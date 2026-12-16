package ai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

type streamIdleKey struct{}

// WithStreamIdleLimit bounds the silence of every completion stream opened
// with the returned context: one that gets no byte from the provider for d,
// before its response starts or in the middle, ends with an error wrapping
// context.DeadlineExceeded. The client has no limit of its own, because a long
// answer is legitimate; 0 keeps it that way.
func WithStreamIdleLimit(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, streamIdleKey{}, d)
}

// doStream sends a streaming request under the idle limit of its context.
func (c *Client) doStream(req *http.Request) (*http.Response, error) {
	limit, _ := req.Context().Value(streamIdleKey{}).(time.Duration)
	if limit <= 0 {
		return c.httpClient.Do(req)
	}
	ctx, cancel := context.WithCancel(req.Context())
	w := &idleWatch{limit: limit, cancel: cancel}
	var resp *http.Response
	err := w.wait(func() (err error) {
		resp, err = c.httpClient.Do(req.WithContext(ctx)) //nolint:bodyclose // closed by idleBody.Close
		return err
	})
	if err != nil {
		if resp != nil {
			_ = resp.Body.Close()
		}
		cancel()
		return nil, err
	}
	resp.Body = &idleBody{ReadCloser: resp.Body, watch: w}
	return resp, nil
}

// idleWatch cancels a request that waits for the provider longer than limit.
type idleWatch struct {
	limit  time.Duration
	cancel context.CancelFunc
}

// wait runs fn, which waits for the provider. Only that time counts: a slow
// reader of the stream is no silent provider.
func (w *idleWatch) wait(fn func() error) error {
	t := time.AfterFunc(w.limit, w.cancel)
	err := fn()
	if !t.Stop() {
		return fmt.Errorf("ai: the provider sent nothing for %s: %w", w.limit, context.DeadlineExceeded)
	}
	return err
}

type idleBody struct {
	io.ReadCloser
	watch *idleWatch
}

func (b *idleBody) Read(p []byte) (n int, err error) {
	err = b.watch.wait(func() (err error) {
		n, err = b.ReadCloser.Read(p)
		return err
	})
	return n, err
}

func (b *idleBody) Close() error {
	defer b.watch.cancel()
	return b.ReadCloser.Close()
}
