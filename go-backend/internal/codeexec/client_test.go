package codeexec

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/sandbox"
	"github.com/justrag/go-backend/internal/sandbox/runner"
	"github.com/justrag/go-backend/internal/userfiles"
)

// A refusal that arrives while the files are still being sent is an answer,
// not a broken connection.
func TestEarlyAnswerDuringUpload(t *testing.T) {
	small := startRunner(t, func(c *runner.Config) { c.MaxInput = 1 << 20 })
	conflict := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(409) }))
	defer conflict.Close()
	manager := func(status int, body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	w := newWorld()
	big := w.add("1", "big.bin", strings.Repeat("x", 40<<20))
	for url, want := range map[string]string{
		small.URL:                               "too large",
		conflict.URL:                            "not available",
		manager(503, `{"error":"busy"}`):        "busy",
		manager(502, `{"error":"crashed"}`):     "crashed",
		manager(502, `{"error":"unreachable"}`): "not available",
	} {
		for range 10 {
			_, err := w.executor(url).Run(WithTurn(context.Background(), NewTurn(testUser, []userfiles.UserFile{big})), "print(1)")
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want %q", err, want)
			}
		}
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	_, err := newWorld().executor(srv.URL).Run(WithTurn(context.Background(), NewTurn(testUser, nil)), "print(1)")
	if err == nil || !strings.Contains(err.Error(), "not available") || hits.Load() != 0 {
		t.Errorf("err = %v, %d requests to the other host", err, hits.Load())
	}
}

func TestRequestHeaders(t *testing.T) {
	got := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header
		w.WriteHeader(503)
	}))
	defer srv.Close()
	e := newWorld().executor(srv.URL + "/")
	// Go never proxies localhost, so only the field can be checked.
	if e.client.transport.Proxy != nil {
		t.Error("the client uses a proxy")
	}
	_, _ = e.Run(WithTurn(context.Background(), NewTurn("abc", nil)), "print(1)")
	h := <-got
	// With it the server closes at once and an early refusal can get lost,
	// which is too rare on a fast machine for TestEarlyAnswerDuringUpload.
	if c := h.Get("Connection"); c != "" {
		t.Errorf("connection = %q", c)
	}
	// SHA-256 test vector for "abc".
	if o := h.Get(sandbox.OwnerHeader); o != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("owner = %q", o)
	}
	if a := h.Get("Authorization"); a != "Bearer "+testToken {
		t.Errorf("authorization = %q", a)
	}
}

// The sandbox's own deadline and the caller's end are told apart.
func TestNoAnswerInTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer srv.Close()
	w := newWorld()
	e := w.executor(srv.URL)

	ctx, cancel := context.WithCancel(WithTurn(context.Background(), NewTurn(testUser, nil)))
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err := e.Run(ctx, "print(1)")
	var ve *mcp.VisibleError
	if !errors.As(err, &ve) || !errors.Is(err, context.Canceled) || !strings.Contains(ve.Msg, "cancelled") {
		t.Errorf("cancelled call: %v", err)
	}

	if e.client.timeout != 150*time.Second {
		t.Errorf("request timeout = %v", e.client.timeout)
	}
	e.client.timeout = 50 * time.Millisecond
	_, err = e.Run(WithTurn(context.Background(), NewTurn(testUser, nil)), "print(1)")
	if err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("hung sandbox: %v", err)
	}
}

// The error body of the answer may never end.
func TestStalledErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(502)
		_, _ = io.WriteString(w, `{"error":`)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := NewClient(srv.URL, testToken)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, _, rerr := c.run(ctx, "owner", sandbox.RunMeta{Code: "print(1)"}, nil, t.TempDir()); rerr == nil || rerr.msg != msgCancelled || rerr.outcome != "" {
		t.Errorf("cancelled call: %+v", rerr)
	}
	c.timeout = 50 * time.Millisecond
	if _, _, rerr := c.run(context.Background(), "owner", sandbox.RunMeta{Code: "print(1)"}, nil, t.TempDir()); rerr == nil || rerr.outcome != outcomeUnavailable {
		t.Errorf("hung sandbox: %+v", rerr)
	}
}

// Without a connection no run can have crashed.
func TestNotConnected(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // complains about the TLS bytes
	srv.Start()
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	for name, c := range map[string]*Client{
		"no scheme":           NewClient("sandbox.local", testToken),
		"unknown scheme":      NewClient("ftp://"+host, testToken),
		"newline in token":    NewClient(srv.URL, testToken+"\n"),
		"https to plain http": NewClient("https://"+host, testToken),
	} {
		_, _, rerr := c.run(context.Background(), "owner", sandbox.RunMeta{Code: "print(1)"}, nil, t.TempDir())
		if rerr == nil || rerr.outcome != outcomeUnavailable || rerr.msg != msgUnavailable || rerr.class != "not_connected" {
			t.Errorf("%s: %+v", name, rerr)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests arrived", hits.Load())
	}
}
