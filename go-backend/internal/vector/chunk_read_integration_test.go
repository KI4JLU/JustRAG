//go:build integration

// chunk_read / document_outline against a live vector Postgres: the order and
// the row choice live in SQL, so only a real database proves them. Skipped
// when VECTOR_DB_* env is unset.

package vector

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// seedChunkReadFile writes one file the way ingestion does: every leaf in one
// batch (one transaction, one created_at), here in reverse document order,
// plus a RAPTOR summary without a chunkIndex. It returns the chunk ids by
// content.
func seedChunkReadFile(t *testing.T) (svc *SearchService, kbID, fileID string, ids map[string]string) {
	t.Helper()
	pool := openBM25TestPool(t, "VECTOR_DB_HOST", "VECTOR_DB_PORT", "VECTOR_DB_USER", "VECTOR_DB_PASSWORD", "VECTOR_DB_NAME")
	if pool == nil {
		t.Skip("chunk_read tests require VECTOR_DB_* env (vector Postgres)")
	}
	ctx := context.Background()
	const dim = 8
	chunks := NewChunkService(pool)
	kbID, fileID = uuid.NewString(), uuid.NewString()
	t.Cleanup(func() {
		if err := chunks.DeleteChunksByKbID(ctx, kbID, dim); err != nil {
			t.Logf("cleanup %s: %v", kbID, err)
		}
	})

	emb := []float64{1, 0.5, 0.3, 0.2, 0.1, 0.1, 0.1, 0.1}
	leaf := func(content string, idx int, sections ...string) ChunkInput {
		return ChunkInput{Content: content, Embedding: emb, KbID: kbID, FileID: fileID, NodeKind: "leaf",
			Metadata: map[string]any{"chunkIndex": idx, "sections": sections}}
	}
	// Index 10 sorts before 2 as text: the order must be numeric.
	batch := []ChunkInput{
		leaf("c10", 10, "B", "B.1"),
		leaf("c3", 3, "B"),
		leaf("c2", 2, "A", "A.1"),
		leaf("c1", 1, "A"),
		leaf("c0", 0, "A"),
		{Content: "summary", Embedding: emb, KbID: kbID, FileID: fileID, NodeKind: "summary", TreeLevel: 1,
			Metadata: map[string]any{"sections": []string{"not a heading"}}},
	}
	if err := chunks.AddDocumentChunks(ctx, fileID, batch, dim, "simple"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	ids = map[string]string{}
	rows, err := pool.Query(ctx, `SELECT content, id::text FROM document_chunks_8 WHERE kb_id = $1::uuid`, kbID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var content, id string
		if err := rows.Scan(&content, &id); err != nil {
			t.Fatal(err)
		}
		ids[content] = id
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return &SearchService{vectorDB: pool, chunkSvc: chunks}, kbID, fileID, ids
}

func TestLookupChunkNeighbors_DocumentOrder(t *testing.T) {
	svc, kbID, _, ids := seedChunkReadFile(t)
	for _, tc := range []struct {
		name, target, direction string
		depth                   int
		want                    []string
	}{
		{"both", "c2", "both", 1, []string{"c1", "c2", "c3"}},
		{"default direction", "c2", "", 1, []string{"c1", "c2", "c3"}},
		{"prev", "c3", "prev_sibling", 2, []string{"c1", "c2", "c3"}},
		{"next over an index gap", "c2", "next_sibling", 2, []string{"c2", "c3", "c10"}},
		{"start of file", "c0", "both", 1, []string{"c0", "c1"}},
		{"end of file excludes summaries", "c10", "both", 1, []string{"c3", "c10"}},
		{"summary has no siblings", "summary", "both", 3, []string{"summary"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := svc.LookupChunkNeighbors(context.Background(), kbID, ids[tc.target], tc.direction, tc.depth)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range rows {
				got = append(got, r.Content)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	rows, err := svc.LookupChunkNeighbors(context.Background(), kbID, uuid.NewString(), "both", 1)
	if err != nil || len(rows) != 0 {
		t.Errorf("unknown chunk: got %v, %v; want no rows, no error", rows, err)
	}
	if _, err := svc.LookupChunkNeighbors(context.Background(), kbID, "not-a-uuid", "both", 1); err == nil {
		t.Error("a database error must not read as an unknown chunk")
	}
}

func TestDocumentOutline_DocumentOrder(t *testing.T) {
	svc, kbID, fileID, _ := seedChunkReadFile(t)
	got, err := svc.DocumentOutline(context.Background(), kbID, fileID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"A", "A / A.1", "B", "B / B.1"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
