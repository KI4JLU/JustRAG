package eval

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// stdoutPath is the one output that is no regular file.
const stdoutPath = "/dev/stdout"

// WritePrivateFile writes data to path readable by the owner only, also when
// path already exists with a looser mode: it writes a new 0600 temp file in
// the same directory and renames it over path (os.WriteFile and OpenFile
// keep the mode of an existing file). Reports hold confidential answers, so
// path must be new or a regular file: a symlink, a pipe or a device could hand
// them to somebody else and is refused. /dev/stdout means standard output.
//
// When no temp file can be made or renamed onto path (a read-only directory, a
// file bind-mounted into it) the existing file is rewritten in place after a
// chmod 0600, which must succeed.
func WritePrivateFile(path string, data []byte) error {
	if path == stdoutPath {
		_, err := os.Stdout.Write(data)
		return err
	}
	exists, err := regularOrNew(path)
	if err != nil {
		return err
	}
	err = writeViaTemp(path, data)
	if exists && errors.Is(err, errNoTemp) {
		return writeInPlace(path, data)
	}
	return err
}

// regularOrNew reports whether path exists, and fails when it is there but is
// no regular file. A symlink is not followed.
func regularOrNew(path string) (exists bool, err error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() {
		return true, fmt.Errorf("%s is not a regular file (%s)", path, fi.Mode().Type())
	}
	return true, nil
}

// openRegular opens the existing regular file path for writing, without
// truncating it, and fails when it was swapped for something else meanwhile.
func openRegular(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || !os.SameFile(before, fi) {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not the regular file it was", path)
	}
	return f, nil
}

// errNoTemp: the directory allows no temp file or no rename onto the file. Any
// other failure (a full disk) leaves the existing file alone.
var errNoTemp = errors.New("no temp file can replace the output")

func noTemp(err error) error {
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EBUSY) {
		return fmt.Errorf("%w: %w", errNoTemp, err)
	}
	return err
}

func writeViaTemp(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return noTemp(err)
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp, 0o600)
	}
	if werr == nil {
		werr = noTemp(os.Rename(tmp, path))
	}
	if werr != nil {
		_ = os.Remove(tmp)
	}
	return werr
}

// writeInPlace makes the existing file 0600 first (and fails if that fails),
// then truncates and writes it.
func writeInPlace(path string, data []byte) error {
	f, err := openRegular(path)
	if err != nil {
		return err
	}
	werr := f.Chmod(0o600)
	if werr == nil {
		werr = f.Truncate(0)
	}
	if werr == nil {
		_, werr = f.Write(data)
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// CheckWritable fails when WritePrivateFile could not write path, without
// changing an existing file: call it before a long run whose report must not
// be lost at the end.
func CheckWritable(path string) error {
	if path == stdoutPath {
		return nil
	}
	exists, err := regularOrNew(path)
	if err != nil {
		return err
	}
	if exists {
		f, err := openRegular(path)
		if err != nil {
			return err
		}
		defer f.Close() //nolint:errcheck // nothing was written
		// Writing in place needs a chmod, which only the owner may do; setting
		// the mode it has changes nothing.
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		return f.Chmod(fi.Mode().Perm())
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}
