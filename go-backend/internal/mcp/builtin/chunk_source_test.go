package builtin

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/vector"
)

type fixedSearch struct{ chunks []vector.SearchChunk }

func (f fixedSearch) Search(context.Context, string, string, int, vector.SearchOptions) (*vector.SearchResult, error) {
	return &vector.SearchResult{Chunks: f.chunks}, nil
}

// kb_search and chunk_read keep what a citation needs: the pages and whether
// the chunk is a summary.
func TestChunksKeepPagesAndKind(t *testing.T) {
	t.Parallel()
	meta := map[string]any{"pages": []any{float64(47), float64(48)}}
	for name, tool := range map[string]mcp.Tool{
		"kb_search":  NewKbSearch(fixedSearch{[]vector.SearchChunk{{ID: "c1", Metadata: meta, NodeKind: "summary", TreeLevel: 2}}}),
		"chunk_read": NewChunkRead(&fakeChunkReader{rows: []vector.ChunkRow{{ID: "c1", Metadata: meta, NodeKind: "summary", TreeLevel: 2}}}),
	} {
		res, err := tool.Handler.Invoke(context.Background(), json.RawMessage(`{"query":"q","chunk_id":"c1","kb_id":"kb"}`))
		if err != nil || len(res.Chunks) != 1 {
			t.Fatalf("%s: %v, %+v", name, err, res.Chunks)
		}
		if c := res.Chunks[0]; !slices.Equal(c.Pages, []int{47, 48}) || c.NodeKind != "summary" || c.TreeLevel != 2 {
			t.Errorf("%s: %+v", name, c)
		}
	}
}
