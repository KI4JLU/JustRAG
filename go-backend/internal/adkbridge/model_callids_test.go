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
	parts := assembleContent("", "", calls).Parts
	if a, b := parts[0].FunctionCall.ID, parts[1].FunctionCall.ID; a != "same" || b == "" || a == b {
		t.Fatalf("ids %q and %q", a, b)
	}
}
