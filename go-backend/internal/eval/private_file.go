package eval

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// stdoutPath is the one output that is no regular file.
const stdoutPath = "/dev/stdout"

// WritePrivateFile writes data to path readable by the owner only, also when
// path already exists with a looser mode: it writes a new 0600 temp file in
// the same directory and renames it over path. An existing file is never
// written in place: somebody who has it open could read the new content.
// Reports hold confidential answers, so path must be new or a regular file: a
// symlink, a pipe or a device could hand them to somebody else and is refused.
// /dev/stdout means standard output.
//
// When the rename fails (a file bind-mounted into the directory) the old file
// stays, and the error names the temp file that holds the data.
func WritePrivateFile(path string, data []byte) error {
	if path == stdoutPath {
		_, err := os.Stdout.Write(data)
		return err
	}
	if err := regularOrNew(path); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*") // 0600
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("%w; the data is in %s", err, tmp)
	}
	return nil
}

// regularOrNew fails when path is there but is no regular file. A symlink is
// not followed.
func regularOrNew(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (%s)", path, fi.Mode().Type())
	}
	return nil
}

// mountPoint is isMountPoint; tests replace it.
var mountPoint = isMountPoint

// CheckWritable fails when WritePrivateFile could not write next to path,
// without changing an existing file: call it before a long run whose report
// must not be lost at the end.
func CheckWritable(path string) error {
	if path == stdoutPath {
		return nil
	}
	if err := regularOrNew(path); err != nil {
		return err
	}
	if mountPoint(path) {
		return fmt.Errorf("%s is a mount point: the report cannot replace it at the end; mount its directory instead", path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}
