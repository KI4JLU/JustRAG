package adkbridge

import (
	"testing"

	"github.com/justrag/go-backend/internal/ai"
)

// Oracle: two calls of one response never share an id, as results are paired
// and redacted by it.
func TestDuplicateToolCallIDsAreReplaced(t *testing.T) {
	calls := make([]ai.ToolCall, 2)
	calls[0].ID, calls[1].ID = "same", "same"
	calls[0].Function.Name, calls[1].Function.Name = "Read", "Write"
	parts := assembleContent("", "", calls, &callIDs{}).Parts
	if a, b := parts[0].FunctionCall.ID, parts[1].FunctionCall.ID; a != "same" || b == "" || a == b {
		t.Fatalf("ids %q and %q", a, b)
	}
}

// Oracle: a call gets an id of its own when an earlier step used its id.
func TestToolCallIDOfAnEarlierStepIsReplaced(t *testing.T) {
	calls := make([]ai.ToolCall, 1)
	calls[0].ID = "same"
	history := []ai.ChatMessage{{Role: "assistant", ToolCalls: calls}, {Role: "tool", ToolCallID: "same"}}
	ids := &callIDs{}
	ids.see(history)
	// A compaction can take the earlier step out of the prompt.
	ids.see(nil)
	if id := assembleContent("", "", calls, ids).Parts[0].FunctionCall.ID; id == "" || id == "same" {
		t.Fatalf("id %q", id)
	}
}

// Oracle: an id that names saved work is not given to a new call.
func TestReservedToolCallIDIsReplaced(t *testing.T) {
	m := &Model{callIDs: &callIDs{}}
	m.ReserveCallIDs("saved")
	calls := make([]ai.ToolCall, 1)
	calls[0].ID = "saved"
	if id := assembleContent("", "", calls, m.callIDs).Parts[0].FunctionCall.ID; id == "" || id == "saved" {
		t.Fatalf("id %q", id)
	}
}
