package chat

import (
	"context"
	"testing"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"google.golang.org/genai"

	"google.golang.org/adk/v2/model"

	"github.com/justrag/go-backend/internal/adkbridge"
)

// Oracle: file calls never use up the answer's tool cap, stay offered once it
// is spent, and end at their own cap.
func TestFileToolsHaveTheirOwnCap(t *testing.T) {
	b := &toolCallBudget{max: 1}
	call := func(name string) bool {
		out, err := b.beforeTool(nil, namedTool(name, adkbridge.ApprovalNever), nil)
		if err != nil {
			t.Fatal(err)
		}
		return out == nil
	}
	offered := func() []string {
		req := &model.LLMRequest{Config: &genai.GenerateContentConfig{Tools: []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{{Name: "web_search"}, {Name: writeToolName}}}}}}
		if _, err := b.beforeModel(nil, req); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tl := range req.Config.Tools {
			for _, d := range tl.FunctionDeclarations {
				names = append(names, d.Name)
			}
		}
		return names
	}
	for range maxFileToolCalls - 1 {
		if !call(writeToolName) {
			t.Fatal("a file call was refused below its cap")
		}
	}
	if !call("web_search") || call("web_search") {
		t.Fatal("the other tools' cap must be 1, whatever files were written")
	}
	if got := offered(); len(got) != 1 || got[0] != writeToolName {
		t.Fatalf("offered %v, want only %s", got, writeToolName)
	}
	if !call(readToolName) || call(bashToolName) {
		t.Fatalf("file calls must end after %d", maxFileToolCalls)
	}
	if got := offered(); len(got) != 0 {
		t.Fatalf("offered %v after both caps", got)
	}
}

// Oracle: file calls are capped where the other calls are not (a plugin's
// sub-agent has no cap of its own).
func TestFileCapWithoutOtherCap(t *testing.T) {
	b := &toolCallBudget{files: maxFileToolCalls}
	if out, _ := b.beforeTool(nil, namedTool(writeToolName, adkbridge.ApprovalNever), nil); out == nil {
		t.Fatal("file call past its cap ran")
	}
	if out, _ := b.beforeTool(nil, namedTool("web_search", adkbridge.ApprovalNever), nil); out != nil {
		t.Fatalf("uncapped call refused: %v", out)
	}
}

// Oracle: a first lookup that fails (a sub-agent out of time) does not keep
// the answer from reading the chat's URLs later.
func TestFailedURLSeedIsRetried(t *testing.T) {
	def, _ := LookupAgent("atlas")
	w := (&AgentChatHandler{}).newWebTurn(&def, agentChatProps{})
	calls := 0
	w.seed = func(context.Context) ([]string, error) {
		if calls++; calls == 1 {
			return nil, context.DeadlineExceeded
		}
		return []string{"https://chat.example/a"}, nil
	}
	if _, err := w.mayFetch(t.Context(), "https://chat.example/a"); err == nil {
		t.Fatal("the failed lookup must be an error")
	}
	if ok, err := w.mayFetch(t.Context(), "https://chat.example/a"); err != nil || !ok {
		t.Fatalf("second lookup: %v, %v", ok, err)
	}
}

// Oracle: the result of a read never shows its content, also when its call id
// is used again before the result.
func TestWorkspaceFilterKeepsReadRedacted(t *testing.T) {
	trim := newWorkspaceFilter()
	trim(events.NewToolCallStartEvent("id", readToolName))
	trim(events.NewToolCallStartEvent("id", writeToolName))
	args := trim(events.NewToolCallArgsEvent("id", `{"file_path":"a","content":"secret"}`)).(*events.ToolCallArgsEvent)
	if args.Delta != `{"file_path":"a"}` {
		t.Fatalf("arguments %q", args.Delta)
	}
	got := trim(events.NewToolCallResultEvent("m", "id", `{"result":"secret"}`)).(*events.ToolCallResultEvent)
	if got.Content != "{}" {
		t.Fatalf("content %q", got.Content)
	}
}
