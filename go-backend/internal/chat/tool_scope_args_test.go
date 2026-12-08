package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/justrag/go-backend/internal/mcp"
)

// A tool must read the KB of the turn, whatever keys the model sent.
func TestToolDispatch_ModelCannotPickTheKB(t *testing.T) {
	t.Parallel()
	var gotKB string
	reg := mcp.NewRegistry()
	reg.RegisterBuiltin(mcp.Tool{Name: "probe", Handler: mcp.ToolHandlerFunc(
		func(_ context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
			var a struct {
				KbID string `json:"kb_id"`
			}
			err := json.Unmarshal(raw, &a)
			gotKB = a.KbID
			return mcp.ToolResult{Text: "ok"}, err
		})})
	d := &MCPDispatcher{Registry: reg}
	ctx := context.Background()

	if _, err := d.Dispatch(ctx, "kb-1", "probe", injectInjectedIDs("{\"Kb_id\":\"kb-2\"}", "kb-1", "", false)); err != nil {
		t.Fatal(err)
	}
	if gotKB != "kb-1" {
		t.Errorf("answer tools: handler read kb %q", gotKB)
	}
	if _, err := d.RunTool(ctx, "kb-1", "probe", map[string]any{"Kb_id": "kb-2"}, ""); err != nil {
		t.Fatal(err)
	}
	if gotKB != "kb-1" {
		t.Errorf("planner: handler read kb %q", gotKB)
	}
}

// "null" is valid JSON and decodes a map to nil.
func TestInjectInjectedIDs_NullArguments(t *testing.T) {
	t.Parallel()
	if got := string(injectInjectedIDs("null", "kb-1", "", false)); got != `{"kb_id":"kb-1"}` {
		t.Errorf("got %s", got)
	}
}
