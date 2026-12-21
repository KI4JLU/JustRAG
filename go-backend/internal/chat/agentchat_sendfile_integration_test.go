//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: the acceptance of SendUserFile. The report the agent wrote is a
// library file of the user and a download of the answer, live and after a
// reload; a refused call sends nothing and says why.
func TestAgentSendsWorkspaceFile(t *testing.T) {
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		fileCall("w1", writeToolName, map[string]any{"file_path": "reports/Wärme im Altbau.md", "content": "# Bericht\nText"}),
		fileCall("s1", sendFileToolName, map[string]any{"files": []string{"reports/fehlt.md"}}),
		fileCall("s2", sendFileToolName, map[string]any{"files": []string{"/workspace/reports/Wärme im Altbau.md"}, "caption": "Bericht", "status": "normal"}),
		agentTextTurn("Der Bericht ist fertig."),
	}}
	blobs, err := storage.New(storage.Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.LibraryFiles = userfiles.NewIngester(userfiles.NewStore(d.Store.pool), blobs, nil)
	})
	cleanupBranchSessions(t, f.asyncChatFixture)
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Schreib mir einen Bericht."))
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, "justrag.files.v1")
	chat := resp.Header.Get("X-Chat-Id")

	reqs := client.requests()
	require.Contains(t, declaredTools(reqs[0]), sendFileToolName)
	require.Contains(t, reqs[0].Messages[0].Content, "Hand over a finished one with SendUserFile")
	last := reqs[len(reqs)-1].Messages
	results := map[string]string{}
	for _, m := range last {
		if m.Role == "tool" {
			results[m.ToolCallID] = m.Content
		}
	}
	require.Contains(t, results["s1"], "error")
	require.Contains(t, results["s2"], "Sent to the user")

	_, body := surfaceRequest(t, f.server, "/api/chats/"+chat+"/messages", f.userID, nil)
	var messages []MessageRow
	require.NoError(t, json.Unmarshal([]byte(body), &messages), body)
	answer := messages[len(messages)-1]
	require.Len(t, answer.Attachments, 1)
	require.Equal(t, "Wärme im Altbau.md", answer.Attachments[0].Name)
	var steps []string
	for _, e := range answer.Trajectory {
		if e.Reason == sendFileToolName {
			steps = append(steps, e.Decision+":"+e.Query)
		}
	}
	require.Equal(t, []string{"agent_tool_call:reports/fehlt.md", "agent_tool_call_failed:",
		"agent_tool_call:/workspace/reports/Wärme im Altbau.md", "agent_tool_call_result:"}, steps)

	var scope, mime, path string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT scope,mime,storage_path FROM user_files WHERE owner_user_id=$1`, f.userID).Scan(&scope, &mime, &path))
	require.Equal(t, []string{userfiles.ScopeLibrary, "text/markdown"}, []string{scope, mime})
	stored, err := blobs.ReadFile(t.Context(), path)
	require.NoError(t, err)
	require.Equal(t, "# Bericht\nText", string(stored))
}

type savesFiles func(name string) error

func (s savesFiles) Ingest(_ context.Context, _ string, up *uploadcheck.Upload) (*userfiles.UserFile, bool, error) {
	if err := s(up.Header.Filename); err != nil {
		return nil, false, err
	}
	return &userfiles.UserFile{ID: uuid.NewString()}, true, nil
}

func TestSendFileRefusals(t *testing.T) {
	f := workspaceFixture(t, &agentFakeClient{})
	ctx, _ := seedAgentChat(t, f, f.userID)
	w := &agentWorkspace{pool: f.pool}
	for path, content := range map[string]string{"a.md": "a", "b/a.md": "b", "b/b.csv": "1,2", "leer.md": "", "x.exe": "MZ"} {
		_, err := w.write(ctx, path, content)
		require.NoError(t, err)
	}
	var saved []string
	fail := map[string]error{}
	turn := codeexec.NewTurn(f.userID, nil)
	s := &sendFileTool{workspace: w, turn: turn, save: savesFiles(func(name string) error {
		saved = append(saved, name)
		return fail[name]
	})}
	send := func(paths ...string) (string, error) {
		raw, err := json.Marshal(map[string]any{"files": paths})
		require.NoError(t, err)
		return s.run(ctx, raw)
	}
	for name, paths := range map[string][]string{
		"none": {}, "directory": {"b"}, "workspace": {"/workspace"}, "missing beside a good one": {"a.md", "c.md"}, "same name": {"a.md", "b/a.md"},
		"empty": {"leer.md"}, "executable": {"a.md", "x.exe"}, "skills": {"/skills/x/SKILL.md"}, "outside": {"/etc/passwd"}, "traversal": {"../a.md"},
		"too many": strings.Split("1 2 3 4 5 6 7 8 9 10 11", " "),
	} {
		_, err := send(paths...)
		require.Error(t, err, name)
		require.Empty(t, saved, name+": nothing is saved")
	}
	text, err := send("a.md", "./a.md", "b/b.csv")
	require.NoError(t, err)
	require.Contains(t, text, `"/workspace/a.md","/workspace/b/b.csv"`)
	require.Equal(t, []string{"a.md", "b.csv"}, saved)
	require.Len(t, turn.Outputs(), 2)

	fail["b.csv"] = &userfiles.QuotaError{}
	_, err = send("a.md", "b/b.csv")
	require.ErrorContains(t, err, "library is full")
	require.ErrorContains(t, err, "The first 1 of your files", "the model learns what went out")
	require.NotContains(t, err.Error(), "a.md", "readers without citations see errors")
	fail["a.md"] = errors.New("disk: secret path")
	_, err = send("a.md")
	require.NotContains(t, err.Error(), "secret")
	require.Len(t, turn.Outputs(), 3, "two, and the one sent before the full library")

	// Parallel calls share the answer's limit.
	clear(fail)
	s.turn = codeexec.NewTurn(f.userID, nil)
	many := make([]string, maxSendFiles)
	for i := range many {
		many[i] = fmt.Sprintf("m%d.md", i)
		_, err := w.write(ctx, many[i], many[i])
		require.NoError(t, err)
	}
	var wg sync.WaitGroup
	for range 2 * maxAnswerFiles / maxSendFiles {
		wg.Go(func() { _, _ = send(many...) })
	}
	wg.Wait()
	require.LessOrEqual(t, len(s.turn.Outputs()), maxAnswerFiles)
	require.Len(t, saved, 5+maxAnswerFiles, "every call past the limit saves nothing")

	// Another chat's file is out of reach.
	other, _ := seedAgentChat(t, f, f.userID)
	_, err = s.run(other, json.RawMessage(`{"files":["a.md"]}`))
	require.Error(t, err)
}

type deletedAtOnce struct {
	LibraryFileSaver
	pool *pgxpool.Pool
}

func (d deletedAtOnce) Ingest(ctx context.Context, owner string, up *uploadcheck.Upload) (*userfiles.UserFile, bool, error) {
	f, created, err := d.LibraryFileSaver.Ingest(ctx, owner, up)
	if err == nil {
		_, err = d.pool.Exec(ctx, `DELETE FROM user_files WHERE id=$1`, f.ID)
	}
	return f, created, err
}

// The user can delete the file while the agent still writes: the answer stays.
func TestAnswerSurvivesDeletedFile(t *testing.T) {
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		fileCall("w1", writeToolName, map[string]any{"file_path": "a.md", "content": "a"}),
		fileCall("s1", sendFileToolName, map[string]any{"files": []string{"a.md"}}),
		agentTextTurn("Fertig."),
	}}
	blobs, err := storage.New(storage.Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.LibraryFiles = deletedAtOnce{userfiles.NewIngester(userfiles.NewStore(d.Store.pool), blobs, nil), d.Store.pool}
	})
	cleanupBranchSessions(t, f.asyncChatFixture)
	resp, _ := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Schick mir a.md."))
	_, body := surfaceRequest(t, f.server, "/api/chats/"+resp.Header.Get("X-Chat-Id")+"/messages", f.userID, nil)
	var messages []MessageRow
	require.NoError(t, json.Unmarshal([]byte(body), &messages), body)
	answer := messages[len(messages)-1]
	require.Equal(t, "Fertig.", answer.Content)
	require.Empty(t, answer.Attachments)
}
