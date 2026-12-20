//go:build chromium

package fetcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/launcher"
)

// Oracle: the HTTP status the server sent. A page that stays an error page in
// the browser must not read as a success, or its text is stored as a source;
// a challenge that lets the browser through counts as the page behind it.
func TestFetchTier2_ReportsThePagesOwnStatus(t *testing.T) {
	bin, ok := launcher.LookPath()
	if !ok {
		t.Skip("no Chromium installed")
	}
	const text = "<p>A long enough paragraph of text, so that the page has something to extract from it.</p>"
	challenged := false
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// A subresource's and a frame's status are not the page's.
		_, _ = w.Write([]byte(text + `<img src="/missing.png"><iframe src="/blocked"></iframe>`))
	})
	mux.HandleFunc("/blocked", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(text))
	})
	mux.HandleFunc("/challenge", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if !challenged {
			challenged = true
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<script>location.reload()</script>`))
			return
		}
		_, _ = w.Write([]byte(text))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	f := New(ctx, Config{BrowserBin: bin})
	defer f.Close() //nolint:errcheck
	for path, want := range map[string]int{"/ok": 200, "/blocked": 403, "/challenge": 200} {
		res, err := f.Fetch(ctx, srv.URL+path, Options{Mode: ModeBrowser, AllowPrivateHosts: true})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if res.StatusCode != want {
			t.Errorf("%s: status = %d, want %d", path, res.StatusCode, want)
		}
		if got := res.Headers["content-type"]; got != "text/html" {
			t.Errorf("%s: content-type = %q", path, got)
		}
	}
}
