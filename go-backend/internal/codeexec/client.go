package codeexec

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/sandbox"
)

const (
	runSeconds = 60
	// requestTimeout covers the queue (15 s), upload (30 s), run (60 s),
	// cleanup and response (30 s).
	requestTimeout = 150 * time.Second

	maxOutputFiles = 10
	maxOutputBytes = 25 << 20
	maxStreamBytes = 64 << 10
	maxHeadBytes   = 1 << 20 // JSON escaping can make the streams six times bigger
	maxErrorBytes  = 1 << 10
	framingBytes   = 1 << 20
)

// Outcomes of a run, the label of rag_code_exec_runs_total.
const (
	outcomeBusy        = "busy"
	outcomeUnavailable = "unavailable"
	outcomeCrashed     = string(sandbox.OutcomeCrashed)
	outcomeTimeout     = string(sandbox.OutcomeTimeout)
)

// Texts for the model. They hold no program output and no file names, because
// errors get logged.
const (
	msgBusy        = "The code sandbox is busy. The code did not run. Try again in a moment."
	msgUnavailable = "The code sandbox is not available at the moment. There is no result. Tell the user; trying again at once will not help."
	msgTooLarge    = "The code did not run: the input files or the code are too large for the sandbox."
	msgCrashed     = "The run crashed, probably because it used too much memory (the limit is 1 GiB). There is no output and no file was saved. Process the data in smaller parts."
	msgCancelled   = "The code run was cancelled."
	msgOutOfTime   = "There was no time left to finish the code run. There is no result."
)

// runError is a run without a usable result.
type runError struct {
	outcome string // "" = the caller left, which says nothing about the sandbox
	msg     string
	class   string // for the log
	cause   error  // only a context error: others can quote the sandbox's bytes or its address
}

func (e *runError) Error() string { return e.class }

// Client sends runs to the sandbox manager, or to a runner in development.
type Client struct {
	url, token string
	timeout    time.Duration
	transport  *http.Transport
}

// NewClient returns a client for the service at baseURL.
func NewClient(baseURL, token string) *Client {
	return &Client{
		url:     strings.TrimRight(baseURL, "/") + "/v1/runs",
		token:   token,
		timeout: requestTimeout,
		transport: &http.Transport{
			Proxy:               nil, // the files and the token go to the sandbox only
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
			// Never reuse a connection. DisableKeepAlives would also send
			// "Connection: close", and then an early refusal is lost when the
			// server resets the connection.
			MaxIdleConnsPerHost:    -1,
			DisableCompression:     true, // no gzip bombs
			MaxResponseHeaderBytes: 64 << 10,
		},
	}
}

// received is an output file, spooled to path. Size is the real one.
type received struct {
	name, path string
	size       int64
}

// run sends one run and spools its output files to dir. The answer is
// untrusted: the code can forge it.
func (c *Client) run(ctx context.Context, owner, code string, files []sandbox.File, dir string) (*sandbox.RunResult, []received, *runError) {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	connected := false
	traceCtx := httptrace.WithClientTrace(reqCtx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected = true }, // RoundTrip calls it itself
	})
	pr, pw := io.Pipe()
	req, err := http.NewRequestWithContext(traceCtx, http.MethodPost, c.url, pr)
	if err != nil {
		return nil, nil, &runError{outcome: outcomeUnavailable, msg: msgUnavailable, class: "bad_url"}
	}
	mw := multipart.NewWriter(pw)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set(sandbox.OwnerHeader, owner)

	meta := sandbox.RunMeta{Code: code, TimeoutSeconds: runSeconds, Files: make([]sandbox.FileInfo, len(files))}
	for i, f := range files {
		meta.Files[i] = f.FileInfo
	}
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		pw.CloseWithError(sandbox.Write(mw, "meta", meta, files))
	}()
	// The caller removes the files: the writer must be done with them.
	defer func() { pr.Close(); <-sent }()

	// RoundTrip, not a client: a redirect would take the token elsewhere.
	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return nil, nil, exchangeError(ctx, reqCtx, err, connected)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		e := statusError(resp)
		if ctx.Err() != nil { // the caller may have left while the body was read
			e = contextError(ctx.Err())
		}
		return nil, nil, e
	}
	res, outs, err := readResult(resp, dir)
	if err != nil {
		return nil, nil, exchangeError(ctx, reqCtx, err, true)
	}
	return res, outs, nil
}

// statusError classifies a refusal. Only the manager's own codes mean busy or
// crashed: an ingress sends 502 and 503 as well.
func statusError(resp *http.Response) *runError {
	e := &runError{outcome: outcomeUnavailable, msg: msgUnavailable, class: "status_" + strconv.Itoa(resp.StatusCode)}
	switch resp.StatusCode {
	case http.StatusServiceUnavailable:
		if errorCode(resp.Body) == "busy" {
			e.outcome, e.msg = outcomeBusy, msgBusy
		}
	case http.StatusBadGateway:
		if errorCode(resp.Body) == "crashed" {
			e.outcome, e.msg = outcomeCrashed, msgCrashed
		}
	case http.StatusRequestEntityTooLarge:
		e.msg = msgTooLarge
	}
	return e
}

// errorCode reads the code of an error answer, "" if there is none. It is
// untrusted: compare it, never show or log it.
func errorCode(body io.Reader) string {
	var answer struct {
		Error string `json:"error"`
	}
	data, err := io.ReadAll(io.LimitReader(body, maxErrorBytes))
	if err != nil || json.Unmarshal(data, &answer) != nil {
		return ""
	}
	return answer.Error
}

// errLocal marks a failure on our side while receiving the answer.
var errLocal = errors.New("cannot spool an output file")

// exchangeError classifies a failed exchange. Once connected, a lost
// connection or a broken answer means that the runner died.
func exchangeError(ctx, reqCtx context.Context, err error, connected bool) *runError {
	if ctx.Err() != nil {
		return contextError(ctx.Err())
	}
	unavailable := func(class string) *runError {
		return &runError{outcome: outcomeUnavailable, msg: msgUnavailable, class: class}
	}
	var opErr *net.OpError
	var certErr *tls.CertificateVerificationError
	switch {
	case reqCtx.Err() != nil:
		e := unavailable("no_answer")
		e.cause = reqCtx.Err()
		return e
	case errors.Is(err, errLocal):
		return unavailable("local_disk")
	case errors.As(err, &opErr) && opErr.Op == "dial":
		return unavailable("dial")
	case errors.As(err, &certErr):
		return unavailable("tls")
	case !connected: // a bad URL or token, a failed TLS handshake
		return unavailable("not_connected")
	default:
		return &runError{outcome: outcomeCrashed, msg: msgCrashed, class: "broken_answer"}
	}
}

// contextError reports that the caller's context ended.
func contextError(err error) *runError {
	if errors.Is(err, context.DeadlineExceeded) {
		return &runError{outcome: outcomeTimeout, msg: msgOutOfTime, class: "caller_deadline", cause: err}
	}
	return &runError{msg: msgCancelled, class: "cancelled", cause: err}
}

// readResult reads an answer within the limits, whatever it declares.
func readResult(resp *http.Response, dir string) (*sandbox.RunResult, []received, error) {
	_, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		return nil, nil, sandbox.ErrMalformed
	}
	body := http.MaxBytesReader(nil, resp.Body, maxHeadBytes+maxOutputBytes+framingBytes)
	mr := multipart.NewReader(body, params["boundary"])
	var res sandbox.RunResult
	if err := sandbox.ReadHead(mr, "result", &res, maxHeadBytes); err != nil {
		return nil, nil, err
	}
	if len(res.Files) > maxOutputFiles {
		return nil, nil, sandbox.ErrTooLarge
	}
	var outs []received
	err = sandbox.ReadFiles(mr, res.Files, maxOutputBytes, func(fi sandbox.FileInfo, src io.Reader) error {
		p := filepath.Join(dir, "out"+strconv.Itoa(len(outs)))
		n, err := spool(p, src)
		outs = append(outs, received{name: fi.Name, path: p, size: n})
		if err != nil && !errors.Is(err, sandbox.ErrMalformed) && !errors.Is(err, sandbox.ErrTooLarge) {
			return errLocal
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	var cutOut, cutErr bool
	res.Stdout, cutOut = capStream(res.Stdout)
	res.Stderr, cutErr = capStream(res.Stderr)
	res.StdoutTruncated = res.StdoutTruncated || cutOut
	res.StderrTruncated = res.StderrTruncated || cutErr
	return &res, outs, nil
}

// capStream limits program output. Postgres cannot store NUL characters.
func capStream(s string) (string, bool) {
	s = strings.ReplaceAll(s, "\x00", "�")
	c := cut(s, maxStreamBytes)
	return c, len(c) < len(s)
}

// spool writes src to a new file at path.
func spool(path string, src io.Reader) (int64, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, src)
	return n, errors.Join(err, f.Close())
}
