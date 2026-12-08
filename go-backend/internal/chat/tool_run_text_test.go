package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/vector"
)

// Text results of one tool in a plan: different ones all survive the dedup,
// and one marked MetaNoEvidence adds no source.
func TestRunTool_TextResults(t *testing.T) {
	reg := mcp.NewRegistry()
	reg.RegisterBuiltin(mcp.Tool{
		Name:        "outline",
		InputSchema: json.RawMessage(`{"type":"object"}`),
		Handler: mcp.ToolHandlerFunc(func(_ context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
			var args struct {
				File string `json:"file"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return mcp.ToolResult{}, err
			}
			return mcp.ToolResult{
				Text: "outline of " + args.File,
				Meta: map[string]any{mcp.MetaNoEvidence: args.File == "none"},
			}, nil
		}),
	})
	d := NewMCPDispatcher(reg)

	var got []vector.SearchChunk
	for _, file := range []string{"a", "b", "a", "none"} {
		chunks, err := d.RunTool(context.Background(), "kb-1", "outline", map[string]any{"file": file}, "")
		if err != nil {
			t.Fatal(err)
		}
		got = deduplicateChunks(got, chunks)
	}
	if len(got) != 2 || got[0].Content != "outline of a" || got[1].Content != "outline of b" {
		t.Errorf("got %+v, want the outlines of a and b once each", got)
	}
}

// chunk_read exists to read past the preview: its chunks come in full text,
// followed by the tool's own note.
func TestStringifyToolResult_ChunkReadFullText(t *testing.T) {
	long := strings.Repeat("x", 2*answerToolChunksMaxBytes)
	got, err := stringifyToolResult(DispatchedToolResult{
		Text: "[note]",
		Chunks: []vector.SearchChunk{
			{ID: "c1", FileID: "f", FileName: "a.pdf", Content: long},
			{ID: "c2", FileID: "f", FileName: "a.pdf", Content: "end"},
		},
		Meta: map[string]any{mcp.MetaFullText: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "a.pdf (chunk_id: c1, file_id: f):\n" + long + "\n\na.pdf (chunk_id: c2, file_id: f):\nend\n\n[note]"
	if got != want {
		t.Errorf("got %d bytes ending %q, want %d", len(got), got[max(0, len(got)-80):], len(want))
	}
}

// A remote tool gets the chat_id the model gave it and never ours; a built-in
// never gets the model's.
func TestChatIDOfRemoteTools(t *testing.T) {
	var gotArgs map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := map[string]any{}
		switch req.Method {
		case "tools/list":
			result["tools"] = []map[string]any{{"name": "send", "inputSchema": map[string]any{"type": "object", "required": []string{"chat_id"}}}}
		case "tools/call":
			gotArgs = req.Params.Arguments
			result["content"] = []map[string]any{{"type": "text", "text": "ok"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer srv.Close()

	reg := mcp.NewRegistry()
	reg.RegisterBuiltin(mcp.Tool{Name: "local", Handler: mcp.ToolHandlerFunc(
		func(_ context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
			gotArgs = nil
			return mcp.ToolResult{}, json.Unmarshal(raw, &gotArgs)
		})})
	reg.ConfigureGlobal(context.Background(), []mcp.ServerSpec{{Name: "messenger", URL: srv.URL}})
	d := NewMCPDispatcher(reg)

	for tool, want := range map[string]any{"send": "room-7", "local": nil} {
		if _, err := d.RunTool(context.Background(), "kb-1", tool, map[string]any{"chat_id": "room-7", "kb_id": "kb-2"}, ""); err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if gotArgs["chat_id"] != want || gotArgs["kb_id"] != "kb-1" {
			t.Errorf("plan: %s got %v, want chat_id %v and kb_id kb-1", tool, gotArgs, want)
		}
	}

	for _, tc := range []struct {
		tool, args string
		want       any
	}{
		{"send", `{"chat_id":"room-7","kb_id":"kb-2"}`, "room-7"},
		{"local", `{"chat_id":"room-7","kb_id":"kb-2"}`, "our-chat"},
	} {
		gotArgs = nil
		runner := &fakeRoundRunner{rounds: [][]roundStreamEvent{
			{
				{ToolCallDeltas: []ai.ToolCallDelta{{ID: "c1", Type: "function", Name: tc.tool, Arguments: tc.args}}},
				{FinishReason: "tool_calls", Done: true},
			},
			{{Content: "ok"}, {FinishReason: "stop", Done: true}},
		}}
		if err := runAnswerWithToolsWithRunner(context.Background(), runAnswerInput{
			Tools: d.AnswerToolCatalog("kb-1"), Dispatcher: d, KbID: "kb-1", ChatID: "our-chat", MaxRounds: 2,
		}, runner, func(ai.StreamEvent) {}, nil); err != nil {
			t.Fatalf("%s: %v", tc.tool, err)
		}
		if gotArgs["chat_id"] != tc.want || gotArgs["kb_id"] != "kb-1" {
			t.Errorf("answer tools: %s got %v, want chat_id %v and kb_id kb-1", tc.tool, gotArgs, tc.want)
		}
	}
}
