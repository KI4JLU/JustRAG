//nolint:bodyclose // the request helpers close every body through t.Cleanup
package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/sandbox"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("python3 is required in CI")
		}
		t.Skip("python3 not found")
	}
	cfg := DefaultConfig()
	cfg.WorkDir = t.TempDir()
	cfg.MaxRun = 20 * time.Second
	return cfg
}

func serve(t *testing.T, cfg Config) string {
	t.Helper()
	srv := httptest.NewServer(NewHandler(cfg))
	t.Cleanup(srv.Close)
	return srv.URL
}

type input struct{ name, data string }

func encode(t *testing.T, meta sandbox.RunMeta, inputs []input) (contentType string, body *bytes.Buffer) {
	t.Helper()
	var files []sandbox.File
	for _, in := range inputs {
		fi := sandbox.FileInfo{Name: in.name, Size: int64(len(in.data))}
		meta.Files = append(meta.Files, fi)
		files = append(files, sandbox.File{FileInfo: fi, Open: func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(in.data)), nil
		}})
	}
	body = &bytes.Buffer{}
	w := multipart.NewWriter(body)
	if err := sandbox.Write(w, "meta", meta, files); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), body
}

func newRequest(url, contentType string, body io.Reader) *http.Request {
	req := httptest.NewRequest(http.MethodPost, url+"/v1/runs", body)
	req.RequestURI = "" // makes it a client request
	req.Header.Set("Content-Type", contentType)
	req.Header.Set(sandbox.OwnerHeader, "u1")
	return req
}

func post(t *testing.T, url string, meta sandbox.RunMeta, inputs ...input) *http.Response {
	t.Helper()
	ct, body := encode(t, meta, inputs)
	resp, err := http.DefaultClient.Do(newRequest(url, ct, body))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func decode(resp *http.Response) (res sandbox.RunResult, files map[string]string, err error) {
	_, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return res, nil, err
	}
	mr := multipart.NewReader(resp.Body, params["boundary"])
	if err := sandbox.ReadHead(mr, "result", &res, 1<<20); err != nil {
		return res, nil, err
	}
	files = map[string]string{}
	err = sandbox.ReadFiles(mr, res.Files, 100<<20, func(fi sandbox.FileInfo, r io.Reader) error {
		b, err := io.ReadAll(r)
		files[fi.Name] = string(b)
		return err
	})
	return res, files, err
}

func run(t *testing.T, url string, meta sandbox.RunMeta, inputs ...input) (sandbox.RunResult, map[string]string) {
	t.Helper()
	resp := post(t, url, meta, inputs...)
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	res, files, err := decode(resp)
	if err != nil {
		t.Fatal(err)
	}
	return res, files
}

func wantError(t *testing.T, resp *http.Response, status int, code string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != status || body.Error != code {
		t.Fatalf("got %d %q, want %d %q", resp.StatusCode, body.Error, status, code)
	}
}

func code(lines ...string) sandbox.RunMeta {
	return sandbox.RunMeta{Code: strings.Join(lines, "\n")}
}

func TestHealthz(t *testing.T) {
	resp, err := http.Get(serve(t, DefaultConfig()) + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestRunPrints(t *testing.T) {
	res, _ := run(t, serve(t, testConfig(t)), code("print(1+1)"))
	if res.Outcome != sandbox.OutcomeOK || res.Stdout != "2\n" || res.ExitCode != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestRunPythonError(t *testing.T) {
	res, _ := run(t, serve(t, testConfig(t)), code("1/0"))
	if res.Outcome != sandbox.OutcomeError || res.ExitCode != 1 || !strings.Contains(res.Stderr, "ZeroDivisionError") {
		t.Fatalf("%+v", res)
	}
}

func TestRunCrashed(t *testing.T) {
	res, _ := run(t, serve(t, testConfig(t)), code("import os", "os.kill(os.getpid(), 9)"))
	if res.Outcome != sandbox.OutcomeCrashed {
		t.Fatalf("%+v", res)
	}
}

// Past the pod's limit the kernel kills the whole gVisor sandbox, runner
// included. So the code must meet a limit of its own first.
func TestMemoryLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the limit needs Linux")
	}
	// bytearray reserves the memory without using it.
	res, _ := run(t, serve(t, testConfig(t)), code("print('started')", "bytearray(2 << 30)"))
	if res.Outcome != sandbox.OutcomeError || res.Stdout != "started\n" || !strings.Contains(res.Stderr, "MemoryError") {
		t.Errorf("2 GiB: %+v", res)
	}
	res, _ = run(t, serve(t, testConfig(t)), code(
		"import resource",
		"bytearray(500 << 20)",
		"print(*resource.getrlimit(resource.RLIMIT_AS))", // hard too: the code cannot raise it
	))
	if want := fmt.Sprintf("%d %[1]d\n", 900<<20); res.Outcome != sandbox.OutcomeOK || res.Stdout != want {
		t.Errorf("500 MiB: %+v, want limits %s", res, want)
	}
}

// Each thread reserves address space, which counts towards the limit.
func TestMemoryLimitAllowsThreads(t *testing.T) {
	res, _ := run(t, serve(t, testConfig(t)), code(
		"import threading",
		"gate = threading.Barrier(33)",
		"def work():",
		"    data = [str(i) for i in range(1000)]",
		"    gate.wait(10)",
		"for _ in range(32): threading.Thread(target=work).start()",
		"gate.wait(10)",
		"print('ok')",
	))
	if res.Outcome != sandbox.OutcomeOK || res.Stdout != "ok\n" {
		t.Fatalf("%+v", res)
	}
}

func TestMissingPython(t *testing.T) {
	cfg := testConfig(t)
	cfg.Python = "no-such-python"
	wantError(t, post(t, serve(t, cfg), code("print(1)")), http.StatusInternalServerError, "internal")
}

func TestRunTimeout(t *testing.T) {
	cfg := testConfig(t)
	cfg.MaxRun = time.Second
	meta := code("open('out/partial.txt','w').write('x')", "print('started')", "while True: pass")
	meta.TimeoutSeconds = 1 << 40 // capped at MaxRun
	start := time.Now()
	res, files := run(t, serve(t, cfg), meta)
	if res.Outcome != sandbox.OutcomeTimeout || time.Since(start) > 4*time.Second {
		t.Fatalf("after %s: %+v", time.Since(start), res)
	}
	if res.Stdout != "started\n" || files["partial.txt"] != "x" {
		t.Fatalf("partial result lost: %+v %v", res, files)
	}
}

func TestClientTimeout(t *testing.T) {
	meta := code("while True: pass")
	meta.TimeoutSeconds = 1
	start := time.Now()
	res, _ := run(t, serve(t, testConfig(t)), meta)
	if res.Outcome != sandbox.OutcomeTimeout || time.Since(start) > 4*time.Second {
		t.Fatalf("after %s: %+v", time.Since(start), res)
	}
}

func TestBackgroundChildDoesNotHang(t *testing.T) {
	start := time.Now()
	res, _ := run(t, serve(t, testConfig(t)), code(
		"import subprocess",
		"p = subprocess.Popen(['sleep', '30'], start_new_session=True)",
		"print(p.pid)",
	))
	// Outside a container the runner cannot reach a process in a new session.
	if pid, err := strconv.Atoi(strings.TrimSpace(res.Stdout)); err == nil && pid > 1 {
		defer syscall.Kill(pid, syscall.SIGKILL)
	}
	if res.Outcome != sandbox.OutcomeOK || time.Since(start) > 4*time.Second {
		t.Fatalf("after %s: %+v", time.Since(start), res)
	}
}

func TestLeftoverInGroupIsKilled(t *testing.T) {
	res, _ := run(t, serve(t, testConfig(t)), code(
		"import subprocess",
		"print(subprocess.Popen(['sleep', '30'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).pid)",
	))
	pid, err := strconv.Atoi(strings.TrimSpace(res.Stdout))
	if err != nil {
		t.Fatalf("%+v", res)
	}
	waitGone(t, pid)
}

// waitGone fails unless pid is dead (a zombie counts) within two seconds.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		// "pid (name) state …"; the name may contain anything.
		if i := bytes.LastIndex(stat, []byte(") ")); i >= 0 && stat[i+2] == 'Z' {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("process is still running")
		}
	}
}

func TestDisconnectKillsRun(t *testing.T) {
	cfg := testConfig(t)
	ct, body := encode(t, code(
		"import os, time",
		"open('pid.tmp','w').write(str(os.getpid()))",
		"os.rename('pid.tmp', 'pid')",
		"time.sleep(15)",
	), nil)
	// Bytes after the closing boundary: the runner must still reach the body's
	// end, or net/http does not watch the connection.
	body.Write(make([]byte, 64<<10))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := newRequest(serve(t, cfg), ct, body).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	var pid int
	for deadline := time.Now().Add(5 * time.Second); pid == 0; time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(cfg.WorkDir, "pid"))
		pid, _ = strconv.Atoi(string(b))
		if time.Now().After(deadline) {
			t.Fatal("run did not start")
		}
	}
	cancel()
	<-done
	waitGone(t, pid)
}

func TestStdoutCapped(t *testing.T) {
	res, _ := run(t, serve(t, testConfig(t)), code("print('x' * 5_000_000)"))
	if len(res.Stdout) != 64*1024 || !res.StdoutTruncated || res.StderrTruncated || res.Outcome != sandbox.OutcomeOK {
		t.Fatalf("len %d truncated %v outcome %s", len(res.Stdout), res.StdoutTruncated, res.Outcome)
	}
}

func TestStdoutInvalidUTF8Capped(t *testing.T) {
	// Every replacement character is three bytes: the cap holds after repair.
	res, _ := run(t, serve(t, testConfig(t)), code("import sys", `sys.stdout.buffer.write(b'a\xff' * 30_000)`))
	if len(res.Stdout) > 64*1024 || !res.StdoutTruncated || !strings.HasPrefix(res.Stdout, "a�a") {
		t.Fatalf("len %d truncated %v", len(res.Stdout), res.StdoutTruncated)
	}
}

func TestChildEnv(t *testing.T) {
	t.Setenv("SANDBOX_TEST_SECRET", "x")
	res, _ := run(t, serve(t, testConfig(t)), code("import os", "print(*sorted(os.environ))"))
	got := strings.Fields(res.Stdout)
	// Python itself adds LC_CTYPE when it coerces the C locale.
	got = slices.DeleteFunc(got, func(s string) bool { return s == "LC_CTYPE" })
	want := []string{"HOME", "MALLOC_ARENA_MAX", "MPLBACKEND", "MPLCONFIGDIR", "OPENBLAS_NUM_THREADS", "PATH", "PYTHONUNBUFFERED"}
	if !slices.Equal(got, want) {
		t.Fatalf("env %v", got)
	}
}

func TestInputNames(t *testing.T) {
	parent := t.TempDir()
	cfg := testConfig(t)
	cfg.WorkDir = filepath.Join(parent, "work")
	if err := os.Mkdir(cfg.WorkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Reuse = true
	url := serve(t, cfg)
	res, _ := run(t, url, code(
		"import os",
		"for n in sorted(os.listdir('in')): print(n, open('in/' + n).read())",
	), input{"../evil.txt", "1"}, input{"a/b.txt", "2"}, input{`ä "x".csv`, "3"})
	if res.Stdout != "b.txt 2\nevil.txt 1\nä \"x\".csv 3\n" {
		t.Fatalf("%+v", res)
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 1 {
		t.Fatalf("written outside the work dir: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(cfg.WorkDir, "evil.txt")); err == nil {
		t.Fatal("written outside in/")
	}
	for _, name := range []string{".", "..", "", "/", "a/..", "a\x00b", strings.Repeat("x", 256)} {
		wantError(t, post(t, url, code("print(1)"), input{name, "1"}), 400, "bad_request")
	}
	wantError(t, post(t, url, code("print(1)"), input{"a/x", "1"}, input{"b/x", "2"}), 400, "bad_request")
}

func TestOutputs(t *testing.T) {
	cfg := testConfig(t)
	cfg.Reuse = true
	url := serve(t, cfg)

	t.Run("only top-level regular files", func(t *testing.T) {
		res, files := run(t, url, code(
			"import os",
			"open('out/a.txt','w').write('hello')",
			"os.symlink('/etc/passwd', 'out/link')",
			"os.symlink('a.txt', 'out/inner')",
			"os.mkdir('out/sub'); open('out/sub/b.txt','w').write('x')",
			"os.mkfifo('out/fifo')",
		))
		if len(files) != 1 || files["a.txt"] != "hello" || len(res.SkippedFiles) != 0 {
			t.Fatalf("%v %+v", files, res)
		}
	})
	t.Run("out is a symlink", func(t *testing.T) {
		res, files := run(t, url, code("import os", "os.rmdir('out')", "os.symlink('/etc', 'out')"))
		if len(files) != 0 || res.Outcome != sandbox.OutcomeOK {
			t.Fatalf("%v %+v", files, res)
		}
	})
	t.Run("too many", func(t *testing.T) {
		res, files := run(t, url, code("for i in range(12): open(f'out/{i:02}','w').write('x')"))
		if len(files) != 10 || !slices.Equal(res.SkippedFiles, []string{"10", "11"}) {
			t.Fatalf("%v %v", files, res.SkippedFiles)
		}
	})
	t.Run("too big", func(t *testing.T) {
		res, files := run(t, url, code(
			"open('out/big','wb').write(b'x' * (26 << 20))",
			"open('out/small','w').write('x')",
		))
		if len(files) != 1 || files["small"] != "x" || !slices.Equal(res.SkippedFiles, []string{"big"}) {
			t.Fatalf("%d files, skipped %v", len(files), res.SkippedFiles)
		}
	})
	t.Run("flood of names stays bounded", func(t *testing.T) {
		res, files := run(t, url, code("for i in range(5000): open(f'out/{i}','w').close()"))
		if len(files) != 10 || len(res.SkippedFiles) != maxSkipped {
			t.Fatalf("%d files, %d skipped", len(files), len(res.SkippedFiles))
		}
	})
}

// A process the runner cannot reach may still write to an output.
func TestGrowingOutputBreaksOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int64{2, 4} { // grown, shrunk
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		out := outputFile(f, "f", size)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeResult(w, sandbox.RunResult{Files: []sandbox.FileInfo{out.FileInfo}}, []sandbox.File{out})
		}))
		resp, err := http.Get(srv.URL)
		if err == nil {
			_, _, err = decode(resp)
			resp.Body.Close()
		}
		srv.Close()
		if err == nil {
			t.Errorf("declared %d, real 3: response looks complete", size)
		}
	}
}

func TestSingleUse(t *testing.T) {
	url := serve(t, testConfig(t))
	run(t, url, code("print(1)"))
	wantError(t, post(t, url, code("print(1)")), 409, "already_used")

	// The use is claimed before the body is read: a bad request burns it too.
	url = serve(t, testConfig(t))
	wantError(t, post(t, url, code(""), input{".", ""}), 400, "bad_request")
	wantError(t, post(t, url, code("print(1)")), 409, "already_used")
}

func TestDone(t *testing.T) {
	cfg := testConfig(t)
	done := make(chan struct{}, 2)
	cfg.Done = func() { done <- struct{}{} }
	url := serve(t, cfg)
	if res, _ := run(t, url, code("print(1)")); res.Stdout != "1\n" {
		t.Fatalf("stdout = %q", res.Stdout)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Done was not called")
	}
	wantError(t, post(t, url, code("print(2)")), 503, "busy")
	if len(done) != 0 {
		t.Error("Done was called for a refused request")
	}
}

func TestReuse(t *testing.T) {
	cfg := testConfig(t)
	cfg.Reuse = true
	url := serve(t, cfg)
	run(t, url, code("for d in ('in', 'out', '.'): open(d + '/left.txt', 'w').write('x')"), input{"i.txt", "1"})
	res, files := run(t, url, code("import os", "print(os.listdir('in'), os.listdir('out'), os.path.exists('left.txt'))"))
	if res.Stdout != "[] [] False\n" || len(files) != 0 {
		t.Fatalf("%+v %v", res, files)
	}
}

func TestReuseRunsDoNotOverlap(t *testing.T) {
	cfg := testConfig(t)
	cfg.Reuse = true
	url := serve(t, cfg)
	// An unfinished body already holds the runner.
	pr, pw := io.Pipe()
	ct, body := encode(t, code("print(1)"), nil)
	first := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(newRequest(url, ct, pr))
		if err == nil {
			_, _, err = decode(resp)
			resp.Body.Close()
		}
		first <- err
	}()
	if _, err := pw.Write(body.Next(10)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(cfg.WorkDir, "in")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first request did not arrive")
		}
	}
	wantError(t, post(t, url, code("print(2)")), 409, "already_used")
	if _, err := io.Copy(pw, body); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestTooLarge(t *testing.T) {
	cfg := testConfig(t)
	cfg.Reuse = true
	cfg.MaxInput = 10
	url := serve(t, cfg)
	wantError(t, post(t, url, code(strings.Repeat("#", 256<<10+1))), 413, "too_large")
	wantError(t, post(t, url, code("print(1)"), input{"a", "123456"}, input{"b", "123456"}), 413, "too_large")
	// Escaping makes the JSON bigger than the code; only the code counts.
	res, _ := run(t, url, code("#"+strings.Repeat("\x01", 256<<10-10), "print(1)"))
	if res.Stdout != "1\n" {
		t.Fatalf("%+v", res)
	}
}

func TestMalformed(t *testing.T) {
	cfg := testConfig(t)
	cfg.Reuse = true
	url := serve(t, cfg)
	for _, ct := range []string{"application/json", "multipart/form-data; boundary=b"} {
		resp, err := http.DefaultClient.Do(newRequest(url, ct, strings.NewReader("{}")))
		if err != nil {
			t.Fatal(err)
		}
		wantError(t, resp, 400, "bad_request")
		resp.Body.Close()
	}
}

type lines struct{ read int }

func (l *lines) Read(b []byte) (int, error) {
	if l.read > 8<<20 {
		return 0, errors.New("endless preamble was read on")
	}
	for i := range b {
		b[i] = '\n'
	}
	l.read += len(b)
	return len(b), nil
}

// Called directly: over a socket the early answer races the upload.
func TestEndlessPreamble(t *testing.T) {
	req := newRequest("", "multipart/form-data; boundary=b", &lines{})
	rec := httptest.NewRecorder()
	cfg := testConfig(t)
	cfg.MaxCode, cfg.MaxInput = 1<<10, 1<<10
	NewHandler(cfg).ServeHTTP(rec, req)
	wantError(t, rec.Result(), 413, "too_large")
}

func TestRefusedBeforeClaim(t *testing.T) {
	for name, set := range map[string]func(*Config){
		"token": func(c *Config) { c.Token = "right" },
		"hash":  func(c *Config) { c.TokenSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("right"))) },
	} {
		t.Run(name, func(t *testing.T) { testRefusedBeforeClaim(t, set) })
	}
}

func testRefusedBeforeClaim(t *testing.T, set func(*Config)) {
	t.Helper()
	cfg := testConfig(t)
	set(&cfg)
	url := serve(t, cfg) // single use: a refusal that claims breaks the last step
	send := func(owner, authorization string) *http.Response {
		ct, body := encode(t, code("import os", "print('right' in os.environ.values())"), nil)
		req := newRequest(url, ct, body)
		req.Header.Set(sandbox.OwnerHeader, owner)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	for _, auth := range []string{"", "Bearer wrong", "Bearer ", "right"} {
		wantError(t, send("u1", auth), 401, "unauthorized")
	}
	wantError(t, send("", "Bearer right"), 400, "bad_request")
	res, _, err := decode(send("u1", "Bearer right"))
	if err != nil || res.Stdout != "False\n" {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestValidate(t *testing.T) {
	hash := strings.Repeat("0a", 32)
	for _, tc := range []struct {
		token, hash string
		ok          bool
	}{
		{"", "", true}, {"t", "", true}, {"", hash, true},
		{"t", hash, false}, {"", hash[2:], false}, {"", "zz" + hash[2:], false},
	} {
		if err := (Config{Token: tc.token, TokenSHA256: tc.hash}).Validate(); (err == nil) != tc.ok {
			t.Errorf("token %q, hash %q: err = %v", tc.token, tc.hash, err)
		}
	}
}

func TestWorkDirIsOnlyEmptiedWithReuse(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		cfg := testConfig(t)
		cfg.Reuse = reuse
		precious := filepath.Join(cfg.WorkDir, "precious.txt")
		if err := os.WriteFile(precious, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		resp := post(t, serve(t, cfg), code("print(1)"))
		_, err := os.Stat(precious)
		if reuse {
			if resp.StatusCode != http.StatusOK || err == nil {
				t.Errorf("reuse: status %d, stat %v", resp.StatusCode, err)
			}
			continue
		}
		wantError(t, resp, 500, "internal")
		if err != nil {
			t.Errorf("single use deleted a file: %v", err)
		}
	}
}

// A slow upload must not eat the time of the run: the result still arrives
// although the read deadline passes while the code is running.
func TestSlowUploadKeepsResult(t *testing.T) {
	cfg := testConfig(t)
	cfg.MaxRun = time.Second
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = newServer(cfg, 2*time.Second, 0, 500*time.Millisecond)
	srv.Start()
	t.Cleanup(srv.Close)

	ct, body := encode(t, code("print('started')", "while True: pass"), nil)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(body.Next(10))
		time.Sleep(1500 * time.Millisecond)
		_, err := io.Copy(pw, body)
		pw.CloseWithError(err)
	}()
	resp, err := http.DefaultClient.Do(newRequest(srv.URL, ct, pr))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	res, _, err := decode(resp)
	if err != nil || res.Outcome != sandbox.OutcomeTimeout || res.Stdout != "started\n" {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A full disk is told apart in the log, without the path in the error.
func TestRefusedLog(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	full := &fs.PathError{Op: "write", Path: "/work/in/secret.csv", Err: syscall.ENOSPC}
	for _, tc := range []struct {
		err    error
		status int
		want   string
	}{
		{errors.Join(full, nil), 500, "code=internal disk_full=true\n"}, // as writeNew returns it
		{&fs.PathError{Op: "open", Path: "/work/in/secret.csv", Err: syscall.EACCES}, 500, "code=internal disk_full=false\n"},
		{sandbox.ErrMalformed, 400, "code=bad_request disk_full=false\n"},
	} {
		logs.Reset()
		w := httptest.NewRecorder()
		refuse(w, httptest.NewRequest(http.MethodPost, "/v1/runs", nil), tc.err)
		if w.Code != tc.status || !strings.HasSuffix(logs.String(), tc.want) ||
			strings.Contains(logs.String()+w.Body.String(), "secret") {
			t.Errorf("%v: status %d, log %s", tc.err, w.Code, &logs)
		}
	}
}

// Anybody who reaches an idle pod can send headers, before any token check.
func TestHeaderLimit(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = NewServer(DefaultConfig())
	srv.Start()
	t.Cleanup(srv.Close)
	for size, want := range map[int]int{8 << 10: 200, 32 << 10: 431} {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/healthz", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Fill", strings.Repeat("x", size))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%d bytes of headers: status %d, want %d", size, resp.StatusCode, want)
		}
	}
}

func TestSkillScriptRun(t *testing.T) {
	cfg := testConfig(t)
	cfg.Reuse = true
	url := serve(t, cfg)
	spec := sandbox.SkillScript{Skill: "calendar", Path: "scripts/day.py", Args: []string{"two words", "-c"}, Stdin: "Friday"}
	meta := sandbox.RunMeta{SkillScript: &spec}
	script := input{"skills/calendar/scripts/day.py", "import os,sys,stat\nassert open('days.txt').read() == 'fr'\nassert (os.stat(sys.argv[0]).st_mode & 0o222) == 0\nfrom helper import suffix\nprint(sys.argv[1:], input(), open('../../a.csv').read()+suffix)\n"}
	res, _ := run(t, url, meta, script, input{"skills/calendar/scripts/helper.py", "suffix = '!'"}, input{"skills/calendar/days.txt", "fr"}, input{"a.csv", "data"})
	if res.Outcome != sandbox.OutcomeOK || res.Stdout != "['two words', '-c'] Friday data!\n" {
		t.Fatalf("%+v", res)
	}
	for _, p := range []string{"../day.py", "scripts/../../day.py", "/tmp/day.py", "day.txt", "../../outside.py"} {
		spec.Path = p
		wantError(t, post(t, url, meta, script), 400, "bad_request")
	}
}
