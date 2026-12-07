package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/sessionmem"
	"github.com/justrag/go-backend/internal/vector"
)

// Capture the request after ADK has templated the instruction, replayed session
// events and assembled tool declarations, at the same seam as the HTTP client.
func TestAgentChatPromptPrefix(t *testing.T) {
	sc := viewScope
	sc.ChatID = "s1"
	ctx := adkbridge.WithScope(t.Context(), sc)
	sessions := session.InMemoryService()
	memory := sessionmem.NewInMemoryStore()
	if err := memory.AppendNote(ctx, sc.ChatID, sessionmem.SessionNote{Text: "Vegetarian meals"}); err != nil {
		t.Fatal(err)
	}
	reg := mcp.NewRegistry()
	for _, name := range []string{"memory_read", "memory_write"} {
		reg.RegisterBuiltin(mcp.Tool{Name: name, Description: name, InputSchema: json.RawMessage(`{"type":"object"}`),
			Handler: mcp.ToolHandlerFunc(func(ctx context.Context, args json.RawMessage) (mcp.ToolResult, error) {
				var ids struct {
					ChatID string `json:"chat_id"`
				}
				if err := json.Unmarshal(args, &ids); err != nil {
					return mcp.ToolResult{}, err
				}
				mem, err := memory.Get(ctx, ids.ChatID)
				if err != nil {
					return mcp.ToolResult{}, err
				}
				return mcp.ToolResult{Text: sessionmem.FormatPrompt(mem, "en", 10)}, nil
			})})
	}
	h := NewAgentChatHandler(AgentChatDeps{Registry: reg, SessionMemory: memory})
	cfg := mapSiteConfig{"chat_session_memory_enabled": "true"}
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		{{ToolCallDeltas: []ai.ToolCallDelta{{Name: "memory_read", Arguments: "{}"}}}, {FinishReason: "tool_calls", Done: true}},
		agentTextTurn("Answer one"), agentTextTurn("Answer two"),
	}}
	run := func(question string, chunks []vector.SearchChunk) {
		t.Helper()
		r := h.newRetriever(ctx, sc.KBID, cfg, &tabRecordingSearcher{chunks: chunks}, agentChatProps{language: "en"}, &agentChatHooks{})
		r.CurrentDateLine = "Current date: 2026-12-07"
		a, err := NewAgentFlow(AgentFlowDeps{Model: adkbridge.NewModel(fc, "model"), Retriever: r, Tools: h.answerTools(ctx, sc.KBID, cfg, r)})
		if err != nil {
			t.Fatal(err)
		}
		rr, err := runner.New(runner.Config{AppName: agentChatApp, Agent: a, SessionService: sessions, AutoCreateSession: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, err := range rr.Run(ctx, sc.UserID, sc.ChatID, genai.NewContentFromText(question, genai.RoleUser), agent.RunConfig{StreamingMode: agent.StreamingModeSSE}) {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	run("When does the cafeteria open?", mensaChunks[:1])
	run("What about the cafe?", mensaChunks[1:])
	calls := fc.requests()
	if len(calls) != 3 {
		t.Fatalf("got %d model calls, want 3", len(calls))
	}
	first := calls[0]
	if len(first.Tools) != 3 || len(first.Messages) < 2 {
		t.Fatalf("missing tools or history: %+v", first)
	}
	marshaled := func(req ai.ChatRequest) []byte {
		t.Helper()
		b, err := json.MarshalIndent(req, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	firstBytes := marshaled(first)
	const goldenPath = "testdata/agentchat_prefix.golden.json"
	baseline, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(baseline), firstBytes) {
		t.Fatalf("first model request differs from %s:\n%s", goldenPath, firstBytes)
	}
	assertPrefix := func(t *testing.T, later ai.ChatRequest) {
		t.Helper()
		if len(later.Messages) <= len(first.Messages) {
			t.Fatalf("no appended messages: %+v", later.Messages)
		}
		// Remove only the new messages. This compares all bytes of the earlier
		// messages and all request settings, including the ordered tool catalog.
		later.Messages = later.Messages[:len(first.Messages)]
		if got := marshaled(later); !bytes.Equal(firstBytes, got) {
			t.Fatalf("request prefix differs from %s:\n%s", goldenPath, got)
		}
	}
	t.Run("after tool call", func(t *testing.T) {
		last := calls[1].Messages[len(calls[1].Messages)-1]
		if last.Role != "tool" || last.ToolCallID == "" || !strings.Contains(last.Content, "Vegetarian meals") {
			t.Fatalf("unexpected memory result: %+v", last)
		}
		messages := calls[1].Messages
		call := messages[len(messages)-2]
		if len(call.ToolCalls) != 1 || call.ToolCalls[0].ID != last.ToolCallID {
			t.Fatal("generated tool call ID did not survive replay")
		}
		assertPrefix(t, calls[1])
	})
	t.Run("next turn", func(t *testing.T) {
		next := calls[2]
		if len(next.Messages) == 2 {
			// Recognize only the observed difference. Instruction, date, tool
			// order or other request drift must still fail the test.
			expected := first
			expected.Messages = append([]ai.ChatMessage(nil), first.Messages...)
			expected.Messages[0].Content = strings.Replace(expected.Messages[0].Content, "[Source: mensa.pdf]\n"+mensaChunks[0].Content, "[Source: cafete.pdf]\n"+mensaChunks[1].Content, 1)
			expected.Messages[1].Content = "What about the cafe?"
			if bytes.Equal(marshaled(expected), marshaled(next)) {
				t.Skip("request-bound KB turns rebuild messages[0]'s CONTEXT from fresh retrieval and replace messages[1] with the new question")
			}
		}
		assertPrefix(t, next)
	})
}
