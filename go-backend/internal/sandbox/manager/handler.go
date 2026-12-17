package manager

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/sandbox"
)

// How a request that passed the checks ended (label of sandbox_runs_total).
const (
	resultDone         = "done"         // the runner's result was passed on
	resultRefused      = "refused"      // the runner answered with an error status
	resultBusy         = "busy"         // no pod in time
	resultCrashed      = "crashed"      // the runner died or sent a broken answer
	resultUnreachable  = "unreachable"  // no connection, no answer in time, or the pod is not trustworthy
	resultDisconnected = "disconnected" // the client left or stopped sending
)

// writeGrace is the time left to tell the client that maxRequest has passed.
const writeGrace = 5 * time.Second

// lostAfter is how long a runner may leave the manager's TCP packets
// unanswered, about.
const lostAfter = 20 * time.Second

type handler struct {
	pool          *Pool
	token         string
	maxRequest    time.Duration
	uploadTimeout time.Duration
	transport     *http.Transport
	mux           *http.ServeMux
	runs          *prometheus.CounterVec
	wait          prometheus.Histogram
}

// NewHandler serves POST /v1/runs (bearer token required), /healthz, /readyz
// and /metrics. maxRequest limits a run from the moment it has a pod.
func NewHandler(p *Pool, token string, maxRequest time.Duration) http.Handler {
	return newHandler(p, token, maxRequest)
}

func newHandler(p *Pool, token string, maxRequest time.Duration) *handler {
	h := &handler{
		pool:          p,
		token:         token,
		maxRequest:    maxRequest,
		uploadTimeout: 30 * time.Second, // as in the runner
		transport: &http.Transport{
			Proxy: nil, // pods are reached directly
			DialContext: (&net.Dialer{
				Timeout: 5 * time.Second,
				// Out of memory, the kernel kills a gVisor sandbox together
				// with its network stack, so nobody closes the connection.
				// This notices after lostAfter; Go's default takes longer than
				// maxRequest.
				Control: limitUnacked,
				KeepAliveConfig: net.KeepAliveConfig{
					Enable: true, Idle: lostAfter / 4, Interval: lostAfter / 4, Count: 3,
				},
			}).DialContext,
			// Never reuse a connection. DisableKeepAlives would also send
			// "Connection: close", and then a runner that refuses a request
			// early resets the connection before its answer is read.
			MaxIdleConnsPerHost: -1,
			// Otherwise a runner could have the manager unpack a gzip bomb.
			DisableCompression:     true,
			MaxResponseHeaderBytes: 64 << 10,
		},
		mux: http.NewServeMux(),
		runs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sandbox_runs_total", Help: "Run requests by result.",
		}, []string{"result"}),
		wait: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "sandbox_wait_seconds", Help: "Time a run request waited for a pod.",
			Buckets: []float64{.01, .1, .5, 1, 2, 5, 10, 15},
		}),
	}
	// Not the default registry: that one holds the app's metrics.
	reg := prometheus.NewRegistry()
	reg.MustRegister(h.runs, h.wait)
	for _, s := range []podState{stateStarting, stateIdle, stateBusy, stateDeleting} {
		reg.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "sandbox_pods", Help: "Runner pods by state.",
			ConstLabels: prometheus.Labels{"state": string(s)},
		}, func() float64 { return float64(p.count(s)) }))
	}
	h.mux.HandleFunc("POST /v1/runs", h.run)
	h.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h.mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if p.count(stateIdle, stateBusy) == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	h.mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	return h
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

func (h *handler) run(w http.ResponseWriter, r *http.Request) {
	log := logctx.From(r.Context())
	got, want := []byte(r.Header.Get("Authorization")), []byte("Bearer "+h.token)
	if subtle.ConstantTimeCompare(got, want) != 1 {
		log.Warn("sandbox.request.unauthorized")
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	owner := r.Header.Get(sandbox.OwnerHeader)
	if owner == "" {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}

	start := time.Now()
	pod, release, err := h.pool.Acquire(r.Context(), owner)
	waited := time.Since(start)
	h.wait.Observe(waited.Seconds())
	if err != nil {
		result := resultDisconnected
		if errors.Is(err, ErrBusy) {
			result = resultBusy
		}
		h.runs.WithLabelValues(result).Inc()
		log.Warn("sandbox.request.no_pod", "result", result, "wait_ms", waited.Milliseconds())
		writeError(w, http.StatusServiceUnavailable, "busy")
		return
	}
	defer release() // also when proxy panics to cut the connection

	result := resultCrashed
	defer func() {
		h.runs.WithLabelValues(result).Inc()
		log.Info("sandbox.request.done", "result", result, "pod", pod.Name, "request_bytes", r.ContentLength,
			"wait_ms", waited.Milliseconds(), "duration_ms", (time.Since(start) - waited).Milliseconds())
	}()
	h.proxy(w, r, pod, owner, release, &result)
}

// badGateway answers for a failed exchange with the runner. The app tells the
// model that a crashed run probably used too much memory, so only a runner
// that died during a run may count as crashed.
func badGateway(w http.ResponseWriter, result *string, code string) {
	*result = code
	writeError(w, http.StatusBadGateway, code)
}

// proxy sends the request to the pod and its answer back. The answer is
// untrusted: only its status, content type and body are passed on.
func (h *handler) proxy(w http.ResponseWriter, r *http.Request, pod Pod, owner string, release func(), result *string) {
	// These replace the server's timeouts, which only cover the queue.
	// net/http lifts the read deadline once the body was read; from then on it
	// also notices when the client leaves, and cancels the context.
	rc := http.NewResponseController(w)
	now := time.Now()
	if err := errors.Join(rc.SetReadDeadline(now.Add(h.uploadTimeout)),
		rc.SetWriteDeadline(now.Add(h.maxRequest+writeGrace))); err != nil {
		*result = resultDisconnected // the connection is gone
		panic(http.ErrAbortHandler)
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.maxRequest)
	defer cancel()

	body := &clientBody{r: r.Body}
	target := "http://" + net.JoinHostPort(pod.IP, strconv.Itoa(runnerPort)) + "/v1/runs"
	out, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		release()
		badGateway(w, result, resultUnreachable)
		return
	}
	out.ContentLength = r.ContentLength
	if r.ContentLength == 0 {
		out.Body = http.NoBody
	}
	out.Header.Set("Authorization", "Bearer "+pod.Token) // never the client's
	out.Header.Set(sandbox.OwnerHeader, owner)
	if ct := r.Header.Get("Content-Type"); ct != "" {
		out.Header.Set("Content-Type", ct)
	}

	// RoundTrip, not a client: a runner must not redirect the manager.
	resp, err := h.transport.RoundTrip(out)
	if err == nil && resp.StatusCode < http.StatusOK {
		// No final status. WriteHeader would switch protocols or panic.
		resp.Body.Close()
		err = errors.New("invalid status")
	}
	if err != nil {
		release() // the answer may have to wait for a slow client
		if body.failed.Load() || r.Context().Err() != nil {
			*result = resultDisconnected
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		class, code := errorClass(err), resultCrashed
		if class == "dial" || class == "timeout" {
			code = resultUnreachable
		}
		logctx.From(r.Context()).Warn("sandbox.request.runner_failed", "pod", pod.Name, "class", class)
		badGateway(w, result, code)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusConflict {
		// A fresh runner accepts its token: something else used this one or
		// answers in its place.
		release()
		logctx.From(r.Context()).Warn("sandbox.request.pod_untrusted", "pod", pod.Name, "status", resp.StatusCode)
		badGateway(w, result, resultUnreachable)
		return
	}

	// Assigned as a whole: without a content type net/http must not guess one.
	w.Header()["Content-Type"] = resp.Header["Content-Type"]
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		if r.Context().Err() != nil {
			*result = resultDisconnected
		}
		// The status is out: only a cut connection tells the client that the
		// body is incomplete.
		panic(http.ErrAbortHandler)
	}
	*result = resultDone
	if resp.StatusCode != http.StatusOK {
		*result = resultRefused
	}
}

// errorClass names a failed exchange with a runner. The error itself must not
// be logged: it may quote bytes that the code in the sandbox sent.
func errorClass(err error) string {
	var netErr net.Error
	var opErr *net.OpError
	isOp := errors.As(err, &opErr)
	switch {
	case isOp && opErr.Op == "dial":
		return "dial"
	case errors.Is(err, syscall.ETIMEDOUT):
		// The keep-alive probes failed. Before the next case: this error calls
		// itself a timeout too, but maxRequest has not passed.
		return "lost"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case isOp, errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "closed"
	default:
		return "invalid_answer"
	}
}

// clientBody remembers whether reading from the client failed, which a failed
// RoundTrip does not tell. It has no real Close: net/http closes the request
// body itself, and the transport's Close could wait for a slow client.
type clientBody struct {
	r      io.Reader
	failed atomic.Bool
}

func (b *clientBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && err != io.EOF {
		b.failed.Store(true)
	}
	return n, err
}

func (b *clientBody) Close() error { return nil }

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// NewServer returns the manager's HTTP server on port 8080. Its timeouts cover
// the queue and refused requests; a request with a pod gets its own.
func NewServer(h http.Handler) *http.Server {
	return &http.Server{
		Addr:              ":8080",
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       time.Minute,
	}
}
