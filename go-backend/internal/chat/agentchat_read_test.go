package chat

import (
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/stretchr/testify/require"
)

func TestOwnerAgentSendPolicy(t *testing.T) {
	limit := 2
	for _, tc := range []struct {
		availability, role string
		steps              int64
		paused             bool
		reason             string
	}{
		{"off", "user", 0, false, "agent_unavailable"},
		{"off", "admin", 2, true, "agent_unavailable"},
		{"admins", "user", 0, false, "agent_unavailable"},
		{"admins", "admin", 0, false, ""},
		{"admins", "superadmin", 2, false, "step_limit_reached"},
		{"all", "user", 1, false, ""},
		{"all", "user", 0, true, "step_limit_reached"},
	} {
		def := AgentDefinition{Name: "Display name", Availability: tc.availability, MaxSteps: &limit}
		row := ChatRow{agentSteps: tc.steps, agentPaused: tc.paused}
		row.setAgentAccess(def, &auth.Claims{Role: tc.role})
		require.Equal(t, &AgentChatAccess{AgentName: def.Name, CanSend: tc.reason == "", SendDisabledReason: tc.reason}, row.AgentChatAccess)
	}
}
