//go:build integration

// chunk_read / document_outline against a live vector Postgres: the order and
// the row choice live in SQL, so only a real database proves them. Skipped
// when VECTOR_DB_* env is unset.

package vector

import (
	"context"
	"slices"
	"testing"
	"time"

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
				if summary := r.Content == "summary"; summary != (r.NodeKind == "summary") || summary != (r.TreeLevel == 1) {
					t.Errorf("%s: node kind %q, tree level %d", r.Content, r.NodeKind, r.TreeLevel)
				}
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
	rows, err = svc.LookupChunkNeighbors(context.Background(), kbID, "<result of n1>", "both", 1)
	if err != nil || len(rows) != 0 {
		t.Errorf("malformed chunk id: got %v, %v; want no rows, no error", rows, err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.LookupChunkNeighbors(canceled, kbID, ids["c2"], "both", 1); err == nil {
		t.Error("a database error must not read as an unknown chunk")
	}
}

func TestDocumentOutline_DocumentOrder(t *testing.T) {
	svc, kbID, fileID, _ := seedChunkReadFile(t)
	_, got, err := svc.DocumentOutline(context.Background(), kbID, fileID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"A", "A / A.1", "B", "B / B.1"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	_, got, err = svc.DocumentOutline(context.Background(), kbID, "report.pdf")
	if err != nil || len(got) != 0 {
		t.Errorf("malformed file id: got %v, %v; want no headings, no error", got, err)
	}
}

// The tools name the file from the main DB.
func TestChunkTools_FileName(t *testing.T) {
	svc, kbID, fileID, ids := seedChunkReadFile(t)
	mainPool, _ := openBM25TestPools(t)
	svc.mainDB = mainPool
	ctx := context.Background()
	if _, err := mainPool.Exec(ctx, `INSERT INTO knowledge_bases (id, name) VALUES ($1::uuid, 'chunk tools test')`, kbID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = mainPool.Exec(ctx, `DELETE FROM files WHERE id = $1::uuid`, fileID)
		_, _ = mainPool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, kbID)
	})
	if _, err := mainPool.Exec(ctx, `INSERT INTO files (id, kb_id, name, type) VALUES ($1::uuid, $2::uuid, 'report.pdf', 'application/pdf')`, fileID, kbID); err != nil {
		t.Fatal(err)
	}

	name, _, err := svc.DocumentOutline(ctx, kbID, fileID)
	if err != nil || name != "report.pdf" {
		t.Errorf("outline: name %q, %v", name, err)
	}
	rows, err := svc.LookupChunkNeighbors(ctx, kbID, ids["c2"], "both", 1)
	if err != nil || len(rows) != 3 || rows[0].FileName != "report.pdf" {
		t.Errorf("chunk_read: %+v, %v", rows, err)
	}
}

// A KB re-embedded with another dimension is found again once its cache entry
// has expired.
func TestResolveKBChunkTable_ExpiredEntry(t *testing.T) {
	svc, kbID, _, _ := seedChunkReadFile(t)
	for _, tc := range []struct {
		age  time.Duration
		want string
	}{{0, "document_chunks"}, {2 * kbTableCacheTTL, "document_chunks_8"}} {
		svc.kbTableCache.m.Store(kbID, kbTableEntry{table: "document_chunks", expires: time.Now().Add(kbTableCacheTTL - tc.age)})
		got, err := svc.resolveKBChunkTable(context.Background(), kbID)
		if err != nil || got != tc.want {
			t.Errorf("entry aged %v: got %q, %v; want %q", tc.age, got, err, tc.want)
		}
	}
}
