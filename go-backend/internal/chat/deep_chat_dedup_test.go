package chat

import (
	"slices"
	"testing"

	"github.com/justrag/go-backend/internal/vector"
)

func TestDeduplicateChunks(t *testing.T) {
	t.Parallel()
	hit := func(id string, idx int, content string) vector.SearchChunk {
		return vector.SearchChunk{ID: id, FileID: "f", Content: content, Metadata: map[string]any{"chunkIndex": float64(idx)}}
	}
	tool := func(id, content string) vector.SearchChunk {
		return vector.SearchChunk{ID: id, FileID: "f", Content: content}
	}
	for _, tc := range []struct {
		name string
		a, b []vector.SearchChunk
		want []string
	}{
		{"same index, other id", []vector.SearchChunk{hit("1", 3, "first")}, []vector.SearchChunk{hit("2", 3, "second")}, []string{"first"}},
		{"search hit, then tool", []vector.SearchChunk{hit("1", 3, "hit")}, []vector.SearchChunk{tool("1", "tool")}, []string{"hit"}},
		{"tool, then search hit", []vector.SearchChunk{tool("1", "tool"), tool("2", "other")}, []vector.SearchChunk{hit("1", 3, "hit"), hit("3", 3, "dup")}, []string{"hit", "other"}},
		{"tool twice", []vector.SearchChunk{tool("1", "first")}, []vector.SearchChunk{tool("1", "second")}, []string{"first"}},
		{"hits without id", []vector.SearchChunk{hit("", 1, "one")}, []vector.SearchChunk{hit("", 2, "two")}, []string{"one", "two"}},
	} {
		var got []string
		for _, c := range deduplicateChunks(tc.a, tc.b) {
			got = append(got, c.Content)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
