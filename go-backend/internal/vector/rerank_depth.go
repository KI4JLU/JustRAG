package vector

// MaxRerankCandidateDepth bounds the pre-rerank candidate pool. jina-v3 at
// 500 candidates is already several seconds; anything larger is a
// misconfiguration, not a tuning choice.
const MaxRerankCandidateDepth = 500

// EffectiveRerankDepth resolves how many fused candidates Search() fetches
// per arm before reranking. Sentinel ladder mirrors EffectiveTopN: the
// per-route key (0 = inherit) → the global key (0 = legacy) → the legacy
// formula max(4×limit, 50) with a reranker, max(2×limit, 30) without.
// The legacy formula's value is returned as-is, uncapped — a long-context
// query or a KB with a large top_n must not get a narrower per-arm fetch than
// before this knob existed. The fused pool the reranker scores is cut to this
// value either way (capRerankPool; long-context exempt). The floor (never
// below limit) and the MaxRerankCandidateDepth cap apply only when an
// operator has supplied an explicit depth (global or per-route key).
func EffectiveRerankDepth(cfg KBVectorConfig, queryType string, limit int, rerankerActive bool) int {
	depth := 0
	switch queryType {
	case QueryTypeLookup:
		depth = cfg.RerankCandidateDepthLookup
	case QueryTypeEnumeration:
		depth = cfg.RerankCandidateDepthEnumeration
	case QueryTypeComplexReasoning:
		depth = cfg.RerankCandidateDepthComplexReasoning
	}
	if depth <= 0 {
		depth = cfg.RerankCandidateDepth
	}
	if depth <= 0 {
		if rerankerActive {
			return max(limit*4, 50)
		}
		return max(limit*2, 30)
	}
	if depth < limit {
		depth = limit
	}
	if depth > MaxRerankCandidateDepth {
		depth = MaxRerankCandidateDepth
	}
	return depth
}

// capRerankPool keeps the best depth candidates of the RRF-sorted fused list
// for the reranker. Every arm fetches depth candidates, so two arms (more with
// multi-query or sub-queries) fuse to up to twice that; without the cap the
// reranker scored all of them on every turn. Long-context mode keeps its wide
// pool. The fused list is sorted by RRF score, so the tail cut is the least
// relevant by both arms.
//
// protected chunks (the BM25 floor's candidates, bm25FloorCandidateIDs) stay
// in the pool even when they rank past depth: the floor reinserts only chunks
// that went through the reranker. They take the places of the lowest
// unprotected head entries, so the pool keeps its size.
func capRerankPool(fused []RankedDoc, depth int, longContext bool, protected []string) []RankedDoc {
	if longContext || depth <= 0 || len(fused) <= depth {
		return fused
	}
	if len(protected) == 0 {
		return fused[:depth]
	}
	want := make(map[string]bool, len(protected))
	for _, id := range protected {
		want[id] = true
	}
	var rescued []RankedDoc
	for _, d := range fused[depth:] {
		if want[d.ID] {
			rescued = append(rescued, d)
		}
	}
	if len(rescued) == 0 {
		return fused[:depth]
	}
	// Drop the lowest unprotected head entries to make room.
	drop := min(len(rescued), depth)
	out := make([]RankedDoc, 0, depth)
	skip := make(map[int]bool, drop)
	for i := depth - 1; i >= 0 && len(skip) < drop; i-- {
		if !want[fused[i].ID] {
			skip[i] = true
		}
	}
	for i, d := range fused[:depth] {
		if !skip[i] {
			out = append(out, d)
		}
	}
	room := depth - len(out)
	return append(out, rescued[:min(room, len(rescued))]...)
}

// bm25FloorCandidateIDs returns the chunks ApplyBM25Floor protects: each
// file's best keyword chunk, for the first maxFiles files in BM25 order.
// Keep in step with the candidate loop of ApplyBM25Floor.
func bm25FloorCandidateIDs(keywordDocs []RankedDoc, maxFiles int) []string {
	if maxFiles <= 0 {
		return nil
	}
	seen := make(map[string]bool, maxFiles)
	ids := make([]string, 0, maxFiles)
	for _, kd := range keywordDocs {
		if kd.FileID == "" || seen[kd.FileID] {
			continue
		}
		seen[kd.FileID] = true
		ids = append(ids, kd.ID)
		if len(ids) >= maxFiles {
			break
		}
	}
	return ids
}
