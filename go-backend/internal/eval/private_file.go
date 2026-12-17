package eval

import (
	"os"
	"path/filepath"
)

// WritePrivateFile writes data to path readable by the owner only, also when
// path already exists with a looser mode: it writes a new 0600 temp file in
// the same directory and renames it over path (os.WriteFile and OpenFile
// keep the mode of an existing file). Reports hold confidential answers.
func WritePrivateFile(path string, data []byte) error {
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
