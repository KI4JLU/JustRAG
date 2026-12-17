package chat

import (
	"context"
	"errors"
	"testing"
)

// Oracle: developer ruling 14.12.2026 — a role that requires reasoning
// thinks at "medium" when the turn has reasoning off; a level the turn asked
// for stays; a failed read keeps the turn's own level (reasoning off).
func TestTurnReasoningLevel(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		body     sendMessageRequest
		required bool
		err      error
		want     string
	}{
		{"off, role does not require", sendMessageRequest{}, false, nil, ""},
		{"off, role requires", sendMessageRequest{}, true, nil, "medium"},
		{"on without level, role requires", sendMessageRequest{ReasoningEnabled: true}, true, nil, "medium"},
		{"on high, role requires", sendMessageRequest{ReasoningEnabled: true, ReasoningLevel: "high"}, true, nil, "high"},
		{"on low, role does not require", sendMessageRequest{ReasoningEnabled: true, ReasoningLevel: "low"}, false, nil, "low"},
		{"off, read fails", sendMessageRequest{}, true, errors.New("db down"), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMockStore()
			m.requiresReasoning, m.reasoningErr = c.required, c.err
			h := &Handler{store: m}
			if got := h.turnReasoningLevel(ctx, c.body, "kb-1", "chat-1"); got != c.want {
				t.Errorf("turnReasoningLevel = %q, want %q", got, c.want)
			}
		})
	}
}
