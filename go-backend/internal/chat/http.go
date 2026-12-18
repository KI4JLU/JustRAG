package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/agentresults"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatattach"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kg"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/longmem"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/sessionmem"
	"github.com/justrag/go-backend/internal/store"
	"github.com/justrag/go-backend/internal/tabular"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/usage"
	"github.com/justrag/go-backend/internal/vector"
)

// ---------------------------------------------------------------------------
// Handler
// ---------------------------------------------------------------------------

// Handler holds the dependencies for the chat CRUD endpoints.
type Handler struct {
	agentHistory       *PGStore
	savedResults       *agentresults.Store // optional
	asyncTurns         *asyncKBTurns
	store              Store
	aiResolver         *ai.ConfigResolver
	searchService      vector.Searcher
	rdb                *redis.Client // optional, for deep chat relay
	siteConfigReader   SiteConfigReader
	asynqClient        *asynq.Client            // optional, for Phase 3 §G RAGAS sampling
	decisionRecorder   DecisionRecorder         // optional, Phase 1 §1.4 admin metrics panel
	toolDispatcher     ToolDispatcher           // optional, Phase 2 §2.1 MCP tool dispatch
	sessionMemory      sessionmem.Store         // optional, Phase 2 §2.3 chat-session memory
	kbRouterCandidates KBRouterCandidateLister  // optional, AP-A4 sub-KB router
	kgStore            kg.Store                 // optional, AP-C4 graph-routing heuristic
	longmemStore       longmem.Store            // optional, AP-D1 per-user memory
	tabularCatalog     TabularCatalogSummariser // optional, Phase-3 tabular-guidance gate
	recencyLister      RecencyLister            // optional, deterministic recency-listing path
	tabularRouter      *TabularRouter           // optional, deterministic spreadsheet SQL path
	fileDates          FileDateLookup           // optional, per-turn source freshness dates
	// raptorDescendants is the Phase F bridge that resolves a set of
	// RAPTOR summary chunk ids to their transitive leaf descendants.
	// Used by runPostResponseTasks to feed the citation validator's
	// n-gram check the leaf bodies before checking a summary
	// citation. Optional — when nil, summary citations validate
	// against summary content alone (legacy n-gram path; the
	// semantic-similarity fallback still applies).
	raptorDescendants RaptorDescendantsResolver
	// kbConfigStore loads per-KB site_config overrides (kb_site_configs).
	// Optional — when nil, forKB is a no-op and every KB uses the global
	// reader + shared SearchService (zero added cost).
	kbConfigStore KBConfigOverrideLister
	// corpusChunks reads full per-file chunk text for corpus-comparison
	// table queries. Optional — when nil, RunCorpusTableChat falls back
	// to an error path (guarded by the caller before dispatch).
	corpusChunks CorpusChunkReader
	// fileExcerpts feeds the starter questions (WithFileExcerpts). Optional.
	fileExcerpts FileExcerptReader
	// topicFiles lists a topic's ready files for the document-check agent
	// (WithTopicFileLister). Optional.
	topicFiles TopicFileLister
	// starterCache holds generated starter questions (always set by
	// NewHandler; see starterCache).
	starterCache *starterCache
	// attachmentStore persists parsed in-chat comparison attachments
	// (uploaded documents compared against a KB, never ingested).
	// Optional — when nil, UploadAttachment guards the call with an
	// explicit 500 ("feature not fully initialized") rather than
	// panicking on a nil-interface .Put; the CompareEnabled gate
	// short-circuits before that on deployments where the feature is
	// off. Wired in a later task.
	attachmentStore chatattach.Store
	// parserFactory parses uploaded comparison attachments in memory
	// (via a temp file, since the parser API reads from disk). Built
	// from parser.DefaultFactoryWith(nil) when unset so UploadAttachment
	// always has a working factory without extra wiring.
	parserFactory *parser.Factory
	usageRecorder usage.Recorder // optional, per-turn usage ledger (internal/usage)
	// tabularQueryLog persists one row of the tabular router's SQL audit
	// trail (tabular_query_log) per turn, written post-response with the
	// AI message id. Optional — when nil, runPostResponseTasks skips the
	// insert; the router's decision is still visible via TabularTrace on
	// the eval harness and via trajectory events.
	tabularQueryLog TabularQueryLogger
	// libraryChats / libraryFiles / libraryText back the KB-less library
	// chat endpoints (library_http.go, WithLibraryChat). Optional — when any
	// is nil those endpoints answer 503; the KB paths never touch them.
	libraryChats LibraryChatStore
	libraryFiles LibraryFileGetter
	libraryText  LibraryTextProvider
	codeExec     *codeexec.Executor
	// Chat attachments (attachments_http.go, WithChatAttachments): the
	// message links, the scoped ingest, the file deleter and the upload
	// limits. They also need libraryFiles + libraryText (WithLibraryChat).
	// Optional — without them POST /api/kb/{id}/chat/attachments answers 503
	// and a send carrying attachmentIds is refused.
	attachmentFiles AttachmentStore
	attachIngester  AttachmentIngester
	attachDeleter   UserFileDeleter
	attachLimits    uploadcheck.Limits
	attachTokens    *attachmentTokenCounter
	// kbAccess resolves a reader's KB capabilities where the request did
	// not pass RequireKBRole for that KB (citation visibility on stored
	// messages and on KB-router turns, citation_visibility.go). Optional —
	// when nil, citations are hidden on exactly those reads (fail closed).
	kbAccess kbaccess.KBStore
	// feedbackHook is told about every stored answer feedback (WithFeedbackHook).
	// Optional — the notifications to the topic's owners hang off it.
	feedbackHook FeedbackHook
	// topicAgent answers a topic in agent mode (WithTopicAgent). Optional —
	// without it runTopicAgent fails with errTopicAgentNotStarted (the turn falls back).
	topicAgent TopicAgentDeps
}

// FeedbackHook is called after an answer feedback was stored. It must not
// block for long and never fails the request.
type FeedbackHook func(ctx context.Context, ev FeedbackEvent)

// FeedbackEvent is one stored answer feedback.
type FeedbackEvent struct {
	KBID, ChatID, MessageID, UserID string
	// Rating is "positive", "negative" or "" for a cleared feedback.
	Rating string
	// Preview is set for a chat started while previewing a role: its
	// feedback never counts.
	Preview   bool
	Technical bool
	Receipt   []notifications.Created
}

// WithFeedbackHook installs the hook SubmitFeedback calls after a stored
// feedback.
func WithFeedbackHook(fn FeedbackHook) HandlerOption {
	return func(h *Handler) { h.feedbackHook = fn }
}

// TabularQueryLogger is the persistence surface the chat handler uses to
// record one tabular-router decision/execution per turn. Satisfied by
// *tabular.Catalog. Optional — when nil, no query-log row is written.
type TabularQueryLogger interface {
	InsertQueryLog(ctx context.Context, e tabular.QueryLogEntry) error
}

// RaptorDescendantsResolver is the narrow interface
// runPostResponseTasks uses to expand RAPTOR summary citations.
// Returns a map keyed by summary chunk id → list of descendant leaf
// contents. Empty input yields nil. Missing ids (summary deleted
// between search and validation) are silently absent from the map.
// vector.ChunkService.GetRaptorDescendantLeafContentsAcrossDims
// satisfies this interface — wire it via
// WithRaptorDescendantsResolver. The "AcrossDims" suffix on the
// concrete method is what lets the chat handler stay
// dimension-agnostic; threading the dim through every orchestrator
// just for citation validation would be over-engineering.
type RaptorDescendantsResolver interface {
	GetRaptorDescendantLeafContentsAcrossDims(ctx context.Context, summaryIDs []string) (map[string][]string, error)
}

// DecisionRecorder is the persistence surface the chat handler uses to log
// per-chat agent-decision rows for the admin metrics panel. Inserts are
// fire-and-forget in a goroutine so a transient DB hiccup never propagates
// to the user-visible chat response. The interface is intentionally tiny so
// production (adminagentmetrics.PgStore) and tests can each satisfy it
// without dragging in unrelated dependencies.
type DecisionRecorder interface {
	// Record persists one chat-decision row. toolCalls is the AP-B4
	// per-turn tool-dispatch sequence captured by ToolCallRecorder;
	// nil/empty signals "no MCP calls this turn" and lands as an
	// empty JSONB array on disk. policyRule (W6-R6) is the chat_orchestrator_policy
	// rule index that pinned the route, nil when the flag ladder
	// decided — including for a "prefer" rule that matched but whose
	// orchestrator was disabled. Implementations are fire-and-forget —
	// failures should log and drop, never propagate.
	Record(ctx context.Context, kbID, mode, outcome string, hops, rounds, latencyMs int, toolCalls []ToolCallRecord, policyRule *int)
}

// TabularCatalogChecker reports whether a KB has materialized tabular sheets.
// Satisfied by *tabular.Catalog. Optional — when nil, the Phase-3 chart
// guidance is never injected.
type TabularCatalogChecker interface {
	HasDataForKB(ctx context.Context, kbID string) (bool, error)
}

// TabularCatalogSummariser extends TabularCatalogChecker with the catalog
// listing the Task-9 per-KB tabular-guidance snippet renders into a
// tabular.CompactSchema summary. Satisfied by *tabular.Catalog. Optional —
// when nil, maybeTabularGuidance never fires.
type TabularCatalogSummariser interface {
	TabularCatalogChecker
	ListByKB(ctx context.Context, kbID string) ([]tabular.CatalogEntry, error)
}

// HandlerOption is a functional option for NewHandler.
type HandlerOption func(*Handler)

// WithSavedResults deletes the saved agent results of a deleted chat at once.
func WithSavedResults(s *agentresults.Store) HandlerOption {
	return func(h *Handler) { h.savedResults = s }
}

// WithKBAccess sets the store citation visibility resolves capabilities
// through outside the KB route chain (see Handler.kbAccess).
func WithKBAccess(s kbaccess.KBStore) HandlerOption {
	return func(h *Handler) { h.kbAccess = s }
}

// WithRedis attaches a Redis client to the Handler (used for deep chat relay).
func WithRedis(rdb *redis.Client) HandlerOption {
	return func(h *Handler) {
		h.rdb = rdb
	}
}

// WithSiteConfigReader attaches a SiteConfigReader to the Handler (used to
// gate factchecking via the factcheck_in_chat site-config key).
func WithSiteConfigReader(r SiteConfigReader) HandlerOption {
	return func(h *Handler) {
		h.siteConfigReader = r
	}
}

// WithAsynqClient attaches an Asynq client to the Handler so post-response
// tasks (Phase 3 §G RAGAS sampling) can be enqueued. Optional — when
// absent, the sampling code path skips enqueue entirely.
func WithAsynqClient(c *asynq.Client) HandlerOption {
	return func(h *Handler) {
		h.asynqClient = c
	}
}

// WithDecisionRecorder attaches a DecisionRecorder so the handler can
// emit per-chat agent-decision rows for the Phase 1 §1.4 admin metrics
// panel. Optional — when absent, the recording call short-circuits so
// deployments that don't run the admin panel pay zero overhead.
func WithDecisionRecorder(r DecisionRecorder) HandlerOption {
	return func(h *Handler) {
		h.decisionRecorder = r
	}
}

// WithUsageRecorder attaches the usage ledger so each accepted web turn writes
// one usage_events row. Optional — when absent the recording call
// short-circuits, so eval and test paths pay nothing.
func WithUsageRecorder(r usage.Recorder) HandlerOption {
	return func(h *Handler) {
		h.usageRecorder = r
	}
}

// WithToolDispatcher attaches a Phase 2 §2.1 MCP tool dispatcher to the
// handler. When provided AND the chat_use_mcp_tools site_config is true,
// the plan-execute orchestrator routes its iterate-stage searches
// through the registry. Optional — when absent, both orchestrators
// fall back to direct vector.SearchService.Search calls.
func WithToolDispatcher(d ToolDispatcher) HandlerOption {
	return func(h *Handler) {
		h.toolDispatcher = d
	}
}

// WithSessionMemory attaches the Phase 2 §2.3 session-memory store. When
// provided, every chat turn prepends the session's Conversation memory:
// block to the orchestrator system prompt so multi-turn conversations
// can carry durable facts forward. Optional — when absent, no memory
// is read or written and the orchestrators run as if the chat were
// stateless.
func WithSessionMemory(s sessionmem.Store) HandlerOption {
	return func(h *Handler) {
		h.sessionMemory = s
	}
}

// WithLongmemStore attaches the AP-D1 long-term memory store.
// When provided AND chat_longmem_enabled is on, the chat handler
// recalls the user's durable facts at turn start (prepended to
// the system prompt) and writes new facts at turn end (extracted
// via ai.ExtractSalientFacts, fire-and-forget). Optional — when
// absent, the longmem branch short-circuits and chat behaves as
// if memory were off.
//
// Privacy: enabling this requires the DSGVO drawer (per-row
// delete + bulk-clear + JSON export) to be wired in the frontend.
// The store's DeleteByUser method handles the bulk path; the
// drawer UI is a separate iteration.
func WithLongmemStore(s longmem.Store) HandlerOption {
	return func(h *Handler) {
		h.longmemStore = s
	}
}

// WithKGStore attaches the AP-C4 graph-routing kg.Store. When
// provided AND chat_graph_routing_enabled is on, the chat handler
// runs `NeedsGraphTraversal` before the standard search pipeline
// and emits a `graph_traversal` trajectory event when a query
// matches a kg_entity alias. Optional — when absent, the
// heuristic short-circuits with `db_error` outcome (see metric
// `rag_graph_traversal_total`).
func WithKGStore(s kg.Store) HandlerOption {
	return func(h *Handler) {
		h.kgStore = s
	}
}

// WithKBRouterCandidates attaches the AP-A4 sub-KB router candidate
// lister. When provided AND `chat_kb_router_enabled` is on AND the
// request signals `?route=auto`, the chat handler asks an LLM to pick
// the right KB for the query and overrides the URL kb_id with the
// router's choice. Optional — when absent (or the gate is off, or
// auto isn't requested), the URL kb_id is used as-is.
func WithKBRouterCandidates(l KBRouterCandidateLister) HandlerOption {
	return func(h *Handler) {
		h.kbRouterCandidates = l
	}
}

// WithTabularCatalog attaches the Phase-3 tabular-catalog summariser used to
// gate and render the per-KB tabular-guidance snippet (chart guidance when
// only chat_tabular_charts_enabled is on; the full catalog summary + rules
// when chat_tabular_query_enabled is also on). Wraps c in a 60s per-KB
// ListByKB cache (cachedTabularCatalog) since the gate runs on every
// complex_reasoning chat turn of every KB but the catalog only changes on
// ingest/delete.
func WithTabularCatalog(c TabularCatalogSummariser) HandlerOption {
	return func(h *Handler) {
		h.tabularCatalog = newCachedTabularCatalog(c, time.Now)
	}
}

// WithRecencyLister attaches the recency-listing file lookup backing the
// deterministic "what is new / recently added" path (recency_listing.go).
// Production wiring adapts mcp/builtin.PgxRecentDocsStore. Optional —
// when absent, recency queries fall back to plain semantic retrieval.
func WithRecencyLister(l RecencyLister) HandlerOption {
	return func(h *Handler) {
		h.recencyLister = l
	}
}

// WithTabularRouter attaches the deterministic tabular router: on a KB with
// ingested spreadsheet data it answers the question with one validated
// read-only SQL statement (injected as a system-prompt addendum) and hands
// retrieval two hints — identifier literals quoted as BM25 phrases and the
// simple keyword arm forced on. Production wiring only builds it when a
// read-only DSN is configured (JUSTRAG_DB_URL_READONLY); optional
// everywhere, and nil-receiver safe.
func WithTabularRouter(r *TabularRouter) HandlerOption {
	return func(h *Handler) {
		h.tabularRouter = r
	}
}

// WithTabularQueryLog attaches the tabular router's SQL audit-log writer.
// Production wiring passes the same *tabular.Catalog used to build the
// router (Task 4/routes.go) so both read the same tabular_query_log table.
// Optional — when nil, runPostResponseTasks never writes a query-log row,
// which only costs observability, never a chat turn.
func WithTabularQueryLog(l TabularQueryLogger) HandlerOption {
	return func(h *Handler) {
		h.tabularQueryLog = l
	}
}

// WithRaptorDescendantsResolver attaches the Phase F bridge that
// resolves RAPTOR summary chunk ids to their transitive leaf
// descendants. Production wiring passes vector.ChunkService —
// which implements GetRaptorDescendantLeafContents over the
// recursive CTE on raptor_parent_id. Optional — when absent,
// summary citations validate against summary content alone.
func WithRaptorDescendantsResolver(r RaptorDescendantsResolver) HandlerOption {
	return func(h *Handler) {
		h.raptorDescendants = r
	}
}

// WithKBConfigStore attaches the per-KB site_config override lister. When
// provided, the chat handler overlays a KB's kb_site_configs values onto the
// global reader for that turn (registry keys only). Optional — when absent,
// per-KB overrides are inert and all KBs read global config.
func WithKBConfigStore(s KBConfigOverrideLister) HandlerOption {
	return func(h *Handler) {
		h.kbConfigStore = s
	}
}

// WithCorpusChunks attaches the corpus-table per-file chunk reader used by
// RunCorpusTableChat to assemble full file text for comparison queries.
// Production wiring passes *vector.ChunkService, which satisfies
// CorpusChunkReader via GetChunksByFileID. Optional — when absent, the
// corpus-table dispatch path is inert.
func WithCorpusChunks(r CorpusChunkReader) HandlerOption {
	return func(h *Handler) {
		h.corpusChunks = r
	}
}

// WithAttachmentStore attaches the in-chat comparison-attachment store used by
// UploadAttachment to persist parsed uploaded documents (compared against a KB,
// never ingested). Production wiring passes chatattach.NewRedisStore. Optional —
// when absent, UploadAttachment guards the call with an explicit 500 rather than
// dereferencing a nil store.
func WithAttachmentStore(s chatattach.Store) HandlerOption {
	return func(h *Handler) {
		h.attachmentStore = s
	}
}

// NewHandler creates a Handler backed by the given store, AI resolver, and
// search service. Optional functional options (e.g. WithRedis) configure
// additional dependencies.
func NewHandler(store Store, aiResolver *ai.ConfigResolver, searchService vector.Searcher, opts ...HandlerOption) *Handler {
	h := &Handler{
		store:         store,
		aiResolver:    aiResolver,
		searchService: searchService,
		starterCache:  newStarterCache(starterCacheMaxEntries, starterCacheTTL, starterFailureTTL, starterGenerateTimeout),
		attachTokens:  newAttachmentTokenCounter(),
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// GET /api/kb/{id}/chats
// ---------------------------------------------------------------------------

// ListChats handles GET /api/kb/{id}/chats.
// Returns all chats for the authenticated user in the specified knowledge base.
// Auth + KB view permission are enforced by middleware in main.go.
func (h *Handler) ListChats(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	kbID := r.PathValue("id")

	chats, err := h.store.GetChats(r.Context(), kbID, user.ID)
	if err != nil {
		logctx.From(r.Context()).Error("chat.list: get chats", "error", err, "kb_id", kbID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch chats")
		return
	}
	if chats == nil {
		chats = []ChatRow{}
	}

	if !h.addAgentAccess(w, r, len(chats), func(i int) *ChatRow { return &chats[i] }) {
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, chats)
}

// ListAllChats handles GET /api/chats across the caller's visible topics.
// A limit requests a filtered page. Omitting it returns the legacy list.
func (h *Handler) ListAllChats(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	page, err := parseHistoryPage(r.URL.RawQuery)
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, err.Error())
		return
	}
	if page != nil {
		rows, err := h.store.GetChatHistoryPage(r.Context(), user.ID, user.Role, *page)
		if err != nil {
			logctx.From(r.Context()).Error("chat.list_all: get page", "error", err, "user_id", user.ID)
			httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch chats")
			return
		}
		if !h.addAgentAccess(w, r, len(rows), func(i int) *ChatRow { return &rows[i].ChatRow }) {
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, page.response(rows))
		return
	}

	chats, err := h.store.GetAllChats(r.Context(), user.ID, user.Role, AllChatsLimit)
	if err != nil {
		logctx.From(r.Context()).Error("chat.list_all: get chats", "error", err, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch chats")
		return
	}
	if chats == nil {
		chats = []ChatListRow{}
	}

	if !h.addAgentAccess(w, r, len(chats), func(i int) *ChatRow { return &chats[i].ChatRow }) {
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, chats)
}

// ---------------------------------------------------------------------------
// GET /api/chats/{id}/messages
// ---------------------------------------------------------------------------

// GetChat answers GET /api/chats/{id}: one chat of the caller's, as a row of
// the chat list (GET /api/kb/{id}/chats) without `hasBranches`. It exists so a
// link names a chat by its id alone: the row carries the topic (`kbId`, ""
// for a library chat). Another
// user's chat, a missing one and a malformed id are all 404, as for
// GET /api/chats/{id}/messages, so the route says nothing about chats that
// are not the caller's.
func (h *Handler) GetChat(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	parsed, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}
	chatID := parsed.String()

	chat, _ := h.readableChat(r.Context(), w, user, chatID)
	if chat == nil {
		return
	}

	if !h.addAgentAccess(w, r, 1, func(i int) *ChatRow { return chat }) {
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, chat)
}

// readableChat checks ownership first, then the current view role of an
// independent agent thread's bound resource. The caller can reuse the same
// access decision for citation projection.
func (h *Handler) readableChat(ctx context.Context, w http.ResponseWriter, user *auth.Claims, chatID string) (*ChatRow, *kbaccess.KBAccessResult) {
	chat, err := h.store.GetChatByID(ctx, chatID)
	if err != nil {
		logctx.From(ctx).Error("chat: load chat for read", "error", err, "chat_id", chatID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to fetch chat")
		return nil, nil
	}
	if chat == nil || chat.UserID != user.ID {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "chat not found")
		return nil, nil
	}
	access, ok := CheckAgentRead(ctx, w, h.kbAccess, chat, user)
	if !ok {
		return nil, nil
	}
	return chat, access
}

// CheckAgentRead authorizes a bound independent agent thread before returning
// its data, including through the research status and export handlers.
func CheckAgentRead(ctx context.Context, w http.ResponseWriter, store kbaccess.KBStore, chat *ChatRow, user *auth.Claims) (*kbaccess.KBAccessResult, bool) {
	if chat.AgentID == "" || chat.KbID == "" {
		return nil, true
	}
	if chat.UserID != user.ID {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "chat not found")
		return nil, false
	}
	if store == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to check chat access")
		return nil, false
	}
	access, err := kbaccess.ResolveChatAccess(ctx, store, chat.KbID, user.ID, user.Role, "")
	switch {
	case err != nil:
		logctx.From(ctx).Error("chat: check agent resource", "error", err, "chat_id", chat.ID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to check chat access")
	case access == nil:
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
	case !kbaccess.AtLeast(access.Role, kbaccess.RoleView):
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "knowledge base access required")
	default:
		return access, true
	}
	return nil, false
}

// GetMessages handles GET /api/chats/{id}/messages.
// Returns all messages for the specified chat, verified to belong to the caller.
// Auth is enforced by middleware in main.go.
func (h *Handler) GetMessages(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	chatID := r.PathValue("id")

	ctx := r.Context()
	chat, access := h.readableChat(ctx, w, user, chatID)
	if chat == nil {
		return
	}

	messages, err := h.store.GetChatMessages(r.Context(), chatID)
	if err != nil {
		logctx.From(r.Context()).Error("chat.get_messages: list messages", "error", err, "chat_id", chatID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch messages")
		return
	}
	if messages == nil {
		messages = []MessageRow{}
	}
	h.fillMessageAttachments(r.Context(), messages)
	if chat.AgentID != "" && h.agentHistory != nil {
		approvals, err := h.agentHistory.getToolApprovals(ctx, user.ID, chat.ID)
		if err != nil {
			logctx.From(ctx).Error("chat.get_messages: load tool approvals", "error", err, "chat_id", chat.ID)
			httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to fetch messages")
			return
		}
		for i := range messages {
			messages[i].ToolApprovals = approvals[messages[i].ID]
		}
		if err := h.agentHistory.fillUnsettledSteps(ctx, chat.ID, messages); err != nil {
			logctx.From(ctx).Error("chat.get_messages: load unsettled agent steps", "error", err, "chat_id", chat.ID)
			httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to fetch messages")
			return
		}
	}
	// The first KB attachment commits with its question and turn. If the
	// preflight saw an unbound agent, authorize again after loading the rows.
	if chat.AgentID != "" && chat.KbID == "" {
		chat, access = h.readableChat(ctx, w, user, chatID)
		if chat == nil {
			return
		}
	}
	if access != nil {
		ctx = kbaccess.WithAccess(ctx, access)
	}
	// Stored messages keep their sources; they are stripped here, for this
	// reader and the KB's current flags (a library chat has no KB and keeps
	// them — they are the reader's own files). A chat started in a preview
	// is read as the previewed role, after the preview as during it.
	preview := ""
	if chat.PreviewRole != nil {
		preview = *chat.PreviewRole
	}
	if chat.KbID != "" && !h.citationsVisibleAs(ctx, chat.KbID, user, preview) {
		RedactMessagesForReader(messages)
	} else if chat.AgentID != "" {
		h.redactHiddenTopicCitations(ctx, user, messages)
	}

	w.Header().Set("Cache-Control", "no-cache")
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, messages)
}

// ---------------------------------------------------------------------------
// DELETE /api/chats/{id}
// ---------------------------------------------------------------------------

// DeleteChat handles DELETE /api/chats/{id}.
// Deletes the specified chat after verifying it belongs to the caller.
// Auth is enforced by middleware in main.go.
func (h *Handler) DeleteChat(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	chatID := r.PathValue("id")

	chat, err := h.store.GetChatByID(r.Context(), chatID)
	if err != nil {
		logctx.From(r.Context()).Error("chat.delete: get chat", "error", err, "chat_id", chatID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch chat")
		return
	}
	if chat == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}

	if chat.UserID != user.ID {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}

	// The chat's own attachments are collected before the delete, while the
	// message links still exist, and removed after it (attachments_http.go).
	var attachmentRefs []userFileRef
	if h.attachmentFiles != nil {
		refs, err := h.attachmentFiles.ChatScopedAttachments(r.Context(), chatID)
		if err != nil {
			logctx.From(r.Context()).Warn("chat.delete: list attachments; the pending sweep removes them later", "error", err, "chat_id", chatID)
		}
		attachmentRefs = refs
	}

	if err := h.store.DeleteChat(r.Context(), chatID); err != nil {
		logctx.From(r.Context()).Error("chat.delete: delete chat", "error", err, "chat_id", chatID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to delete chat")
		return
	}
	h.cleanupChatAttachments(r.Context(), attachmentRefs)
	if h.savedResults != nil {
		// What fails here is left to the worker's hourly sweep.
		safego.Go(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
			defer cancel()
			if _, err := h.savedResults.Purge(ctx); err != nil {
				logctx.From(ctx).Warn("chat.delete: purge saved agent results", "error", err)
			}
		})
	}

	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// PATCH /api/chats/{id}
// ---------------------------------------------------------------------------

// renameChatRequest is the parsed JSON body for PATCH /api/chats/{id}.
type renameChatRequest struct {
	Title string `json:"title"`
}

// maxChatTitleLen caps a user-chosen chat title, in characters (runes);
// auto-generated titles are far shorter, and the history list truncates
// anyway.
const maxChatTitleLen = 200

// RenameChat handles PATCH /api/chats/{id}: sets a user-chosen title on a
// chat the caller owns. Auth is enforced by middleware; ownership by the
// store's UPDATE (WHERE id AND user_id), so a malformed id, a missing chat
// and someone else's chat are all the same 404. The rename leaves updated_at
// alone and does not reorder the history.
//
// A chat a self-joined reader keeps on a staged topic is read-only, its
// title included: 403 kb_not_published_readonly (chatRenameReadOnly).
// Deleting it stays allowed — the delete removes only the caller's own chat
// and its attachments, nothing of the topic.
func (h *Handler) RenameChat(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	parsed, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}
	chatID := parsed.String()

	var body renameChatRequest
	// The title is at most maxChatTitleLen runes; 4 KiB leaves ample room.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	// A title is one line: collapse every whitespace run (incl. line breaks)
	// to a single space, then refuse any other control character.
	title := strings.Join(strings.Fields(body.Title), " ")
	if strings.IndexFunc(title, isLineBreakOrControl) >= 0 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "title must not contain control characters")
		return
	}
	if title == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "title is required")
		return
	}
	if utf8.RuneCountInString(title) > maxChatTitleLen {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest,
			fmt.Sprintf("title too long (max %d characters)", maxChatTitleLen))
		return
	}

	readOnly, err := h.chatRenameReadOnly(r.Context(), chatID, user)
	if err != nil {
		logctx.From(r.Context()).Error("chat.rename: read-only check", "error", err, "chat_id", chatID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to rename chat")
		return
	}
	if readOnly {
		httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusForbidden, kbaccess.NotPublishedReadOnlyCode,
			"This topic is not published at the moment; its chats are read-only")
		return
	}

	if err := h.store.UpdateChatTitle(r.Context(), chatID, user.ID, title); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
			return
		}
		logctx.From(r.Context()).Error("chat.rename: update title", "error", err, "chat_id", chatID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to rename chat")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// chatRenameReadOnly reports whether the caller's chat lies on a staged
// topic they only joined themselves (kbaccess.StagedReadOnly) — the rule
// the KB chat routes apply. Not the caller's chat, no KB chat (an agent chat
// stays usable), a chat started
// in a preview, a missing KB: false, the store's UPDATE then decides. Without
// a KB access store (wired in production) there is nothing to check.
func (h *Handler) chatRenameReadOnly(ctx context.Context, chatID string, user *auth.Claims) (bool, error) {
	if h.kbAccess == nil {
		return false, nil
	}
	c, err := h.store.GetChatByID(ctx, chatID)
	if err != nil {
		return false, fmt.Errorf("load chat: %w", err)
	}
	if c == nil || c.UserID != user.ID || c.KbID == "" || c.PreviewRole != nil || c.Type == "agent" {
		return false, nil
	}
	kb, err := h.kbAccess.GetKBByID(ctx, c.KbID)
	if err != nil || kb == nil {
		return false, err
	}
	memberRole, err := h.kbAccess.GetKBRole(ctx, c.KbID, user.ID)
	if err != nil {
		return false, fmt.Errorf("kb role: %w", err)
	}
	return kbaccess.LookupStagedReadOnly(ctx, h.kbAccess, kb, user.Role, memberRole, user.ID)
}

type pinChatRequest struct {
	// SectionID files the chat in one of the caller's sections; absent or
	// null pins it in the built-in "Angepinnt".
	SectionID *string `json:"sectionId"`
}

// optionalSectionID parses a section id from a request body: nil stays nil.
// A malformed id is reported with ok false.
func optionalSectionID(raw *string) (id *string, ok bool) {
	if raw == nil {
		return nil, true
	}
	parsed, err := uuid.Parse(*raw)
	if err != nil {
		return nil, false
	}
	s := parsed.String()
	return &s, true
}

// PinChat handles PUT /api/chats/{id}/pin: the caller keeps one of their
// chats at hand in the history — in the built-in "Angepinnt", or with
// {"sectionId"} in one of their own sections; a chat kept already moves
// there. The body is optional. 204, idempotent. 400 for a body that is not
// JSON or a malformed sectionId; 404 for a chat or a section that is not the
// caller's, an unknown id or a malformed chat id, as for PATCH
// /api/chats/{id}.
func (h *Handler) PinChat(w http.ResponseWriter, r *http.Request) {
	var body pinChatRequest
	// One optional id; 1 KiB leaves ample room. An empty body is no section.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	sectionID, ok := optionalSectionID(body.SectionID)
	if !ok {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "sectionId must be a section id")
		return
	}
	h.setChatPinned(w, r, true, sectionID)
}

// UnpinChat handles DELETE /api/chats/{id}/pin: the chat goes back to the
// plain history, out of "Angepinnt" or its section. 204, idempotent; 404 as
// for PinChat.
func (h *Handler) UnpinChat(w http.ResponseWriter, r *http.Request) {
	h.setChatPinned(w, r, false, nil)
}

func (h *Handler) setChatPinned(w http.ResponseWriter, r *http.Request, pinned bool, sectionID *string) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	parsed, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}
	chatID := parsed.String()

	if err := h.store.SetChatPinned(r.Context(), chatID, user.ID, pinned, sectionID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
			return
		}
		logctx.From(r.Context()).Error("chat.pin: set pinned", "error", err, "chat_id", chatID, "user_id", user.ID, "pinned", pinned)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to pin chat")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

type pinnedOrderRequest struct {
	ChatIDs []string `json:"chatIds"`
	// SectionID names the section the order is for; absent or null is the
	// built-in "Angepinnt".
	SectionID *string `json:"sectionId"`
}

// SetPinnedOrder handles PUT /api/chats/pin-order: the caller's own order of
// the chats of one section ("Angepinnt" without sectionId), front to back,
// as the web app's history saves it after a drag. The body is that section's
// whole order; a chat of it that is left out loses its place, and ids that
// are not the caller's chats in that section are ignored. 204. 400 for a
// body that is not JSON, more than MaxPinnedOrder ids or a malformed id —
// refused before anything is written.
func (h *Handler) SetPinnedOrder(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	var body pinnedOrderRequest
	// MaxPinnedOrder ids of 36 characters with quotes and commas fit in 32 KiB.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(body.ChatIDs) > MaxPinnedOrder {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest,
			fmt.Sprintf("too many chats (max %d)", MaxPinnedOrder))
		return
	}
	sectionID, ok := optionalSectionID(body.SectionID)
	if !ok {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "sectionId must be a section id")
		return
	}
	ids := make([]string, len(body.ChatIDs))
	for i, raw := range body.ChatIDs {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "chatIds must be chat ids")
			return
		}
		ids[i] = parsed.String()
	}

	if err := h.store.SetPinnedOrder(r.Context(), user.ID, sectionID, ids); err != nil {
		logctx.From(r.Context()).Error("chat.pin_order: set order", "error", err, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to save the order")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

type branchChatRequest struct {
	MessageID string `json:"messageId"`
}

// BranchChat handles POST /api/chats/{id}/branch: copies the conversation up
// to messageId into a new chat of the caller and returns it (201) with
// copiedMessageId, the copy of messageId. Every way of taking a conversation
// elsewhere opens one: "Verzweigen" on an answer branches at that answer,
// "Antwort neu generieren" at its question (then answers it in the branch),
// editing a question at the turn before it (then sends the edit there) — an
// omitted messageId for the first question, an empty branch. 404 for a chat
// that is not the caller's, an unknown id, or a message outside the chat —
// one answer for all, so the route does not tell which chats exist.
//
// A branch is a new chat in the parent's KB, so the caller must still be
// allowed to chat there (branchAllowed): after leaving a topic its retained
// chats can be read but not continued, branched included.
func (h *Handler) BranchChat(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}
	parsed, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}
	chatID := parsed.String()

	var body branchChatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	messageID := ""
	if body.MessageID != "" {
		msg, err := uuid.Parse(body.MessageID)
		if err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "messageId must be a message id")
			return
		}
		messageID = msg.String()
	}

	if !h.branchAllowed(w, r, chatID, user) {
		return
	}

	row, err := h.store.BranchChat(r.Context(), chatID, messageID, user.ID)
	if err != nil {
		if errors.Is(err, chatturn.ErrAccessDenied) {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusForbidden, "knowledge base access required")
			return
		}
		if errors.Is(err, errAgentBranchBusy) {
			httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusConflict, "agent_branch_busy", "settle the active agent turn or approval before branching")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
			return
		}
		logctx.From(r.Context()).Error("chat.branch", "error", err, "chat_id", chatID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to branch chat")
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusCreated, row)
}

// branchAllowed applies the use rule of the KB chat routes (kbUseChain,
// kbaccess.RequireKBUse) to the chat's KB, which the branch route does not
// pass through: some role on the ladder, and more than the implicit view of
// a published public KB (403 kb_join_required, which the client answers with
// its join offer), and not a self-join of a staged KB (403
// kb_not_published_readonly). A chat started in a preview keeps the preview's rule
// instead: the caller must still be allowed to preview, and joined (a preview
// is no membership, as on RequireKBUse). It answers and
// returns false when the branch is refused. Without a KB access store it
// fails closed.
func (h *Handler) branchAllowed(w http.ResponseWriter, r *http.Request, chatID string, user *auth.Claims) bool {
	ctx := r.Context()
	parent, err := h.store.GetChatByID(ctx, chatID)
	if err != nil {
		logctx.From(ctx).Error("chat.branch: load chat", "error", err, "chat_id", chatID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to branch chat")
		return false
	}
	if parent == nil || parent.UserID != user.ID {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "chat not found")
		return false
	}
	if parent.KbID == "" {
		// Not a KB chat: the store refuses it with the same 404.
		return true
	}
	if parent.Type == "agent" {
		// An agent chat only reads its topic, so read access is enough, as for
		// its turns. The store checks it under the chat's row lock.
		return true
	}
	var (
		kb         *kbaccess.KnowledgeBase
		memberRole string
	)
	if h.kbAccess != nil {
		if kb, err = h.kbAccess.GetKBByID(ctx, parent.KbID); err == nil && kb != nil {
			memberRole, err = h.kbAccess.GetKBRole(ctx, parent.KbID, user.ID)
		}
		if err != nil {
			logctx.From(ctx).Error("chat.branch: resolve kb role", "error", err, "chat_id", chatID)
			httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to branch chat")
			return false
		}
	}
	preview := ""
	if parent.PreviewRole != nil {
		preview = *parent.PreviewRole
	}
	switch {
	case kb == nil || kbaccess.EffectiveRole(kb, user.Role, memberRole) == "":
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "Insufficient permissions")
	case preview != "" && !kbaccess.MayPreview(kbaccess.EffectiveRole(kb, user.Role, memberRole)):
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "Insufficient permissions")
	case kbaccess.RequiresJoin(kb, memberRole):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusForbidden, kbaccess.JoinRequiredCode, "Join this topic to use it")
	case preview != "":
		return true
	default:
		readOnly, err := kbaccess.LookupStagedReadOnly(ctx, h.kbAccess, kb, user.Role, memberRole, user.ID)
		if err != nil {
			logctx.From(ctx).Error("chat.branch: resolve self-join", "error", err, "chat_id", chatID)
			httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to branch chat")
			return false
		}
		if !readOnly {
			return true
		}
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusForbidden, kbaccess.NotPublishedReadOnlyCode,
			"This topic is not published at the moment; its chats are read-only")
	}
	return false
}

// ---------------------------------------------------------------------------
// POST /api/kb/{id}/chats/{chatId}/messages/{messageId}/feedback
// ---------------------------------------------------------------------------

// feedbackRequest is the parsed JSON body for the feedback endpoint.
type feedbackRequest struct {
	Feedback *string `json:"feedback"`
	Comment  *string `json:"comment,omitempty"`
	// Reason is one of FeedbackReasons; only a negative feedback carries one.
	Reason *string `json:"reason,omitempty"`
	// Shared is the giver's consent to show question and answer to the
	// topic's owners and KB admins.
	Shared        bool   `json:"shared,omitempty"`
	CopyChat      bool   `json:"copyChat,omitempty"`
	Named         bool   `json:"named,omitempty"`
	TechnicalKind string `json:"technicalKind,omitempty"`
}

const maxFeedbackCommentLen = 2000

// SubmitFeedback handles POST /api/kb/{id}/chats/{chatId}/messages/{messageId}/feedback.
// Updates message feedback after verifying the chat belongs to the caller.
// Auth + KB view permission are enforced by middleware in main.go.
func (h *Handler) SubmitFeedback(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	chatUUID, chatErr := uuid.Parse(r.PathValue("chatId"))
	messageUUID, messageErr := uuid.Parse(r.PathValue("messageId"))
	if chatErr != nil || messageErr != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid chat or message id")
		return
	}
	chatID, messageID := chatUUID.String(), messageUUID.String()

	chat, err := h.store.GetChatByID(r.Context(), chatID)
	if err != nil {
		logctx.From(r.Context()).Error("chat.feedback: get chat", "error", err, "chat_id", chatID, "message_id", messageID, "user_id", user.ID)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch chat")
		return
	}
	if chat == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}
	if chat.UserID != user.ID || !feedbackChatScope(r, chat) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return
	}

	var body feedbackRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}

	if body.Feedback != nil && *body.Feedback != "positive" && *body.Feedback != "negative" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest,
			`feedback must be "positive", "negative" or null`)
		return
	}
	// Validation: comment length cap, counted in characters.
	if body.Comment != nil && utf8.RuneCountInString(*body.Comment) > maxFeedbackCommentLen {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest,
			fmt.Sprintf("comment too long (max %d chars)", maxFeedbackCommentLen))
		return
	}
	// Validation: cleared rating cannot carry a non-empty comment.
	if body.Feedback == nil && body.Comment != nil && *body.Comment != "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest,
			"cannot clear feedback with a comment")
		return
	}
	if body.Reason != nil && *body.Reason != "" {
		if body.Feedback == nil || *body.Feedback != "negative" {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest,
				"only a negative feedback carries a reason")
			return
		}
		if !FeedbackReasons[*body.Reason] {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "unknown feedback reason")
			return
		}
	}

	technical := body.Reason != nil && *body.Reason == "technical"
	if technical && body.TechnicalKind == "" {
		body.TechnicalKind = "other"
	}
	if body.TechnicalKind != "" && (!technical || !validTechnicalKind(body.TechnicalKind)) {
		httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid_technical_kind", "invalid technical report kind")
		return
	}
	negative := body.Feedback != nil && *body.Feedback == "negative"
	if chat.KbID == "" && body.Feedback != nil && !technical {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "only technical feedback is available without a topic")
		return
	}
	preview := ""
	if chat.PreviewRole != nil {
		preview = *chat.PreviewRole
	}
	if access := kbaccess.AccessFromContext(r.Context()); access != nil && preview == "" {
		preview = access.PreviewRole
	}
	var receipt []notifications.Created
	in := FeedbackInput{
		Rating: body.Feedback, Comment: body.Comment, Reason: body.Reason, Shared: body.Shared && !technical,
		CopyChat: technical || negative && body.CopyChat, Named: negative && body.Named,
		TechnicalKind: body.TechnicalKind, Receipt: &receipt,
	}
	if in.CopyChat && chat.KbID != "" {
		in.CitationsHidden = !h.citationsVisibleAs(r.Context(), chat.KbID, user, preview)
	}
	if err := h.store.UpdateMessageFeedback(r.Context(), messageID, chatID, user.ID, in); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "message not found")
		} else {
			logctx.From(r.Context()).Error("chat.feedback: update feedback", "error", err, "chat_id", chatID, "message_id", messageID, "user_id", user.ID)
			httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to update feedback")
		}
		return
	}

	// Determine the metric label: "positive", "negative", or "cleared".
	rating := "cleared"
	if body.Feedback != nil {
		rating = *body.Feedback
	}
	observability.RecordChatFeedback(rating)
	if h.feedbackHook != nil {
		ev := FeedbackEvent{
			KBID: chat.KbID, ChatID: chatID, MessageID: messageID, UserID: user.ID,
			Preview: preview != "", Technical: technical, Receipt: receipt,
		}
		if body.Feedback != nil {
			ev.Rating = *body.Feedback
		}
		h.feedbackHook(r.Context(), ev)
	}

	// Structured log carries the high-cardinality fields.
	hasComment := body.Comment != nil && *body.Comment != ""
	commentLen := 0
	if hasComment {
		commentLen = utf8.RuneCountInString(*body.Comment)
	}
	logctx.From(r.Context()).Info("chat.feedback.submitted",
		"message_id", messageID,
		"chat_id", chatID,
		"kb_id", chat.KbID,
		"user_id", user.ID,
		"rating", rating,
		"has_comment", hasComment,
		"comment_len", commentLen,
	)

	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, map[string]bool{"success": true})
}

func feedbackChatScope(r *http.Request, chat *ChatRow) bool {
	access := kbaccess.AccessFromContext(r.Context())
	if access != nil {
		return access.KB != nil && access.KB.ID == chat.KbID
	}
	id := r.PathValue("id")
	if id != "" {
		parsed, err := uuid.Parse(id)
		return err == nil && parsed.String() == chat.KbID
	}
	return chat.KbID == ""
}

func validTechnicalKind(kind string) bool {
	switch kind {
	case "truncated", "formatting", "language", "source_link", "other":
		return true
	default:
		return false
	}
}
