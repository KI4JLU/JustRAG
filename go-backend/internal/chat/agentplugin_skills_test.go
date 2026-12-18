package chat

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agentplugin"
)

// Oracle: the contract's naming — a unique name stands alone, a name two
// plugins define takes its plugin's UUID — and the shape a /command may have.
func TestSkillCommands(t *testing.T) {
	plugin := func(id string, names ...string) livePlugin {
		p := livePlugin{ID: id}
		for _, n := range names {
			p.Content.Skills = append(p.Content.Skills, agentplugin.Skill{Name: n})
		}
		return p
	}
	a, b := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	command := skillCommands([]livePlugin{plugin(a, "pdf", "notes"), plugin(b, "notes")})
	require.Equal(t, "pdf", command(a, "pdf"))
	require.Equal(t, a+"/notes", command(a, "notes"))
	require.Equal(t, b+"/notes", command(b, "notes"))

	for text, want := range map[string]bool{
		"deep-research": true, "x": true, a + "/notes": true,
		"": false, "Notes": false, "etc/hosts": false, "2026-12-18": false, "a/notes": false,
		"abcdefghijklmnopqrstuvwxyz0123456": false, // 33 characters
	} {
		require.Equal(t, want, skillCommandPattern.MatchString(text), text)
	}
}

// Oracle: the contract — a /command naming no available skill is answered,
// also while no plugin is live at all (no pluginTurn); anything not shaped
// like a skill name adds nothing.
func TestUnavailableSkillNote(t *testing.T) {
	require.Contains(t, unavailableSkillNote("pdf"), "starts with /pdf, but no skill of that name is available")
	require.Empty(t, unavailableSkillNote("etc/hosts"))
	require.Empty(t, unavailableSkillNote(""))

	def := AgentDefinitions()[0]
	props := agentChatProps{agent: &def, steps: &agentSteps{}, skillNote: unavailableSkillNote("pdf")}
	_, err := (&AgentChatHandler{}).addPluginTools(context.Background(), &props, adkbridge.NewModel(&agentFakeClient{}, "model"), nil)
	require.NoError(t, err)
	require.Contains(t, props.fileInstruction, "starts with /pdf")
}
