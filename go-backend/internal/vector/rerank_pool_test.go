package vector

import (
	"fmt"
	"testing"
)

func fusedDocs(n int) []RankedDoc {
	docs := make([]RankedDoc, n)
	for i := range docs {
		docs[i] = RankedDoc{ID: fmt.Sprintf("d%d", i), Score: float64(n - i)}
	}
	return docs
}

// Two arms of depth 120 fuse to up to 240 candidates; the reranker must see
// only the best `depth` of them (a production turn reranked 250 chunks with
// rerank_depth 120 and overloaded the reranker).
func TestCapRerankPool_KeepsTheBestDepth(t *testing.T) {
	got := capRerankPool(fusedDocs(250), 120, false, nil)
	if len(got) != 120 {
		t.Fatalf("len = %d, want 120", len(got))
	}
	if got[0].ID != "d0" || got[119].ID != "d119" {
		t.Fatalf("kept %s..%s, want d0..d119 (the RRF head)", got[0].ID, got[119].ID)
	}
}

func TestCapRerankPool_ShortPoolUntouched(t *testing.T) {
	if got := capRerankPool(fusedDocs(40), 120, false, nil); len(got) != 40 {
		t.Fatalf("len = %d, want 40", len(got))
	}
}

// Long-context mode keeps the wide pool on purpose (T2-1).
func TestCapRerankPool_LongContextUncapped(t *testing.T) {
	if got := capRerankPool(fusedDocs(250), 120, true, nil); len(got) != 250 {
		t.Fatalf("len = %d, want 250", len(got))
	}
}

func TestCapRerankPool_NonPositiveDepthUncapped(t *testing.T) {
	if got := capRerankPool(fusedDocs(250), 0, false, nil); len(got) != 250 {
		t.Fatalf("len = %d, want 250", len(got))
	}
}

// The BM25 floor can only reinsert chunks that went through the reranker
// (its snapshot is the post-rerank list). The cap must therefore keep each
// file's best keyword chunk even when the vector arm fills the top `depth`
// on its own (e.g. rrf_weight_vector 2 against 1).
func TestCapRerankPool_KeepsBM25FloorCandidates(t *testing.T) {
	fused := fusedDocs(80)
	for i := range fused {
		fused[i].FileID = "fv"
	}
	// The best keyword chunks of two files sit beyond the cut.
	fused[60].FileID, fused[70].FileID = "fk1", "fk2"
	keyword := []RankedDoc{
		{ID: fused[60].ID, FileID: "fk1"},
		{ID: "not-in-pool", FileID: "fk3"},
		{ID: fused[70].ID, FileID: "fk2"},
	}
	protected := bm25FloorCandidateIDs(keyword, 5)

	got := capRerankPool(fused, 50, false, protected)
	if len(got) != 50 {
		t.Fatalf("len = %d, want 50 (the cap holds)", len(got))
	}
	ids := map[string]bool{}
	for _, d := range got {
		ids[d.ID] = true
	}
	if !ids["d60"] || !ids["d70"] {
		t.Fatalf("protected keyword chunks dropped by the cap: d60=%v d70=%v", ids["d60"], ids["d70"])
	}
	if !ids["d0"] || ids["d49"] || ids["d48"] {
		t.Fatalf("the RRF head must stay and the two lowest head entries make room (d0=%v d48=%v d49=%v)", ids["d0"], ids["d48"], ids["d49"])
	}

	// End to end: the floor finds them in the snapshot and can reinsert.
	snapshot := map[string]RankedDoc{}
	for _, d := range got {
		snapshot[d.ID] = d
	}
	final, reinserted := ApplyBM25Floor(append([]RankedDoc(nil), got[:10]...), keyword, snapshot, 10, 5)
	if reinserted != 2 {
		t.Fatalf("reinserted = %d, want 2 (final %d docs)", reinserted, len(final))
	}
}
