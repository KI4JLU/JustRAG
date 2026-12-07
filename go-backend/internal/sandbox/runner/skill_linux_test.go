package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Changing permission bits as the runner uid cannot make sealed content writable.
func TestSealedSkillResource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resource")
	_, f, err := writeSkillInput(path, strings.NewReader("approved"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("altered"), 0600); err == nil {
		t.Fatal("sealed resource was writable")
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "approved" {
		t.Fatalf("read: %q, %v", body, err)
	}
}
