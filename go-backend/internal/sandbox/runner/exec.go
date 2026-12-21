package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/sandbox"
)

const (
	// waitDelay is how long a finished run may keep its output pipes open.
	waitDelay = 2 * time.Second
	// maxListed and maxSkipped bound the memory a flood of output files costs.
	maxListed  = 1000
	maxSkipped = 100
)

// execute runs the code in the work dir and fills everything but the files.
// An error means the code never started.
func (h *handler) execute(ctx context.Context, meta sandbox.RunMeta) (sandbox.RunResult, error) {
	args := []string{"main.py"}
	dir := h.cfg.WorkDir
	var stdin io.Reader
	if s := meta.SkillScript; s != nil {
		dir = filepath.Join(dir, "in", "skills", s.Skill)
		args = append([]string{"--", s.Path}, s.Args...)
		stdin = strings.NewReader(s.Stdin)
	} else {
		script := filepath.Join(h.cfg.WorkDir, "main.py")
		if _, err := writeNew(script, strings.NewReader(meta.Code)); err != nil {
			return sandbox.RunResult{}, err
		}
	}
	limit := h.cfg.MaxRun
	// Compared in seconds: a huge value would overflow as a Duration.
	if s := int64(meta.TimeoutSeconds); s > 0 && s < int64(limit/time.Second) {
		limit = time.Duration(s) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	stdout, stderr := &capped{max: h.cfg.MaxStream}, &capped{max: h.cfg.MaxStream}
	killed := false
	cmd, err := h.command(ctx, args)
	if err != nil {
		return sandbox.RunResult{}, err
	}
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=/tmp",
		"MPLCONFIGDIR=/tmp",
		"MPLBACKEND=Agg",
		"OPENBLAS_NUM_THREADS=1",
		// Otherwise every thread reserves address space for an arena of its
		// own, and a thread pool runs into MaxMemory without using it.
		"MALLOC_ARENA_MAX=2",
		"PYTHONUNBUFFERED=1",
	}
	if s := meta.SkillScript; s != nil {
		// Python resolves the sealed script file before choosing sys.path[0].
		// Keep imports beside the named script available at their snapshot paths.
		cmd.Env = append(cmd.Env, "PYTHONPATH="+filepath.Dir(filepath.Join(dir, s.Path)), "PYTHONDONTWRITEBYTECODE=1")
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = waitDelay
	cmd.Cancel = func() error {
		killed = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		// The code may have moved itself to another process group.
		return cmd.Process.Kill()
	}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return sandbox.RunResult{}, err
	}
	// The process state tells how the code ended. The error adds nothing: it is
	// also set when only a leftover child held the pipes (exec.ErrWaitDelay).
	_ = cmd.Wait()
	res := sandbox.RunResult{
		ExitCode:   cmd.ProcessState.ExitCode(),
		DurationMs: time.Since(start).Milliseconds(),
	}
	killLeftovers(cmd.Process.Pid)

	switch {
	case cmd.ProcessState.Success():
		res.Outcome = sandbox.OutcomeOK
	case cmd.ProcessState.Exited():
		res.Outcome = sandbox.OutcomeError
	case killed:
		res.Outcome = sandbox.OutcomeTimeout
	default:
		res.Outcome = sandbox.OutcomeCrashed
	}
	res.Stdout, res.StdoutTruncated = stdout.text()
	res.Stderr, res.StderrTruncated = stderr.text()
	return res, nil
}

// command runs Python on args with MaxMemory as its address space limit. prlimit sets
// it on itself and then becomes Python, so the code never runs without it.
func (h *handler) command(ctx context.Context, args []string) (*exec.Cmd, error) {
	if h.cfg.MaxMemory == 0 || runtime.GOOS != "linux" {
		return exec.CommandContext(ctx, h.cfg.Python, args...), nil
	}
	// Looked up here: prlimit would report a missing Python as a failed run.
	python, err := exec.LookPath(h.cfg.Python)
	if err != nil {
		return nil, err
	}
	limit := "--as=" + strconv.FormatInt(h.cfg.MaxMemory, 10)
	return exec.CommandContext(ctx, "prlimit", append([]string{limit, python}, args...)...), nil
}

// killLeftovers kills what the run left behind, so nothing writes to the
// outputs any more. Processes in a session of their own are only reachable
// when the runner is the container's init process.
func killLeftovers(pgid int) {
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	if os.Getpid() != 1 {
		return // kill(-1) would hit every process of the user
	}
	// Orphans become children of PID 1: ECHILD means that all are gone.
	for deadline := time.Now().Add(waitDelay); time.Now().Before(deadline); {
		_ = syscall.Kill(-1, syscall.SIGKILL)
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		switch {
		case errors.Is(err, syscall.ECHILD):
			return
		case pid <= 0:
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// collectOutputs opens the regular files directly in dir, in name order, as
// far as the limits allow. Other regular files are returned by name.
func collectOutputs(dir string, maxFiles int, maxBytes int64) (files []sandbox.File, skipped []string) {
	skipped = []string{}
	// O_NOFOLLOW: the code may have replaced out/ itself.
	d, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, skipped
	}
	defer d.Close()
	entries, _ := d.ReadDir(maxListed)
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	skip := func(name string) {
		if len(skipped) < maxSkipped {
			skipped = append(skipped, name)
		}
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if len(files) == maxFiles {
			skip(e.Name())
			continue
		}
		// The entry may have changed since: never follow a link, never block
		// on a FIFO, and trust only the opened file.
		f, err := os.OpenFile(filepath.Join(dir, e.Name()), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			skip(e.Name())
			continue
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
			f.Close()
			skip(e.Name())
			continue
		}
		maxBytes -= info.Size()
		files = append(files, outputFile(f, e.Name(), info.Size()))
	}
	return files, skipped
}

// outputFile sends at most one byte more than size: enough for sandbox.Write
// to notice a file that is still growing, without following it for ever.
func outputFile(f *os.File, name string, size int64) sandbox.File {
	return sandbox.File{
		FileInfo: sandbox.FileInfo{Name: name, Size: size},
		Open: func() (io.ReadCloser, error) {
			return struct {
				io.Reader
				io.Closer
			}{io.LimitReader(f, size+1), f}, nil
		},
	}
}

// closeAll closes the files Write did not get to; closing twice is harmless.
func closeAll(files []sandbox.File) {
	for _, f := range files {
		if rc, err := f.Open(); err == nil {
			rc.Close()
		}
	}
}

// capped keeps the first max bytes and swallows the rest, so the code never
// blocks on a full pipe.
type capped struct {
	buf       []byte
	max       int64
	truncated bool
}

func (c *capped) Write(p []byte) (int, error) {
	keep := p
	if room := c.max - int64(len(c.buf)); int64(len(p)) > room {
		keep = p[:room]
		c.truncated = true
	}
	c.buf = append(c.buf, keep...)
	return len(p), nil
}

// text returns valid UTF-8 of at most max bytes. Repairing here keeps the JSON
// encoder from growing binary output past the limit.
func (c *capped) text() (s string, truncated bool) {
	s = strings.ToValidUTF8(string(c.buf), "�")
	if int64(len(s)) <= c.max {
		return s, c.truncated
	}
	end := int(c.max)
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}
