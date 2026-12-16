package ai

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamIdleLimit(t *testing.T) {
	frame := func(s string) string {
		return fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", s)
	}
	const done = "data: [DONE]\n\n"
	for name, tc := range map[string]struct {
		first  time.Duration // 0 = limit
		limit  time.Duration
		delay  time.Duration // before the first write, after the headers
		writes []string
		every  time.Duration // between the writes
		read   time.Duration // what the reader takes for each chunk
		stall  bool          // the provider goes silent after the writes
		cancel bool          // the caller gives up during the silence
		want   string
		err    error
	}{
		"longer than the limit in all": {limit: time.Second, every: 250 * time.Millisecond, want: "abcdef",
			writes: []string{frame("a"), frame("b"), frame("c"), frame("d"), frame("e"), frame("f"), done}},
		// A comment is a byte, too: the provider is there.
		"keep-alive comments": {limit: time.Second, every: 250 * time.Millisecond, want: "a",
			writes: []string{": ping\n\n", ": ping\n\n", ": ping\n\n", ": ping\n\n", ": ping\n\n", frame("a"), done}},
		"slow reader": {limit: 100 * time.Millisecond, read: 250 * time.Millisecond, want: "abc",
			writes: []string{frame("a") + frame("b") + frame("c") + done}},
		"silent in the middle": {limit: 100 * time.Millisecond, writes: []string{frame("a")}, stall: true, want: "a", err: context.DeadlineExceeded},
		"queued":               {first: time.Minute, limit: 100 * time.Millisecond, delay: 500 * time.Millisecond, writes: []string{frame("a") + done}, want: "a"},
		"queued for too long":  {first: 100 * time.Millisecond, limit: time.Hour, stall: true, err: context.DeadlineExceeded},
		"silent after a queue": {first: time.Hour, limit: 100 * time.Millisecond, writes: []string{frame("a")}, stall: true, want: "a", err: context.DeadlineExceeded},
		"caller gives up":      {limit: time.Hour, writes: []string{frame("a")}, stall: true, cancel: true, want: "a", err: context.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stop := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				w.(http.Flusher).Flush()
				time.Sleep(tc.delay)
				for _, s := range tc.writes {
					_, _ = io.WriteString(w, s)
					w.(http.Flusher).Flush()
					time.Sleep(tc.every)
				}
				if tc.stall {
					<-stop
				}
			}))
			defer srv.Close()
			defer close(stop)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ch, err := NewClient(srv.URL, "k").StreamChatCompletion(WithStreamIdleLimit(ctx, cmp.Or(tc.first, tc.limit), tc.limit), ChatRequest{Model: "m"})
			if err != nil {
				t.Fatal(err)
			}
			var got strings.Builder
			var last error
			for c := range ch {
				got.WriteString(c.Content)
				last = c.Err
				if tc.cancel {
					cancel()
				}
				time.Sleep(tc.read)
			}
			if got.String() != tc.want || !errors.Is(last, tc.err) {
				t.Errorf("got %q, %v, want %q, %v", got.String(), last, tc.want, tc.err)
			}
		})
	}
}

// No response at all: the limit covers the wait for the headers.
func TestStreamIdleLimitBeforeResponse(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }))
	defer srv.Close()
	defer close(stop)
	_, err := NewClient(srv.URL, "k").StreamChatCompletion(WithStreamIdleLimit(context.Background(), 100*time.Millisecond, time.Hour), ChatRequest{Model: "m"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}

// Headers do not start the wait for the first byte anew.
func TestStreamIdleLimitFirstByteInAll(t *testing.T) {
	const part = 800 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(part)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(part)
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	ch, err := NewClient(srv.URL, "k").StreamChatCompletion(WithStreamIdleLimit(context.Background(), time.Second, time.Hour), ChatRequest{Model: "m"})
	if err == nil {
		for c := range ch {
			err = c.Err
		}
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}
