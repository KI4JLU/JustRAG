package manager

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/sandbox"
	"github.com/justrag/go-backend/internal/sandbox/runner"
)

const testToken = "0123456789abcdef0123456789abcdef"

type env struct {
	url  string
	kube *fakeKube
	pool *Pool
	h    *handler
}

// newEnv starts a manager whose pods all lead to runner.
func newEnv(t *testing.T, runner http.HandlerFunc, change func(*fakeKube, *handler)) *env {
	t.Helper()
	stub := httptest.NewServer(runner)
	t.Cleanup(stub.Close)

	k := newFakeKube()
	p := NewPool(k, PoolConfig{Wait: 300 * time.Millisecond, Tick: 10 * time.Millisecond})
	h := newHandler(p, testToken, 20*time.Second)
	h.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !strings.HasPrefix(addr, "10.0.0.") || !strings.HasSuffix(addr, ":8080") {
			return nil, fmt.Errorf("unexpected address %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, stub.Listener.Addr().String())
	}
	if change != nil {
		change(k, h)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = p.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	srv := NewServer(h)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return &env{url: "http://" + ln.Addr().String(), kube: k, pool: p, h: h}
}

func (e *env) request(t *testing.T, ctx context.Context, body io.Reader) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url+"/v1/runs", body)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(sandbox.OwnerHeader, "owner-1")
	r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	return r
}

func do(t *testing.T, r *http.Request) (status int, body string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func eventually(t *testing.T, within time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not within %v: %s", within, what)
		}
	}
}

func (e *env) wantDeleted(t *testing.T, n int) {
	t.Helper()
	eventually(t, 2*time.Second, fmt.Sprintf("%d pods deleted", n), func() bool {
		_, deleted, _ := e.kube.counts()
		return deleted == n
	})
}

func (e *env) metrics(t *testing.T) string {
	t.Helper()
	resp, err := http.Get(e.url + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestAuth(t *testing.T) {
	e := newEnv(t, func(http.ResponseWriter, *http.Request) { t.Error("the runner was called") }, nil)
	eventually(t, 2*time.Second, "pool filled", func() bool { return e.pool.count(stateIdle) == 3 })
	for name, tc := range map[string]struct {
		change func(http.Header)
		status int
		body   string
	}{
		"wrong token":   {func(h http.Header) { h.Set("Authorization", "Bearer "+testToken+"x") }, 401, "unauthorized"},
		"bare token":    {func(h http.Header) { h.Set("Authorization", testToken) }, 401, "unauthorized"},
		"missing token": {func(h http.Header) { h.Del("Authorization") }, 401, "unauthorized"},
		"missing owner": {func(h http.Header) { h.Del(sandbox.OwnerHeader) }, 400, "bad_request"},
	} {
		t.Run(name, func(t *testing.T) {
			r := e.request(t, t.Context(), strings.NewReader("x"))
			tc.change(r.Header)
			if status, body := do(t, r); status != tc.status || !strings.Contains(body, tc.body) {
				t.Errorf("got %d %s, want %d %s", status, body, tc.status, tc.body)
			}
		})
	}
	if _, deleted, _ := e.kube.counts(); deleted != 0 || e.pool.count(stateIdle) != 3 {
		t.Error("a refused request claimed a pod")
	}
}

func TestProxies(t *testing.T) {
	reqBody, respBody := make([]byte, 3<<20), make([]byte, 2<<20)
	_, _ = rand.Read(reqBody)
	_, _ = rand.Read(respBody)
	type seen struct {
		header http.Header
		length int64
		body   []byte
		path   string
	}
	got := make(chan seen, 1)
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- seen{r.Header, r.ContentLength, b, r.URL.Path}
		w.Header().Set("Content-Type", "multipart/form-data; boundary=y")
		w.Header().Set("Set-Cookie", "a=b")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(respBody)
	}, nil)

	tokens := map[string]bool{}
	for _, length := range []int64{int64(len(reqBody)), -1} {
		r := e.request(t, t.Context(), bytes.NewReader(reqBody))
		r.ContentLength = length
		r.Header.Set("Cookie", "secret=1")
		r.Header.Set("X-Other", "1")
		r.Header.Set("Accept-Encoding", "identity")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || !bytes.Equal(b, respBody) || resp.StatusCode != http.StatusOK {
			t.Fatalf("response changed: status %d, %d bytes, err %v", resp.StatusCode, len(b), err)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "multipart/form-data; boundary=y" {
			t.Errorf("response Content-Type = %q", ct)
		}
		for _, name := range []string{"Set-Cookie", "Content-Encoding"} {
			if v := resp.Header.Get(name); v != "" {
				t.Errorf("the runner's %s reached the client: %q", name, v)
			}
		}
		s := <-got
		if !bytes.Equal(s.body, reqBody) || s.length != length || s.path != "/v1/runs" {
			t.Errorf("request changed: %d bytes, length %d, path %s", len(s.body), s.length, s.path)
		}
		s.header.Del("User-Agent") // Go's own
		s.header.Del("Content-Length")
		auth, _ := strings.CutPrefix(s.header.Get("Authorization"), "Bearer ")
		if len(auth) != 64 || auth == testToken || tokens[auth] {
			t.Error("the runner did not get a token of its own")
		}
		tokens[auth] = true
		if len(s.header) != 3 || s.header.Get(sandbox.OwnerHeader) != "owner-1" ||
			s.header.Get("Content-Type") != "multipart/form-data; boundary=x" {
			t.Errorf("the runner got %d headers: %v", len(s.header), s.header)
		}
	}
	e.wantDeleted(t, 2)
	m := e.metrics(t)
	for _, line := range []string{`sandbox_runs_total{result="done"} 2`, `sandbox_wait_seconds_count 2`, `sandbox_pods{state="busy"} 0`} {
		if !strings.Contains(m, line) {
			t.Errorf("metrics lack %s", line)
		}
	}
	if strings.Contains(m, "rag_") {
		t.Error("the app's metrics are served")
	}
}

func TestRunnerStatusPassesThrough(t *testing.T) {
	status := make(chan int, 1)
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(<-status)
		_, _ = io.WriteString(w, "why")
	}, func(k *fakeKube, _ *handler) { k.ip = "10.0.0.1" }) // a kept connection would be reused
	var conns atomic.Int32
	dial := e.h.transport.DialContext
	e.h.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conns.Add(1)
		return dial(ctx, network, addr)
	}
	codes := []int{400, 413, 500}
	for _, code := range codes {
		status <- code
		if got, body := do(t, e.request(t, t.Context(), strings.NewReader("x"))); got != code || body != "why" {
			t.Fatalf("got %d %q, want %d", got, body, code)
		}
	}
	// A refusal may come long before the upload is complete.
	status <- 413
	if got, body := do(t, e.request(t, t.Context(), bytes.NewReader(make([]byte, 20<<20)))); got != 413 || body != "why" {
		t.Fatalf("early refusal: got %d %q, want 413", got, body)
	}
	e.wantDeleted(t, len(codes)+1)
	if n := conns.Load(); int(n) != len(codes)+1 {
		t.Errorf("%d connections for %d requests", n, len(codes)+1)
	}
}

// rawRunner answers with raw bytes and closes the connection.
func rawRunner(answer string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(err)
		}
		_, _ = io.WriteString(conn, answer)
		_ = conn.Close()
	}
}

func TestRunnerDies(t *testing.T) {
	for name, answer := range map[string]string{
		"before the response": "",
		"garbage":             "hello\r\n\r\n",
		"switching protocols": "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n",
		"invalid status":      "HTTP/1.1 099 Odd\r\nContent-Length: 0\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, rawRunner(answer), nil)
			if status, body := do(t, e.request(t, t.Context(), strings.NewReader("x"))); status != 502 || !strings.Contains(body, `"crashed"`) {
				t.Errorf("got %d %s, want 502 crashed", status, body)
			}
			e.wantDeleted(t, 1)
			eventually(t, 2*time.Second, "result counted", func() bool {
				return strings.Contains(e.metrics(t), `sandbox_runs_total{result="crashed"} 1`)
			})
		})
	}
	for name, answer := range map[string]string{
		"mid-body, with length": "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nabc",
		"mid-body, chunked":     "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, rawRunner(answer), nil)
			resp, err := http.DefaultClient.Do(e.request(t, t.Context(), strings.NewReader("x")))
			if err == nil {
				_, err = io.ReadAll(resp.Body)
				resp.Body.Close()
			}
			if err == nil {
				t.Error("the client got a complete response")
			}
			e.wantDeleted(t, 1)
		})
	}
}

// Nobody answers, so nothing says that the code crashed.
func TestRunnerHangs(t *testing.T) {
	stop := make(chan struct{})
	e := newEnv(t, func(_ http.ResponseWriter, r *http.Request) { <-stop },
		func(_ *fakeKube, h *handler) { h.maxRequest = 200 * time.Millisecond })
	defer close(stop)
	e.wantUnreachable(t)
}

// vanishedConn is a connection whose peer stopped answering after it took the
// request: the keep-alive probes fail.
type vanishedConn struct {
	net.Conn
	wrote chan struct{}
	once  sync.Once
}

func (c *vanishedConn) Write(b []byte) (int, error) {
	defer c.once.Do(func() { close(c.wrote) })
	return len(b), nil
}

func (c *vanishedConn) Read([]byte) (int, error) {
	<-c.wrote
	return 0, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}
}

// The kernel kills a gVisor sandbox as a whole when it runs out of memory. The
// connection is then never closed.
func TestRunnerVanishes(t *testing.T) {
	logs := captureLogs(t)
	e := newEnv(t, func(http.ResponseWriter, *http.Request) {}, func(_ *fakeKube, h *handler) {
		dial := h.transport.DialContext
		h.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dial(ctx, network, addr)
			return &vanishedConn{Conn: conn, wrote: make(chan struct{})}, err
		}
	})
	if status, body := do(t, e.request(t, t.Context(), strings.NewReader("x"))); status != 502 || !strings.Contains(body, `"crashed"`) {
		t.Errorf("got %d %s, want 502 crashed", status, body)
	}
	e.wantDeleted(t, 1)
	if !strings.Contains(logs.String(), "class=lost\n") {
		t.Errorf("no class lost in the log:\n%s", logs)
	}
}

func (e *env) wantUnreachable(t *testing.T) {
	t.Helper()
	if status, body := do(t, e.request(t, t.Context(), strings.NewReader("x"))); status != 502 || body != `{"error":"unreachable"}`+"\n" {
		t.Errorf("got %d %s, want 502 unreachable", status, body)
	}
	e.wantDeleted(t, 1)
	eventually(t, 2*time.Second, "result counted", func() bool {
		return strings.Contains(e.metrics(t), `sandbox_runs_total{result="unreachable"} 1`)
	})
	if strings.Contains(e.metrics(t), `result="crashed"`) {
		t.Error("also counted as crashed")
	}
}

// The node is gone, but the pool does not know yet. The refusal comes while
// the client is still sending.
func TestRunnerUnreachable(t *testing.T) {
	e := newEnv(t, nil, func(_ *fakeKube, h *handler) {
		h.transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:1")
		}
	})
	e.wantUnreachable(t)
	if status, body := do(t, e.request(t, t.Context(), bytes.NewReader(make([]byte, 20<<20)))); status != 502 || !strings.Contains(body, `"unreachable"`) {
		t.Errorf("big upload: got %d %s, want 502 unreachable", status, body)
	}
}

func TestClientDisconnect(t *testing.T) {
	running := make(chan struct{})
	stop := make(chan struct{})
	e := newEnv(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(running)
		<-stop
	}, nil)
	defer close(stop)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-running
		cancel()
	}()
	if resp, err := http.DefaultClient.Do(e.request(t, ctx, strings.NewReader("x"))); err == nil {
		resp.Body.Close()
		t.Fatal("the request was not cancelled")
	}
	e.wantDeleted(t, 1)
	eventually(t, 2*time.Second, "result counted", func() bool {
		return strings.Contains(e.metrics(t), `sandbox_runs_total{result="disconnected"} 1`)
	})
}

// A client that leaves while it queues goes unnoticed until it gets a pod.
func TestClientGoneWhileQueued(t *testing.T) {
	for name, body := range map[string]string{"whole body sent": "0123456789", "body cut": "01234"} {
		t.Run(name, func(t *testing.T) {
			stop := make(chan struct{})
			e := newEnv(t, func(_ http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				<-stop
			}, func(k *fakeKube, h *handler) {
				k.listErr = errors.New("api down")
				h.pool.cfg.Wait = 10 * time.Second
			})
			defer close(stop)
			conn, err := net.Dial("tcp", strings.TrimPrefix(e.url, "http://"))
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fmt.Fprintf(conn, "POST /v1/runs HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\n%s: o\r\nContent-Length: 10\r\n\r\n%s",
				testToken, sandbox.OwnerHeader, body)
			queued := func() int {
				e.pool.mu.Lock()
				defer e.pool.mu.Unlock()
				return len(e.pool.waiters)
			}
			eventually(t, 2*time.Second, "request queued", func() bool { return queued() == 1 })
			_ = conn.Close()
			e.kube.set(func() { e.kube.listErr = nil })
			e.wantDeleted(t, 1)
		})
	}
}

// A client that stops sending must not keep the pod for the whole time limit.
func TestStalledUpload(t *testing.T) {
	e := newEnv(t, func(_ http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) },
		func(_ *fakeKube, h *handler) { h.uploadTimeout = 200 * time.Millisecond })
	conn, err := net.Dial("tcp", strings.TrimPrefix(e.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "POST /v1/runs HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\n%s: o\r\nContent-Length: 10\r\n\r\n01234",
		testToken, sandbox.OwnerHeader)
	e.wantDeleted(t, 1)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

// The upload limit ends with the upload: a run may take longer.
func TestRunOutlastsUploadTimeout(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(400 * time.Millisecond)
		_, _ = io.WriteString(w, "ok")
	}, func(_ *fakeKube, h *handler) { h.uploadTimeout = 100 * time.Millisecond })
	if status, body := do(t, e.request(t, t.Context(), strings.NewReader("x"))); status != 200 || body != "ok" {
		t.Errorf("got %d %q", status, body)
	}
}

func TestBusy(t *testing.T) {
	e := newEnv(t, func(http.ResponseWriter, *http.Request) {}, func(k *fakeKube, _ *handler) { k.listErr = errors.New("api down") })
	ready := func() int {
		resp, err := http.Get(e.url + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := ready(); got != http.StatusServiceUnavailable {
		t.Errorf("/readyz without pods = %d", got)
	}
	if status, body := do(t, e.request(t, t.Context(), strings.NewReader("x"))); status != 503 || !strings.Contains(body, `"busy"`) {
		t.Errorf("got %d %s, want 503 busy", status, body)
	}
	if m := e.metrics(t); !strings.Contains(m, `sandbox_runs_total{result="busy"} 1`) {
		t.Error("busy was not counted")
	}
	e.kube.set(func() { e.kube.listErr = nil })
	eventually(t, 2*time.Second, "/readyz is 200", func() bool { return ready() == http.StatusOK })
	resp, err := http.Get(e.url + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/healthz = %d", resp.StatusCode)
	}
}

// Go's transport errors quote the runner's bytes: code in the sandbox could
// write into the manager's log.
func TestRunnerErrorLog(t *testing.T) {
	const secret = "INJECTED"
	for name, tc := range map[string]struct {
		runner http.HandlerFunc
		change func(*fakeKube, *handler)
		class  string
	}{
		"status line":  {rawRunner(secret + "\r\n\r\n"), nil, "invalid_answer"},
		"status code":  {rawRunner("HTTP/1.1 " + secret + "\r\n\r\n"), nil, "invalid_answer"},
		"header":       {rawRunner("HTTP/1.1 200 OK\r\n" + secret + "\r\n\r\n"), nil, "invalid_answer"},
		"length":       {rawRunner("HTTP/1.1 200 OK\r\nContent-Length: " + secret + "\r\n\r\n"), nil, "invalid_answer"},
		"encoding":     {rawRunner("HTTP/1.1 200 OK\r\nTransfer-Encoding: " + secret + "\r\n\r\n"), nil, "invalid_answer"},
		"early status": {rawRunner("HTTP/1.1 099 " + secret + "\r\n\r\n"), nil, "invalid_answer"},
		"closed":       {rawRunner(""), nil, "closed"},
		"cut":          {rawRunner("HTTP/1.1 200 OK\r\n" + secret), nil, "invalid_answer"},
		"timeout": {func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}, func(_ *fakeKube, h *handler) { h.maxRequest = 100 * time.Millisecond }, "timeout"},
		"dial": {rawRunner(""), func(_ *fakeKube, h *handler) {
			h.transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:1")
			}
		}, "dial"},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			e := newEnv(t, tc.runner, tc.change)
			if status, _ := do(t, e.request(t, t.Context(), strings.NewReader("x"))); status != 502 {
				t.Errorf("status = %d, want 502", status)
			}
			if strings.Contains(logs.String(), secret) {
				t.Errorf("the runner's bytes are in the log:\n%s", logs)
			}
			if !strings.Contains(logs.String(), "class="+tc.class+"\n") {
				t.Errorf("no class %s in the log:\n%s", tc.class, logs)
			}
		})
	}
}

// A fresh pod accepts its token. If it does not, somebody else was there.
func TestUntrustedPod(t *testing.T) {
	for _, code := range []int{401, 409} {
		logs := captureLogs(t)
		e := newEnv(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, "why")
		}, nil)
		e.wantUnreachable(t)
		if !strings.Contains(logs.String(), fmt.Sprintf("level=WARN msg=sandbox.request.pod_untrusted pod=pod-1 status=%d\n", code)) {
			t.Errorf("runner status %d: no warning in the log:\n%s", code, logs)
		}
	}
}

// The manager and real runners, one per pod.
func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("python3 is required in CI")
		}
		t.Skip("python3 not found")
	}
	logs := captureLogs(t)
	var mu sync.Mutex
	runners := map[string]*httptest.Server{} // by address
	e := newEnv(t, nil, func(k *fakeKube, h *handler) {
		h.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			defer mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, runners[addr].Listener.Addr().String())
		}
	})
	eventually(t, 2*time.Second, "pool filled", func() bool { return e.pool.count(stateIdle) == 3 })
	mu.Lock()
	for i := 1; i <= 3; i++ {
		cfg := runner.DefaultConfig()
		cfg.WorkDir = t.TempDir()
		e.kube.set(func() { cfg.TokenSHA256 = e.kube.hashes[fmt.Sprintf("pod-%d", i)] })
		srv := httptest.NewServer(runner.NewHandler(cfg))
		t.Cleanup(srv.Close)
		runners[fmt.Sprintf("10.0.0.%d:8080", i)] = srv
	}
	mu.Unlock()
	var tokens []string
	e.pool.mu.Lock()
	for _, p := range e.pool.pods {
		tokens = append(tokens, p.token)
	}
	e.pool.mu.Unlock()

	// Code in one pod cannot use up another one: without a token, or with a
	// token of another pod, every runner refuses and stays fresh.
	for i := 1; i <= 3; i++ {
		var own string
		e.kube.set(func() { own = e.kube.hashes[fmt.Sprintf("pod-%d", i)] })
		for _, token := range append([]string{"", testToken, own}, tokens...) {
			if hashToken(token) == own {
				continue
			}
			r := e.request(t, t.Context(), strings.NewReader("x"))
			r.URL.Host = runners[fmt.Sprintf("10.0.0.%d:8080", i)].Listener.Addr().String()
			r.Header.Set("Authorization", "Bearer "+token)
			if token == "" {
				r.Header.Del("Authorization")
			}
			if status, _ := do(t, r); status != http.StatusUnauthorized {
				t.Fatalf("pod %d answered a foreign request with %d", i, status)
			}
		}
	}

	for i := range 3 {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		if err := sandbox.Write(mw, "meta", sandbox.RunMeta{Code: fmt.Sprintf("print(%d)", i)}, nil); err != nil {
			t.Fatal(err)
		}
		r := e.request(t, t.Context(), &body)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		var res sandbox.RunResult
		if err := sandbox.ReadHead(multipart.NewReader(resp.Body, params["boundary"]), "result", &res, 1<<20); err != nil {
			t.Fatalf("status %d: %v", resp.StatusCode, err)
		}
		if res.Outcome != sandbox.OutcomeOK || res.Stdout != fmt.Sprintf("%d\n", i) {
			t.Errorf("run %d: %+v", i, res)
		}
	}
	for _, token := range tokens {
		if strings.Contains(logs.String(), token) {
			t.Error("a pod token is in the log")
		}
	}
}
