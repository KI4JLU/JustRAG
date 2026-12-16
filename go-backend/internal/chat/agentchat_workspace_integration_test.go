//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/storage"
)

func workspaceFixture(t *testing.T, client *agentFakeClient) *asyncAgentFixture {
	t.Helper()
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	cleanupBranchSessions(t, f.asyncChatFixture)
	return f
}

func fileCall(id, tool string, args map[string]any) []ai.StreamChunk {
	raw, _ := json.Marshal(args)
	return []ai.StreamChunk{{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: tool, Arguments: string(raw)}}}, {FinishReason: "tool_calls", Done: true}}
}

// seedAgentChat inserts an agent chat of user and returns the context of a
// run in it.
func seedAgentChat(t *testing.T, f *asyncAgentFixture, user string) (context.Context, string) {
	t.Helper()
	var id string
	require.NoError(t, f.pool.QueryRow(t.Context(), `INSERT INTO chats(user_id,title,type,harness_agent_id) VALUES($1,'ws','agent','atlas') RETURNING id::text`, user).Scan(&id))
	return adkbridge.WithScope(t.Context(), adkbridge.Scope{UserID: user, AgentID: "atlas", ChatID: id}), id
}

// The acceptance run of the workspace: the agent creates folders and notes,
// lists, reads and edits them in a later answer of the same chat, and no
// other chat or user sees them. Oracle: the tool results the model gets, the
// stored steps and the wire, none of which repeat a file's content.
func TestAgentWorkspaceAcrossTurns(t *testing.T) {
	secret := "Geheimnotiz Nr. 7"
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		fileCall("w1", bashToolName, map[string]any{"command": "mkdir -p research_notes/mensa reports && ls", "description": "Create folders"}),
		fileCall("w2", writeToolName, map[string]any{"file_path": "research_notes/mensa/a.md", "content": "# Mensa\n" + secret + "\n"}),
		fileCall("w3", editToolName, map[string]any{"file_path": "/skills/x/SKILL.md", "old_string": "a", "new_string": "b"}),
		agentTextTurn("Notizen angelegt."),
		fileCall("w4", globToolName, map[string]any{"pattern": "research_notes/**/*.md"}),
		fileCall("w5", readToolName, map[string]any{"file_path": "/workspace/research_notes/mensa/a.md"}),
		fileCall("w6", editToolName, map[string]any{"file_path": "research_notes/mensa/a.md", "old_string": "Nr. 7", "new_string": "Nr. 8"}),
		fileCall("w7", grepToolName, map[string]any{"pattern": "Nr", "output_mode": "content"}),
		agentTextTurn("Gelesen."),
		fileCall("o1", globToolName, map[string]any{"pattern": "**"}),
		agentTextTurn("Nichts da."),
		fileCall("o2", bashToolName, map[string]any{"command": "ls -R"}),
		agentTextTurn("Auch nichts."),
	}}
	f := workspaceFixture(t, client)
	resp, first := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Recherchiere"))
	require.Contains(t, first, "Notizen angelegt.")
	chat := resp.Header.Get("X-Chat-Id")
	_, second := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(chat, "Lies die Notizen"))
	require.Contains(t, second, "Gelesen.")

	reqs := client.requests()
	result := func(i int) string {
		m := reqs[i].Messages[len(reqs[i].Messages)-1]
		require.Equal(t, "tool", m.Role)
		var r struct{ Result, Error string }
		require.NoError(t, json.Unmarshal([]byte(m.Content), &r), m.Content)
		return r.Result + r.Error
	}
	require.Equal(t, "reports/\nresearch_notes/", result(1))
	require.Equal(t, "File created at /workspace/research_notes/mensa/a.md.", result(2))
	require.Contains(t, result(3), "/skills is read-only")
	require.Equal(t, "/workspace/research_notes/mensa/a.md", result(5))
	require.Equal(t, workspaceFileLabel+"     1\t# Mensa\n     2\t"+secret, result(6))
	require.Equal(t, "File /workspace/research_notes/mensa/a.md updated (1 replaced).", result(7))
	require.Equal(t, grepContentLabel+"/workspace/research_notes/mensa/a.md:2:Geheimnotiz Nr. 8", result(8))
	// The instruction and the tools are the same in both turns.
	require.Contains(t, reqs[0].Messages[0].Content, "Your working directory is /workspace")
	require.Equal(t, reqs[0].Messages[0], reqs[4].Messages[0])
	require.Equal(t, reqs[0].Tools, reqs[4].Tools)

	require.NotContains(t, second, "Geheimnotiz")
	// The first answer wrote the note without showing it anywhere.
	require.NotContains(t, first, "Geheimnotiz")
	require.Contains(t, first, `{\"file_path\":\"research_notes/mensa/a.md\"}`)
	_, wire := surfaceRequest(t, f.server, "/api/chats/"+chat+"/messages", f.userID, nil)
	require.NotContains(t, wire, "Geheimnotiz")
	var messages []MessageRow
	require.NoError(t, json.Unmarshal([]byte(wire), &messages))
	var steps []string
	for _, m := range messages {
		for _, e := range m.Trajectory {
			if strings.HasPrefix(e.Decision, "agent_tool_call") && e.Decision != "agent_tool_call_result" {
				require.Empty(t, e.Args)
				steps = append(steps, strings.TrimPrefix(e.Decision, "agent_tool_call")+e.Reason+" "+e.Query)
			}
		}
	}
	require.Equal(t, []string{
		"Bash mkdir -p research_notes/mensa reports && ls", "Write research_notes/mensa/a.md", "Edit /skills/x/SKILL.md", "_failedEdit ",
		"Glob research_notes/**/*.md", "Read /workspace/research_notes/mensa/a.md", "Edit research_notes/mensa/a.md", "Grep Nr",
	}, steps)
	page, err := f.messages.readProtocol(t.Context(), f.userID, chat, protocolCursor{}, 100)
	require.NoError(t, err)
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	require.Contains(t, string(raw), "research_notes/mensa/a.md")
	require.NotContains(t, string(raw), "Geheimnotiz")

	// Another user's chat, and another chat of the same user, start empty.
	other := agentChatUser(t, f.pool)
	_, third := surfaceRequest(t, f.server, agentRoute, other, agentUserMsg("", "Was liegt da?"))
	require.Contains(t, third, "Nichts da.")
	_, fourth := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Und hier?"))
	require.Contains(t, fourth, "Auch nichts.")
	reqs = client.requests()
	require.Equal(t, "No files found.", result(10))
	require.Equal(t, workspaceDir+":", result(12))
}

func TestWorkspaceFileOperations(t *testing.T) {
	f := workspaceFixture(t, &agentFakeClient{})
	ctx, chat := seedAgentChat(t, f, f.userID)
	w := &agentWorkspace{pool: f.pool}
	bash := func(command string) (string, error) {
		raw, _ := json.Marshal(map[string]any{"command": command})
		return w.bash(ctx, raw)
	}
	run := func(command, want string) {
		t.Helper()
		got, err := bash(command)
		require.NoError(t, err, command)
		require.Equal(t, want, got, command)
	}
	fails := func(command, want string) {
		t.Helper()
		_, err := bash(command)
		msg := visibleMsgOf(t, err)
		require.Contains(t, msg, want, command)
		require.NotContains(t, msg, "Geheim")
	}
	write := func(p, content string) {
		t.Helper()
		_, err := w.write(ctx, p, content)
		require.NoError(t, err)
	}
	run("ls", "Done.")
	run("mkdir a && mkdir a/b; pwd", "/workspace")
	fails("mkdir a", "already exists")
	run("mkdir -p a a/b", "Done.")
	fails("mkdir Geheim/y", "parent directory does not exist")
	write("a/x.md", "one one\n")
	write("a/.hidden", "h")
	write("a/b/ü.md", "two")
	run("ls a", "b/\nx.md")
	run("ls -a a/", ".hidden\nb/\nx.md")
	run("ls -R", "/workspace:\na/\n\n/workspace/a:\nb/\nx.md\n\n/workspace/a/b:\nü.md")
	run("ls a/x.md", "/workspace/a/x.md")
	out, err := bash("ls -l a")
	require.NoError(t, err)
	require.Regexp(t, `^d +0 \d{4}-\d\d-\d\d \d\d:\d\d b/\n- +8 \d{4}-\d\d-\d\d \d\d:\d\d x\.md$`, out)
	fails("mkdir a/x.md/z -p", "is a file, not a directory")
	_, err = w.write(ctx, "a/x.md/z", "")
	require.Contains(t, visibleMsgOf(t, err), "is a file, not a directory")
	_, err = w.write(ctx, "a", "")
	require.Contains(t, visibleMsgOf(t, err), "is a directory")

	// cp and mv: into a directory, onto a name, whole trees, replacements.
	fails("cp a c", "cp -r")
	run("cp -r a c && ls c", "b/\nx.md")
	write("a/x.md", "new")
	run("cp -r a/b a/x.md c", "Done.") // merges into c/b, replaces c/x.md
	files, err := w.contents(ctx, []string{"/workspace/c/x.md", "/workspace/c/b/ü.md", "/workspace/nope"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"/workspace/c/x.md": "new", "/workspace/c/b/ü.md": "two"}, files)
	run("mv c/b/ü.md c/b/z.md; ls c/b", "z.md")
	run("mv c d && ls -R d", "/workspace/d:\nb/\nx.md\n\n/workspace/d/b:\nz.md")
	fails("mv d d/b", "into itself")
	fails("cp -r d d/q", "into itself")
	fails("mv d/x.md d", "the same")
	fails("mv a/b d", "already exists")
	fails("mv . d", "cannot be moved")
	fails("mv a/x.md d/x.md nowhere", "must be an existing directory")
	fails("cp a/x.md nowhere/", "parent directory does not exist")
	fails("mv Geheim d", notFoundMsg)
	fails("ls /skills", "Bash works under /workspace only")
	run("mv a/x.md d && ls a", "b/")
	// Nothing is lost to a clash of names or a trailing slash.
	write("m1/report", "1")
	write("m2/report", "2")
	run("mkdir out", "Done.")
	fails("mv m1/report m2/report out", "same name")
	fails("cp m1/report m2/report out", "same name")
	fails("mv m1/report m2/report/", "must be a directory")
	fails("mv m1/report/ out", "must be a directory")
	fails("mv m1 out/m1/report/ out", "must be a directory") // the first source makes the second a file
	run("ls m1 m2 out", "/workspace/m1:\nreport\n\n/workspace/m2:\nreport\n\n/workspace/out:")
	run("mv m1 m2 out/ && ls out && mkdir keep && mv out keep", "m1/\nm2/")
	run("mv keep .hidden-keep", "Done.")
	// rm: files, trees, nothing half done, nothing beside the named path.
	write("r/a", "1")
	write("r/b", "2")
	write("r2/a", "3")
	fails("rm r", "rm -r")
	fails("rm r/a Geheim", notFoundMsg)
	fails("rm -r r/a/", "must be a directory")
	fails("rm -rf .", "cannot be deleted")
	fails("rm -rf /skills/x", "Bash works under /workspace only")
	run("ls r", "a\nb")
	run("rm r/a && ls r", "b")
	run("rm -rf r nope; ls r2", "a")
	fails("ls r", notFoundMsg)
	run("rm -r r2", "Done.")
	// The output keeps to its budget however much is listed.
	out, err = bash(strings.TrimSuffix(strings.Repeat("ls -R . . . . .;", 50), ";"))
	require.NoError(t, err)
	require.LessOrEqual(t, jsonLen(out), fileToolBudget)
	require.Regexp(t, `\n\[\d+ of \d+ lines shown\. List a smaller directory\.\]$`, out)
	// ; goes on after a failure, && does not, and the last command decides.
	run("mkdir d; mkdir e && mkdir f; ls", "Command 1 (mkdir) failed: Something already exists at that path.\na/\nd/\ne/\nf/")
	fails("ls; mkdir d && mkdir g", "Command 2 (mkdir) failed: Something already exists at that path.\nThe other commands ran; their output is not shown.")
	_, err = w.list(ctx, "g")
	require.NoError(t, err)
	fails("ls g", notFoundMsg)

	edit := func(p, old, new string, all bool) (string, error) {
		raw, _ := json.Marshal(map[string]any{"file_path": p, "old_string": old, "new_string": new, "replace_all": all})
		return w.editTool(ctx, raw)
	}
	write("e/t.md", "aaa")
	_, err = edit("e/t.md", "aa", "b", false)
	require.Contains(t, visibleMsgOf(t, err), "more than once", "overlapping matches are ambiguous")
	_, err = w.editTool(ctx, json.RawMessage(`{"file_path":"e/t.md","old_string":"aaa"}`))
	require.Contains(t, visibleMsgOf(t, err), "new_string is required")
	_, err = w.writeTool(ctx, json.RawMessage(`{"file_path":"e/t.md","content":"x","Geheim":1}`))
	require.Contains(t, visibleMsgOf(t, err), "Supported: file_path, content.")
	require.NotContains(t, visibleMsgOf(t, err), "Geheim")
	_, err = edit("e/t.md", "aaa", "", false)
	require.NoError(t, err)
	write("e/t.md", "one one\n")
	for _, tc := range []struct{ path, old, new, want string }{
		{"e/t.md", "one", "two", "occurs more than once"}, {"e/t.md", "Geheim", "x", "was not found"}, {"e/Geheim.md", "a", "b", notFoundMsg},
		{"e", "a", "b", "is a directory"}, {"e/t.md", "", "b", "must not be empty"}, {"e/t.md", "one", "one", "are the same"},
	} {
		_, err := edit(tc.path, tc.old, tc.new, false)
		require.Contains(t, visibleMsgOf(t, err), tc.want)
		require.NotContains(t, visibleMsgOf(t, err), "Geheim")
	}
	got, err := edit("e/t.md", "one", "two", true)
	require.NoError(t, err)
	require.Equal(t, "File /workspace/e/t.md updated (2 replaced).", got)
	write("e/big", strings.Repeat("a", workspaceMaxFile))
	_, err = edit("e/big", "a", strings.Repeat("b", 1<<19), true)
	require.Equal(t, errWorkspaceFileSize, err)
	_, err = w.write(ctx, "e/big2", strings.Repeat("a", workspaceMaxFile+1))
	require.Equal(t, errWorkspaceFileSize, err)
	_, err = w.write(ctx, "e/nul", "a\x00b")
	require.Equal(t, errWorkspaceText, err)

	// A listing carries no content; Grep loads it in batches and skips nothing.
	listed, err := w.files(ctx, workspaceDir)
	require.NoError(t, err)
	for _, file := range listed {
		require.Empty(t, file.content)
	}
	for i := range 4 {
		write(fmt.Sprintf("batch/%d", i), strings.Repeat("x", workspaceMaxFile-7)+"\nneedle")
	}
	space := agentFileSpace{workspaceRoot: w}
	found, err := space.grep(ctx, json.RawMessage(`{"pattern":"needle$","path":"batch","output_mode":"count"}`))
	require.NoError(t, err)
	require.Equal(t, "/workspace/batch/0:1\n/workspace/batch/1:1\n/workspace/batch/2:1\n/workspace/batch/3:1", found)
	found, err = space.grep(ctx, json.RawMessage(`{"pattern":"needle$","glob":"./batch/0"}`))
	require.NoError(t, err)
	require.Equal(t, "Found 1 files\n/workspace/batch/0", found)
	found, err = space.glob(ctx, json.RawMessage(`{"pattern":"./batch/./[01]"}`))
	require.NoError(t, err)
	require.Equal(t, "/workspace/batch/0\n/workspace/batch/1", found)
	_, err = space.read(ctx, json.RawMessage(`{"file_path":"batch"}`))
	require.Contains(t, visibleMsgOf(t, err), "is a directory")

	// Another user cannot reach the chat, whatever its id.
	foreign := adkbridge.WithScope(t.Context(), adkbridge.Scope{UserID: agentChatUser(t, f.pool), AgentID: "atlas", ChatID: chat})
	entries, err := w.list(foreign, "")
	require.NoError(t, err)
	require.Empty(t, entries)
	stolen, err := w.contents(foreign, []string{"/workspace/e/t.md"})
	require.NoError(t, err)
	require.Empty(t, stolen)
	_, err = w.write(foreign, "x", "x")
	require.Contains(t, visibleMsgOf(t, err), "no workspace")
	_, err = w.write(t.Context(), "x", "x")
	require.ErrorIs(t, err, adkbridge.ErrNoScope)
}

// Oracle: the limits themselves. Writers that start together, in one chat and
// across two chats of a user, never end above them, and exactly the room
// there is gets used.
func TestWorkspaceQuotaUnderParallelWriters(t *testing.T) {
	f := workspaceFixture(t, &agentFakeClient{})
	w := &agentWorkspace{pool: f.pool}
	ctx, chat := seedAgentChat(t, f, f.userID)
	parallel := func(n int, write func(i int) error) (ok int, failures []error) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Go(func() {
				<-start
				err := write(i)
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					ok++
				} else {
					failures = append(failures, err)
				}
			})
		}
		close(start)
		wg.Wait()
		return ok, failures
	}
	body := strings.Repeat("a", workspaceMaxFile)
	ok, failures := parallel(16, func(i int) error { _, err := w.write(ctx, fmt.Sprintf("d/%d", i), body); return err })
	require.Equal(t, 10, ok)
	for _, err := range failures {
		require.Equal(t, errWorkspaceChatQuota, err)
	}
	require.Equal(t, workspaceMaxChatBytes, f.count(t, `SELECT sum(size) FROM harness_workspace_files WHERE chat_id=$1`, chat))
	// Full, a file can still shrink.
	_, err := w.write(ctx, "d/"+fmt.Sprint(firstFile(t, f, chat)), "")
	require.NoError(t, err)

	// Entries: 495 exist, 12 writers add one file each.
	entries, _ := seedAgentChat(t, f, f.userID)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO harness_workspace_files(chat_id,path) SELECT $1,'f'||n FROM generate_series(1,495) n`, chatOf(t, entries))
	require.NoError(t, err)
	ok, failures = parallel(12, func(i int) error { _, err := w.write(entries, fmt.Sprintf("n%d", i), ""); return err })
	require.Equal(t, 5, ok)
	for _, err := range failures {
		require.Equal(t, errWorkspaceEntries, err)
	}

	// The user: other chats hold all but 3 MiB, two chats compete for it.
	used := f.count(t, `SELECT sum(f.size) FROM harness_workspace_files f JOIN chats c ON c.id=f.chat_id WHERE c.user_id=$1`, f.userID)
	_, filler := seedAgentChat(t, f, f.userID)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO harness_workspace_files(chat_id,path,content) VALUES($1,'filler',repeat('x',$2))`, filler, workspaceMaxUserBytes-3<<20-used)
	require.NoError(t, err)
	one, _ := seedAgentChat(t, f, f.userID)
	two, _ := seedAgentChat(t, f, f.userID)
	ok, failures = parallel(8, func(i int) error {
		c := one
		if i%2 == 0 {
			c = two
		}
		_, err := w.write(c, fmt.Sprint(i), body)
		return err
	})
	require.Equal(t, 3, ok)
	for _, err := range failures {
		require.Equal(t, errWorkspaceUserQuota, err)
	}
	// Another user is not affected.
	other, _ := seedAgentChat(t, f, agentChatUser(t, f.pool))
	_, err = w.write(other, "x", body)
	require.NoError(t, err)

	// A branch that does not fit starts without the files.
	branch, err := f.messages.BranchChat(t.Context(), chat, "", f.userID)
	require.NoError(t, err)
	require.True(t, branch.WorkspaceOmitted)
	require.Zero(t, f.count(t, `SELECT count(*) FROM harness_workspace_files WHERE chat_id=$1`, branch.ID))
}

func chatOf(t *testing.T, ctx context.Context) string {
	t.Helper()
	sc, ok := adkbridge.ScopeFrom(ctx)
	require.True(t, ok)
	return sc.ChatID
}

func firstFile(t *testing.T, f *asyncAgentFixture, chat string) int {
	t.Helper()
	return f.count(t, `SELECT min(substr(path,3)::int) FROM harness_workspace_files WHERE chat_id=$1 AND NOT is_dir`, chat)
}

// Oracle: parallel edits of one file all land; none overwrites another's.
func TestWorkspaceParallelEdits(t *testing.T) {
	f := workspaceFixture(t, &agentFakeClient{})
	w := &agentWorkspace{pool: f.pool}
	ctx, _ := seedAgentChat(t, f, f.userID)
	var content strings.Builder
	for i := range 10 {
		fmt.Fprintf(&content, "item-%d: open\n", i)
	}
	_, err := w.write(ctx, "list", content.String())
	require.NoError(t, err)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			_, err := w.edit(ctx, "list", fmt.Sprintf("item-%d: open", i), fmt.Sprintf("item-%d: done", i), false)
			require.NoError(t, err)
		})
	}
	wg.Wait()
	got, err := w.contents(ctx, []string{"/workspace/list"})
	require.NoError(t, err)
	require.Equal(t, strings.ReplaceAll(content.String(), "open", "done"), got["/workspace/list"])
}

// Oracle: a branch has its own copy of the files as they are now; deleting a
// chat or its owner removes the files.
func TestWorkspaceBranchAndDelete(t *testing.T) {
	f := workspaceFixture(t, &agentFakeClient{})
	w := &agentWorkspace{pool: f.pool}
	owner := agentChatUser(t, f.pool)
	ctx, chat := seedAgentChat(t, f, owner)
	require.NoError(t, w.mkdir(ctx, []string{"empty"}, false))
	_, err := w.write(ctx, "a/x", "source")
	require.NoError(t, err)
	branch, err := f.messages.BranchChat(t.Context(), chat, "", owner)
	require.NoError(t, err)
	require.False(t, branch.WorkspaceOmitted)
	copied := adkbridge.WithScope(t.Context(), adkbridge.Scope{UserID: owner, ChatID: branch.ID})
	entries, err := w.list(copied, "")
	require.NoError(t, err)
	var paths []string
	for _, e := range entries {
		paths = append(paths, e.path)
	}
	require.Equal(t, []string{"a", "a/x", "empty"}, paths)
	_, err = w.write(copied, "a/x", "branch")
	require.NoError(t, err)
	got, err := w.contents(ctx, []string{"/workspace/a/x"})
	require.NoError(t, err)
	require.Equal(t, "source", got["/workspace/a/x"])

	files := func(id string) int {
		return f.count(t, `SELECT count(*) FROM harness_workspace_files WHERE chat_id=$1`, id)
	}
	require.NoError(t, f.messages.DeleteChat(t.Context(), chat))
	require.Zero(t, files(chat))
	require.Equal(t, 3, files(branch.ID))
	blobs, err := storage.New(storage.Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	// Writers of the chat and the delete of its owner never deadlock.
	deadline, cancel := context.WithTimeout(copied, 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for range 10 {
				if _, err := w.write(deadline, fmt.Sprint(i), "x"); err != nil {
					require.Contains(t, err.Error(), "no workspace")
					return
				}
			}
		})
	}
	require.NoError(t, cascade.New(f.pool, f.pool, blobs).DeleteUser(t.Context(), owner))
	wg.Wait()
	require.Zero(t, files(branch.ID))
}

// Oracle: a plugin sub-agent that lists Write and Edit works on the chat's
// own workspace: it edits what Atlas wrote, and Atlas reads the result. One
// without a tools list gets the reading tools only.
func TestSubagentSharesWorkspace(t *testing.T) {
	client := &agentFakeClient{}
	f := workspaceFixture(t, client)
	plugin, commit := uuid.NewString(), strings.Repeat("c", 64)
	content, err := json.Marshal(agentplugin.Snapshot{Agents: []agentplugin.Agent{
		{Name: "writer", Description: "Writes.", Body: "Write notes.", Tools: []string{"Write", "Edit"}},
		{Name: "reader", Description: "Reads.", Body: "Read notes."},
	}})
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO harness_plugins(id,name,enabled,newest_commit,live_commit) VALUES($1,'ws',true,$2,$2)`, plugin, commit)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE id=$1`, plugin) })
	_, err = f.pool.Exec(t.Context(), `INSERT INTO harness_plugin_snapshots(plugin_id,commit,content) VALUES($1,$2,$3)`, plugin, commit, content)
	require.NoError(t, err)
	delegate := func(name string) string { return pluginToolID("delegate", name, plugin, name) }
	client.turns = [][]ai.StreamChunk{
		fileCall("a1", writeToolName, map[string]any{"file_path": "notes.md", "content": "draft"}),
		fileCall("a2", delegate("writer"), map[string]any{"request": "Finish notes.md"}),
		fileCall("s1", editToolName, map[string]any{"file_path": "notes.md", "old_string": "draft", "new_string": "final"}),
		agentTextTurn("Wrote notes.md."),
		fileCall("a3", delegate("reader"), map[string]any{"request": "Check notes.md"}),
		agentTextTurn("Looks good."),
		fileCall("a4", readToolName, map[string]any{"file_path": "notes.md"}),
		agentTextTurn("Alles fertig."),
	}
	_, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Los"))
	require.Contains(t, wire, "Alles fertig.")
	reqs := client.requests()
	require.Len(t, reqs, 8)
	offered := func(i int) (names []string) {
		for _, tl := range reqs[i].Tools {
			names = append(names, tl.Function.Name)
		}
		return names
	}
	require.ElementsMatch(t, []string{writeToolName, editToolName}, offered(2))
	require.ElementsMatch(t, []string{readToolName, globToolName, grepToolName}, offered(5))
	require.Contains(t, reqs[2].Messages[0].Content, "All agents of this chat share it.")
	require.Contains(t, reqs[7].Messages[len(reqs[7].Messages)-1].Content, `1\tfinal`)
}

// Oracle: deleting a user and one of that user's chats at once both succeed;
// they lock the chat's session, then the chat, in the same order.
func TestWorkspaceUserAndChatDeleteTogether(t *testing.T) {
	f := workspaceFixture(t, &agentFakeClient{})
	w := &agentWorkspace{pool: f.pool}
	blobs, err := storage.New(storage.Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	for range 15 {
		owner := agentChatUser(t, f.pool)
		ctx, chat := seedAgentChat(t, f, owner)
		_, err := f.pool.Exec(t.Context(), `INSERT INTO adk_sessions(app_name,user_id,id,update_time) VALUES($1,$2,$3,now())`, agentChatApp, owner, chat)
		require.NoError(t, err)
		_, err = w.write(ctx, "a/b", "x")
		require.NoError(t, err)
		errs := make(chan error, 2)
		go func() { errs <- f.messages.DeleteChat(t.Context(), chat) }()
		go func() { errs <- cascade.New(f.pool, f.pool, blobs).DeleteUser(t.Context(), owner) }()
		require.NoError(t, <-errs)
		require.NoError(t, <-errs)
	}
}

// Oracle: a read that waited for its approval finishes in a later run; the
// model gets the content, the stream does not.
func TestApprovedReadKeepsContentOffTheStream(t *testing.T) {
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		fileCall("r1", readToolName, map[string]any{"file_path": "note.md"}),
		agentTextTurn("Gelesen."),
	}}
	f := workspaceFixture(t, client)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO harness_agent_settings(agent_id,display_name,description,availability,tool_levels)
		VALUES('atlas','Atlas','','all','{"Read":"ask"}')`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_agent_settings WHERE agent_id='atlas'`)
	})
	ctx, chat := seedAgentChat(t, f, f.userID)
	f.chatID = chat
	_, err = (&agentWorkspace{pool: f.pool}).write(ctx, "note.md", "Geheimnotiz")
	require.NoError(t, err)
	_, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(chat, "Lies"))
	require.Contains(t, wire, `"reason":"tool_approval"`)
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	_, wire = answerCode(t, f, state["interrupts"].([]any)[0].(map[string]any), map[string]any{"approved": true})
	require.Contains(t, wire, "Gelesen.")
	require.Contains(t, wire, "TOOL_CALL_RESULT")
	require.NotContains(t, wire, "Geheimnotiz")
	reqs := client.requests()
	require.Contains(t, reqs[1].Messages[len(reqs[1].Messages)-1].Content, "Geheimnotiz")
}
