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
	got := capRerankPool(fusedDocs(250), 120, false)
	if len(got) != 120 {
		t.Fatalf("len = %d, want 120", len(got))
	}
	if got[0].ID != "d0" || got[119].ID != "d119" {
		t.Fatalf("kept %s..%s, want d0..d119 (the RRF head)", got[0].ID, got[119].ID)
	}
}

func TestCapRerankPool_ShortPoolUntouched(t *testing.T) {
	if got := capRerankPool(fusedDocs(40), 120, false); len(got) != 40 {
		t.Fatalf("len = %d, want 40", len(got))
	}
}

// Long-context mode keeps the wide pool on purpose (T2-1).
func TestCapRerankPool_LongContextUncapped(t *testing.T) {
	if got := capRerankPool(fusedDocs(250), 120, true); len(got) != 250 {
		t.Fatalf("len = %d, want 250", len(got))
	}
}

func TestCapRerankPool_NonPositiveDepthUncapped(t *testing.T) {
	if got := capRerankPool(fusedDocs(250), 0, false); len(got) != 250 {
		t.Fatalf("len = %d, want 250", len(got))
	}
}
