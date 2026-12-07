//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/sandbox"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/userfiles"
)

func TestActivatedScriptThroughAgent(t *testing.T) {
	const code = "print('Friday')\n"
	longScript := strings.Repeat("ü", 4100)
	var runs atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		require.NoError(t, err)
		var meta sandbox.RunMeta
		require.NoError(t, sandbox.ReadHead(mr, "meta", &meta, 1<<20))
		require.NotNil(t, meta.SkillScript)
		require.Equal(t, "workdays", meta.SkillScript.Skill)
		require.Equal(t, "scripts/day.py", meta.SkillScript.Path)
		require.Equal(t, []string{"two words"}, meta.SkillScript.Args)
		require.Equal(t, "input", meta.SkillScript.Stdin)
		files := map[string]string{}
		require.NoError(t, sandbox.ReadFiles(mr, meta.Files, 1<<20, func(info sandbox.FileInfo, reader io.Reader) error {
			b, err := io.ReadAll(reader)
			files[info.Name] = string(b)
			return err
		}))
		require.Equal(t, code, files["skills/workdays/scripts/day.py"])
		require.Equal(t, "fr", files["skills/workdays/data.txt"])
		require.Contains(t, files["skills/workdays/SKILL.md"], "Use dates")
		runs.Add(1)
		out := sandbox.File{FileInfo: sandbox.FileInfo{Name: "summary.txt", Size: 2}, Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("ok")), nil }}
		mw := multipart.NewWriter(w)
		w.Header().Set("Content-Type", mw.FormDataContentType())
		require.NoError(t, sandbox.Write(mw, "result", sandbox.RunResult{Outcome: sandbox.OutcomeOK, Stdout: "Friday", Files: []sandbox.FileInfo{out.FileInfo}}, []sandbox.File{out}))
	}))
	t.Cleanup(server.Close)
	client := &agentFakeClient{}
	var revokeAtModel atomic.Bool
	var cfg *switchableCodeConfig
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: func(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		if revokeAtModel.Swap(false) {
			cfg.enabled.Store(false)
		}
		return client.StreamChatCompletion(ctx, req)
	}}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		cfg = &switchableCodeConfig{SiteConfigReader: d.SiteConfig}
		cfg.enabled.Store(true)
		d.SiteConfig = cfg
		blobs, err := storage.New(storage.Config{DataDir: t.TempDir()})
		require.NoError(t, err)
		store := userfiles.NewStore(d.Store.pool)
		d.CodeExecutor = codeexec.NewExecutor(codeexec.NewClient(server.URL, "test"), store, blobs, userfiles.NewIngester(store, blobs, nil))
		d.Registry = mcp.NewRegistry()
		d.Registry.RegisterBuiltin(testCodeTool(d.CodeExecutor.Run))
	})
	src := "https://git.example/" + uuid.NewString()
	pluginTestSetting(t, f, agentplugin.SourcesKey, fmt.Sprintf("[%q]", src))
	id := uuid.NewString()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), query, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO harness_plugins(id,name,repository_url,branch,enabled) VALUES($1,'Study',$2,'main',true)`, id, src)
	t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE id=$1`, id) })
	snap, err := agentplugin.Parse(map[string]string{"agents/study.md": "---\nname: study\ndescription: Help\n---\nRead a skill", "skills/workdays/SKILL.md": "---\nname: workdays\ndescription: Calendar\n---\nUse dates", "skills/workdays/scripts/day.py": code, "skills/workdays/other.py": longScript, "skills/workdays/data.txt": "fr"})
	require.NoError(t, err)
	activate := func(commit string) {
		exec(`INSERT INTO harness_plugin_snapshots(plugin_id,commit,content,repository_url)VALUES($1,$2,$3,$4)`, id, commit, snap, src)
		exec(`UPDATE harness_plugins SET live_commit=$2,newest_commit=$2 WHERE id=$1`, id, commit)
	}
	first, second := strings.Repeat("a", 40), strings.Repeat("b", 40)
	activate(first)
	call := func(id, name, args string) []ai.StreamChunk {
		return []ai.StreamChunk{{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: name, Arguments: args}}}, {FinishReason: "tool_calls", Done: true}}
	}
	script := func(id, path string) []ai.StreamChunk {
		return call(id, skillScriptTool, fmt.Sprintf(`{"skill":"workdays","path":%q,"args":["two words"],"stdin":"input"}`, path))
	}
	const day = "scripts/day.py"
	child := pluginToolID("delegate", "study", id, "study")
	client.turns = [][]ai.StreamChunk{script("one", day), script("two", day), script("three", day), script("other", "other.py"), agentTextTurn("Finished"), script("pending", "other.py"), agentTextTurn("Updated"), script("changed", day), agentTextTurn("Denied"), script("traversal", "../outside.py"), agentTextTurn("Refused"), call("delegate", child, `{"request":"Read a skill"}`), agentTextTurn("child"), agentTextTurn("parent"), script("revoked", day), agentTextTurn("Skipped"), agentTextTurn("off")}
	thread := ""
	question := func() string {
		resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(thread, "Run the skill"))
		if thread == "" {
			thread = resp.Header.Get("X-Chat-Id")
			f.chatID = thread
		}
		return wire
	}
	pending := func(wire, path, commit string) map[string]any {
		t.Helper()
		require.Contains(t, wire, `"reason":"tool_approval"`)
		state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
		entry := state["interrupts"].([]any)[0].(map[string]any)
		meta := entry["metadata"].(map[string]any)
		require.Equal(t, skillScriptTool, meta["tool"])
		card := meta["request"].(map[string]any)["toolConfirmation"].(map[string]any)["payload"].(map[string]any)
		require.Equal(t, id, card["plugin_id"])
		require.Equal(t, "Study", card["plugin"])
		require.Equal(t, commit, card["commit"])
		require.Equal(t, path, card["path"])
		if path == "other.py" {
			require.Equal(t, true, card["script_truncated"])
			require.EqualValues(t, len(longScript), card["script_size_bytes"])
			require.Len(t, card["script"].(string), 8192)
		} else {
			require.Equal(t, code, card["script"])
		}
		require.Equal(t, "python3 -- "+path+" 'two words'", card["command"])
		return entry
	}
	entry := pending(question(), day, first)
	require.Zero(t, runs.Load())
	_, wire := answerCode(t, f, entry, map[string]any{"approved": true, "scope": "once"})
	entry = pending(wire, day, first)
	require.EqualValues(t, 1, runs.Load())
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	entry = pending(wire, "other.py", first)
	require.Contains(t, wire, "justrag.tool_approval.v1")
	require.EqualValues(t, 3, runs.Load())
	_, wire = answerCode(t, f, entry, map[string]any{"approved": false})
	require.Contains(t, wire, "justrag.files.v1")
	require.EqualValues(t, 3, runs.Load())
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM message_attachments a JOIN messages m ON m.id=a.message_id JOIN user_files f ON f.id=a.user_file_id WHERE m.chat_id=$1 AND f.name='summary.txt'`, f.chatID))
	history := readQuestionApprovals(t, f)
	require.Len(t, history, 1)
	require.Len(t, history[0], 4)
	requireApprovalOutcome(t, history[0][0], skillScriptTool, "one", "once", true, false)
	requireApprovalOutcome(t, history[0][1], skillScriptTool, "two", "chat", true, false)
	requireApprovalOutcome(t, history[0][2], skillScriptTool, "three", "chat", true, true)
	requireApprovalOutcome(t, history[0][3], skillScriptTool, "other", "once", false, false)
	entry = pending(question(), "other.py", first)
	activate(second)
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true})
	require.Contains(t, wire, "Updated")
	require.EqualValues(t, 3, runs.Load())
	entry = pending(question(), day, second)
	_, wire = answerCode(t, f, entry, map[string]any{"approved": false})
	require.Contains(t, wire, "Denied")
	require.Contains(t, question(), "Refused")
	require.EqualValues(t, 3, runs.Load())
	hasScript := func(req ai.ChatRequest) bool {
		return slices.ContainsFunc(req.Tools, func(tool ai.ChatTool) bool { return tool.Function.Name == skillScriptTool })
	}
	require.Contains(t, question(), "parent")
	reqs := client.requests()
	require.False(t, hasScript(reqs[len(reqs)-2]))
	require.True(t, hasScript(reqs[len(reqs)-1]))
	revokeAtModel.Store(true)
	require.Contains(t, question(), "Skipped")
	reqs = client.requests()
	require.True(t, hasScript(reqs[len(reqs)-2]))
	require.Contains(t, reqs[len(reqs)-1].Messages[len(reqs[len(reqs)-1].Messages)-1].Content, errPluginRevoked.Msg)
	require.EqualValues(t, 3, runs.Load())
	require.Contains(t, question(), "off")
	reqs = client.requests()
	require.False(t, hasScript(reqs[len(reqs)-1]))
	pluginTestSetting(t, f, "agent_chat_enabled", "true")
	for _, canSend := range []bool{true, false} {
		if !canSend {
			exec(`UPDATE chats SET harness_paused_limit=1 WHERE id=$1`, f.chatID)
		}
		for _, path := range []string{"/api/chats/" + f.chatID, "/api/chats", "/api/agents/atlas/chats"} {
			resp, body := surfaceRequest(t, f.server, path, f.userID, nil)
			require.Equal(t, http.StatusOK, resp.StatusCode, body)
			var rows []ChatRow
			if path == "/api/chats/"+f.chatID {
				var row ChatRow
				require.NoError(t, json.Unmarshal([]byte(body), &row))
				rows = []ChatRow{row}
			} else {
				require.NoError(t, json.Unmarshal([]byte(body), &rows))
			}
			at := slices.IndexFunc(rows, func(r ChatRow) bool { return r.ID == f.chatID })
			require.NotEqual(t, -1, at, path)
			row := rows[at]
			require.Equal(t, "atlas", row.AgentID)
			require.Equal(t, "", row.KbID)
			require.NotNil(t, row.AgentChatAccess)
			require.Equal(t, "Atlas Agent", row.AgentName)
			require.Equal(t, canSend, row.CanSend)
			if canSend {
				require.Empty(t, row.SendDisabledReason)
			} else {
				require.Equal(t, "step_limit_reached", row.SendDisabledReason)
			}
		}
	}
	exec(`UPDATE users SET role='admin' WHERE id=$1`, f.userID)
	resp, body := surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/agent-events?limit=100", f.userID, nil)
	require.Equal(t, 200, resp.StatusCode)
	var page protocolPage
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	for _, kind := range []string{"agent.tool_use", "agent.confirmation_requested", "user.tool_confirmation", "agent.tool_result"} {
		require.True(t, slices.ContainsFunc(page.Events, func(e protocolEvent) bool {
			return e.Type == kind && e.Details["tool"] == skillScriptTool && e.Details["path"] == day
		}), kind)
	}
}
