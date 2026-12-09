package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/vector"
)

type fakeChunkReader struct {
	rows         []vector.ChunkRow
	gotKbID      string
	gotChunkID   string
	gotDirection string
	gotDepth     int
}

func (f *fakeChunkReader) LookupChunkNeighbors(_ context.Context, kbID, chunkID, direction string, depth int) ([]vector.ChunkRow, error) {
	f.gotKbID = kbID
	f.gotChunkID = chunkID
	f.gotDirection = direction
	f.gotDepth = depth
	return f.rows, nil
}

func TestChunkRead_RequiresChunkID(t *testing.T) {
	t.Parallel()
	tool := NewChunkRead(&fakeChunkReader{})
	_, err := tool.Handler.Invoke(context.Background(), json.RawMessage(`{"kb_id":"kb-1"}`))
	if err == nil {
		t.Error("expected error on missing chunk_id")
	}
}

func TestChunkRead_RequiresKbID(t *testing.T) {
	t.Parallel()
	tool := NewChunkRead(&fakeChunkReader{})
	_, err := tool.Handler.Invoke(context.Background(), json.RawMessage(`{"chunk_id":"c1"}`))
	if err == nil {
		t.Error("expected error on missing kb_id")
	}
}

// TestChunkRead_DefaultDirection: when direction is omitted, the
// underlying SearchService method receives empty string and applies
// its own "both" default. The tool layer must NOT silently rewrite
// the direction — that would mask wiring errors.
func TestChunkRead_DefaultDirection(t *testing.T) {
	t.Parallel()
	fake := &fakeChunkReader{
		rows: []vector.ChunkRow{
			{ID: "c1", FileID: "f1", Content: "self"},
		},
	}
	tool := NewChunkRead(fake)
	got, err := tool.Handler.Invoke(context.Background(),
		json.RawMessage(`{"chunk_id":"c1","kb_id":"kb-1","depth":3}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if fake.gotDepth != 3 {
		t.Errorf("depth not propagated: %d", fake.gotDepth)
	}
	if fake.gotDirection != "" {
		t.Errorf("direction must be passed-through-empty (let SearchService default), got %q", fake.gotDirection)
	}
	if len(got.Chunks) != 1 || got.Chunks[0].ID != "c1" {
		t.Errorf("chunks not bubbled: %+v", got.Chunks)
	}
}

// Over the cap the result keeps the target and its closest neighbours, in
// whatever spelling of the UUID the model asked for it.
func TestChunkRead_CapsAroundTheTarget(t *testing.T) {
	t.Parallel()
	id := func(i int) string { return fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", i) }
	read := func(content string, n int, target string) mcp.ToolResult {
		rows := make([]vector.ChunkRow, n)
		for i := range rows {
			rows[i] = vector.ChunkRow{ID: id(i), FileID: "f", FileName: "a.pdf", Content: content}
		}
		raw, _ := json.Marshal(map[string]any{"chunk_id": target, "kb_id": "kb-1"})
		got, err := NewChunkRead(&fakeChunkReader{rows: rows}).Handler.Invoke(context.Background(), raw)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	text := strings.Repeat("x", 2000)

	if got := read(text, 3, id(1)); len(got.Chunks) != 3 || got.Text != "" {
		t.Errorf("under the cap: %d chunks, note %q", len(got.Chunks), got.Text)
	}

	for _, target := range []string{id(10), strings.ToUpper(id(10)), strings.ReplaceAll(id(10), "-", ""), "{" + id(10) + "}"} {
		got := read(text, 21, target)
		var shown []string
		for _, c := range got.Chunks {
			shown = append(shown, c.ID)
		}
		if want := []string{id(8), id(9), id(10), id(11), id(12)}; !slices.Equal(shown, want) {
			t.Errorf("target %s: shown %v, want %v", target, shown, want)
		}
		if !strings.Contains(got.Text, "5 of 21") {
			t.Errorf("target %s: note %q", target, got.Text)
		}
	}

	got := read(strings.Repeat("ä", chunkReadMaxBytes), 3, id(1))
	if len(got.Chunks) != 1 || got.Chunks[0].ID != id(1) || len(got.Chunks[0].Content) > chunkReadMaxBytes ||
		!utf8.ValidString(got.Chunks[0].Content) || got.Text == "" {
		t.Errorf("oversized target: %d chunks, note %q", len(got.Chunks), got.Text)
	}
}
