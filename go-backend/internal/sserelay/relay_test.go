package sserelay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// flushedRecorder wraps httptest.ResponseRecorder and implements http.Flusher
// so that writeSSEEvent's Flush() call is exercised in tests.
type flushedRecorder struct {
	*httptest.ResponseRecorder
	flushed bool
}

func (r *flushedRecorder) Flush() {
	r.flushed = true
	r.ResponseRecorder.Flush()
}

func newFlushedRecorder() *flushedRecorder {
	return &flushedRecorder{ResponseRecorder: httptest.NewRecorder()}
}

// TestWriteSSEEvent_Format verifies that writeSSEEvent produces the correct
// "data: <payload>\n\n" framing and triggers a Flush.
func TestWriteSSEEvent_Format(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    string
	}{
		{
			name:    "JSON payload",
			payload: `{"type":"progress","step":1}`,
			want:    "data: {\"type\":\"progress\",\"step\":1}\n\n",
		},
		{
			name:    "heartbeat payload",
			payload: `{"type":"heartbeat"}`,
			want:    "data: {\"type\":\"heartbeat\"}\n\n",
		},
		{
			name:    "simple string",
			payload: "hello",
			want:    "data: hello\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := newFlushedRecorder()
			writeSSEEvent(rec, tt.payload)

			got := rec.Body.String()
			if got != tt.want {
				t.Errorf("body:\n  want %q\n   got %q", tt.want, got)
			}
			if !rec.flushed {
				t.Error("Flush was not called")
			}
		})
	}
}

// TestWriteSSEEvent_NoFlusher verifies writeSSEEvent does not panic when the
// ResponseWriter does not implement http.Flusher (e.g. a plain httptest.ResponseRecorder).
func TestWriteSSEEvent_NoFlusher(t *testing.T) {
	// httptest.ResponseRecorder does implement Flusher, so use a minimal stub.
	var plain plainWriter
	writeSSEEvent(&plain, "test")

	want := "data: test\n\n"
	if plain.buf != want {
		t.Errorf("want %q, got %q", want, plain.buf)
	}
}

// plainWriter is a minimal http.ResponseWriter that does NOT implement http.Flusher.
type plainWriter struct {
	buf     string
	headers http.Header
}

func (p *plainWriter) Header() http.Header {
	if p.headers == nil {
		p.headers = make(http.Header)
	}
	return p.headers
}
func (p *plainWriter) Write(b []byte) (int, error) { p.buf += string(b); return len(b), nil }
func (p *plainWriter) WriteHeader(_ int)           {}

// TestWriteSSEEvent_MultipleEvents verifies that multiple events written
// sequentially are all correctly framed and flushed.
func TestWriteSSEEvent_MultipleEvents(t *testing.T) {
	rec := newFlushedRecorder()

	events := []string{
		`{"type":"start"}`,
		`{"type":"progress","pct":50}`,
		`{"type":"done"}`,
	}
	for _, e := range events {
		writeSSEEvent(rec, e)
	}

	body := rec.Body.String()
	for _, e := range events {
		want := "data: " + e + "\n\n"
		if !strings.Contains(body, want) {
			t.Errorf("expected body to contain %q, got:\n%s", want, body)
		}
	}
}
