package agentplugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Everything that ships must load, and the deep-research skill must keep the
// contract its steps depend on: the tools it names, the paths it hands to
// its sub-agents and the files they are told to read.
func TestPlatform(t *testing.T) {
	plugins, err := Platform()
	require.NoError(t, err)
	byKey := map[string]PlatformPlugin{}
	for _, p := range plugins {
		require.Regexp(t, `^[a-f0-9]{64}$`, p.Commit)
		require.NotEmpty(t, p.Snapshot.Manifest.Name, p.Key)
		require.NotEmpty(t, p.Snapshot.Manifest.Description, p.Key)
		byKey[p.Key] = p
	}
	skills := byKey["deep-research"].Snapshot.Skills
	require.Len(t, skills, 1)
	s := skills[0]
	require.Equal(t, "deep-research", s.Name)
	for _, want := range []string{"AskUserQuestion", "TodoWrite", "SendUserFile", `subagent_type="general-purpose"`, "run_in_background=false",
		"research_notes/{research title}/{topic}.md", "reports/{research title}.md"} {
		require.Contains(t, s.Body, want)
	}
	require.Len(t, s.Files, 2)
	for name := range s.Files {
		require.Contains(t, s.Body, "{path_to_skill}/"+name)
	}
	for _, heading := range []string{"### Takeaway", "### Cited Findings", "### Inferences", "### Gaps"} {
		require.Equal(t, 1, strings.Count(s.Files["references/researcher.md"], heading))
	}
}
