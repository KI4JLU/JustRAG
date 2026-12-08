package agentplugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const exampleSkill = "---\nname: study\ndescription: Help with studying\n---\nInstructions.\n"

func TestParsePlugin(t *testing.T) {
	files := map[string]string{"agents/study.md": exampleSkill, "skills/study/SKILL.md": exampleSkill, "skills/study/scripts/read.py": "print(42)", ".mcp.json": `{"mcpServers":{"wiki":{"type":"http","url":"https://wiki.example/mcp"}}}`}
	s, err := Parse(files)
	require.NoError(t, err)
	require.Len(t, s.Agents, 1)
	require.Equal(t, "print(42)", s.Skills[0].Files["scripts/read.py"])
	require.Equal(t, "https://wiki.example/mcp", s.Connectors["wiki"].URL)
	for _, src := range []string{`{"mcpServers":{"x":{"command":"node","type":"stdio"}}}`, `{"mcpServers":{"x":{"type":"http","url":"https://a/b","headers":{"Authorization":"x"}}}}`, `{"mcpServers":{"x":{"type":"http","url":"https://user:pass@a/b"}}}`} {
		files[".mcp.json"] = src
		_, err := Parse(files)
		require.Error(t, err)
	}
	for _, files := range []map[string]string{{"AGENTS.md": strings.Repeat("x", MaxFile+1)}, {"agents/study.md": strings.Replace(exampleSkill, "---\nInstructions", "unknown: x\n---\nInstructions", 1)}, {"skills/study/../file": ""}, {"skills/other/SKILL.md": exampleSkill}} {
		_, err := Parse(files)
		require.Error(t, err)
	}
}
func TestSourceBoundary(t *testing.T) {
	entries, err := ParseSources(`["https://git.example/group/"]`)
	require.NoError(t, err)
	require.True(t, Allowed(entries, "https://git.example/group/repo"))
	for _, src := range []string{"https://git.example/group2/repo", "https://git.example/group/%2e%2e/repo", "https://git.example/group/../repo", "https://git.example@elsewhere/group/repo", "file:///group/repo", "https://git.example/group/repo?q=1"} {
		require.False(t, Allowed(entries, src))
	}
}

func TestManifestIgnoresClaudeCodeFields(t *testing.T) {
	files := map[string]string{"skills/study/SKILL.md": exampleSkill,
		".claude-plugin/plugin.json": `{"name":"study","description":"d","version":"7.0.2","author":{"name":"A","email":"a@example.org"},"license":"MIT","keywords":["skills","tdd"]}`}
	s, err := Parse(files)
	require.NoError(t, err)
	require.Equal(t, Manifest{Name: "study", Description: "d", Version: "7.0.2"}, s.Manifest)
	for _, src := range []string{`{"name":"a","Name":"b"}`, `{"name":"a"} {}`, `{"name":7}`, `{"description":"no name"}`, `["name"]`} {
		files[".claude-plugin/plugin.json"] = src
		_, err := Parse(files)
		require.Error(t, err, src)
	}
}
