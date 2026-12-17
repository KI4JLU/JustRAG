// Package runner is the HTTP server inside a sandbox pod: it takes one run
// request, executes the untrusted Python code and streams the result back.
//
// The code runs with the runner's own uid, so it can kill the runner or forge
// its answer. The pod is the security boundary, not this package. What holds
// here: input names never lead outside in/, outputs never follow symlinks or
// block on special files, a run ends in time and memory stays bounded.
package runner

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/sandbox"
)

const (
	// fileListBytes is the room for the file list in the request head.
	fileListBytes = 256 << 10
	// framingBytes is the room for multipart boundaries and part headers.
	framingBytes = 1 << 20
	maxNameBytes = 255
)

// Config holds the runner's limits. Sizes are in bytes.
type Config struct {
	WorkDir, Python string
	MaxRun          time.Duration
	MaxCode         int64
	MaxInput        int64 // all input files together
	MaxOutput       int64 // all output files together
	MaxStream       int64 // stdout and stderr each
	MaxOutputFiles  int
	// MaxMemory limits the address space of each process of the code, 0 means
	// no limit. It must stay below the container's memory limit: past that one
	// the kernel kills a gVisor sandbox as a whole, and nobody can answer.
	// Linux only.
	MaxMemory int64
	// Reuse serves one run after the other and empties WorkDir before each
	// (development).
	Reuse bool
	// Done, if set, is called once the only run of this runner is answered, so
	// the process can end and its container start afresh (staging). A request
	// that comes too late is then told "busy": another try may work.
	Done func()
	// Token, if set, is required as a bearer token (development; runner pods
	// hold no secrets).
	Token string
	// TokenSHA256, if set, is the hex SHA-256 of the required bearer token
	// (runner pods). The code can read it, but not use it.
	TokenSHA256 string
}

// Validate checks the token settings.
func (c Config) Validate() error {
	if c.TokenSHA256 == "" {
		return nil
	}
	if c.Token != "" {
		return errors.New("set either a token or a token hash, not both")
	}
	if b, err := hex.DecodeString(c.TokenSHA256); err != nil || len(b) != sha256.Size {
		return errors.New("the token hash must be a hex SHA-256")
	}
	return nil
}

// DefaultConfig returns the production limits.
func DefaultConfig() Config {
	return Config{
		WorkDir:        "/work",
		Python:         "python3",
		MaxRun:         60 * time.Second,
		MaxCode:        256 << 10,
		MaxInput:       50 << 20,
		MaxOutput:      25 << 20,
		MaxStream:      64 << 10,
		MaxOutputFiles: 10,
		MaxMemory:      900 << 20, // of the pod's 1 GiB
	}
}

type handler struct {
	cfg     Config
	claimed atomic.Bool
}

// NewHandler serves POST /v1/runs and GET /healthz.
func NewHandler(cfg Config) http.Handler {
	h := &handler{cfg: cfg}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/runs", h.run)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

func (h *handler) run(w http.ResponseWriter, r *http.Request) {
	if status, code := h.authorize(r); status != 0 {
		logctx.From(r.Context()).Warn("sandbox.run.refused", "code", code)
		writeError(w, status, code)
		return
	}
	// Claimed before the body is read, so two requests never share a work dir.
	if !h.claimed.CompareAndSwap(false, true) {
		if h.cfg.Done != nil {
			writeError(w, http.StatusServiceUnavailable, "busy")
			return
		}
		writeError(w, http.StatusConflict, "already_used")
		return
	}
	if h.cfg.Done != nil {
		defer h.cfg.Done() // also for a request that is refused below
	}
	if h.cfg.Reuse {
		defer h.claimed.Store(false)
	}
	log := logctx.From(r.Context())

	if err := prepareWorkDir(h.cfg.WorkDir, h.cfg.Reuse); err != nil {
		log.Error("sandbox.run.setup_failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	var skillFiles []*os.File
	defer func() {
		for _, f := range skillFiles {
			_ = f.Close()
		}
	}()
	meta, inputBytes, err := h.receive(w, r, &skillFiles)
	if err != nil {
		refuse(w, r, err)
		return
	}

	res, err := h.execute(r.Context(), meta)
	if err != nil {
		log.Error("sandbox.run.start_failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if r.Context().Err() != nil {
		log.Info("sandbox.run.disconnected", "duration_ms", res.DurationMs)
		return
	}

	outputs, skipped := collectOutputs(filepath.Join(h.cfg.WorkDir, "out"), h.cfg.MaxOutputFiles, h.cfg.MaxOutput)
	defer closeAll(outputs)
	res.SkippedFiles = skipped
	res.Files = make([]sandbox.FileInfo, len(outputs))
	var outputBytes int64
	for i, f := range outputs {
		res.Files[i] = f.FileInfo
		outputBytes += f.Size
	}
	log.Info("sandbox.run.done", "outcome", res.Outcome, "duration_ms", res.DurationMs,
		"code_bytes", len(meta.Code), "input_files", len(meta.Files), "input_bytes", inputBytes,
		"output_files", len(outputs), "output_bytes", outputBytes, "skipped_files", len(skipped))
	writeResult(w, res, outputs)
}

// authorize returns the refusal of a request, or 0. A web page in a
// developer's browser can post a form to a local runner: the custom header
// forces a CORS preflight, which fails, and the token stops DNS rebinding. In
// the cluster the token keeps the code in other pods out.
func (h *handler) authorize(r *http.Request) (status int, code string) {
	if h.cfg.Token != "" {
		got, want := []byte(r.Header.Get("Authorization")), []byte("Bearer "+h.cfg.Token)
		if subtle.ConstantTimeCompare(got, want) != 1 {
			return http.StatusUnauthorized, "unauthorized"
		}
	}
	if h.cfg.TokenSHA256 != "" {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(token))
		want, err := hex.DecodeString(h.cfg.TokenSHA256)
		if !ok || err != nil || subtle.ConstantTimeCompare(got[:], want) != 1 {
			return http.StatusUnauthorized, "unauthorized"
		}
	}
	if r.Header.Get(sandbox.OwnerHeader) == "" {
		return http.StatusBadRequest, "bad_request"
	}
	return 0, ""
}

var errBadName = errors.New("bad input name")

// receive reads the request and stores its files in in/.
func (h *handler) receive(w http.ResponseWriter, r *http.Request, skillFiles *[]*os.File) (meta sandbox.RunMeta, inputBytes int64, err error) {
	// JSON escaping can make the code up to six times bigger.
	maxHead := 6*h.cfg.MaxCode + fileListBytes
	r.Body = http.MaxBytesReader(w, r.Body, maxHead+h.cfg.MaxInput+framingBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		return meta, 0, errors.Join(sandbox.ErrMalformed, err)
	}
	if err := sandbox.ReadHead(mr, "meta", &meta, maxHead); err != nil {
		return meta, 0, err
	}
	if int64(len(meta.Code)) > h.cfg.MaxCode {
		return meta, 0, sandbox.ErrTooLarge
	}
	script := meta.SkillScript
	if script != nil && !script.Valid() {
		return meta, 0, errBadName
	}
	seen := make(map[string]bool, len(meta.Files))
	for i := range meta.Files {
		raw := meta.Files[i].Name
		if script != nil && strings.HasPrefix(raw, script.Prefix()) {
			if !sandbox.SafeSkillPath(strings.TrimPrefix(raw, script.Prefix())) || seen[raw] {
				return meta, 0, errBadName
			}
			seen[raw] = true
			continue
		}
		name := path.Base(raw)
		if script != nil && (raw != name || name == "skills") {
			return meta, 0, errBadName
		}
		if name == "." || name == ".." || name == "/" || len(name) > maxNameBytes ||
			strings.ContainsRune(name, 0) || seen[name] {
			return meta, 0, errBadName
		}
		seen[name] = true
		meta.Files[i].Name = name
	}
	if script != nil && !seen[script.Prefix()+script.Path] {
		return meta, 0, errBadName
	}
	err = sandbox.ReadFiles(mr, meta.Files, h.cfg.MaxInput, func(fi sandbox.FileInfo, src io.Reader) error {
		dest := filepath.Join(h.cfg.WorkDir, "in", fi.Name)
		if script != nil && strings.HasPrefix(fi.Name, script.Prefix()) {
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				return err
			}
			n, file, err := writeSkillInput(dest, src)
			if file != nil {
				*skillFiles = append(*skillFiles, file)
			}
			inputBytes += n
			return err
		}
		n, err := writeNew(dest, src)
		inputBytes += n
		return err
	})
	if err != nil {
		return meta, 0, err
	}
	// net/http only notices a disconnect once the body was read to its end.
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		return meta, 0, errors.Join(sandbox.ErrMalformed, err)
	}
	return meta, inputBytes, nil
}

// refuse answers a request that could not be received.
func refuse(w http.ResponseWriter, r *http.Request, err error) {
	status, code := classify(err)
	// The error text may quote the request or hold a file name.
	logctx.From(r.Context()).Warn("sandbox.run.refused", "code", code,
		"disk_full", errors.Is(err, syscall.ENOSPC))
	writeError(w, status, code)
}

func classify(err error) (status int, code string) {
	var tooLong *http.MaxBytesError
	switch {
	case errors.Is(err, sandbox.ErrTooLarge), errors.As(err, &tooLong):
		return http.StatusRequestEntityTooLarge, "too_large"
	case errors.Is(err, sandbox.ErrMalformed), errors.Is(err, errBadName):
		return http.StatusBadRequest, "bad_request"
	default: // the disk
		return http.StatusInternalServerError, "internal"
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func writeResult(w http.ResponseWriter, res sandbox.RunResult, files []sandbox.File) {
	mw := multipart.NewWriter(w)
	w.Header().Set("Content-Type", mw.FormDataContentType())
	if err := sandbox.Write(mw, "result", res, files); err != nil {
		// The status is out. Cutting the connection is the only way left to
		// tell the client that the result is incomplete.
		panic(http.ErrAbortHandler)
	}
}

// prepareWorkDir creates in/ and out/ in dir, which must be empty. Only with
// empty set does it delete what is there: a runner started by hand must not
// wipe somebody's real /work. dir itself is a mount point and stays.
func prepareWorkDir(dir string, empty bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) > 0 && !empty {
		return errors.New("the work dir is not empty")
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			// The path may hold a file name of the last run.
			return errors.New("cannot empty the work dir")
		}
	}
	for _, sub := range []string{"in", "out"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func writeNew(name string, src io.Reader) (int64, error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, src)
	return n, errors.Join(err, f.Close())
}

// NewServer returns the runner's HTTP server on port 8080.
func NewServer(cfg Config) *http.Server {
	// Cleanup: the open pipes of a finished run, then its leftover processes.
	return newServer(cfg, 30*time.Second, 2*waitDelay, 30*time.Second)
}

// newServer gives each phase of a request its own time. net/http lifts the
// read deadline once the body was read, so it only limits the upload. The
// write deadline starts with the request and has to cover every phase.
func newServer(cfg Config, upload, cleanup, respond time.Duration) *http.Server {
	return &http.Server{
		Addr:         ":8080",
		Handler:      NewHandler(cfg),
		ReadTimeout:  upload,
		WriteTimeout: upload + cfg.MaxRun + cleanup + respond,
		// Headers are read before the token is checked: they must not fill the
		// memory of an idle pod.
		MaxHeaderBytes: 16 << 10,
	}
}
