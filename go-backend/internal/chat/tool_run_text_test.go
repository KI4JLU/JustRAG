package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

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

// chunk_read exists to read past the preview: full text, and over the cap the
// target with its closest neighbours.
func TestStringifyToolResult_ChunkReadFullText(t *testing.T) {
	read := func(size, n int, target string) string {
		chunks := make([]vector.SearchChunk, n)
		for i := range chunks {
			id := fmt.Sprintf("c%02d", i)
			chunks[i] = vector.SearchChunk{ID: id, FileID: "f", FileName: "a.pdf", Content: strings.Repeat("x", size) + "end-" + id}
		}
		got, err := stringifyToolResult(DispatchedToolResult{Chunks: chunks, Meta: map[string]any{mcp.MetaTargetChunk: target}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) > answerToolReadMaxBytes+200 {
			t.Errorf("%d bytes, cap %d", len(got), answerToolReadMaxBytes)
		}
		return got
	}

	if got := read(2000, 3, "c01"); !strings.Contains(got, "end-c00") || !strings.Contains(got, "end-c01") ||
		!strings.Contains(got, "end-c02") || strings.Contains(got, "[truncated") {
		t.Errorf("three chunks under the cap are cut: %q", got)
	}

	got := read(2000, 21, "c10")
	var shown []string
	for i := range 21 {
		if id := fmt.Sprintf("c%02d", i); strings.Contains(got, "end-"+id) {
			shown = append(shown, id)
		}
	}
	if want := []string{"c07", "c08", "c09", "c10", "c11", "c12"}; !slices.Equal(shown, want) {
		t.Errorf("shown %v, want %v", shown, want)
	}
	if strings.Index(got, "end-c07") > strings.Index(got, "end-c12") || !strings.Contains(got, "[truncated: 6 of 21") {
		t.Errorf("order or note wrong: %q", got[len(got)-120:])
	}

	if got := read(20000, 1, "c00"); !strings.Contains(got, "[truncated") {
		t.Error("an oversized chunk has no truncation note")
	}
}

// A plan passes a remote tool its own chat_id, a built-in never the model's.
func TestRunTool_ChatIDOfRemoteTools(t *testing.T) {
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
			t.Errorf("%s got %v, want chat_id %v and kb_id kb-1", tool, gotArgs, want)
		}
	}
}
