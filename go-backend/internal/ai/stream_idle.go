package ai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ErrStreamSilent is in the error of a stream that a limit of
// WithStreamIdleLimit ended. It is a context.DeadlineExceeded.
var ErrStreamSilent = fmt.Errorf("%w", context.DeadlineExceeded)

type streamIdleKey struct{}

type streamIdle struct{ first, idle time.Duration }

// WithStreamIdleLimit bounds the silence of every completion stream opened
// with the returned context: one that gets no first byte of its response
// within first, or then no byte from the provider for idle, ends with an error
// wrapping ErrStreamSilent. The wait for the first byte has its own
// limit because a busy server queues requests and reads long prompts in
// silence. The client has no limit of its own, because a long answer is
// legitimate; without an idle limit it stays that way.
func WithStreamIdleLimit(ctx context.Context, first, idle time.Duration) context.Context {
	return context.WithValue(ctx, streamIdleKey{}, streamIdle{first, idle})
}

// doStream sends a streaming request under the idle limit of its context.
func (c *Client) doStream(req *http.Request) (*http.Response, error) {
	limit, _ := req.Context().Value(streamIdleKey{}).(streamIdle)
	if limit.idle <= 0 {
		return c.httpClient.Do(req)
	}
	ctx, cancel := context.WithCancel(req.Context())
	w := &idleWatch{streamIdle: limit, cancel: cancel}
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

// idleWatch cancels a request that waits for the provider longer than its
// limits.
type idleWatch struct {
	streamIdle
	cancel context.CancelFunc
	begun  bool          // the first byte of the body is there
	waited time.Duration // for the first byte, so far: headers may come before it
}

// wait runs fn, which waits for the provider. Only that time counts: a slow
// reader of the stream is no silent provider.
func (w *idleWatch) wait(fn func() error) error {
	what, limit, left := "nothing", w.idle, w.idle
	if !w.begun {
		what, limit, left = "no first byte", w.first, w.first-w.waited
	}
	start := time.Now()
	t := time.AfterFunc(left, w.cancel)
	err := fn()
	w.waited += time.Since(start)
	if !t.Stop() {
		return fmt.Errorf("ai: the provider sent %s for %s: %w", what, limit, ErrStreamSilent)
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
	b.watch.begun = b.watch.begun || n > 0
	return n, err
}

func (b *idleBody) Close() error {
	defer b.watch.cancel()
	return b.ReadCloser.Close()
}
