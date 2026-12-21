package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/aibudget"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbbehavior"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/longmem"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/sessionmem"
	"github.com/justrag/go-backend/internal/tabular"
	"github.com/justrag/go-backend/internal/vector"
)

// ---------------------------------------------------------------------------
// SendMessage helper functions
//
// These are the sub-functions SendMessage delegates to. Each is a discrete
// pipeline stage (validate, resolve chat, classify, etc.) that was extracted
// from the original 600+ line handler so the orchestration in SendMessage
// stays readable and each stage stays independently testable.
// ---------------------------------------------------------------------------

// attachTurnBudget binds the AP-A3 per-turn budgets (time, tokens, tool
// calls) onto ctx. All three defaults are 0 = unlimited so a deployment
// that hasn't set any chat_turn_budget_* keys sees no behaviour change.
// Token budget reuses internal/aibudget; time + tool-call dimensions
// live on chat.TurnBudget.
func (h *Handler) attachTurnBudget(ctx context.Context) context.Context {
	budgetSeconds := ChatTurnBudgetSeconds(ctx, h.siteConfigReader)
	budgetTokens := ChatTurnBudgetTokens(ctx, h.siteConfigReader)
	budgetToolCalls := ChatTurnBudgetToolCalls(ctx, h.siteConfigReader)
	if budgetTokens > 0 {
		ctx = aibudget.New(ctx, budgetTokens)
	}
	if budgetSeconds > 0 || budgetToolCalls > 0 {
		ctx = WithTurnBudget(ctx, NewTurnBudget(
			time.Duration(budgetSeconds)*time.Second,
			budgetToolCalls,
		))
	}
	return ctx
}

// parseAndValidateMessage decodes the JSON body and applies length +
// prompt-security validation. On failure, writes the HTTP error and
// returns ok=false so the caller can return immediately.
//
// Length and prompt-security checks run BEFORE downstream LLM calls
// (KB router, classifiers) so an oversized or disallowed message
// doesn't pay for expensive work. The explicit length check produces a
// descriptive error ("exceeds maximum length"); ValidatePromptInput's
// own length cap is the secondary gate that produces a generic
// "disallowed content" response when callers bypass the fast path.
func parseAndValidateMessage(w http.ResponseWriter, r *http.Request, userID string) (sendMessageRequest, bool) {
	var body sendMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return body, false
	}
	if body.Message == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "message is required")
		return body, false
	}
	if msg := messageTextError(userID, body.Message); msg != "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, msg)
		return body, false
	}
	// Regenerate is shape-checked here rather than where it is resolved,
	// because resolving it needs a chat — and by then the caller has already
	// created one and recorded a usage event. A regenerate that cannot
	// possibly be answered must not leave either behind. It names an existing
	// answer, so an absent chatId or a client placeholder id ("temp-ai-…") is
	// malformed, not a normal turn.
	// A role is chosen when a chat starts; an existing chat keeps the one it
	// was started in.
	if body.RoleID != "" && body.ChatID != "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "roleId is only accepted when a chat starts")
		return body, false
	}
	if body.RegenerateOfMessageID != "" {
		if body.ChatID == "" {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "regenerateOfMessageId requires chatId")
			return body, false
		}
		if SanitizeParentMessageID(body.RegenerateOfMessageID) == nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "regenerateOfMessageId must be a message id")
			return body, false
		}
	}
	return body, true
}

// messageTextError applies the length and prompt-security checks to a new
// user message and returns the client error text, "" when it passes. Shared
// by the legacy chat and the agent chat so both refuse the same input.
func messageTextError(userID, message string) string {
	if len(message) > MaxMessageLength {
		return "message exceeds maximum length of 32,000 characters"
	}
	validation := ValidatePromptInput(message, "message")
	if !validation.IsValid {
		LogSecurityWarning(userID, message, validation.Warnings)
		return "message contains disallowed content"
	}
	return ""
}

// maybeRouteKB applies the AP-A4 sub-KB router when the URL carries
// `?route=auto`. ResolveKBViaRouter is fail-open at every step — on
// disabled gate, missing lister, LLM error, or below-threshold
// confidence, it returns the original kbID unchanged so the rest of
// the pipeline behaves identically.
//
// The requested KB passed the route gate (kbaccess.RequireKBUse); the
// router's pick did not. So the pick is taken only when the caller may use
// it the same way (routedKBUsable) — otherwise the turn stays on the
// requested KB — and this runs before the chat row and the usage record.
func (h *Handler) maybeRouteKB(ctx context.Context, r *http.Request, user *auth.Claims, kbID, message string) (context.Context, string) {
	if r.URL.Query().Get("route") != "auto" {
		return ctx, kbID
	}
	resolvedKBID, _, rerr := ResolveKBViaRouter(
		ctx, h.aiResolver, h.siteConfigReader,
		h.kbRouterCandidates,
		user.ID, kbID, message,
		true,
	)
	if rerr != nil {
		logctx.From(ctx).Warn("kb_router: resolver error; keeping URL kb_id", "error", rerr)
	}
	if resolvedKBID == "" || resolvedKBID == kbID {
		return ctx, kbID
	}
	if !h.routedKBUsable(ctx, user, resolvedKBID) {
		logctx.From(ctx).Info("rag.kb_router.refused",
			"requested_kb_id", kbID, "resolved_kb_id", resolvedKBID)
		return ctx, kbID
	}
	logctx.From(ctx).Info("rag.kb_router.override",
		"requested_kb_id", kbID, "resolved_kb_id", resolvedKBID)
	return logctx.WithKB(ctx, resolvedKBID), resolvedKBID
}

// routedKBUsable applies kbaccess.MayUse — the check RequireKBUse makes —
// to the router's pick: a membership (not only the public view) and not a
// self-joined reader of a staged topic. Fails closed: without a KB access
// store, for a missing KB or on a lookup error the pick is not taken.
func (h *Handler) routedKBUsable(ctx context.Context, user *auth.Claims, kbID string) bool {
	if h.kbAccess == nil {
		return false
	}
	kb, err := h.kbAccess.GetKBByID(ctx, kbID)
	if err != nil || kb == nil {
		if err != nil {
			logctx.From(ctx).Warn("kb_router: load routed kb", "error", err, "resolved_kb_id", kbID)
		}
		return false
	}
	memberRole, err := h.kbAccess.GetKBRole(ctx, kbID, user.ID)
	if err != nil {
		logctx.From(ctx).Warn("kb_router: routed kb role", "error", err, "resolved_kb_id", kbID)
		return false
	}
	ok, err := kbaccess.MayUse(ctx, h.kbAccess, kb, user.Role, memberRole, user.ID)
	if err != nil {
		logctx.From(ctx).Warn("kb_router: routed kb use check", "error", err, "resolved_kb_id", kbID)
		return false
	}
	return ok
}

// resolveOrCreateChat returns the chat ID to use for this turn and the
// preview role the turn is served as. When chatID is non-empty, verifies the
// chat belongs to userID + kbID and returns a 403 otherwise; the turn then
// takes the chat's stored preview role (chats.preview_role), and a request
// previewing a different one (preview, from kbaccess.PreviewRoleHeader) is
// a 409 — a chat stays in the role it was started in. When chatID is empty,
// creates a new chat titled from the first 50 characters of message, started
// in roleID and/or the preview role when set (checked by the caller). On
// error, writes the HTTP response and returns ok=false.
func (h *Handler) resolveOrCreateChat(ctx context.Context, w http.ResponseWriter, chatID, kbID, userID, message, roleID, preview string) (string, string, bool) {
	if chatID != "" {
		chat, err := h.store.GetChatByID(ctx, chatID)
		if err != nil {
			logctx.From(ctx).Error("chat.send: get chat", "error", err, "chat_id", chatID, "user_id", userID, "kb_id", kbID)
			httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to fetch chat")
			return "", "", false
		}
		if chat == nil || chat.UserID != userID || chat.KbID != kbID || chat.AgentID != "" {
			httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "access denied")
			return "", "", false
		}
		stored := ""
		if chat.PreviewRole != nil {
			stored = *chat.PreviewRole
		}
		if preview != "" && preview != stored {
			httputil.WriteErrorCtx(ctx, w, http.StatusConflict, "chat was not started in this preview")
			return "", "", false
		}
		return chatID, stored, true
	}
	var (
		newChat *ChatRow
		err     error
	)
	if roleID != "" || preview != "" {
		newChat, err = h.store.CreateChatWithRole(ctx, kbID, userID, chatTitle(message), roleID, preview)
	} else {
		newChat, err = h.store.CreateChat(ctx, kbID, userID, chatTitle(message))
	}
	if err != nil {
		logctx.From(ctx).Error("chat.send: create chat", "error", err, "user_id", userID, "kb_id", kbID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to create chat")
		return "", "", false
	}
	return newChat.ID, preview, true
}

// chatTitle is a new chat's title: the first 50 runes of its first message.
func chatTitle(message string) string {
	if runes := []rune(message); len(runes) > 50 {
		return string(runes[:50])
	}
	return message
}

// queryClassification captures the routing decisions derived from the
// raw user query: whether to enable HyDE / MultiQuery for the deep
// chat path, and the QueryType bucket that downstream adaptive logic
// keys on.
type queryClassification struct {
	UseHyDE       bool
	UseMultiQuery bool
	QueryType     string
}

// classifyQuery applies the heuristic + LLM complexity check and the
// enumeration regex, records per-query telemetry and emits the
// `rag.query_classification` log line.
//
// Cheap syntactic heuristic short-circuits short factual lookups (the
// dominant case), saving a classifier round-trip. For everything else
// we defer to the LLM — the heuristic's "Complex" verdict is treated
// as "unknown" so we don't push more queries into deep chat than the
// LLM classifier would have.
//
// QueryType bucketing (priority order):
//   - complex_reasoning: LLM classifier flagged it complex (trusts
//     semantic understanding over the syntactic enumeration regex when
//     both apply)
//   - enumeration: list/aggregate-shape queries that the LLM did not
//     deem complex
//   - lookup: everything else (the dominant case)
func (h *Handler) classifyQuery(ctx context.Context, searchQuery, enhance, kbID, lang string) queryClassification {
	useHyDE := false
	useMultiQuery := false
	heuristicVerdictName := "skipped" // enhance != "" path
	llmComplexityVerdict := "skipped" // heuristic short-circuited or path bypassed
	if enhance == "" {
		hv := ai.HeuristicComplexity(searchQuery)
		switch hv {
		case ai.ComplexitySimple:
			heuristicVerdictName = "simple"
		case ai.ComplexityComplex:
			heuristicVerdictName = "complex"
		default:
			heuristicVerdictName = "unknown"
		}
		if hv != ai.ComplexitySimple {
			isComplex, classifyErr := ai.ClassifyQueryComplexity(ctx, h.aiResolver, searchQuery, kbID, lang, ChatClassifyModel(ctx, h.siteConfigReader))
			switch {
			case classifyErr != nil:
				llmComplexityVerdict = "error"
			case isComplex:
				llmComplexityVerdict = "complex"
				useHyDE = true
				useMultiQuery = true
			default:
				llmComplexityVerdict = "simple"
			}
		}
	}

	isEnum := IsEnumerationQuery(searchQuery, lang)
	queryType := vector.QueryTypeLookup
	switch {
	case useHyDE && useMultiQuery:
		queryType = vector.QueryTypeComplexReasoning
	case isEnum:
		queryType = vector.QueryTypeEnumeration
	}
	observability.RecordQueryType(queryType)

	logctx.From(ctx).Info("rag.query_classification",
		"heuristic", heuristicVerdictName,
		"llm_complexity", llmComplexityVerdict,
		"is_enumeration", isEnum,
		"query_type", queryType,
	)

	return queryClassification{UseHyDE: useHyDE, UseMultiQuery: useMultiQuery, QueryType: queryType}
}

// assembleSystemPrompt loads the KB's system prompt — in the role the chat
// was started in, else the KB's active role — and prepends the
// session-memory and long-term-memory blocks when their respective
// gates are on. Returns the (possibly updated) context — the
// per-turn memory_write WriteCounter is attached when session memory
// is enabled so that goroutines spawned downstream (e.g. MCP tool
// dispatch) inherit the rate-limit counter.
//
// Order is intentional: durable longmem facts first, then per-chat
// session memory, then the KB prompt body, so the LLM reads identity
// facts before transient state.
func (h *Handler) assembleSystemPrompt(ctx context.Context, chatID, kbID, userID, lang, searchQuery string) (context.Context, string) {
	kbSystemPrompt := h.rolePrompt(ctx, kbID, chatID)

	if h.sessionMemory != nil && ChatSessionMemoryEnabled(ctx, h.siteConfigReader) {
		ctx = sessionmem.WithWriteCounter(ctx, sessionmem.NewWriteCounter())
		if chatID != "" {
			if mem, merr := h.sessionMemory.Get(ctx, chatID); merr != nil {
				logctx.From(ctx).Warn("session memory: read failed; proceeding without memory",
					"chat_id", chatID, "error", merr)
			} else if mp := sessionmem.FormatPrompt(mem, lang, 10); mp != "" {
				kbSystemPrompt = prependBlock(mp, kbSystemPrompt)
			}
		}
	}

	if h.longmemStore != nil && ChatLongmemEnabled(ctx, h.siteConfigReader) {
		topK := ChatLongmemRecallTopK(ctx, h.siteConfigReader)
		decayDays := ChatLongmemDecayDays(ctx, h.siteConfigReader)
		recalled := h.recallUserMemory(ctx, userID, kbID, searchQuery, topK, decayDays)
		if mp := longmem.FormatMemoriesForPrompt(recalled); mp != "" {
			kbSystemPrompt = prependBlock(mp, kbSystemPrompt)
		}
	}

	// Appended AFTER the KB body (unlike the prepended memory blocks):
	// tabular guidance is a lower-priority capability note, so the
	// operator's KB identity prompt stays at the top.
	if g := maybeTabularGuidance(ctx, h.siteConfigReader, h.tabularCatalog, kbID, lang); g != "" {
		if kbSystemPrompt == "" {
			kbSystemPrompt = g
		} else {
			kbSystemPrompt = kbSystemPrompt + "\n\n" + g
		}
	}

	return ctx, kbSystemPrompt
}

// rolePrompt is the KB's system prompt in the role of the chat; "" when there
// is none or it cannot be read.
func (h *Handler) rolePrompt(ctx context.Context, kbID, chatID string) string {
	if sp, err := h.store.GetChatSystemPrompt(ctx, kbID, chatID); err == nil && sp != nil {
		return *sp
	}
	return ""
}

// recallUserMemory picks between ANN-based RecallSemantic (T1-2) and
// the legacy recency-only Recall based on the
// chat_longmem_recall_semantic flag. The semantic path needs both
// the flag AND a non-empty searchQuery AND a working embedder; any
// of those failing falls back to Recall so the chat path always
// returns the user something. Failures emit one warning each.
//
// Note on QueryInstruction: ai.EncodeQuery applies the configured
// query-side asymmetric prefix (the Qwen3-Embedding instruction).
// The insert path uses ai.GenerateEmbedding (no prefix) so a fact
// stored as document-side embeds the same way chunks do. This keeps
// the asymmetric-encoding contract intact between chunks and
// memory.
func (h *Handler) recallUserMemory(ctx context.Context, userID, kbID, searchQuery string, topK, decayDays int) []longmem.Memory {
	useSemantic := ChatLongmemRecallSemantic(ctx, h.siteConfigReader) && strings.TrimSpace(searchQuery) != ""
	if useSemantic {
		emb, eerr := ai.EncodeQuery(ctx, h.aiResolver, searchQuery, "", kbID, nil)
		if eerr == nil && len(emb) > 0 {
			recalled, lerr := h.longmemStore.RecallSemantic(ctx, userID, kbID, emb, topK, decayDays)
			if lerr == nil {
				return recalled
			}
			// Dim mismatch or pool error — fall back to v1 and surface
			// the cause once. The error chain typically reads
			// "different vector dimensions" when the column hasn't
			// been migrated for the deployment's embedder.
			logctx.From(ctx).Warn("longmem: semantic recall failed; falling back to recency-only",
				"user_id", userID, "kb_id", kbID, "error", lerr)
		} else if eerr != nil {
			logctx.From(ctx).Warn("longmem: query embed failed; falling back to recency-only",
				"user_id", userID, "kb_id", kbID, "error", eerr)
		}
	}
	recalled, lerr := h.longmemStore.Recall(ctx, userID, kbID, topK, decayDays)
	if lerr != nil {
		logctx.From(ctx).Warn("longmem: recall failed; proceeding without long-term memory",
			"user_id", userID, "kb_id", kbID, "error", lerr)
		return nil
	}
	return recalled
}

// prependBlock returns block + "\n" + existing, or just block when
// existing is empty — the helper exists so the memory-injection paths
// don't repeat the same nil-handling logic.
func prependBlock(block, existing string) string {
	if existing == "" {
		return block
	}
	return block + "\n" + existing
}

// maybeTabularGuidance returns the Task-9 per-turn tabular-guidance snippet
// for the answer prompt: when the tabular master flag
// (chat_tabular_query_enabled) is on and the KB has materialized tables, the
// full per-KB catalog summary + rules (via prompts.TabularGuidance),
// optionally folding in chart-rendering rules when charts are also on; when
// only chart_tabular_charts_enabled is on, the pre-Task-9 chart-only
// snippet. Returns "" when neither flag is on, when cat is nil, or when the
// KB has no materialized tabular data. Fails closed on any catalog error (no
// guidance) so a transient DB issue never blocks the answer.
//
// R66: the token budget (ChatTabularGuidanceMaxTokens) is read and applied
// HERE, on every call, never inside cachedTabularCatalog — that decorator
// only memoizes ListByKB's raw []tabular.CatalogEntry for tabularCatalogTTL,
// not the compacted summary text. So a per-KB config override (or an
// operator changing the global default) takes effect on the very next turn,
// even for a KB whose catalog entries are still served from the 60s cache;
// there is no cache key to fold the budget into.

func maybeTabularGuidance(ctx context.Context, reader SiteConfigReader, cat TabularCatalogSummariser, kbID, lang string) string {
	master := ChatTabularQueryEnabled(ctx, reader)
	charts := ChatTabularChartsEnabled(ctx, reader)
	if !master && !charts {
		return ""
	}
	if cat == nil {
		return ""
	}
	has, err := cat.HasDataForKB(ctx, kbID)
	if err != nil {
		logctx.From(ctx).Warn("chat: tabular-catalog check failed; skipping tabular guidance",
			"kb_id", kbID, "error", err)
		return ""
	}
	if !has {
		return ""
	}

	if !master {
		// Master flag off, charts on (the only remaining case given the
		// "neither" check above): keep the pre-Task-9 chart-only snippet.
		return prompts.TabularGuidance(lang, "", true)
	}

	entries, err := cat.ListByKB(ctx, kbID)
	if err != nil {
		logctx.From(ctx).Warn("chat: tabular-catalog listing failed; skipping tabular guidance",
			"kb_id", kbID, "error", err)
		return ""
	}
	summary := tabular.CompactSchema(entries, nil, "", ChatTabularGuidanceMaxTokens(ctx, reader)).Text
	if summary == "" {
		// R41: HasDataForKB reported materialized tables, but the
		// compacted rendering came back empty. An empty catalogSummary
		// tells prompts.TabularGuidance to emit chart guidance only (or
		// nothing) — fall back to a placeholder line so the "## Tables"
		// rules block still renders.
		if lang == "de" {
			summary = "(keine Tabellen katalogisiert)"
		} else {
			summary = "(no tables catalogued)"
		}
	}
	return prompts.TabularGuidance(lang, summary, charts)
}

// tabularCatalogTTL bounds how long cachedTabularCatalog reuses a KB's
// ListByKB result before re-reading the catalog. maybeTabularGuidance runs
// on every complex_reasoning chat turn of every KB, but the catalog only
// changes when a spreadsheet file is ingested or deleted — a minute of
// staleness costs at most a one-turn-late pickup of a fresh upload.
const tabularCatalogTTL = 60 * time.Second

type tabularCatalogCacheEntry struct {
	entries []tabular.CatalogEntry
	at      time.Time
}

// cachedTabularCatalog wraps a TabularCatalogSummariser so ListByKB results
// are memoized per KB for tabularCatalogTTL. HasDataForKB passes straight
// through the embedded interface — it's already a cheap indexed EXISTS
// query, so caching it separately isn't worth the staleness. now is
// injectable for tests; WithTabularCatalog wires time.Now in production.
type cachedTabularCatalog struct {
	TabularCatalogSummariser
	now func() time.Time
	m   sync.Map // kbID -> tabularCatalogCacheEntry
}

func newCachedTabularCatalog(c TabularCatalogSummariser, now func() time.Time) *cachedTabularCatalog {
	return &cachedTabularCatalog{TabularCatalogSummariser: c, now: now}
}

func (c *cachedTabularCatalog) ListByKB(ctx context.Context, kbID string) ([]tabular.CatalogEntry, error) {
	now := c.now()
	if v, ok := c.m.Load(kbID); ok {
		if e, ok := v.(tabularCatalogCacheEntry); ok && now.Sub(e.at) < tabularCatalogTTL {
			return e.entries, nil
		}
	}
	entries, err := c.TabularCatalogSummariser.ListByKB(ctx, kbID)
	if err != nil {
		return nil, err
	}
	c.m.Store(kbID, tabularCatalogCacheEntry{entries: entries, at: now})
	return entries, nil
}

// resolveReasoningLevel returns the effective reasoning level for this
// turn: "" when reasoning is disabled, or the explicit ReasoningLevel
// (defaulting to "medium" when reasoning is enabled but unspecified).
func resolveReasoningLevel(body sendMessageRequest) string {
	if !body.ReasoningEnabled {
		return ""
	}
	if body.ReasoningLevel == "" {
		return "medium"
	}
	return body.ReasoningLevel
}

// turnReasoningLevel is the reasoning level of a turn in chatID of kbID: the
// one the request asked for (resolveReasoningLevel), raised to "medium" when
// the role the chat answers in requires reasoning (kbbehavior.ReasoningLevelFor).
// A failed read keeps the requested level.
func (h *Handler) turnReasoningLevel(ctx context.Context, body sendMessageRequest, kbID, chatID string) string {
	level := resolveReasoningLevel(body)
	if level != "" || kbID == "" {
		return level
	}
	required, err := h.store.ChatRoleRequiresReasoning(ctx, kbID, chatID)
	if err != nil {
		logctx.From(ctx).Warn("chat.send: reading whether the role requires reasoning failed; using the turn's level",
			"error", err, "chat_id", chatID, "kb_id", kbID)
		return level
	}
	return kbbehavior.ReasoningLevelFor(level, required)
}

// resolveGraphRouting computes the AP-C4 graph-traversal decision and
// the matched subgraph chunk IDs. Telemetry: emits
// `rag_graph_routing_chunks_injected_total` with the appropriate
// outcome bucket when the gate fired but injection produced nothing
// (no chunks resolved, or chunk-injection sub-flag disabled). The
// "happy path" — gate fired AND chunks resolved AND injection on —
// records inside the search pipeline via SearchOptions.GraphChunkIDs.
func (h *Handler) resolveGraphRouting(ctx context.Context, kbID, searchQuery, queryType string) (GraphTraversalDecision, []string, map[string]int) {
	graphDec := NeedsGraphTraversal(ctx, h.kgStore, h.siteConfigReader, kbID, searchQuery, queryType)
	// HippoRAG-2 recognition memory: refine PPR seeds before chunk resolution.
	// Scoped to ppr mode so neighbours/paths modes are unaffected. Best-effort.
	if graphDec.Fired &&
		ChatGraphRoutingPathMode(ctx, h.siteConfigReader) == "ppr" &&
		ChatGraphRoutingPPRTripleFilterEnabled(ctx, h.siteConfigReader) {
		fn := func(c context.Context, prompt, system, kb, model string, spec *ai.StructuredSpec) (string, error) {
			res, gerr := ai.GenerateCompletionStructured(c, h.aiResolver, prompt, system, kb, model, spec)
			if gerr != nil {
				return "", gerr
			}
			return res.Content, nil
		}
		graphDec.MatchedEntities = refineSeedsWithTripleFilter(
			ctx, fn, h.kgStore, kbID, searchQuery,
			ChatGraphRoutingPPRTripleFilterModel(ctx, h.siteConfigReader),
			ChatGraphRoutingPPRTripleFilterMaxTriples(ctx, h.siteConfigReader),
			graphDec.MatchedEntities,
		)
	}
	graphChunkIDs := ResolveGraphChunksIfEnabled(ctx, h.kgStore, h.siteConfigReader, kbID, graphDec)

	// Bridge-evidence reranking: tally chunks lying on KG paths between the
	// (post-triple-filter) matched entities, so the search pipeline can boost
	// multi-hop bridge chunks. Inert when the flag is off (nil tally → no boost).
	//
	// Known minor redundancy: when path_mode=="paths" AND inject_chunks is on,
	// ResolveGraphChunksIfEnabled above already ran bridgeChunkTally internally
	// (resolveGraphChunksPaths). Re-running it here with the same entities
	// double-queries PathChunks in that specific both-on operator config. Left
	// as-is (bounded: ≤ N² pairs, disconnected pairs short-circuit; both flags
	// default off) rather than thread the tally back through the mode-dispatch
	// switch (8+ call sites). Revisit if both features ship enabled by default.
	var bridgeChunks map[string]int
	if graphDec.Fired && ChatGraphRoutingBridgeRerankEnabled(ctx, h.siteConfigReader) {
		bridgeChunks = bridgeChunkTally(ctx, h.kgStore, h.siteConfigReader, kbID,
			graphDec.MatchedEntities, ChatGraphRoutingMaxChunks(ctx, h.siteConfigReader))
	}

	if graphDec.Fired && len(graphChunkIDs) == 0 && ChatGraphRoutingInjectChunks(ctx, h.siteConfigReader) {
		observability.RecordGraphRoutingChunksInjected("no_chunks", 0)
	} else if graphDec.Fired && !ChatGraphRoutingInjectChunks(ctx, h.siteConfigReader) {
		observability.RecordGraphRoutingChunksInjected("skipped_disabled", 0)
	}
	return graphDec, graphChunkIDs, bridgeChunks
}

// chatResponseParams carries the state shared between the streaming
// and non-streaming response writers. Extracted as a struct because
// the alternative — a 12-argument function — obscures the per-call
// pipeline data the writers need.
type chatResponseParams struct {
	// The orchestrator is non-nil on the multi-step path, including the
	// default two-step research run whose orchestrator value is empty.
	deepOrchestrator   *Orchestrator
	span               trace.Span
	chatID             string
	kbID               string
	lang               string
	userMessage        string
	reasoningLevel     string
	webSearch          *bool
	userMsgID          string
	chatCtx            *ChatContext
	bufferedTrajectory []map[string]any
	chatStartTime      time.Time
	// history is the recent-conversation block passed to the answer LLM
	// (ai.BuildAnswerMessages). Nil when chat_answer_history_enabled is off
	// or the chat has no prior turns.
	history []ai.ChatHistoryEntry
	// agentMode overrides the mode recorded in agent_decisions; empty means
	// the legacy "crag" (standard path).
	agentMode string
	// policyRule is the chat_orchestrator_policy rule index that pinned this
	// turn's route (W6-R6), recorded on the agent_decisions row. nil means
	// the flag ladder decided (no rule matched, a prefer rule's flag was
	// off, or the policy is empty). The standard-path constructor passes
	// standardPathPolicyRule(turnPol, deepChatAttempted) — a non-nil rule
	// index when a "force standard" (or matched "prefer standard") rule
	// pinned this turn AND the deep-chat dispatch was never attempted for
	// it; the deep-chat constructor records its own rule separately via
	// recordAgentDecision inside tryDeepChat.
	policyRule *int
	// queryType is the classifier's verdict for this turn (cls.QueryType),
	// used by the per-route answer-tool allowlist (W6-R8,
	// chat_answer_tools_by_route). Empty on handleTransformFollowUp, which
	// skips retrieval/classification entirely — resolveAnswerToolsRoute
	// treats an empty query type as FULLY RESTRICTED (not "no restriction")
	// whenever chat_answer_tools_by_route configures at least one route, so
	// an unclassified turn can never be a classification-based escape hatch
	// around an operator's restriction.
	queryType string
	// isGlobalSynthesis mirrors IsGlobalSynthesisQuery(searchQuery) at
	// construction time; the "global_synthesis" route key wins over
	// queryType's own entry only when this is true. False (the zero value)
	// on handleTransformFollowUp for the same reason as queryType above.
	isGlobalSynthesis bool
	// library marks a KB-less library chat turn (P3-R5): kbID is "" and the
	// writers skip everything KB-bound — source-date enrichment, answer-time
	// tools, the KB post-response pipeline (longmem, tabular log, factcheck,
	// verifier, refine, RAGAS) and the agent_decisions row. Frames, the
	// degenerate guard, history, citation validation, follow-up questions
	// and [DONE] stay. False everywhere on the KB paths.
	library bool
	// topicAgent, when non-nil, answers the turn with the topic agent
	// (chat_topic_agent_enabled) instead of the answer model; its
	// Instruction, History and Question are filled from shapeAnswer here.
	// nil on every other path.
	topicAgent *topicAgentParams
	// topicInline is how many leading sources are inlined topic rule files:
	// whole documents, so their streamed and stored Content is capped (R8).
	topicInline int
	// topicAgentOut receives the agent's result for the turn log; may be nil.
	topicAgentOut *topicAgentTurn
	// normalCtx is the search result as the normal answer reads it, for a
	// question turn whose agent got no answer (withNormalAnswer); nil elsewhere.
	normalCtx *ChatContext
	// checks is what the post-response tasks of a topic-agent question turn
	// judge and judge by; nil elsewhere.
	checks *answerChecks
}

// handleTransformFollowUp answers a transform follow-up ("kannst du das als
// Tabelle erstellen?") without any retrieval: the system prompt embeds the
// previous AI answer verbatim (BuildTransformChatContext) and the sources of
// that answer are carried over. The previous answer is excluded from the
// answer-history block — it is already in the system prompt in full, while
// the history block caps each message.
func (h *Handler) handleTransformFollowUp(
	ctx context.Context,
	w http.ResponseWriter,
	body sendMessageRequest,
	chatID, kbID, lang, userID string,
	anchor turnAnchor,
	prev *MessageRow,
	convRows []MessageRow,
	stream *chatStream,
) error {
	ctx, kbSystemPrompt := h.assembleSystemPrompt(ctx, chatID, kbID, userID, lang, body.Message)
	prior := *prev
	prior.Content = promptHistoryContent(prior)
	chatCtx := BuildTransformChatContext(prior, kbSystemPrompt, lang)

	logctx.From(ctx).Info("rag.transform_followup.dispatch",
		"prev_message_id", prev.ID,
		"prev_answer_len", len(prev.Content),
		"source_count", len(chatCtx.Sources))

	userMsg, err := h.resolveTurnUserMessage(ctx, AddMessageParams{
		ChatID:  chatID,
		Role:    "user",
		Content: body.Message,
	}, anchor)
	if err != nil {
		logctx.From(ctx).Error("chat.send: save user message (transform)", "error", err, "chat_id", chatID, "kb_id", kbID)
		return stream.pipelineError(ctx, w, "failed to save user message", err)
	}

	var bufferedTrajectory []map[string]any
	if stream != nil {
		emitTrajectory(func(d map[string]any) { bufferedTrajectory = append(bufferedTrajectory, d) },
			TrajectoryEvent{
				Stage:    "decision",
				Decision: "transform_followup",
				Reason:   "reformat previous answer; retrieval skipped",
			}, nil)
	}

	rp := chatResponseParams{
		span:               trace.SpanFromContext(ctx),
		chatID:             chatID,
		kbID:               kbID,
		lang:               lang,
		userMessage:        body.Message,
		reasoningLevel:     h.turnReasoningLevel(ctx, body, kbID, chatID),
		webSearch:          body.WebSearch,
		userMsgID:          userMsg.ID,
		chatCtx:            chatCtx,
		bufferedTrajectory: bufferedTrajectory,
		chatStartTime:      time.Now(),
		history:            h.answerHistory(ctx, historyRowsExcluding(convRows, prev.ID)),
		agentMode:          "transform_followup",
	}
	if stream != nil {
		return h.executeStreamingAnswer(ctx, stream, rp)
	}
	h.writeJSONResponse(ctx, w, rp)
	return nil
}

// lowConfidence is the "fewer than 3 sources" retrieval signal. A library turn
// is not retrieval — a full-text context legitimately has one source per page
// or file — so it never counts as low confidence.
func (p chatResponseParams) lowConfidence(sourceCount int) bool {
	return !p.library && sourceCount < 3
}

// librarySourceSnippetRunes caps each library source's Content in the copy
// that is streamed and persisted. A library context is whole pages, so the
// uncapped pool would put megabytes into the opening SSE frame,
// messages.sources and every message reload.
const librarySourceSnippetRunes = 600

// wireSources returns the sources to stream and persist: on a library turn a
// copy with every Content capped to librarySourceSnippetRunes, on a KB turn
// capWireSources (only chat attachments are capped; a turn without any keeps
// its own slice). Citation validation keeps reading the full in-memory
// p.chatCtx.Sources.
func (p chatResponseParams) wireSources() []ChatSource {
	if !p.library {
		out := capWireSources(p.chatCtx.Sources)
		if p.topicInline > 0 {
			out = capLeadingSources(out, p.topicInline)
		}
		return out
	}
	out := make([]ChatSource, len(p.chatCtx.Sources))
	copy(out, p.chatCtx.Sources)
	for i := range out {
		out[i].Content = truncateRunes(out[i].Content, librarySourceSnippetRunes)
	}
	return out
}

// capWireSources returns sources with the Content of every user-file source
// (a KB turn's chat attachments) capped to
// librarySourceSnippetRunes: those carry whole documents, which would
// otherwise go into the opening SSE frame, messages.sources and every reload.
// A slice without such a source is returned as is (byte-identical KB turns).
func capWireSources(sources []ChatSource) []ChatSource {
	capped := false
	for _, s := range sources {
		if s.IsOwnFile() {
			capped = true
			break
		}
	}
	if !capped {
		return sources
	}
	out := make([]ChatSource, len(sources))
	copy(out, sources)
	for i := range out {
		if out[i].IsOwnFile() {
			out[i].Content = truncateRunes(out[i].Content, librarySourceSnippetRunes)
		}
	}
	return out
}

// capLeadingSources returns a copy of sources whose first n entries have
// their Content capped to librarySourceSnippetRunes.
func capLeadingSources(sources []ChatSource, n int) []ChatSource {
	out := make([]ChatSource, len(sources))
	copy(out, sources)
	for i := range out[:min(n, len(out))] {
		out[i].Content = truncateRunes(out[i].Content, librarySourceSnippetRunes)
	}
	return out
}

// enrichResponseSources stamps freshness dates onto the turn's sources. A
// library turn has no `files` rows to look up (its sources carry UserFileID,
// never FileID), so it is skipped there (P3-R5).
func (h *Handler) enrichResponseSources(ctx context.Context, p chatResponseParams) {
	if p.library {
		return
	}
	enrichSourceDates(ctx, h.fileDates, p.chatCtx.Sources)
}

// runResponsePostTasks runs the post-response pipeline for the writers: the
// full KB pipeline, or for a library turn only its KB-independent part
// (follow-up questions + citation validation, P3-R5).
func (h *Handler) runResponsePostTasks(ctx context.Context, p chatResponseParams, answer, aiMsgID string, emit func(map[string]any)) ([]string, *MessageVerification, string) {
	if p.library {
		followUps, verification := h.runLibraryPostResponseTasks(ctx, p.userMessage, answer, p.lang, aiMsgID, p.chatCtx.Sources)
		return followUps, verification, ""
	}
	contextText := p.chatCtx.Context
	if p.checks != nil {
		answer, contextText = p.checks.answer, p.checks.evidence
		// For the refine gate; runPostResponseTasks keeps the values of ctx,
		// sync and async.
		ctx = context.WithValue(ctx, answerChecksKey{}, p.checks)
	}
	return h.runPostResponseTasks(ctx, p.userMessage, answer, contextText, p.kbID, p.lang, aiMsgID, p.chatCtx.Sources, emit, p.chatCtx.TabularTrace)
}

// writeStreamingResponse attaches a request-bound HTTP stream for library chat.
func (h *Handler) writeStreamingResponse(ctx context.Context, w http.ResponseWriter, p chatResponseParams) {
	_ = h.executeStreamingAnswer(ctx, &chatStream{w: w}, p)
}

// withNormalAnswer is the topic-agent question turn p as a normal turn: the
// same first search, without the agent.
func (p chatResponseParams) withNormalAnswer() chatResponseParams {
	p.topicAgentOut.answeredNormally = true
	cc := *p.normalCtx
	cc.Sources = p.chatCtx.Sources // the same ones, with their dates
	p.chatCtx, p.normalCtx = &cc, nil
	p.agentMode, p.topicAgent, p.topicAgentOut = "", nil, nil
	return p
}

// sourceNumbers is the set of the sources' citation numbers.
func sourceNumbers(sources []ChatSource) map[int]bool {
	out := make(map[int]bool, len(sources))
	for _, s := range sources {
		out[s.Index] = true
	}
	return out
}

// executeStreamingAnswer shares answer generation, the guard, persistence
// and post-response work across the standard and orchestrator paths.
//
// A topic-agent turn (p.topicAgent) whose agent cannot be built returns an
// error wrapping errTopicAgentNotStarted having written nothing (no frame,
// no [DONE]), so the caller can answer on the standard path. Once the agent
// started, every failure ends the turn like a failed stream, except on a
// question turn without an answer (errTopicAgentEmpty: the model stayed empty
// or a call failed before its text was shown): that one gets the normal answer
// from the first search.
func (h *Handler) executeStreamingAnswer(ctx context.Context, stream *chatStream, p chatResponseParams) (err error) {
	stream.start(ctx)
	defer func() {
		if errors.Is(err, errTopicAgentNotStarted) {
			return // the caller answers the turn on the standard path
		}
		stream.done(ctx)
		stream.stop()
	}()
	deep := p.deepOrchestrator != nil

	// Legacy deep chat replays its progress before opening metadata. The
	// standard path has always replayed it after the opening frames.
	if deep && !stream.live {
		for _, evt := range p.bufferedTrajectory {
			stream.emit(ctx, evt)
		}
	}
	if !deep {
		h.enrichResponseSources(ctx, p)
	}
	// Attached documents join the sources before they go out (attachments.go).
	var attachmentEvents []map[string]any
	turnDocumentsFrom(ctx).ensureSources(ctx, p.chatCtx, p.history, p.userMessage,
		func(d map[string]any) { attachmentEvents = append(attachmentEvents, d) })
	sources := p.wireSources()
	enhancedQuery := p.chatCtx.EnhancedQuery
	systemPrompt := p.chatCtx.SystemPrompt

	openTurn := func() {
		stream.writeOpeningFrames(ctx, sources, enhancedQuery, p.chatID, p.userMsgID, p.chatCtx.Conflicts)
		for _, evt := range attachmentEvents {
			stream.emit(ctx, evt)
		}

		// Replay any trajectory events that were buffered during
		// PrepareChatContext (CRAG branch decisions, etc.) so the
		// frontend's reasoning panel sees them in order. An early-opened turn
		// already streamed them live.
		if !deep && !stream.live {
			for _, evt := range p.bufferedTrajectory {
				stream.emit(ctx, evt)
			}
		}
	}
	// The topic agent opens the turn once it is built: until then the turn
	// may still go to the standard path, which opens it itself.
	if p.topicAgent == nil {
		openTurn()
	}

	// Stream AI completion. Mirror the tryDeepChat branch's conditional
	// so lookup/enumeration queries also get answer-time tool calling
	// when chat_answer_tools_enabled is on. The legacy ai.StreamCompletion
	// path runs byte-identically when the flag is off.
	streamStart := time.Now()
	var responseBuf, reasoningBuf strings.Builder
	// Degenerate-run guard (W5-R4) — same wiring as the orchestrator tail in
	// tryDeepChat: only the completion runs under the cancellable child ctx,
	// so a guard cancel ends generation without disturbing the SSE writes,
	// the AddMessage or the post-response tasks that follow.
	genCtx, cancelGen := context.WithCancel(ctx)
	defer cancelGen()
	guard := newAnswerGuard(ChatAnswerDegenerateRunLimit(ctx, h.siteConfigReader), p.lang, "web", cancelGen)
	path := ttftPathForResponse(p)
	if deep {
		path = ttftPathForOrchestrator(*p.deepOrchestrator)
	}
	ttft := newTTFTRecorder(ctx, path, streamStart)
	streamEmit := newGuardedEmit(guard, &responseBuf, &reasoningBuf,
		func(s string) { ttft.mark(); stream.emit(ctx, map[string]string{"content": s}) },
		func(s string) { ttft.mark(); stream.emit(ctx, map[string]string{"reasoning": s}) },
	)
	answerModel := h.answerModel(ctx, p.kbID)
	var agentRes topicAgentResult
	fellBack := false // the normal answer takes the place of the agent's
	answerAt := 0     // where that answer begins in responseBuf, after a preamble
	if p.topicAgent != nil {
		// The time limit of an async turn is the runner's. A normal answer in
		// place of the agent's gets what is left.
		if stream.async == nil {
			var cancel context.CancelFunc
			genCtx, cancel = context.WithTimeout(genCtx, h.topicAgentTimeLimit(ctx))
			defer cancel()
		}
		var aerr error
		agentRes, aerr = h.streamTopicAgentAnswer(ctx, genCtx, stream, p, systemPrompt, openTurn, streamEmit)
		if aerr != nil && !guard.tripped() {
			if cerr := ctx.Err(); cerr != nil {
				// The turn was cancelled (client gone, async cancel): end
				// it, do not answer it again on the standard path.
				return stream.fail(ctx, "AI stream interrupted", cerr)
			}
			if errors.Is(aerr, errTopicAgentNotStarted) {
				return aerr // nothing written yet
			}
			if !errors.Is(aerr, errTopicAgentEmpty) || p.normalCtx == nil {
				logctx.From(ctx).Error("chat.send: run topic agent", "error", aerr, "chat_id", p.chatID, "kb_id", p.kbID)
				return stream.fail(ctx, "failed to run AI stream", aerr)
			}
			logctx.From(ctx).Warn("chat.topic_agent.normal_answer", "error", aerr, "chat_id", p.chatID, "kb_id", p.kbID)
			p, fellBack = p.withNormalAnswer(), true
			systemPrompt = p.chatCtx.SystemPrompt
			first, idle := h.topicAgent.silenceLimits()
			genCtx = ai.WithStreamIdleLimit(genCtx, first, idle)
			if len(agentRes.Sources) > 0 {
				// The client has the agent's sources, too; this answer cites
				// only the first search's.
				stream.emit(ctx, map[string]any{"sources": sources})
				agentRes = topicAgentResult{}
			}
			if preamble := responseBuf.String(); preamble != "" {
				// It stays, a blank line before the answer, but cites no
				// source that this answer does not have.
				kept := stripCitationMarkersExcept(preamble, sourceNumbers(p.chatCtx.Sources))
				if kept != preamble {
					responseBuf.Reset()
					responseBuf.WriteString(kept)
					guard.sentBytes = len(kept)
					stream.emit(ctx, map[string]string{"replaceText": kept})
				}
				if strings.TrimSpace(kept) != "" {
					streamEmit(ai.StreamEvent{Content: "\n\n"})
				}
				answerAt = responseBuf.Len()
			}
		}
		// Retrieved chunks the agent cited from join the sources after the
		// turn's own (topicAgentRun.numberChunks numbered them so).
		if len(agentRes.Sources) > 0 {
			enrichSourceDates(ctx, h.fileDates, agentRes.Sources)
			p.chatCtx.Sources = append(p.chatCtx.Sources, agentRes.Sources...)
			sources = p.wireSources()
			stream.emit(ctx, map[string]any{"sources": sources})
		}
	}
	// A library turn never gets answer-time tools (P3-R5): every catalog tool
	// is KB-scoped, and kbID is "" there; answerToolsForTurn enforces it.
	// answerToolsForTurn resolves the base catalog (admin flag and/or the
	// user's per-turn webSearch switch) and then the per-route allowlist
	// (W6-R8), narrowing dispatcher and catalog together so the catalog
	// projection and the dispatch boundary can never drift apart.
	// The topic agent brings its own tools.
	var answerTools answerToolSet
	var useAnswerTools bool
	if p.topicAgent == nil {
		answerTools, useAnswerTools = h.answerToolsForTurn(ctx, answerToolsInput{
			kbID:              p.kbID,
			lang:              p.lang,
			queryType:         p.queryType,
			isGlobalSynthesis: p.isGlobalSynthesis,
			webSearch:         p.webSearch,
			library:           p.library,
		}, func(pl map[string]any) { stream.emit(ctx, pl) })
	}
	catalog := answerTools.catalog
	// A route restriction can filter the catalog down to empty; running the
	// tool loop with zero tools would be pointless scaffolding, so that case
	// falls through to the plain streaming answer below instead.
	runAnswerTools := shouldRunAnswerToolsLoop(useAnswerTools, catalog)
	switch {
	case p.topicAgent != nil: // answered above
	case runAnswerTools:
		answerTrace := answerToolSteps(func(pl map[string]any) { stream.emit(ctx, pl) })
		shapedSystem, shapedHistory, shapedQuestion := shapeAnswer(ctx, p.chatCtx, answerTools.systemPrompt(systemPrompt), p.history, p.userMessage)
		err := RunAnswerWithTools(genCtx, AnswerToolsParams{
			AIResolver:      h.aiResolver,
			KbID:            p.kbID,
			ChatID:          p.chatID,
			SystemPrompt:    shapedSystem,
			UserPrompt:      shapedQuestion,
			History:         shapedHistory,
			Tools:           catalog,
			Dispatcher:      answerTools.dispatcher,
			MaxRounds:       ChatAnswerToolsMaxRounds(ctx, h.siteConfigReader),
			ReasoningEffort: p.reasoningLevel,
			Temperature:     ChatAnswerTemperature(ctx, h.siteConfigReader),
		}, streamEmit, answerTrace)
		// A guard trip cancels genCtx, which the tool loop reports as a
		// context error — a deliberate abort with a usable answer behind it,
		// not a stream failure. Only a real error bails.
		if err != nil && !guard.tripped() {
			logctx.From(ctx).Error("chat.send: run answer-tools", "error", err, "chat_id", p.chatID, "kb_id", p.kbID)
			return stream.fail(ctx, "failed to run AI stream", err)
		}
	default:
		shapedSystem, shapedHistory, shapedQuestion := shapeAnswer(ctx, p.chatCtx, systemPrompt, p.history, p.userMessage)
		events, err := ai.StreamCompletionWithHistory(genCtx, h.aiResolver, shapedHistory, shapedQuestion, shapedSystem, p.kbID, p.reasoningLevel, ChatAnswerTemperature(ctx, h.siteConfigReader))
		if err != nil {
			logctx.From(ctx).Error("chat.send: start AI stream", "error", err, "chat_id", p.chatID, "kb_id", p.kbID)
			return stream.fail(ctx, "failed to start AI stream", err)
		}
		var streamErr error
		for event := range events {
			if event.Done {
				streamErr = event.Err
				break
			}
			streamEmit(ai.StreamEvent{Content: event.Content, Reasoning: event.Reasoning})
			if guard.tripped() {
				// genCtx is already cancelled; stop consuming instead of
				// waiting for the provider's terminal event (which would
				// arrive carrying context.Canceled).
				break
			}
		}
		if streamErr != nil && !guard.tripped() {
			// Mid-stream abort (connection reset, oversized SSE frame): the
			// buffered content is truncated. Surface the error and bail
			// instead of persisting it as a complete AI message.
			logctx.From(ctx).Error("chat.send: AI stream aborted mid-answer", "error", streamErr, "chat_id", p.chatID, "kb_id", p.kbID)
			return stream.fail(ctx, "AI stream interrupted", streamErr)
		}
	}
	// The event that reports an expired context can get lost with it, and the
	// fallback has a deadline that ctx does not have: half an answer must not
	// pass for a whole one.
	if fellBack && !guard.tripped() && genCtx.Err() != nil {
		logctx.From(ctx).Error("chat.send: normal answer out of time", "chat_id", p.chatID, "kb_id", p.kbID)
		return stream.fail(ctx, "AI stream interrupted", genCtx.Err())
	}
	// A preamble alone, or nothing at all, is no answer.
	if fellBack && !guard.tripped() && strings.TrimSpace(responseBuf.String()[answerAt:]) == "" {
		logctx.From(ctx).Error("chat.send: normal answer is empty, too", "chat_id", p.chatID, "kb_id", p.kbID)
		return stream.fail(ctx, "failed to run AI stream", errors.New("empty answer"))
	}

	fullResponse := responseBuf.String()
	if guard.tripped() {
		// Strip the run from the persisted answer, append the notice, and
		// stream that notice as the final content frame so the user sees why
		// the answer stops. The turn completes normally from here.
		guarded, appended := guard.finish(fullResponse)
		fullResponse = guarded
		if stream.async != nil {
			stream.emit(ctx, map[string]string{"replaceText": fullResponse})
		} else {
			stream.emit(ctx, map[string]string{"content": appended})
		}
		guard.recordTrajectory(func(pl map[string]any) { stream.emit(ctx, pl) })
		logctx.From(ctx).Warn("chat.send: degenerate answer run truncated",
			"chat_id", p.chatID, "kb_id", p.kbID,
			"limit", guard.tracker.Limit(), "run_length", guard.tracker.RunLength())
	}
	var answerFiles []string // written by the topic agent's code
	if p.topicAgent != nil {
		answer := fullResponse
		fullResponse, answerFiles = h.finishTopicAgentAnswer(ctx, stream, p, answer, agentRes)
		if p.topicAgent.Questions {
			p.checks = newAnswerChecks(ctx, p, answer, agentRes, fullResponse != answer)
		}
	}

	toolCallsThisTurn := 0
	if rec := ToolCallRecorderFromContext(ctx); rec != nil {
		toolCallsThisTurn = len(rec.Snapshot())
	}
	completionFields := []any{
		"stage", "llm_completion",
		"answer_len", len(fullResponse),
		"reasoning_len", reasoningBuf.Len(),
		"reasoning_level", p.reasoningLevel,
		"source_count", len(sources),
		"low_confidence", p.lowConfidence(len(sources)),
		"stream", true,
		// answer_tools_path means "the tool loop actually ran" (W6-R8
		// fix round 1), not merely "tools were configured" — a route
		// restriction (or fix-round-2's unknown-query-type case) can
		// leave useAnswerTools true while this is false.
		"answer_tools_path", runAnswerTools,
		"web_search_requested", webSearchLogValue(p.webSearch),
		"tool_calls", toolCallsThisTurn,
	}
	if deep {
		completionFields = append(completionFields, "deep_chat", true)
	} else {
		p.span.SetAttributes(attribute.Int("chat.source_count", len(sources)), attribute.Int("chat.answer_len", len(fullResponse)))
	}
	logctx.From(ctx).Info("rag.completion", append(completionFields, ttft.logFields()...)...)
	observability.RecordCompletion(true, time.Since(streamStart).Seconds())
	if p.lowConfidence(len(sources)) {
		observability.RecordLowConfidence()
	}

	var reasoningPtr *string
	if reasoningBuf.Len() > 0 {
		fullReasoning := reasoningBuf.String()
		reasoningPtr = &fullReasoning
	}
	steps := trajectoryRecorderFrom(ctx)
	// How long the turn worked, stored as its step (the live header counts on the client clock).
	steps.recordWorked()
	savedSteps := steps.count()
	answer := AddMessageParams{
		ChatID:          p.chatID,
		Role:            "ai",
		Content:         fullResponse,
		Sources:         sources,
		Reasoning:       reasoningPtr,
		ParentMessageID: &p.userMsgID,
		Conflicts:       ConflictsForWire(p.chatCtx.Conflicts),
		Trajectory:      steps.stored(),
		Diagnostics:     completionDiagnostics(answerModel, streamStart),
		AttachmentIDs:   answerFiles,
	}
	if deep || stream.async != nil {
		answer.StructuredTable = p.chatCtx.StructuredTable
	}
	postCtx, answerID, err := stream.saveAnswer(ctx, h.store, answer)
	if err != nil {
		logctx.From(ctx).Error("chat.send: save AI message (stream)", "error", err, "chat_id", p.chatID, "kb_id", p.kbID)
		return stream.fail(ctx, "failed to save AI message", err)
	}

	stream.emit(postCtx, map[string]string{"aiMessageId": answerID})
	if answer.StructuredTable != nil {
		stream.emit(postCtx, map[string]any{"structuredTable": answer.StructuredTable})
	}

	// Follow-ups, verification and refinement use the existing post-response
	// budget, with the same sink as generation.
	emit := func(pl map[string]any) { stream.emit(postCtx, pl) }
	followUps, verification, _ := h.runResponsePostTasks(postCtx, p, fullResponse, answerID, emit)
	if p.library && len(followUps) > 0 {
		stream.emit(postCtx, map[string]any{"followUpQuestions": followUps})
	}
	if verification != nil {
		stream.emit(postCtx, map[string]any{"verification": verification})
	}
	if stream.async == nil {
		h.persistLateTrajectory(postCtx, answerID, savedSteps)
		if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
			if err := h.store.UpdateMessageTraceID(ctx, answerID, sc.TraceID().String()); err != nil {
				logctx.From(ctx).Warn("failed to persist message trace_id", "messageId", answerID, "error", err)
			}
		}
	} else {
		var late []TrajectoryEvent
		if steps.count() > savedSteps {
			late = steps.stored()
		}
		if late != nil || verification != nil {
			stream.async.sink.SetPostAnswerWriter(func(ctx context.Context, tx pgx.Tx, id string) error {
				return stream.async.messages.SettleTurnMetadata(ctx, tx, id, verification, late)
			})
		}
	}
	if deep {
		h.recordDeepPathDecision(postCtx, p, streamStart)
	} else {
		h.recordStandardPathDecision(postCtx, p, p.bufferedTrajectory)
	}
	return nil
}

// writeJSONResponse handles the non-streaming JSON branch of
// SendMessage: generates the AI completion, persists the AI message,
// runs post-response tasks, and writes a single JSON response. The
// non-streaming path returns refinedAnswer when AP-A1 produced one
// (no painted-text mismatch concern since there's no SSE channel).
func (h *Handler) writeJSONResponse(ctx context.Context, w http.ResponseWriter, p chatResponseParams) {
	// Same one-shot enrichment as the streaming branch — see there.
	h.enrichResponseSources(ctx, p)
	turnDocumentsFrom(ctx).ensureSources(ctx, p.chatCtx, p.history, p.userMessage, nil)
	sources := p.wireSources()
	enhancedQuery := p.chatCtx.EnhancedQuery
	systemPrompt := p.chatCtx.SystemPrompt

	nonStreamStart := time.Now()
	shapedSystem, shapedHistory, shapedQuestion := shapeAnswer(ctx, p.chatCtx, systemPrompt, p.history, p.userMessage)
	genCtx := ctx
	if p.reasoningLevel == "" {
		// Reasoning off means off: a reasoning-flagged model thinks by default.
		genCtx = ai.WithoutThinking(ctx)
	}
	answerModel := h.answerModel(ctx, p.kbID)
	result, err := ai.GenerateAnswer(genCtx, h.aiResolver, shapedHistory, shapedQuestion, shapedSystem, p.kbID, p.reasoningLevel)
	if err != nil {
		logctx.From(ctx).Error("chat.send: generate completion", "error", err, "chat_id", p.chatID, "kb_id", p.kbID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to generate response")
		return
	}
	// Degenerate-run guard, post hoc (W5-R4): nothing to abort on a
	// non-streaming completion, but the answer must not be persisted or
	// returned with the run in it.
	if guarded, appended := GuardAnswerText(ctx, h.siteConfigReader, result.Content, p.lang, "web"); appended != "" {
		logctx.From(ctx).Warn("chat.send: degenerate answer run stripped (non-streaming)",
			"chat_id", p.chatID, "kb_id", p.kbID)
		result.Content = guarded
	}

	logctx.From(ctx).Info("rag.completion",
		"stage", "llm_completion",
		"answer_len", len(result.Content),
		"reasoning_len", len(result.Reasoning),
		"source_count", len(sources),
		"low_confidence", p.lowConfidence(len(sources)),
		"stream", false,
	)
	p.span.SetAttributes(
		attribute.Int("chat.source_count", len(sources)),
		attribute.Int("chat.answer_len", len(result.Content)),
	)
	observability.RecordCompletion(false, time.Since(nonStreamStart).Seconds())
	if p.lowConfidence(len(sources)) {
		observability.RecordLowConfidence()
	}

	var reasoningPtr *string
	if result.Reasoning != "" {
		reasoningPtr = &result.Reasoning
	}
	aiMsg, err := h.store.AddMessage(ctx, AddMessageParams{
		ChatID:          p.chatID,
		Role:            "ai",
		Content:         result.Content,
		Sources:         sources,
		Reasoning:       reasoningPtr,
		ParentMessageID: &p.userMsgID,
		Conflicts:       ConflictsForWire(p.chatCtx.Conflicts),
		Diagnostics:     completionDiagnostics(answerModel, nonStreamStart),
	})
	if err != nil {
		logctx.From(ctx).Error("chat.send: save AI message", "error", err, "chat_id", p.chatID, "kb_id", p.kbID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to save AI message")
		return
	}

	// Non-streaming path: no SSE channel exists, so emit is nil.
	// The refined answer surfaces via the JSON `answer` field instead.
	followUps, verification, refinedAnswer := h.runResponsePostTasks(ctx, p, result.Content, aiMsg.ID, nil)

	if sc := trace.SpanFromContext(ctx).SpanContext(); sc.IsValid() {
		if err := h.store.UpdateMessageTraceID(ctx, aiMsg.ID, sc.TraceID().String()); err != nil {
			logctx.From(ctx).Warn("failed to persist message trace_id", "messageId", aiMsg.ID, "error", err)
		}
	}

	// W7-R3: the non-streaming path previously recorded no agent_decisions
	// row at all, leaving every non-streaming standard-path turn invisible
	// to the admin metrics panel. Shared with writeStreamingResponse via
	// recordStandardPathDecision so the two cannot drift.
	h.recordStandardPathDecision(ctx, p, p.bufferedTrajectory)

	answerForClient := result.Content
	if refinedAnswer != "" {
		answerForClient = refinedAnswer
	}

	payload := map[string]any{
		"answer":            answerForClient,
		"reasoning":         result.Reasoning,
		"sources":           sources,
		"enhancedQuery":     enhancedQuery,
		"chatId":            p.chatID,
		"userMessageId":     p.userMsgID,
		"aiMessageId":       aiMsg.ID,
		"followUpQuestions": followUps,
		"verification":      verification,
	}
	// Added only when there is something to report, so a client that never
	// sees a conflict sees byte-identical JSON to before this existed —
	// same rule the SSE frame follows.
	if cs := ConflictsForWire(p.chatCtx.Conflicts); cs != nil {
		payload["conflicts"] = cs
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, citationFilterFrom(ctx).Payload(payload))
}
