package eval

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/justrag/go-backend/internal/chat"
)

// Searcher is the minimum interface RunEval needs. vector.SearchService is
// adapted to this in cmd/eval/main.go.
type Searcher interface {
	// Search returns up to k retrieved chunks for q, ordered by descending
	// relevance. Callers must not assume more than k entries even if the
	// underlying service returned more.
	Search(ctx context.Context, q Question, k int) ([]RetrievedChunk, error)
}

// agentTracer is the optional surface RunEval uses to attach a per-question
// AgentTrace record onto each QuestionReport. Adapters that don't dispatch
// through an orchestrator (legacy search, plain ProductionContextAdapter)
// simply don't implement it; QuestionReport.Agent stays nil in that case.
type agentTracer interface {
	AgentTraceForQuestion(questionID string) *AgentTrace
}

// conflictTracer is the optional surface RunEval uses to attach the W5-R7
// conflict / supersession report onto each QuestionReport. Same pattern as
// agentTracer: adapters that never assemble a chat.ChatContext (legacy
// retrieval-only) simply don't implement it and QuestionReport.Conflicts
// stays nil.
type conflictTracer interface {
	ConflictsForQuestion(questionID string) []chat.MessageConflict
}

// RunEval iterates questions sequentially (concurrency currently ignored —
// reserved for a future knob) and returns a populated Report.
//
// Per-question search errors are captured as QuestionReport.Error and DO NOT
// abort the run. The returned error is non-nil only if something structural
// (e.g. ctx cancellation) prevented iteration from completing.
func RunEval(ctx context.Context, searcher Searcher, questions []Question, k int, concurrency int) (Report, error) {
	if k <= 0 {
		return Report{}, fmt.Errorf("eval: invalid k=%d, must be > 0", k)
	}
	_ = concurrency // reserved; see plan
	rep := Report{
		GeneratedAt: time.Now().UTC(),
		K:           k,
		Questions:   make([]QuestionReport, 0, len(questions)),
	}
	tracer, _ := searcher.(agentTracer)
	ct, _ := searcher.(conflictTracer)
	for _, q := range questions {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		qr := runOne(ctx, searcher, q, k)
		if tracer != nil {
			qr.Agent = tracer.AgentTraceForQuestion(q.ID)
		}
		if ct != nil {
			qr.Conflicts = ct.ConflictsForQuestion(q.ID)
		}
		if cqt, ok := searcher.(condensedQueryTracer); ok {
			qr.CondensedQuery = cqt.CondensedQueryForQuestion(q.ID)
		}
		if qr.Error != "" {
			rep.Errors++
		}
		rep.Questions = append(rep.Questions, qr)
	}
	rep.Aggregate = Aggregate(rep.Questions, k)
	rep.RouteAggregates = AggregateByRoute(rep.Questions, k)
	rep.OrchestratorAggregates = AggregateByOrchestrator(rep.Questions, k)
	rep.RoutingAccuracy = RoutingAccuracy(rep.Questions)
	rep.TabularRouterFireRate, rep.TabularSQLErrorRate = TabularRouterRates(rep.Questions)
	rep.TurnKindAggregates = AggregateByTurnKind(rep.Questions, k)
	return rep, nil
}

func runOne(ctx context.Context, searcher Searcher, q Question, k int) QuestionReport {
	start := time.Now()
	chunks, err := searcher.Search(ctx, q, k)
	latencyMs := time.Since(start).Milliseconds()

	qr := QuestionReport{
		Question:  q,
		LatencyMs: latencyMs,
		Metrics:   PerQuestionMetrics{K: k},
	}
	if err != nil {
		qr.Error = err.Error()
		return qr
	}
	if k < len(chunks) {
		chunks = chunks[:k]
	}
	qr.Retrieved = chunks

	qr.Metrics = ScoreChunks(q, chunks, k)
	return qr
}

// ScoreChunks scores chunks (already cut to k) against the question's ground
// truth. runOne and drivers that collect their chunks elsewhere (cmd/eval-chat)
// share it.
func ScoreChunks(q Question, chunks []RetrievedChunk, k int) PerQuestionMetrics {
	// Golden labels can name relevant files by file_id (UUID), file_name, or
	// both. We assign a synthetic canonical token to each labeled file (F0,
	// F1, …) and map every retrieved chunk to that token if its file_id or
	// file_name matches any alias. The metric helpers then operate on those
	// tokens unchanged.
	//
	// Rationale: file_ids are unstable across delete + re-upload — the file's
	// UUID is regenerated, so a golden authored purely by UUID loses every
	// matching chunk whenever the operator re-ingests. Names usually survive
	// re-ingest; authoring goldens by name (or both) makes the set
	// re-ingest-resilient.
	//
	// Caveat: if MustCiteFileIDs and MustCiteFileNames both reference the
	// same logical file, this loop can't dedupe them (no DB lookup here), so
	// the truth set ends up size 2 and recall deflates to 0.5 even when the
	// retrieved chunk is correct. Author goldens with EITHER ids or names per
	// file, not both — see the field doc on Question.
	aliasToCanonical, truth := buildTruth(q)
	tokens := make([]string, len(chunks))
	for i, c := range chunks {
		tokens[i] = canonicalToken(c, aliasToCanonical)
	}

	return PerQuestionMetrics{
		K:              k,
		RecallAtK:      Recall(tokens, truth),
		PrecisionAtK:   Precision(tokens, truth),
		ReciprocalRank: ReciprocalRank(tokens, truth),
		NDCGAtK:        NDCG(tokens, truth),
	}
}

// buildTruth assigns a synthetic canonical token (F0, F1, …) to every
// distinct alias in the question's must_cite lists. Returns the alias→token
// map plus the truth set of canonical tokens. File-id aliases are stored
// bare; file-name aliases are stored with a "name:" prefix to keep the two
// namespaces disjoint.
func buildTruth(q Question) (map[string]string, map[string]struct{}) {
	aliases := make(map[string]string, len(q.MustCiteFileIDs)+len(q.MustCiteFileNames))
	next := 0
	register := func(key string) {
		if _, ok := aliases[key]; ok {
			return
		}
		aliases[key] = "F" + strconv.Itoa(next)
		next++
	}
	for _, id := range q.MustCiteFileIDs {
		register(id)
	}
	for _, name := range q.MustCiteFileNames {
		register("name:" + name)
	}
	truth := make(map[string]struct{}, len(aliases))
	for _, tok := range aliases {
		truth[tok] = struct{}{}
	}
	return aliases, truth
}

// canonicalToken returns the truth token a retrieved chunk maps to, or the
// empty string when neither its file_id nor file_name appears in the truth
// aliases. Empty tokens never match any non-empty truth entry, so they drop
// out of recall / precision / MRR / nDCG naturally.
func canonicalToken(c RetrievedChunk, aliases map[string]string) string {
	if c.FileID != "" {
		if tok, ok := aliases[c.FileID]; ok {
			return tok
		}
	}
	if c.FileName != "" {
		if tok, ok := aliases["name:"+c.FileName]; ok {
			return tok
		}
	}
	return ""
}

func toSet(xs []string) map[string]struct{} {
	s := make(map[string]struct{}, len(xs))
	for _, x := range xs {
		s[x] = struct{}{}
	}
	return s
}
