package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeAgentSettings(t *testing.T) {
	for _, tc := range []struct {
		field string
		value any
		valid bool
	}{
		{"name", strings.Repeat("ü", 100), true}, {"name", strings.Repeat("ü", 101), false}, {"name", " \t ", false}, {"name", "a\x00b", false},
		{"description", strings.Repeat("界", 1000), true}, {"description", strings.Repeat("界", 1001), false}, {"description", "", true}, {"description", nil, false},
		{"max_steps", nil, true}, {"max_steps", 1, true}, {"max_steps", 1000, true}, {"max_steps", 0, false}, {"max_steps", 1001, false}, {"max_steps", 0.5, false},
		{"availability", "all", true}, {"availability", "admins", true}, {"availability", "off", true}, {"availability", "owner", false}, {"model", "x", false},
	} {
		input := map[string]any{"name": " Atlas ", "description": " test ", "max_steps": nil, "availability": "admins"}
		input[tc.field] = tc.value
		body, err := json.Marshal(input)
		require.NoError(t, err)
		_, err = decodeAgentSettings(strings.NewReader(string(body)), AgentDefinitions()[0])
		require.Equal(t, tc.valid, err == nil, "%s %v", tc.field, tc.value)
	}
	for _, body := range []string{`{"name":"Atlas","description":"","availability":"all"}`, `{"name":"Atlas","description":"","max_steps":null,"availability":"all"}{}`} {
		_, err := decodeAgentSettings(strings.NewReader(body), AgentDefinitions()[0])
		require.Error(t, err)
	}
}

func TestWithInheritedFileLevels(t *testing.T) {
	// A save that sends every level keeps the file tools following load_skill.
	in := map[string]ToolLevel{"load_skill": ToolAllow, readToolName: ToolAllow, globToolName: ToolAllow, grepToolName: ToolAsk, "web_search": ToolAllow}
	got := withInheritedFileLevels(in)
	require.Equal(t, map[string]ToolLevel{"load_skill": ToolAllow, grepToolName: ToolAsk, "web_search": ToolAllow}, got)
	def := AgentDefinition{Tools: []string{"load_skill", readToolName, globToolName, grepToolName}, ToolLevels: got}
	def.ToolLevels["load_skill"] = ToolBlock
	require.Equal(t, ToolBlock, def.ToolLevel(readToolName), "a later load_skill block still reaches Read")
	require.Equal(t, ToolAsk, def.ToolLevel(grepToolName), "an own level stays")
	// Without load_skill in the body, a level equal to the catalog default is left out.
	require.Equal(t, map[string]ToolLevel{}, withInheritedFileLevels(map[string]ToolLevel{readToolName: ToolAllow}))
}
