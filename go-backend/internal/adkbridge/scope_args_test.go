package adkbridge

import (
	"encoding/json"
	"testing"
)

func TestInjectScopeIDs_ModelCannotPickTheKB(t *testing.T) {
	t.Parallel()
	args := map[string]any{"Kb_id": "kb-2"}
	injectScopeIDs(args, Scope{KBID: "kb-1"})
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		KbID string `json:"kb_id"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.KbID != "kb-1" {
		t.Errorf("handler reads kb %q", got.KbID)
	}
}
