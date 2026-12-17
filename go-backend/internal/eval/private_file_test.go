package eval

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWritePrivateFileReplacesLooseMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFile(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	if b, _ := os.ReadFile(p); string(b) != "new" {
		t.Errorf("content = %q", b)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Errorf("temp file left behind: %d entries", len(ents))
	}
}

func TestWritePrivateFileNewFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "n.json")
	if err := WritePrivateFile(p, []byte("x")); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
}

// A report is confidential: a link, a pipe or a device could hand it to
// somebody else. It is refused, at the start of a run already.
func TestWritePrivateFileRefusesWhatIsNoRegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	link, dangling := filepath.Join(dir, "link.json"), filepath.Join(dir, "dangling.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing"), dangling); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, dangling, "/dev/null", dir} {
		if err := WritePrivateFile(p, []byte("new")); err == nil {
			t.Errorf("WritePrivateFile(%s) wrote", p)
		}
		if err := CheckWritable(p); err == nil {
			t.Errorf("CheckWritable(%s) passed", p)
		}
	}
	if b, _ := os.ReadFile(target); string(b) != "old" {
		t.Errorf("target = %q", b)
	}
	if err := CheckWritable("/dev/stdout"); err != nil {
		t.Errorf("stdout: %v", err)
	}
}

// A directory that takes no temp file (read-only, or a file bind-mounted
// into it) still gets the report: the existing file is rewritten in place.
func TestWritePrivateFileInReadOnlyDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "out.json")
	if err := os.WriteFile(p, []byte("a longer old content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700) //nolint:errcheck
	if err := WritePrivateFile(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "new" {
		t.Errorf("content = %q", b)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
}

func TestCheckWritable(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "out.json")
	if err := CheckWritable(p); err != nil {
		t.Errorf("new file: %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("check left %d files", len(ents))
	}
	if err := os.WriteFile(p, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckWritable(p); err != nil {
		t.Errorf("existing file: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "keep" {
		t.Errorf("content changed: %q", b)
	}
	if err := CheckWritable(filepath.Join(dir, "missing", "out.json")); err == nil {
		t.Error("missing directory accepted")
	}
}

// Only a directory that allows no temp file or rename leads to a rewrite in
// place, which truncates the old report; a full disk must not.
func TestOnlyAMissingTempFileRewritesInPlace(t *testing.T) {
	for err, want := range map[error]bool{
		syscall.EACCES: true, syscall.EPERM: true, syscall.EROFS: true, syscall.EBUSY: true,
		syscall.ENOSPC: false, syscall.EDQUOT: false, syscall.EIO: false,
	} {
		if got := errors.Is(noTemp(&os.PathError{Op: "rename", Err: err}), errNoTemp); got != want {
			t.Errorf("%v: in place = %v, want %v", err, got, want)
		}
	}
	if noTemp(nil) != nil {
		t.Error("no error became one")
	}
}
