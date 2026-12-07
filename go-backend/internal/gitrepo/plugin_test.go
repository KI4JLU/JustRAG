package gitrepo

import (
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agentplugin"
)

func TestPluginFromBareRepository(t *testing.T) {
	work := t.TempDir()
	bare := filepath.Join(t.TempDir(), "example.git")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = work
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	run("init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("Study notes"), 0600))
	run("add", ".")
	run("-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-m", "fixture")
	run("clone", "--bare", ".", bare)
	// Serve a real bare repository over the same smart HTTP protocol as a forge.
	execPath, err := exec.Command("git", "--exec-path").Output()
	require.NoError(t, err)
	srv := httptest.NewTLSServer(&cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(bare), "GIT_HTTP_EXPORT_ALL=1"}})
	t.Cleanup(srv.Close)
	sha, files, err := fetchPlugin(t.Context(), githttp.NewClient(srv.Client()), srv.URL+"/example.git", "main")
	require.NoError(t, err)
	require.Len(t, sha, 40)
	snap, err := agentplugin.Parse(files)
	require.NoError(t, err)
	require.Equal(t, "Study notes", snap.Instruction)
	_, _, err = FetchPlugin(t.Context(), "file://"+bare, "main")
	require.Error(t, err)
}
