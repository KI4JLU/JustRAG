//go:build !linux

package runner

import (
	"errors"
	"io"
	"os"
)

// The local development runner also supplies read-only copies. Production
// gVisor runners use sealed Linux files.
func writeSkillInput(path string, src io.Reader) (int64, *os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0444)
	if err != nil {
		return 0, nil, err
	}
	n, err := io.Copy(f, src)
	return n, nil, errors.Join(err, f.Close())
}
