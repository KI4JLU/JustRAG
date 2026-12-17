package chat

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/sandbox"
)

func TestPluginActivationComparesEffectivePermissions(t *testing.T) {
	old := agentplugin.Snapshot{Connectors: map[string]agentplugin.Connector{"docs": {Type: "http", URL: "https://a"}}, Agents: []agentplugin.Agent{{Name: "helper"}}}
	next := old
	// Omitted tools grant reading the plugin's own skills; order and repeats do not matter.
	next.Agents = []agentplugin.Agent{{Name: "helper", Tools: []string{"Grep", "load_skill", "Read", "Glob", "load_skill"}}}
	require.False(t, changedPermissions(old, next))
	for _, agents := range [][]agentplugin.Agent{nil, {{Name: "other"}}, {{Name: "helper", Tools: []string{}}}, {{Name: "helper", Tools: []string{"load_skill"}}},
		{{Name: "helper", Tools: []string{"load_skill", "Read", "Glob", "Grep", "kb_search"}}}} {
		next.Agents = agents
		require.True(t, changedPermissions(old, next))
	}
	next = old
	for _, connectors := range []map[string]agentplugin.Connector{nil, {"docs": {Type: "http", URL: "https://b"}}, {"other": old.Connectors["docs"]}} {
		next.Connectors = connectors
		require.True(t, changedPermissions(old, next))
	}
}

func TestScriptGrantBindsInvocationInputs(t *testing.T) {
	card := scriptApproval{PluginID: "1", Commit: "first", SkillScript: sandbox.SkillScript{Skill: "s", Path: "x.py", Args: []string{"a", "b"}, Stdin: "first"}}
	key := card.grantKey()
	for _, change := range []func(*scriptApproval){func(c *scriptApproval) { c.PluginID = "2" }, func(c *scriptApproval) { c.Commit = "next" }, func(c *scriptApproval) { c.Skill = "t" }, func(c *scriptApproval) { c.Path = "y.py" }, func(c *scriptApproval) { c.Args = []string{"a b"} }, func(c *scriptApproval) { c.Stdin = "second" }} {
		next := card
		change(&next)
		require.NotEqual(t, key, next.grantKey())
	}
}
