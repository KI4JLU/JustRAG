package chat

import (
	"testing"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"
)

func TestClaimedToolDecisions(t *testing.T) {
	entries := []types.ResumeEntry{
		{InterruptID: "once"},
		{InterruptID: "grant", Payload: map[string]any{"scope": "chat"}},
		{InterruptID: "cancelled", Payload: map[string]any{"approved": true}},
		{InterruptID: "suggestion"},
	}
	msg := &genai.Content{}
	for i, entry := range entries {
		name := toolconfirmation.FunctionCallName
		if i == 3 {
			name = "other"
		}
		msg.Parts = append(msg.Parts, &genai.Part{FunctionResponse: &genai.FunctionResponse{
			Name: name, ID: entry.InterruptID, Response: map[string]any{"confirmed": i != 2},
		}})
	}
	require.Equal(t, map[string]string{"once": "once", "grant": "chat", "cancelled": "denied"}, claimedToolDecisions(entries, msg))
}
