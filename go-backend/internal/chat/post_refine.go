package chat

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/prompts"
)

// runRefineGate executes the AP-A1/A2 refine round in the main
// goroutine. Returns (refinedAnswer, refineStatus, finalClaims). On
// any fail-open path, refinedAnswer stays empty and finalClaims
// stays at the v1 verdict.
//
// Trajectory emission (AP-A2): refine_start fires BEFORE the LLM
// call so the frontend paints "Korrigiert nach Faktencheck …" as
// soon as the gate decides to refine. refine_complete fires AFTER
// the v2 verifier returns, carrying the word-level diff and the
// residual claim count. Both events go through emitTrajectory which
// is a no-op when emit is nil.
func (h *Handler) runRefineGate(
	ctx context.Context,
	emit func(map[string]any),
	userMessage, aiResponse, contextText, kbID, lang, aiMsgID string,
	v1Claims []ai.FlaggedClaim,
	triggering []ai.FlaggedClaim,
	forceHolistic bool,
) (string, *RefineStatus, []ai.FlaggedClaim) {
	mode := ai.SelectRefineMode(triggering)
	// AP-D2: ISUSE=no overrides the surgical/holistic threshold.
	// "Wrong answer entirely" needs a full rewrite even when the
	// triggering claim count is low (or zero, in the
	// no-ISSUP-but-ISUSE-failed case).
	if forceHolistic {
		mode = prompts.RefineModeHolistic
	}
	refineModel := ChatRefineModel(ctx, h.siteConfigReader)

	emitTrajectory(emit, TrajectoryEvent{
		Stage:        "refine_start",
		Mode:         string(mode),
		ClaimsBefore: len(triggering),
	}, nil)

	refined, rerr := ai.RefineFlaggedClaims(ctx, h.aiResolver,
		userMessage, aiResponse, contextText, triggering,
		mode, kbID, lang, refineModel)
	if rerr != nil {
		class, status := ai.FailureClass(rerr)
		logctx.From(ctx).Warn("factuality refine failed; keeping original answer",
			"failure", class, "upstream_status", status, "mode", string(mode), "triggering", len(triggering))
		return "", nil, v1Claims
	}
	if strings.TrimSpace(refined) == "" {
		logctx.From(ctx).Warn("factuality refine: empty refined output; keeping original answer",
			"mode", string(mode), "triggering", len(triggering))
		return "", nil, v1Claims
	}
	rejected := answerChecksFrom(ctx).rejects(refined)
	if rejected {
		logctx.From(ctx).Warn("factuality refine: unsupported amount in the rewrite; keeping original answer",
			"mode", string(mode), "triggering", len(triggering), "messageId", aiMsgID)
	} else if mode == prompts.RefineModeSurgical && dropsUnflaggedText(aiResponse, refined, triggering) {
		rejected = true
		logctx.From(ctx).Warn("factuality refine: surgical rewrite dropped unflagged text; keeping original answer",
			"triggering", len(triggering), "len_before", len(aiResponse), "len_after", len(refined), "messageId", aiMsgID)
	} else if mode == prompts.RefineModeHolistic && !forceHolistic &&
		utf8.RuneCountInString(refined) < utf8.RuneCountInString(aiResponse)/holisticCollapseShare {
		// Without thinking a holistic rewrite can collapse to one refusal
		// sentence, too. Only where the answer as a whole was judged useless
		// (forceHolistic) may it shrink that far.
		rejected = true
		logctx.From(ctx).Warn("factuality refine: holistic rewrite dropped most of the answer; keeping original answer",
			"triggering", len(triggering), "len_before", len(aiResponse), "len_after", len(refined), "messageId", aiMsgID)
	}
	if rejected || strings.TrimSpace(refined) == strings.TrimSpace(aiResponse) {
		// The original stays: skip persist + v2 verifier (on identical text
		// it would re-spend the same LLM call on the same input). Still emit
		// complete with an empty diff so the frontend can clear its
		// "korrigiert" indicator instead of leaving it spinning.
		status := &RefineStatus{
			Mode:         string(mode),
			ClaimsBefore: len(triggering),
			ClaimsAfter:  len(triggering),
		}
		emitTrajectory(emit, TrajectoryEvent{
			Stage:        "refine_complete",
			Mode:         string(mode),
			ClaimsBefore: len(triggering),
			ClaimsAfter:  len(triggering),
			Diff:         nil,
			Reason:       "unchanged",
		}, nil)
		return "", status, v1Claims
	}

	// The async runner saves the refinement, its cursor and its metadata
	// together at the end of post-response work.
	if !isTurnPostResponse(ctx) {
		if err := h.store.UpdateMessageContent(ctx, aiMsgID, refined); err != nil {
			logctx.From(ctx).Warn("factuality refine: failed to persist refined content",
				"error", err, "messageId", aiMsgID)
			return "", nil, v1Claims
		}
	}

	v2Claims, v2err := ai.VerifyFactuality(ctx, h.aiResolver,
		userMessage, refined, contextText, kbID, lang,
		ChatFactualityVerifierModel(ctx, h.siteConfigReader))
	diff := computeRefineDiff(aiResponse, refined)
	if v2err != nil {
		class, upstream := ai.FailureClass(v2err)
		logctx.From(ctx).Warn("factuality refine: second-pass verifier failed; surfacing v1 verdict",
			"failure", class, "upstream_status", upstream)
		status := &RefineStatus{
			Mode:         string(mode),
			ClaimsBefore: len(triggering),
			ClaimsAfter:  -1, // sentinel: second-pass errored
		}
		emitTrajectory(emit, TrajectoryEvent{
			Stage:        "refine_complete",
			Mode:         string(mode),
			ClaimsBefore: len(triggering),
			ClaimsAfter:  -1,
			Diff:         diff,
			RefinedText:  refined,
			Reason:       "v2_verifier_error",
		}, nil)
		return refined, status, v1Claims
	}

	finalClaims := v2Claims
	status := &RefineStatus{
		Mode:         string(mode),
		ClaimsBefore: len(triggering),
		ClaimsAfter:  len(ai.ClaimsTriggeringRefine(v2Claims)),
	}
	emitTrajectory(emit, TrajectoryEvent{
		Stage:        "refine_complete",
		Mode:         string(mode),
		ClaimsBefore: status.ClaimsBefore,
		ClaimsAfter:  status.ClaimsAfter,
		Diff:         diff,
		RefinedText:  refined,
	}, nil)
	return refined, status, finalClaims
}

// dropsUnflaggedText reports that a surgical rewrite kept less than half of
// the text nobody flagged. Such a rewrite must leave that text as it was; a
// model without thinking sometimes answers with the prompt's example "the
// sources don't say" for the whole answer instead.
func dropsUnflaggedText(original, refined string, claims []ai.FlaggedClaim) bool {
	// A correction may rewrite the whole sentence a claim stands in, so the
	// sentences that hold a quoted claim count as flagged.
	flagged := make([]bool, len(original))
	for _, c := range claims {
		quote := strings.TrimSpace(c.ClaimText)
		i := strings.Index(original, quote)
		if quote == "" || i < 0 {
			continue
		}
		start, end := sentenceAround(original, i, i+len(quote))
		for j := start; j < end; j++ {
			flagged[j] = true
		}
	}
	var kept strings.Builder
	for i, r := range original {
		if !flagged[i] {
			kept.WriteRune(r)
		}
	}
	unflagged := utf8.RuneCountInString(strings.TrimSpace(kept.String()))
	for _, c := range claims {
		if q := strings.TrimSpace(c.ClaimText); q != "" && !strings.Contains(original, q) {
			unflagged -= utf8.RuneCountInString(q) // a claim not quoted verbatim
		}
	}
	return unflagged > 0 && utf8.RuneCountInString(refined) < unflagged/2
}

// holisticCollapseShare: a holistic rewrite shorter than 1/holisticCollapseShare
// of the answer is taken for a collapse (measured rewrites kept about half).
const holisticCollapseShare = 4

// sentenceAround widens the byte range [from, to) of text to the sentence or
// sentences it lies in: from after the end of the sentence before (". ", "! ",
// "? " or a line break) to the end of the last one.
func sentenceAround(text string, from, to int) (int, int) {
	isEnd := func(i int) bool { // text[i] ends a sentence
		switch text[i] {
		case '\n':
			return true
		case '.', '!', '?':
			return i+1 >= len(text) || text[i+1] == ' ' || text[i+1] == '\n'
		}
		return false
	}
	for from > 0 && !isEnd(from-1) {
		from--
	}
	for to < len(text) && !isEnd(to-1) {
		to++
	}
	return from, to
}
