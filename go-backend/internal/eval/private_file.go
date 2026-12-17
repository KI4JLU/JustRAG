package eval

import (
	"os"
	"path/filepath"
)

// WritePrivateFile writes data to path readable by the owner only, also when
// path already exists with a looser mode: it writes a new 0600 temp file in
// the same directory and renames it over path (os.WriteFile and OpenFile
// keep the mode of an existing file). Reports hold confidential answers.
//
// A symlink is followed: the target is written, the link stays. When no temp
// file can be made or renamed onto path (a read-only directory, a file
// bind-mounted into it) the existing file is rewritten in place after a chmod
// 0600, which must succeed. A file that is not a regular one (/dev/stdout, a
// pipe) is written as it is.
func WritePrivateFile(path string, data []byte) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	fi, statErr := os.Stat(path)
	if statErr == nil && !fi.Mode().IsRegular() {
		return writeInPlace(path, data, false)
	}
	if err := writeViaTemp(path, data); err == nil {
		return nil
	} else if statErr != nil {
		return err // nothing to rewrite in place
	}
	return writeInPlace(path, data, true)
}

func writeViaTemp(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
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
		werr = os.Rename(tmp, path)
	}
	if werr != nil {
		_ = os.Remove(tmp)
	}
	return werr
}

// writeInPlace opens the existing file, makes it 0600 first when private is
// set (and fails if that fails), truncates it and writes.
func writeInPlace(path string, data []byte, private bool) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if private {
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Truncate(0); err != nil {
			_ = f.Close()
			return err
		}
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// CheckWritable fails when WritePrivateFile could not write path, without
// changing an existing file: call it before a long run whose report must not
// be lost at the end.
func CheckWritable(path string) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if _, err := os.Stat(path); err == nil {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		return f.Close()
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}
