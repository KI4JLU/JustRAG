package runner

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// The runner and Python share a uid. File modes alone would let Python chmod
// and overwrite a sibling resource. Keep each original in a sealed anonymous
// file for this run, with its normal snapshot name pointing at the open inode.
func writeSkillInput(path string, src io.Reader) (int64, *os.File, error) {
	fd, err := unix.MemfdCreate("skill-resource", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return 0, nil, err
	}
	f := os.NewFile(uintptr(fd), "skill-resource")
	n, err := io.Copy(f, src)
	if err == nil {
		err = f.Chmod(0444)
	}
	if err == nil {
		_, err = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL)
	}
	if err == nil {
		err = os.Symlink(fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), fd), path)
	}
	if err != nil {
		_ = f.Close()
		return n, nil, err
	}
	return n, f, nil
}
