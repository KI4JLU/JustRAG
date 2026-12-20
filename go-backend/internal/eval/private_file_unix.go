//go:build unix

package eval

import (
	"os"
	"path/filepath"
	"syscall"
)

// isMountPoint reports whether path exists and lies on another device than
// its directory, as a file bind-mounted into a container does: a rename onto
// it fails with EBUSY.
func isMountPoint(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return false
	}
	f, ok1 := fi.Sys().(*syscall.Stat_t)
	d, ok2 := di.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && f.Dev != d.Dev
}
