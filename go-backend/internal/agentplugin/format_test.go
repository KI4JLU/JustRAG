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
	for _, files := range []map[string]string{{"AGENTS.md": strings.Repeat("x", MaxFile+1)}, {"agents/study.md": strings.Replace(exampleSkill, "---\nInstructions", "Name: other\n---\nInstructions", 1)}, {"skills/study/../file": ""}, {"skills/other/SKILL.md": exampleSkill}} {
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

func TestParseDescriptionLimit(t *testing.T) {
	skill := func(desc string) map[string]string {
		return map[string]string{"skills/study/SKILL.md": "---\nname: study\ndescription: " + desc + "\n---\nInstructions.\n"}
	}
	// A 570-rune description, as Claude's deep-research skill has, loads.
	if _, err := Parse(skill(strings.Repeat("ä", 570))); err != nil {
		t.Fatalf("570 runes: %v", err)
	}
	if _, err := Parse(skill(strings.Repeat("ä", MaxDescription))); err != nil {
		t.Fatalf("%d runes: %v", MaxDescription, err)
	}
	if _, err := Parse(skill(strings.Repeat("ä", MaxDescription+1))); err == nil {
		t.Fatalf("%d runes: want an error", MaxDescription+1)
	}
}

// A plugin agent may list the file tools by their Claude names; an unknown
// name (or another spelling) keeps the plugin invalid.
func TestAgentFileToolNames(t *testing.T) {
	agent := func(tools string) map[string]string {
		return map[string]string{"agents/a.md": "---\nname: a\ndescription: A.\ntools: " + tools + "\n---\nDo it."}
	}
	s, err := Parse(agent("[Read, Glob, Grep, Write, Edit, Bash, load_skill]"))
	require.NoError(t, err)
	require.Equal(t, []string{"Read", "Glob", "Grep", "Write", "Edit", "Bash", "load_skill"}, s.Agents[0].Tools)
	for _, bad := range []string{"[read]", "[write]", "[BashOutput]"} {
		_, err := Parse(agent(bad))
		require.Error(t, err, bad)
	}
}

// Claude's Agent Skills and subagent frontmatter loads unchanged: keys Atlas
// does not use are ignored, a repeated key is still refused.
func TestFrontmatterIgnoresClaudeKeys(t *testing.T) {
	skill := "---\nname: study\ndescription: >-\n  Help with\n  studying.\nlicense: Apache-2.0\nallowed-tools: Read, Grep\nmetadata:\n  author: A\n  tags: [x, y]\ncompatibility: claude-code\nversion: 1.2.0\n---\nInstructions.\n"
	agent := "---\nname: helper\ndescription: Helps.\nmodel: sonnet\ncolor: blue\ntools: Read, Grep,  Glob\n---\nDo it.\n"
	s, err := Parse(map[string]string{"skills/study/SKILL.md": skill, "agents/helper.md": agent})
	require.NoError(t, err)
	require.Equal(t, "Help with studying.", s.Skills[0].Description)
	require.Equal(t, []string{"Read", "Grep", "Glob"}, s.Agents[0].Tools)

	tools := func(line string) ([]string, error) {
		s, err := Parse(map[string]string{"agents/a.md": "---\nname: a\ndescription: A.\n" + line + "---\nDo it."})
		if err != nil {
			return nil, err
		}
		return s.Agents[0].Tools, nil
	}
	for line, want := range map[string][]string{"": nil, "tools:\n": nil, "tools: []\n": {}, "tools: \"\"\n": {}, "tools: Read\n": {"Read"}, "tools:\n  - Grep\n": {"Grep"}, "\"tools\": [Read]\n": {"Read"}} {
		got, err := tools(line)
		require.NoError(t, err, line)
		require.Equal(t, want, got, line)
	}
	for _, line := range []string{"tools: Read, NotebookEdit\n", "tools: {a: b}\n", "name: b\n", "Description: B.\n", "Tools: []\n", "Max_Steps: 1\n", "<<: {tools: []}\n", "metadata: {key: &k Tools}\n*k: []\n", "? [tools]\n: []\n", "!!binary VG9vbHM=: []\n", "!!str Tools: []\n"} {
		_, err := tools(line)
		require.Error(t, err, line)
	}
	for _, bad := range []string{"---\n- a\n---\nDo it.", "---\nname: study\ndescription: d\nlicense: MIT\nLicense: MIT\n---\nDo it."} {
		_, err := Parse(map[string]string{"skills/study/SKILL.md": bad})
		require.Error(t, err, bad)
	}
}
