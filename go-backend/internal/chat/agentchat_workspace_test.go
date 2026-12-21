package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
)

// Oracle: the documented command set. Quotes, && and ; read as in a shell;
// everything a shell would expand, redirect or run beyond it is refused.
func TestParseBash(t *testing.T) {
	ok := map[string][]bashCommand{
		"pwd":                        {{name: "pwd"}},
		"mkdir -p a/b 'c d'/e":       {{name: "mkdir", flags: "p", args: []string{"a/b", "c d/e"}}},
		"ls -la; ls -R notes":        {{name: "ls", flags: "la"}, {name: "ls", flags: "R", args: []string{"notes"}}},
		"mkdir a && mv a b;":         {{name: "mkdir", args: []string{"a"}}, {name: "mv", args: []string{"a", "b"}, and: true}},
		"\nmkdir a &&\n\nls\n":       {{name: "mkdir", args: []string{"a"}}, {name: "ls", and: true}},
		"mkdir a\r\npwd":             {{name: "mkdir", args: []string{"a"}}, {name: "pwd"}},
		`cp -r -- -x "a;b && "`:      {{name: "cp", flags: "r", args: []string{"-x", "a;b && "}}},
		`mkdir "Übersicht *"#1`:      {{name: "mkdir", args: []string{"Übersicht *#1"}}},
		"rm -rf a 'b c'":             {{name: "rm", flags: "rf", args: []string{"a", "b c"}}},
		"ls a 2>/dev/null; pwd 2>&1": {{name: "ls", args: []string{"a"}}, {name: "pwd"}},
		`ls ""`:                      {{name: "ls", args: []string{""}}},
	}
	for line, want := range ok {
		got, err := parseBash(line)
		require.NoError(t, err, line)
		require.Equal(t, want, got, line)
	}
	for _, line := range []string{
		"", "  \n ", "rm", "rm -i a", "rm -rf *", "rmdir a", "cd a", "cat a", "ls | wc", "ls > x", "ls 2>x", "ls 2>/dev/nullx", "ls a2>&1", "ls 2>&1x", "ls &", "echo x", "ls $HOME", "ls `pwd`", "ls $(pwd)",
		`ls "$HOME"`, `ls "a\"b"`, "ls *.md", "mkdir a/{b,c}", "ls ~", "ls # all", "ls a?", "ls [a]", "(ls)", `ls a\ b`, "ls 'a", "&& ls", "ls && && ls",
		"ls &&", "ls ;; ls", "; ls", "ls || pwd", "ls -h", "mkdir --parents a", "mkdir", "mv a", "cp -a x y", "pwd x", "A=1 ls", "mkdir a\x01",
		"cat > x <<EOF\nGeheim\nEOF", strings.Repeat("x", maxBashBytes+1), strings.Repeat("pwd;", maxBashCommands+1), "ls" + strings.Repeat(" .", maxBashArgs+1),
	} {
		_, err := parseBash(line)
		msg := visibleMsgOf(t, err)
		require.Contains(t, msg, "It runs only mkdir [-p], ls [-l -a -R], mv, cp [-r], rm [-r -f] and pwd", line)
		require.NotContains(t, msg, "Geheim")
	}
}

func TestWorkspacePath(t *testing.T) {
	for in, want := range map[string]string{
		"notes/x.md": "notes/x.md", "./notes/./x.md": "notes/x.md", "/workspace/a": "a", "a/": "a", ".": "", "/workspace/": "", "Übersicht.md": "Übersicht.md",
	} {
		got, err := workspacePath(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
	for in, want := range map[string]string{
		"/skills/x/SKILL.md": "/skills is read-only", "/skills": "/skills is read-only", "/etc/passwd": "Only paths under /workspace", "/workspacex/a": "Only paths under",
		"../x": `".."`, "a/../../x": `".."`, "a//b": "empty", "": "required", "a\nb": "control characters", strings.Repeat("a", 256): "at most 255 bytes",
		`a\b`: "Invalid path", strings.Repeat("a/", 600): "Invalid path", strings.Repeat("a/", 1<<20): "Invalid path", "/": "Only paths under",
	} {
		_, err := workspacePath(in)
		require.Contains(t, visibleMsgOf(t, err), want, in)
	}
}

// Oracle: the stored step and the arguments on the wire carry the path (or
// the parsed command) and never the content, also of a malformed call.
func TestWorkspaceCallsShowNoContent(t *testing.T) {
	long := strings.Repeat("ü", 150)
	cases := []struct {
		tool, args, query, wire string
	}{
		{writeToolName, `{"file_path":" notes/a.md ","content":"Geheim"}`, "notes/a.md", `{"file_path":"notes/a.md"}`},
		{writeToolName, `{"path":"a.md","query":"Geheim","content":"Geheim"}`, "", `{}`},
		{editToolName, `{"file_path":"a.md","old_string":"Geheim","new_string":"Geheim 2"}`, "a.md", `{"file_path":"a.md"}`},
		{editToolName, `{"file_path":"` + long + `","old_string":"Geheim"}`, strings.Repeat("ü", 100) + "…", `{"file_path":"` + strings.Repeat("ü", 100) + `…"}`},
		{bashToolName, `{"command":"mkdir -p notes/x","description":"Geheim"}`, "mkdir -p notes/x", `{"command":"mkdir -p notes/x"}`},
		{bashToolName, `{"command":"cat > a <<EOF\nGeheim\nEOF"}`, "", `{}`},
		{bashToolName, `{"command":7}`, "", `{}`},
	}
	for _, tc := range cases {
		var b answerStepBuilder
		b.add("part", []byte(`{"functionCall":{"id":"c1","name":"`+tc.tool+`","args":`+tc.args+`}}`))
		require.Equal(t, []TrajectoryEvent{{Stage: "decision", Decision: "agent_tool_call", Reason: tc.tool, Query: tc.query, ToolCallID: "c1"}}, b.steps, tc.args)

		trim := newWorkspaceFilter()
		trim(events.NewToolCallStartEvent("c1", tc.tool))
		ev := trim(events.NewToolCallArgsEvent("c1", tc.args)).(*events.ToolCallArgsEvent)
		require.JSONEq(t, tc.wire, ev.Delta)

		var args map[string]any
		require.NoError(t, json.Unmarshal([]byte(tc.args), &args))
		use, ok := protocolToolUse(&genai.FunctionCall{ID: "c1", Name: tc.tool, Args: args})
		require.True(t, ok)
		require.JSONEq(t, tc.wire, use.Details["arguments"].(string))
	}
	// Another tool's arguments go out as they are.
	trim := newWorkspaceFilter()
	trim(events.NewToolCallStartEvent("c2", "web_search"))
	require.Equal(t, `{"query":"x"}`, trim(events.NewToolCallArgsEvent("c2", `{"query":"x"}`)).(*events.ToolCallArgsEvent).Delta)
	for _, name := range []string{readToolName, grepToolName} {
		trim(events.NewToolCallStartEvent(name, name))
		require.JSONEq(t, `{}`, trim(events.NewToolCallResultEvent("m", name, `{"result":"Geheim"}`)).(*events.ToolCallResultEvent).Content)
		require.JSONEq(t, `{"error":"x"}`, trim(events.NewToolCallResultEvent("m", name, `{"error":"x"}`)).(*events.ToolCallResultEvent).Content)
		e, _ := protocolToolResult(&genai.FunctionResponse{ID: "r", Name: name, Response: map[string]any{"result": "Geheim"}})
		require.NotContains(t, e.Details, "preview")
		require.Equal(t, true, e.Details["redacted"])
		e, _ = protocolToolResult(&genai.FunctionResponse{ID: "r", Name: name, Response: map[string]any{"error": notFoundMsg}})
		require.Equal(t, notFoundMsg, e.Details["preview"])
	}
}

// Oracle: the decision that the workspace tools are internal (allow), that
// every chat has them without a plugin, and that a sub-agent gets Write,
// Edit and Bash only when it lists them. The prompt names the tools offered
// and nothing that changes between turns.
func TestWorkspaceToolset(t *testing.T) {
	h := &AgentChatHandler{d: AgentChatDeps{Store: &PGStore{}}}
	def := AgentDefinitions()[0]
	for _, name := range []string{writeToolName, editToolName, bashToolName} {
		require.Equal(t, ToolAllow, def.ToolLevel(name))
		row, _ := catalogTool(name)
		s := h.toolStatus(t.Context(), def, row)
		require.True(t, s.Available)
		require.Empty(t, s.Condition)
	}
	names := func(levels map[string]ToolLevel) (out []string, prompt string) {
		d := def
		d.ToolLevels = levels
		props := agentChatProps{agent: &d, fileInstruction: "\nAttached files"}
		tools, err := h.addPluginTools(t.Context(), &props, nil, nil)
		require.NoError(t, err)
		for _, tl := range tools {
			out = append(out, tl.Name())
			require.Equal(t, d.ToolLevel(tl.Name()).approval(), adkbridge.ApprovalOf(tl))
		}
		return out, props.fileInstruction
	}
	got, prompt := names(nil)
	require.Equal(t, []string{readToolName, globToolName, grepToolName, writeToolName, editToolName, bashToolName}, got)
	require.True(t, strings.HasPrefix(prompt, progressInstruction+"\nYour working directory is /workspace (Read, Glob, Grep, Write, Edit, Bash)"), prompt)
	require.True(t, strings.HasSuffix(prompt, "\nAttached files"), "the stable text comes first")
	got, prompt = names(map[string]ToolLevel{writeToolName: ToolBlock, bashToolName: ToolAsk, "load_skill": ToolBlock})
	require.Equal(t, []string{editToolName, bashToolName}, got)
	require.Contains(t, prompt, "(Edit, Bash)")
}

// Oracle: the quota rules, at and just past each limit.
func TestWorkspaceQuota(t *testing.T) {
	full := workspaceUsage{entries: workspaceMaxEntries, chatBytes: workspaceMaxChatBytes, userBytes: workspaceMaxUserBytes}
	require.NoError(t, full.exceeds(workspaceUsage{}))
	over := full
	over.entries++
	require.Equal(t, errWorkspaceEntries, over.exceeds(full))
	require.NoError(t, over.exceeds(over), "a change that adds nothing passes")
	over = full
	over.chatBytes++
	require.Equal(t, errWorkspaceChatQuota, over.exceeds(full))
	over = full
	over.userBytes++
	require.Equal(t, errWorkspaceUserQuota, over.exceeds(full))
}
