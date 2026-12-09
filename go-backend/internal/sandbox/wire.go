// Package sandbox holds the wire format shared by the code-execution runner,
// the manager (which only proxies) and the app's client.
//
// A message is multipart/form-data: one JSON head part, then the file parts in
// the order of the head's file list. Names travel only in the head, so no
// multipart filename encoding is involved. Either peer may be hostile or die
// mid-stream: readers count real bytes, fail with ErrMalformed/ErrTooLarge and
// never buffer file contents.
//
// The readers bound what they read of a part, not the preamble, part headers
// and framing around it. The caller must bound the whole body (for example
// with http.MaxBytesReader) and, on error, close the body and not read on:
// multipart skips the rest of an unfinished part without a limit.
package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
)

// OwnerHeader names the request header that carries the owning user.
const OwnerHeader = "X-Sandbox-Owner"

// Outcome is how a run ended.
type Outcome string

const (
	OutcomeOK      Outcome = "ok"
	OutcomeError   Outcome = "error"
	OutcomeTimeout Outcome = "timeout"
	OutcomeCrashed Outcome = "crashed"
)

var (
	// ErrTooLarge means a part or the file total exceeded its limit.
	ErrTooLarge = errors.New("sandbox: message too large")
	// ErrMalformed means the stream is truncated, out of order or has surplus parts.
	ErrMalformed = errors.New("sandbox: malformed message")
)

// FileInfo describes one file; the bytes follow as a part. Size is only what
// the sender declared: reading does not verify it.
type FileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// File is a FileInfo plus a way to stream its bytes when writing.
type File struct {
	FileInfo
	Open func() (io.ReadCloser, error)
}

// RunMeta is the head of a run request.
type RunMeta struct {
	SkillScript    *SkillScript `json:"skillScript,omitempty"`
	Code           string       `json:"code"`
	TimeoutSeconds int          `json:"timeoutSeconds"`
	Files          []FileInfo   `json:"files"`
}

// RunResult is the head of a run response.
type RunResult struct {
	ExitCode        int        `json:"exitCode"`
	Stdout          string     `json:"stdout"`
	Stderr          string     `json:"stderr"`
	StdoutTruncated bool       `json:"stdoutTruncated"`
	StderrTruncated bool       `json:"stderrTruncated"`
	Outcome         Outcome    `json:"outcome"`
	SkippedFiles    []string   `json:"skippedFiles"`
	DurationMs      int64      `json:"durationMs"`
	Files           []FileInfo `json:"files"`
}

// Write writes the head as the first part and then each file's bytes, and
// closes w. A file whose real length differs from its declared Size is an error.
func Write(w *multipart.Writer, headName string, head any, files []File) error {
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q`, headName))
	h.Set("Content-Type", "application/json")
	pw, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(pw).Encode(head); err != nil {
		return err
	}
	for i, f := range files {
		fh := textproto.MIMEHeader{}
		fh.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file%d"`, i))
		fh.Set("Content-Type", "application/octet-stream")
		pw, err := w.CreatePart(fh)
		if err != nil {
			return err
		}
		if err := copyFile(pw, f); err != nil {
			return err
		}
	}
	return w.Close()
}

func copyFile(dst io.Writer, f File) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	n, err := io.Copy(dst, rc)
	if err != nil {
		return err
	}
	if n != f.Size {
		return fmt.Errorf("sandbox: file size changed while writing (declared %d, wrote %d)", f.Size, n)
	}
	return nil
}

// ReadHead reads the first part, which must be named headName, as JSON of at
// most maxBytes. The caller bounds the whole stream, see the package comment.
func ReadHead(r *multipart.Reader, headName string, head any, maxBytes int64) error {
	p, err := r.NextRawPart()
	if err != nil {
		return malformed(err)
	}
	if p.FormName() != headName {
		return fmt.Errorf("%w: unexpected head part", ErrMalformed)
	}
	data, err := io.ReadAll(io.LimitReader(p, maxBytes+1))
	if err != nil {
		return malformed(err)
	}
	if int64(len(data)) > maxBytes {
		return ErrTooLarge
	}
	if err := json.Unmarshal(data, head); err != nil {
		return fmt.Errorf("%w: head: %v", ErrMalformed, err)
	}
	return nil
}

// ReadFiles hands each file's stream to each, in the order of infos. Real
// bytes are counted against maxTotal, not the declared Size; bytes each leaves
// unread are drained (within the limit) so they still count. A missing,
// truncated or surplus part is ErrMalformed. The caller bounds the whole
// stream, see the package comment.
func ReadFiles(r *multipart.Reader, infos []FileInfo, maxTotal int64, each func(FileInfo, io.Reader) error) error {
	remaining := maxTotal
	for _, fi := range infos {
		p, err := r.NextRawPart()
		if err != nil {
			return malformed(err)
		}
		lr := &limitedPart{r: p, remaining: &remaining}
		err = each(fi, lr)
		if err == nil {
			_, err = io.Copy(io.Discard, lr)
		}
		if err != nil {
			return err
		}
	}
	// Only the closing boundary gives a plain io.EOF; a stream that just stops
	// gives a wrapped one. (multipart also reports a plain io.EOF when the
	// stream stops right after a full "--boundary" line; every file is complete
	// by then, and HTTP reports a cut body itself.)
	if _, err := r.NextRawPart(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("%w: surplus part", ErrMalformed)
		}
		return malformed(err)
	}
	return nil
}

// limitedPart reads a part against a shared byte budget.
type limitedPart struct {
	r         io.Reader
	remaining *int64
}

func (l *limitedPart) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	// Ask for one byte past the budget so overflow is detected, not clipped.
	max := *l.remaining + 1
	if int64(len(b)) > max {
		b = b[:max]
	}
	n, err := l.r.Read(b)
	if int64(n) > *l.remaining {
		*l.remaining = 0
		return int(*l.remaining), ErrTooLarge
	}
	*l.remaining -= int64(n)
	if err != nil && err != io.EOF {
		return n, malformed(err)
	}
	return n, err
}

func malformed(err error) error {
	if errors.Is(err, ErrTooLarge) || errors.Is(err, ErrMalformed) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrMalformed, err) // keeps *http.MaxBytesError visible
}
