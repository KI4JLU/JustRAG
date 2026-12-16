package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Oracle: only a caller that asks for a complete stream gets an error for one
// that closes early; a finish reason or [DONE] makes it complete.
func TestWithCompleteStream(t *testing.T) {
	const half = `data: {"choices":[{"delta":{"content":"half"}}]}` + "\n\n"
	for name, tc := range map[string]struct {
		body   string
		strict bool
		cut    bool
	}{
		"cut off":       {half, true, true},
		"cut off, lax":  {half, false, false},
		"done":          {half + "data: [DONE]\n\n", true, false},
		"finish reason": {half + `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n", true, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, tc.body)
		}))
		ctx := context.Context(t.Context())
		if tc.strict {
			ctx = WithCompleteStream(ctx)
		}
		ch, err := NewClient(srv.URL, "").StreamChatCompletion(ctx, ChatRequest{Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		var last StreamChunk
		for c := range ch {
			last = c
		}
		srv.Close()
		if !last.Done || errors.Is(last.Err, errStreamCutOff) != tc.cut {
			t.Errorf("%s: last chunk %+v", name, last)
		}
	}
}
