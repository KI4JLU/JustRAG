package mcp

import (
	"encoding/json"
	"testing"
)

// TestSetScopeArgs_LookalikeKeysNeverWin decodes the way a tool handler does.
// encoding/json folds case (Unicode simple folding) when it matches a key to
// a field and the last match wins, so any folded key could beat the trusted one.
func TestSetScopeArgs_LookalikeKeysNeverWin(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"kb_id", "Kb_id", "KB_ID", "Kb_id", "chat_id", "CHAT_ID"} {
		for _, scope := range []struct{ kb, chat string }{{"kb-1", "chat-1"}, {"", ""}} {
			args := SetScopeArgs(map[string]any{key: "other", "query": "q"}, scope.kb, scope.chat)
			raw, err := json.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				KbID   string `json:"kb_id"`
				ChatID string `json:"chat_id"`
				Query  string `json:"query"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.KbID != scope.kb || got.ChatID != scope.chat || got.Query != "q" {
				t.Errorf("key %+q, scope %+v: handler reads %+v", key, scope, got)
			}
		}
	}
}

func TestSetScopeArgs_NilMap(t *testing.T) {
	t.Parallel()
	if got := SetScopeArgs(nil, "kb-1", ""); len(got) != 1 || got["kb_id"] != "kb-1" {
		t.Errorf("got %v", got)
	}
}
