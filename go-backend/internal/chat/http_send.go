package chat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatpolicy"
	"github.com/justrag/go-backend/internal/chatturn"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/usage"
)

// ---------------------------------------------------------------------------
// Language defaults
// ---------------------------------------------------------------------------

// defaultLanguage is the fallback conversation language when the client
// omits the `language` field or sends an unsupported value. German is the
// default because this project's first deployment serves a German-speaking
// university; the prompts in internal/prompts use German wording for the
// "de" branch and English for "en". Adding a new supported language means
// adding the BCP-47 code here and providing the prompt translations.
const defaultLanguage = "de"

// supportedLanguages enumerates the language codes the chat pipeline
// recognises. Anything not present falls back to defaultLanguage.
var supportedLanguages = map[string]bool{
	"de": true,
	"en": true,
}

// ---------------------------------------------------------------------------
// Request type
// ---------------------------------------------------------------------------

// sendMessageRequest is the parsed JSON body for the SendMessage endpoint.
type sendMessageRequest struct {
	Message          string   `json:"message"`
	ChatID           string   `json:"chatId"`
	ParentMessageID  string   `json:"parentMessageId"`
	Language         string   `json:"language"`
	SelectedFileIDs  []string `json:"selectedFileIds"`
	Enhance          string   `json:"enhance"` // "rewrite", "expand", "spell", or ""
	ReasoningEnabled bool     `json:"reasoningEnabled"`
	ReasoningLevel   string   `json:"reasoningLevel"` // "low", "medium", "high"
	// WebSearch is the user's per-turn web-search switch (the "Websuche"
	// capability in the composer). Tri-state: absent keeps the upstream
	// behaviour, true asks for the web_search tool on this turn (needs the
	// admin gate chat_web_search_enabled, else 422), false keeps web_search
	// out of the turn even when chat_answer_tools_enabled is on. See
	// web_search_turn.go.
	WebSearch       *bool    `json:"webSearch"`
	AttachmentID    string   `json:"attachmentId"`
	ComparisonModes []string `json:"comparisonModes"`
	// RegenerateOfMessageID names an AI message to answer again — or a
	// question, to answer it. The turn then carries no question of its own:
	// the stored question is (re-)answered and the new answer hangs under it,
	// beside the named answer if there is one. Overrides Message, Enhance and
	// ParentMessageID — see internal/chat/regenerate.go.
	RegenerateOfMessageID string `json:"regenerateOfMessageId"`
	// FileIDs selects the user-library files of a KB-less library chat turn
	// (POST /api/library/chat, P3-R4). The KB send path ignores it.
	FileIDs []string `json:"fileIds"`
	// AttachmentIDs are files uploaded through POST /api/kb/{id}/chat/attachments
	// and attached to this question (migration 0090). Their text is context
	// for this and every later turn of the chat. See attachments.go.
	AttachmentIDs []string `json:"attachmentIds"`
	// RoleID starts a NEW chat in another role than the KB's active one (a
	// starter question with a role, migration 0092): a catalog template id or
	// one of the KB's own role ids. Stored on the chat, so every later turn
	// answers in it; refused on a turn that names a chatId.
	RoleID string `json:"roleId"`
}

// SanitizeParentMessageID returns a pointer to id when it is a valid UUID, and
// nil otherwise (including the empty string). Client placeholder ids such as
// "temp-error-…" must never reach the uuid `messages` columns; treating an
// invalid id as absent avoids the 22P02 error and falls back to full-chat
// history. Shared with the public API handler, which parses the same field.
func SanitizeParentMessageID(id string) *string {
	if id == "" {
		return nil
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil
	}
	return &id
}

// ---------------------------------------------------------------------------
// SSE helpers
// ---------------------------------------------------------------------------

// sseBufPool reuses encode buffers across writeSSE calls to amortize the
// per-frame allocation a fresh json.Marshal would incur on a long stream.
var sseBufPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// writeSSE writes data as one Server-Sent Events frame — or, when the
// request carries a CitationFilter (the caller may not see citations on the
// KB), the frames that filter turns data into. Every frame of a KB chat turn
// is written here, so the filter sees all of them.
func writeSSE(ctx context.Context, w http.ResponseWriter, data any) {
	// The turn's steps are recorded unredacted, before the filter: stored
	// in full, redacted per reader on the way out (trajectory_record.go).
	trajectoryRecorderFrom(ctx).observe(data)
	if f := citationFilterFrom(ctx); f != nil {
		for _, frame := range f.Frames(data) {
			writeSSEFrame(ctx, w, frame)
		}
		return
	}
	writeSSEFrame(ctx, w, data)
}

// writeSSEFrame encodes data as JSON and writes a Server-Sent Events data frame,
// flushing the response writer if it supports http.Flusher. Marshal can only
// fail for structurally invalid Go values (channels, functions, cyclic data),
// so an error here means a programming bug — log it instead of silently
// emitting a malformed "data: \n\n" frame that the client can't parse.
//
// Fprintf write errors are surfaced via slog at debug level — the typical
// cause is a client disconnect mid-stream, which is expected, not anomalous.
// Long-running orchestrators should check ctx.Done() between iterations to
// stop work when the client has gone away; this log is observability, not
// flow control.
func writeSSEFrame(ctx context.Context, w http.ResponseWriter, data any) {
	// json.Marshal reuses an internal encodeState pool, so it avoids the
	// per-frame json.Encoder struct allocation a fresh NewEncoder incurs on
	// long streams (chat responses emit hundreds of frames). It HTML-escapes
	// identically and returns no trailing newline, so nothing to trim.
	payload, err := json.Marshal(data)
	if err != nil {
		logctx.From(ctx).Error("chat: writeSSE marshal failed", "error", err, "type", fmt.Sprintf("%T", data))
		return
	}
	// Assemble the whole frame in a pooled buffer and emit it in one Write
	// (one Flush syscall) instead of fmt.Fprintf parsing "data: %s\n\n" per
	// token. The buffer reuse keeps GC pressure flat across the stream.
	buf := sseBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer sseBufPool.Put(buf)
	buf.WriteString("data: ")
	buf.Write(payload)
	buf.WriteString("\n\n")
	// Sliding per-frame deadline: bounds how long a half-open client can
	// block this goroutine (see httputil.SSEWriteTimeout).
	httputil.RearmSSEWriteDeadline(w)
	if _, werr := w.Write(buf.Bytes()); werr != nil {
		logctx.From(ctx).Debug("chat: writeSSE write failed (likely client disconnect)", "error", werr)
		return
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// writeOpeningFrames emits a turn's opening metadata frame and, when the
// turn has conflicts, the W5-R7 `{"conflicts": […]}` frame directly after
// it. One function so the two streaming paths (the standard path and the
// orchestrator tail) cannot disagree about the ORDER: the conflict entries
// reference sources by their [N] index, so a client must already hold the
// source list by the time the badge arrives.
//
// The conflicts frame is omitted entirely when there is nothing to report,
// so a turn without conflicts streams exactly the frames it streamed before
// this existed and an old client cannot be confused by an empty array it
// does not know.
func (s *chatStream) writeOpeningFrames(ctx context.Context, sources []ChatSource, enhancedQuery, chatID, userMsgID string, report *ConflictReport) {
	s.emit(ctx, map[string]any{
		"sources":       sources,
		"enhancedQuery": enhancedQuery,
		"chatId":        chatID,
		"userMessageId": userMsgID,
	})
	if cs := ConflictsForWire(report); cs != nil {
		s.emit(ctx, map[string]any{"conflicts": cs})
	}
}

// writeSSEDone writes the SSE stream terminator and flushes. Write errors
// are observed at debug level — see writeSSE for the rationale.
func writeSSEDone(ctx context.Context, w http.ResponseWriter) {
	// Answer text a CitationFilter still holds back goes out before [DONE].
	for _, frame := range citationFilterFrom(ctx).Flush() {
		writeSSEFrame(ctx, w, frame)
	}
	httputil.RearmSSEWriteDeadline(w)
	if _, werr := fmt.Fprint(w, "data: [DONE]\n\n"); werr != nil {
		logctx.From(ctx).Debug("chat: writeSSEDone write failed (likely client disconnect)", "error", werr)
		return
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// ---------------------------------------------------------------------------
// SendMessage handler
// ---------------------------------------------------------------------------

// SendMessage handles POST /api/kb/{id}/chat.
// It validates the request, resolves or creates a chat, runs the RAG pipeline,
// and streams the AI response as Server-Sent Events when ?stream=true, or
// returns a single JSON response otherwise.
// Auth + KB view permission are enforced by middleware in main.go.
func (h *Handler) SendMessage(w http.ResponseWriter, r *http.Request) {
	ctx := withTurnStart(r.Context(), time.Now())
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	kbID := r.PathValue("id")
	streamMode := r.URL.Query().Get("stream") == "true"

	ctx = logctx.WithKB(ctx, kbID)
	ctx = logctx.WithUser(ctx, user.ID)
	// Cache the enriched logger once so the dozens of logctx.From(ctx)
	// calls downstream in the chat pipeline reuse it instead of rebuilding
	// the 3-`.With(...)` chain on every line.
	ctx = logctx.Attach(ctx)

	ctx, span := observability.Tracer().Start(ctx, "chat.send_message")
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.kb_id", kbID),
		attribute.Bool("chat.stream", streamMode),
	)

	body, ok := parseAndValidateMessage(w, r, user.ID)
	if !ok {
		return
	}

	var async bool
	if streamMode && h.asyncTurns != nil {
		var err error
		async, err = h.asyncTurns.runner.Enabled(ctx)
		if err != nil {
			writeAsyncAdmissionError(ctx, w, err)
			return
		}
	}
	if !async {
		ctx = h.withTurnRecorders(ctx)
	}

	var requestID string
	if async {
		var err error
		requestID, err = idempotencyKey(r.Header)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, err.Error())
			return
		}
		if body.ChatID != "" {
			id, err := uuid.Parse(body.ChatID)
			if err != nil {
				httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid chatId")
				return
			}
			body.ChatID = id.String()
		}
	}

	// Never on a regenerate: the KB was decided when the question was first
	// answered, and re-routing would either move the answer to a different
	// corpus than the one above it in the thread, or — since the chat is bound
	// to its KB — 403 in resolveOrCreateChat. The router would also be reading
	// the CLIENT's message, which a regenerate is about to discard.
	//
	// Never for a chat started in a role either: roles belong to the KB the
	// starter question was shown on, so a role chat stays there.
	//
	// Never in a preview (kbaccess.PreviewRoleHeader) either: the previewed
	// role belongs to this KB, and the router picks by the caller's own
	// access, not the previewed role's.
	preview := ""
	if a := kbaccess.AccessFromContext(ctx); a != nil {
		preview = a.PreviewRole
	}
	routeEligible := body.RegenerateOfMessageID == "" && body.RoleID == "" && preview == ""
	if async {
		autoRoute := routeEligible && r.URL.Query().Get("route") == "auto"
		if autoRoute && body.ChatID != "" && !h.asyncTurns.reader.CheckChatView(ctx, w, user, body.ChatID) {
			return
		}
		retry, err := h.asyncTurns.runner.Preflight(ctx, user.ID, body.ChatID, requestID, autoRoute)
		if err != nil {
			writeAsyncAdmissionError(ctx, w, err)
			return
		}
		if retry.ID != "" {
			if retry.AGUI != nil {
				writeAsyncAdmissionError(ctx, w, chatturn.ErrNotFound)
				return
			}
			h.asyncTurns.reader.Attach(ctx, w, retry, user, preview)
			return
		}
	}
	// Web search asked for on a turn that cannot honour it: refuse here,
	// before the KB router, the chat row and the usage record, so a refusal
	// leaves nothing behind (see refuseWebSearchTurn for what is checked).
	if status, msg := h.refuseWebSearchTurn(ctx, body, streamMode); status != 0 {
		httputil.WriteErrorCtx(ctx, w, status, msg)
		return
	}

	if routeEligible {
		ctx, kbID = h.maybeRouteKB(ctx, r, user, kbID, body.Message)
	}

	// Per-KB config: once kb_id is final, swap to a request-local handler whose
	// reader + SearchService overlay this KB's kb_site_configs overrides. No-op
	// (returns h) when the KB has no overrides.
	h = h.forKB(ctx, kbID)

	// The async reader projects frames on attachment. A request-bound
	// answer determines citation visibility once its KB is resolved.
	if !async {
		ctx = h.withCitationVisibility(ctx, kbID, user)
	}

	// Attachments are checked before the chat row and the usage record, so a
	// refused file leaves nothing behind (attachments_http.go).
	newAttachments, attachLimits, attErr := h.validateTurnAttachments(ctx, body, user.ID, kbID)
	if attErr != nil {
		attErr.write(ctx, w)
		return
	}

	// The role is checked before the chat row and the usage record too.
	if body.RoleID != "" {
		has, err := h.store.KBHasRole(ctx, kbID, body.RoleID)
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("check chat role: %w", err))
			return
		}
		if !has {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "unknown roleId")
			return
		}
	}

	if async {
		h.sendAsyncKBChat(ctx, w, user, kbID, preview, requestID, body, newAttachments, attachLimits)
		return
	}

	chatID, chatPreview, ok := h.resolveOrCreateChat(ctx, w, body.ChatID, kbID, user.ID, body.Message, body.RoleID, preview)
	if !ok {
		return
	}
	ctx = h.withChatPreview(ctx, kbID, user, preview, chatPreview)

	// A legacy turn records usage once ownership and the new chat are resolved.
	if h.usageRecorder != nil {
		h.usageRecorder.Record(ctx, kbChatUsage(ctx, kbID, user.ID))
	}

	anchor, ok := h.resolveTurnAnchor(ctx, w, chatID, &body)
	if !ok {
		return
	}
	var stream *chatStream
	if streamMode {
		stream = &chatStream{w: w}
	}
	_ = h.executeKBChat(ctx, w, kbChatInput{
		body: body, chatID: chatID, kbID: kbID, userID: user.ID, anchor: anchor,
		attachments: newAttachments, attachLimits: attachLimits,
	}, stream)
}

func (h *Handler) withTurnRecorders(ctx context.Context) context.Context {
	// AP-A3: bind per-turn budgets onto ctx (defaults are unlimited so
	// existing eval / dev paths see no behaviour change).
	ctx = h.attachTurnBudget(ctx)

	// AP-B4: per-turn tool-call recorder. Attached unconditionally —
	// orchestrators that don't dispatch any MCP tools snapshot an
	// empty slice, which the agent_decisions row stores as the JSONB
	// '[]' default. recordAgentDecision snapshots before its own
	// detached insert goroutine.
	ctx = WithToolCallRecorder(ctx, &ToolCallRecorder{})
	// The turn's steps as they stream, stored with the AI message.
	ctx = withTrajectoryRecorder(ctx)

	return ctx
}

func (h *Handler) withChatPreview(ctx context.Context, kbID string, user *auth.Claims, preview, stored string) context.Context {
	if stored != "" && stored != preview {
		if access := kbaccess.AccessFromContext(ctx); access != nil {
			ctx = kbaccess.WithAccess(ctx, access.WithPreview(stored))
		}
		ctx = h.withCitationVisibility(ctx, kbID, user)
	}
	return ctx
}

func kbChatUsage(ctx context.Context, kbID, userID string) usage.Event {
	return usage.Event{KbID: kbID, UserID: userID, APIKeyID: auth.APIKeyIDFromContext(ctx), Surface: usage.SurfaceWeb}
}

func (h *Handler) resolveTurnAnchor(ctx context.Context, w http.ResponseWriter, chatID string, body *sendMessageRequest) (turnAnchor, bool) {
	// A malformed or foreign parent falls back to full-chat history.
	anchor := turnAnchor{ParentMessageID: h.parentInChat(ctx, chatID, SanitizeParentMessageID(body.ParentMessageID))}
	if body.RegenerateOfMessageID != "" {
		regen, ok := h.resolveRegenerate(ctx, w, chatID, body)
		if !ok {
			return anchor, false
		}
		anchor.Regenerate = regen
	}
	return anchor, true
}

type kbChatInput struct {
	body                 sendMessageRequest
	chatID, kbID, userID string
	anchor               turnAnchor
	attachments          []newAttachment
	attachLimits         *attachmentLimits
}

func (h *Handler) executeKBChat(ctx context.Context, w http.ResponseWriter, in kbChatInput, stream *chatStream) error {
	body, chatID, kbID, userID, anchor := in.body, in.chatID, in.kbID, in.userID, in.anchor
	streamMode := stream != nil
	if streamMode {
		defer stream.stop()
	}

	lang := body.Language
	if !supportedLanguages[lang] {
		lang = defaultLanguage
	}
	dateLine := SystemPromptDateLine(ctx, h.siteConfigReader, lang)

	// Recent turns, loaded once: the answer-history block (every answer
	// path), the transform-follow-up route and the follow-up condense step all
	// need them. publicapi and the agent chat still go through CondenseFollowUp,
	// which loads its own.
	//
	// A regenerate carries its own history rather than re-loading it: both
	// loaders read a nil parent as "no anchor given" and fall back to the
	// WHOLE chat, which for a regenerate at the start of a chat would hand
	// the answer being replaced straight back to the answer LLM.
	var convRows []MessageRow
	if anchor.Regenerate != nil {
		convRows = anchor.Regenerate.HistoryRows
	} else {
		convRows = h.loadConversationRows(ctx, chatID, anchor.ParentMessageID)
		if streamMode && stream.async != nil && anchor.ParentMessageID == nil {
			convRows = excludeAdmittedMessages(convRows, stream.async.turn)
		}
	}
	answerHistory := h.answerHistory(ctx, convRows)

	// Attached documents of the conversation (and of this question), loaded at
	// most once: here when topic agent mode has to know them, else below.
	var regenQuestion []string
	if anchor.Regenerate != nil {
		regenQuestion = []string{anchor.Regenerate.UserMsg.ID}
	}
	turnDocs := sync.OnceValue(func() *turnDocuments {
		return h.prepareTurnDocuments(ctx, kbID, lang, in.attachLimits, convRows, regenQuestion, in.attachments)
	})

	// Topic agent mode (chat_topic_agent_enabled): the agent answers the
	// streaming turns of a conversation with an attached document, reformat
	// follow-ups included — except a turn limited to a subset of the topic's
	// files, running a document comparison or asking about one, which the
	// standard path serves (R12b). A turn without a document is answered as
	// with the mode off.
	//
	// The rule reads the documents from a ctx, as codeTurnFor's caller does:
	// ctx itself gets them only below, after the reformat route.
	var agentFiles *topicFileScope
	topicAgent := streamMode && ChatTopicAgentEnabled(ctx, h.siteConfigReader) &&
		!h.comparisonTurn(ctx, body) &&
		hasTurnDocument(withTurnDocuments(ctx, turnDocs()))
	if topicAgent {
		var narrows bool
		agentFiles, narrows = h.topicFileSelection(ctx, kbID, body.SelectedFileIDs)
		topicAgent = !narrows
	}

	// Transform follow-up: "kannst du das als Tabelle erstellen?" asks to
	// reformat the PREVIOUS ANSWER. Re-retrieving here is wrong twice over —
	// a fresh corpus search redefines the scope (all events instead of the
	// ones just shown), and the condensed query can even hijack the
	// corpus-table map-reduce. Route the turn to a retrieval-free completion
	// over the previous answer instead. Checked before CondenseFollowUp so a
	// positive saves the condense LLM call.
	// A question that brings new attachments is never a reformat of the
	// previous answer.
	transformCtx := ctx // without the documents
	transform := func() (bool, error) {
		if body.Enhance != "" || len(in.attachments) != 0 || !ChatTransformFollowupEnabled(transformCtx, h.siteConfigReader) || !IsTransformFollowUpQuery(body.Message) {
			return false, nil
		}
		prev := lastAIMessage(convRows)
		if prev == nil {
			return false, nil
		}
		return true, h.handleTransformFollowUp(transformCtx, w, body, chatID, kbID, lang, userID, anchor, prev, convRows, stream)
	}
	if !topicAgent {
		if done, err := transform(); done {
			return err
		}
	}

	// The documents ride on ctx, so every answer path below reads the same
	// set (attachments.go).
	ctx = withTurnDocuments(ctx, turnDocs())

	// chat_sse_early_open_enabled: headers + the `: open` comment go out
	// now, so the client sees bytes during condense/classify/retrieval, and
	// progress events stream live instead of being replayed after retrieval.
	// The stream wrapper's heartbeat (httputil.StartSSE) keeps pinging until
	// this handler returns. Every validation error (4xx) is decided above
	// this line; the two late errors below end the open stream with an error
	// frame + [DONE] instead of an HTTP 500.
	if streamMode && ChatSSEEarlyOpenEnabled(ctx, h.siteConfigReader) {
		stream.openEarly(ctx)
	}

	// The agent skips condense, classification, graph routing, the policy
	// and deep chat. When it cannot be built nothing was written, and the
	// turn continues below as if the mode were off (the question row it
	// wrote is reused through anchor.resolved).
	if topicAgent {
		if handled, err := h.answerWithTopicAgent(ctx, w, stream, in, &anchor, lang, dateLine, answerHistory, earlierCodeOutputs(convRows), agentFiles); handled {
			return err
		}
		if done, err := transform(); done {
			return err
		}
	}

	// Condensing needs a preceding turn. A regenerate at the start of a chat
	// has none (convRows is empty there, so condense would be a no-op anyway).
	searchQuery := body.Message
	if anchor.Regenerate == nil || anchor.Regenerate.HistoryParentID != nil {
		searchQuery, _ = CondenseFromHistory(ctx, h.aiResolver, condenseHistoryFromRows(convRows), body.Message, kbID, lang, ChatCondenseModel(ctx, h.siteConfigReader))
	}
	rawQuery := RawQueryForRetrieval(ChatCondenseKeepRawEnabled(ctx, h.siteConfigReader), body.Message, searchQuery)

	cls := h.classifyQuery(ctx, searchQuery, body.Enhance, kbID, lang)

	var kbSystemPrompt string
	ctx, kbSystemPrompt = h.assembleSystemPrompt(ctx, chatID, kbID, userID, lang, searchQuery)

	reasoningLevel := h.turnReasoningLevel(ctx, body, kbID, chatID)

	// AP-C4 graph-routing decision shared across all dispatch paths —
	// the resolved subgraph chunks thread through whichever orchestrator
	// handles the turn (Supervisor / Plan-Execute / Agentic / DeepChat /
	// standard PrepareChatContext).
	graphDec, graphChunkIDs, bridgeChunks := h.resolveGraphRouting(ctx, kbID, searchQuery, cls.QueryType)

	// In-chat document comparison: an attachment + at least one mode + the
	// feature gate routes this turn to the comparison orchestrator (handled
	// inside tryDeepChat's dispatch switch as the highest-priority case).
	// Computed here so the deep-chat gate fires even when the query itself is
	// not classified complex_reasoning.
	compareEnabled := CompareEnabled(ctx, h.siteConfigReader)
	runCompare := willRunComparison(compareEnabled, body.AttachmentID, body.ComparisonModes)

	// Follow-up over a prior upload: when an attachment rides along but this is
	// NOT a fresh comparison run (no modes), inject a capped block of the
	// uploaded document + prior findings into the KB system prompt so the user
	// can ask about the upload without re-uploading. Best-effort: load failures
	// and foreign-owned attachments are silently skipped. Threads through both
	// the deep-chat path and the standard PrepareChatContext path because both
	// receive kbSystemPrompt below.
	if shouldInjectFollowUpContext(body.AttachmentID, runCompare, h.attachmentStore != nil) {
		if att, aerr := h.attachmentStore.Get(ctx, body.AttachmentID); aerr == nil && att.UserID == userID {
			kbSystemPrompt = prependBlock(buildFollowUpContext(att), kbSystemPrompt)
		}
	}

	// W6-R6 / Wave-6 fix round 1: the orchestrator policy is resolved HERE,
	// above the complexity gate, not inside tryDeepChat. `isComplex` is
	// definitionally "the classifier said complex_reasoning" (classifyQuery
	// sets UseHyDE && UseMultiQuery only on that branch), so a policy read
	// below this line could never steer a lookup or an enumeration turn — and
	// `when.query_type` exists precisely to name those.
	turnPol := h.resolveTurnPolicy(ctx, kbID, cls.QueryType, searchQuery, lang, body, answerHistory)

	// Topic agent mode for questions (chat_topic_agent_questions_enabled): a
	// streaming question without an attached document is searched below as
	// always, and the agent answers from the results. A policy rule that
	// applied keeps its route, also one naming "standard", and a turn that
	// asks for web search stays here: the agent has none.
	agentQuestions := streamMode && ChatTopicAgentQuestionsEnabled(ctx, h.siteConfigReader) &&
		!turnPol.gate.Applied && !h.comparisonTurn(ctx, body) && !hasTurnDocument(ctx) && !webSearchRequested(body.WebSearch)

	// Deep chat: complex streaming queries get a 2-step research agent.
	// Comparison turns also route through tryDeepChat (its switch dispatches
	// the comparison orchestrator) regardless of complexity classification.
	//
	// The policy arm only ever WIDENS this gate — with no policy, or with no
	// matching rule, opensDeepChatDispatch() is false and the condition is
	// byte-identical to the pre-W6-R6 one, so a lookup turn still never
	// enters tryDeepChat. A rule naming "standard" does not widen it either
	// (see turnPolicy.opensDeepChatDispatch); its rule index is recorded on
	// the standard path below.
	isComplex := cls.UseHyDE && cls.UseMultiQuery
	deepChatAttempted := false
	if shouldTryDeepChat(isComplex, runCompare, streamMode, turnPol) {
		deepChatAttempted = true
		if stream.async != nil {
			if err := stream.async.sink.PromoteToAgent(ctx); err != nil {
				return fmt.Errorf("set multi-step turn deadline: %w", err)
			}
		}
		if handled, err := h.tryDeepChat(ctx, stream, chatID, kbID, lang, dateLine, searchQuery, rawQuery, cls.QueryType, kbSystemPrompt, reasoningLevel, body, anchor, graphDec, graphChunkIDs, bridgeChunks, answerHistory, turnPol, agentQuestions); handled {
			return err
		}
		// Deep chat failed — fall through to standard path.
	}

	// W6-R16: "a forced orchestrator whose dependencies are missing falls back
	// through the existing orchestrator-error → PrepareChatContext path" — and
	// that fall-back has to be VISIBLE, or an operator who forces a route with
	// missing dependencies sees a perfectly ordinary answer and no reason why.
	// tryDeepChat's own event buffer is discarded when it returns false, so
	// the event is re-emitted into the standard path's buffer below; the log
	// line covers the non-streaming and the buffer-less cases.
	policyFellThrough := deepChatAttempted && turnPol.opensDeepChatDispatch()
	if policyFellThrough {
		logctx.From(ctx).Warn("chat.orchestrator_policy.fallthrough",
			"policy_rule", turnPol.gate.RuleIndex,
			"orchestrator", turnPol.gate.Orchestrator,
			"mode", turnPol.gate.Mode,
			"kb_id", kbID,
		)
	}

	// Buffer trajectory/CRAG events emitted during PrepareChatContext —
	// SSE headers are not yet written, so they have to be replayed
	// later (mirror the tryDeepChat buffer-and-replay pattern). When
	// streamMode is false collectEmit stays nil so the helper short-
	// circuits and the slice never allocates. On an early-opened turn the
	// events go out live as well; the buffer is still kept because
	// recordStandardPathDecision derives the agent_decisions outcome from it,
	// and executeStreamingAnswer skips the replay on live streams.
	var bufferedTrajectory []map[string]any
	var collectEmit func(data map[string]any)
	if streamMode {
		collectEmit = func(data map[string]any) {
			bufferedTrajectory = append(bufferedTrajectory, data)
			if stream.live {
				stream.emit(ctx, data)
			}
		}
	}
	if policyFellThrough {
		idx := turnPol.gate.RuleIndex
		emitTrajectory(collectEmit, TrajectoryEvent{
			Stage:      "orchestrator_policy",
			Decision:   "fallthrough",
			Reason:     "forced orchestrator " + turnPol.gate.Orchestrator + " could not run; answering on the standard path",
			Mode:       turnPol.gate.Mode,
			PolicyRule: &idx,
		}, nil)
	}
	// A prefer rule that could not apply is shown by tryDeepChat in its own
	// buffer; when the agent takes the turn, or an orchestrator that sent it
	// fails, that buffer is not used, so the event goes into this path's
	// buffer, unless a live frame already carried it. Only with
	// agentQuestions, so every other turn stays as it is.
	if deepChatAttempted && agentQuestions && turnPol.gate.Matched && !turnPol.gate.Applied && !stream.policyNearMissSent {
		idx := turnPol.gate.RuleIndex
		emitTrajectory(collectEmit, TrajectoryEvent{
			Stage:      "orchestrator_policy",
			Decision:   "fallthrough",
			Reason:     "prefer rule matched but " + turnPol.gate.Orchestrator + " is disabled",
			Mode:       turnPol.gate.Mode,
			PolicyRule: &idx,
		}, nil)
	}
	params := ChatContextParams{
		KbID:                  kbID,
		SearchQuery:           searchQuery,
		Language:              lang,
		CurrentDateLine:       dateLine,
		Enhance:               body.Enhance,
		FileIDs:               body.SelectedFileIDs,
		HyDE:                  cls.UseHyDE,
		MultiQuery:            cls.UseMultiQuery,
		KbSystemPrompt:        kbSystemPrompt,
		QueryType:             cls.QueryType,
		Emit:                  collectEmit,
		GraphSubgraphChunkIDs: graphChunkIDs,
		BridgeChunks:          bridgeChunks,
		RecencyLister:         h.recencyLister,
		TabularRouter:         h.tabularRouter,
		RawQuery:              rawQuery,
		FileDates:             h.fileDates,
	}

	// AP-C4 trajectory event (standard path): the decision was computed
	// in resolveGraphRouting above; emit the event here so the
	// streaming client's reasoning panel sees it interleaved with the
	// other PrepareChatContext events.
	emitGraphDecision(collectEmit, graphDec)

	chatCtx, err := PrepareChatContext(ctx, h.aiResolver, h.searchService, h.siteConfigReader, params)
	if err != nil {
		logctx.From(ctx).Error("chat.send: prepare context", "error", err, "chat_id", chatID, "user_id", userID, "kb_id", kbID)
		return stream.pipelineError(ctx, w, "failed to prepare context", err)
	}

	enhancedQuery := chatCtx.EnhancedQuery
	hasEnhanced := enhancedQuery != ""
	var enhancedQueryPtr *string
	if hasEnhanced {
		enhancedQueryPtr = &enhancedQuery
	}
	userMsg, err := h.resolveTurnUserMessage(ctx, AddMessageParams{
		ChatID:        chatID,
		Role:          "user",
		Content:       body.Message,
		IsEnhanced:    hasEnhanced,
		EnhancedQuery: enhancedQueryPtr,
		AttachmentIDs: newAttachmentIDs(ctx),
	}, anchor)
	if err != nil {
		logctx.From(ctx).Error("chat.send: save user message", "error", err, "chat_id", chatID, "user_id", userID, "kb_id", kbID)
		return stream.pipelineError(ctx, w, "failed to save user message", err)
	}

	rp := chatResponseParams{
		span:               trace.SpanFromContext(ctx),
		chatID:             chatID,
		kbID:               kbID,
		lang:               lang,
		userMessage:        body.Message,
		reasoningLevel:     reasoningLevel,
		webSearch:          body.WebSearch,
		userMsgID:          userMsg.ID,
		chatCtx:            chatCtx,
		bufferedTrajectory: bufferedTrajectory,
		chatStartTime:      time.Now(),
		history:            answerHistory,
		// W6-R6: a rule that FORCED the standard route pinned this turn, so
		// the agent_decisions row records it. standardPathRule() returns nil
		// for every other case — including a fall-through from a failed
		// orchestrator, where the forced route did not answer and claiming it
		// did would corrupt the measurement (that row stays NULL, and the
		// trajectory event above is where the fall-through is visible).
		policyRule: standardPathPolicyRule(turnPol, deepChatAttempted),
		// W6-R8: feeds the per-route answer-tool allowlist in
		// writeStreamingResponse.
		queryType:         cls.QueryType,
		isGlobalSynthesis: IsGlobalSynthesisQuery(searchQuery),
	}
	if agentQuestions {
		// When the agent cannot be built nothing was written, and the normal
		// answer below uses the same search results and question row.
		if handled, err := h.answerQuestionWithTopicAgent(ctx, stream, rp, topicAgentParams{
			UserID:           userID,
			FirstQuery:       cmp.Or(enhancedQuery, searchQuery),
			EarlierOutputs:   earlierCodeOutputs(convRows),
			EarlierSources:   earlierSourceTexts(convRows),
			EarlierQuestions: earlierQuestionTexts(convRows),
			Files:            selectedFileScope(body.SelectedFileIDs),
		}); handled {
			return err
		}
	}
	if streamMode {
		return h.executeStreamingAnswer(ctx, stream, rp)
	}
	h.writeJSONResponse(ctx, w, rp)
	return nil
}

// ---------------------------------------------------------------------------
// Orchestrator policy (W6-R6) — resolved once per turn in SendMessage
// ---------------------------------------------------------------------------

// turnPolicy is the once-per-turn resolution of chat_orchestrator_policy,
// handed from SendMessage into tryDeepChat so the document is read and the
// signal bag built exactly once.
//
// `gate` is a PRE-decision: it answers "may this turn reach the deep-chat
// dispatch at all", using the orchestrator flags read straight from
// site_config. It deliberately knows nothing about the comparison /
// corpus-table arms — those are re-evaluated (and win) inside
// SelectOrchestratorWithPolicy, which is the authoritative decision for the
// turn. The two agree by construction: same document, same signals, and
// policyEnabledFromConfig builds the same map OrchestratorInputs.policyEnabled
// does (pinned by TestPolicyEnabledMapsAgree).
type turnPolicy struct {
	policy  chatpolicy.OrchestratorPolicy
	signals chatpolicy.Signals
	gate    chatpolicy.Decision
}

// opensDeepChatDispatch reports whether the policy alone justifies entering
// tryDeepChat for a turn the complexity classifier would not have sent there.
//
// A rule naming "standard" is deliberately excluded: the standard path is
// where such a turn already goes, so widening the gate for it would only swap
// PrepareChatContext for RunDeepChat — a routing change the operator did not
// ask for. Its rule index is recorded on the standard path instead.
func (tp turnPolicy) opensDeepChatDispatch() bool {
	return tp.gate.Applied && tp.gate.Orchestrator != chatpolicy.OrchestratorStandard
}

// standardPathRule is the rule index the standard path should record: set only
// when a rule FORCED the standard route for this turn. nil in every other
// case, including a fall-through from a failed orchestrator (the forced route
// did not answer, so the row must not claim it did).
func (tp turnPolicy) standardPathRule() *int {
	if !tp.gate.Applied || tp.gate.Orchestrator != chatpolicy.OrchestratorStandard {
		return nil
	}
	idx := tp.gate.RuleIndex
	return &idx
}

// shouldTryDeepChat is SendMessage's deep-chat entry gate, extracted so the
// W6-R6 widening is directly testable (a condition written inline in a 300-line
// handler is only reachable through an end-to-end turn).
//
// The first three arms are the pre-W6-R6 gate verbatim. The fourth is the
// policy, and it can only ever ADD turns: with no policy, or with no matching
// rule, or with a rule naming "standard", opensDeepChatDispatch() is false and
// this function returns exactly what the original condition returned — which
// is what keeps a lookup or enumeration turn out of tryDeepChat by default.
//
// streamMode still gates everything: tryDeepChat writes SSE, so a
// non-streaming turn cannot use it no matter what the policy says. A rule
// forcing a non-standard orchestrator on a non-streaming turn therefore does
// not apply, and correctly records no rule index.
func shouldTryDeepChat(isComplex, runCompare, streamMode bool, tp turnPolicy) bool {
	return (isComplex || runCompare || tp.opensDeepChatDispatch()) && streamMode
}

// standardPathPolicyRule is what the standard path records in
// agent_decisions.policy_rule. A rule that forced "standard" pinned the turn,
// so it is recorded — but only when the deep-chat dispatch was never
// attempted. When it WAS attempted and fell through, the route the rule named
// did not answer; the row stays NULL and the fall-through is reported as a
// trajectory event and a log line instead.
func standardPathPolicyRule(tp turnPolicy, deepChatAttempted bool) *int {
	if deepChatAttempted {
		return nil
	}
	return tp.standardPathRule()
}

// policyEnabledFromConfig reads the six policy-nameable orchestrator flags
// from site_config into the enabled map chatpolicy.Decide expects. It is the
// reader-sourced twin of OrchestratorInputs.policyEnabled, which builds the
// same map from already-resolved inputs inside tryDeepChat.
func policyEnabledFromConfig(ctx context.Context, reader SiteConfigReader) map[string]bool {
	planExecute := ChatPlanExecuteEnabled(ctx, reader)
	return map[string]bool{
		"drift":            ChatDriftEnabled(ctx, reader),
		"longcontext":      ChatLongContextEnabled(ctx, reader),
		"supervisor":       ChatSupervisorEnabled(ctx, reader),
		"plan_execute":     planExecute,
		"plan_execute_dag": planExecute,
		"agentic":          ChatAgenticEnabled(ctx, reader),
	}
}

// resolveTurnPolicy reads chat_orchestrator_policy and, when a policy exists,
// builds the signal bag and the entry-gate decision.
//
// Everything past the read is skipped for an empty policy — the default, and
// the fail-soft result of an unparseable stored document — so a deployment
// without a policy pays one site_config read and neither of the two regex
// classifiers, and every gate below behaves exactly as it did before W6-R6.
func (h *Handler) resolveTurnPolicy(
	ctx context.Context,
	kbID, queryType, searchQuery, lang string,
	body sendMessageRequest,
	answerHistory []ai.ChatHistoryEntry,
) turnPolicy {
	tp := turnPolicy{
		policy: ChatOrchestratorPolicy(ctx, h.siteConfigReader),
		gate:   chatpolicy.Decision{RuleIndex: -1},
	}
	if len(tp.policy) == 0 {
		return tp
	}
	tp.signals = chatpolicy.Signals{
		QueryType:        queryType,
		GlobalSynthesis:  IsGlobalSynthesisQuery(searchQuery),
		Enumeration:      IsEnumerationQuery(searchQuery, lang),
		RecencyListing:   IsRecencyListingQuery(searchQuery),
		HasFileSelection: len(body.SelectedFileIDs) > 0,
		HistoryTurns:     len(answerHistory),
		KBID:             kbID,
	}
	tp.gate = chatpolicy.Decide(tp.policy, tp.signals, policyEnabledFromConfig(ctx, h.siteConfigReader))
	return tp
}

// emitGraphDecision shows the graph-routing decision as a step, if it fired.
func emitGraphDecision(emit func(map[string]any), dec GraphTraversalDecision) {
	if !dec.Fired || emit == nil {
		return
	}
	queries := make([]string, 0, len(dec.MatchedEntities))
	for _, e := range dec.MatchedEntities {
		queries = append(queries, e.CanonicalName)
	}
	emitTrajectory(emit, TrajectoryEvent{
		Stage:    "decision",
		Decision: "graph_traversal",
		Reason:   dec.Outcome,
		Queries:  queries,
		Findings: len(dec.MatchedEntities),
	}, nil)
}

// ---------------------------------------------------------------------------
// tryDeepChat — 2-step research agent for complex streaming queries
// ---------------------------------------------------------------------------

// tryDeepChat attempts the deep chat path for complex queries. Returns true if
// it handled the response (success or error written to SSE), false if the caller
// should fall through to the standard chat path. With agentQuestions the topic
// agent may answer the turn (OrchTopicAgent): then it returns false at once,
// and the caller runs the agent after the standard path's search.
func (h *Handler) tryDeepChat(
	ctx context.Context,
	stream *chatStream,
	chatID, kbID, lang, dateLine, searchQuery, rawQuery, queryType, kbSystemPrompt, reasoningLevel string,
	body sendMessageRequest,
	anchor turnAnchor,
	graphDec GraphTraversalDecision,
	graphChunkIDs []string,
	bridgeChunks map[string]int,
	answerHistory []ai.ChatHistoryEntry,
	turnPol turnPolicy,
	agentQuestions bool,
) (bool, error) {
	ctx, span := observability.Tracer().Start(ctx, "chat.deep_chat")
	defer span.End()

	// Run deep chat research. Planning-phase LLM calls (RewriteQuery /
	// ExpandQuery / HyDE / MultiQuery) go to the configured enrichment
	// model when one is set, so deep chat stays responsive while the
	// streamed answer still uses the main ChatModel.
	deepParams := DeepChatParams{
		KbID:            kbID,
		ChatID:          chatID,
		Message:         body.Message,
		Query:           searchQuery,
		Language:        lang,
		FileIDs:         body.SelectedFileIDs,
		KbSystemPrompt:  kbSystemPrompt,
		ReasoningLevel:  reasoningLevel,
		PlanningModel:   EnrichmentModel(ctx, h.siteConfigReader),
		QueryType:       queryType,
		GraphChunkIDs:   graphChunkIDs,
		BridgeChunks:    bridgeChunks,
		HyPESearch:      HyPESearchEnabled(ctx, h.siteConfigReader),
		CurrentDateLine: dateLine,
	}

	// Build an emit function that buffers events until SSE headers are set.
	// We'll collect progress events and replay them once we commit to SSE.
	// On an early-opened turn they also stream live and the
	// replay below is skipped; the buffer stays because finishDeepChatAnswer
	// derives the agent_decisions outcome from it. Events of an orchestrator
	// that then fails and falls through stay visible on that path — they
	// were already sent, where the buffered path drops them.
	var progressEvents []map[string]any
	collectEmit := func(data map[string]any) {
		progressEvents = append(progressEvents, data)
		if stream.live {
			stream.emit(ctx, data)
		}
	}

	// AP-C4 trajectory event for the orchestrator path (mirrors the
	// emission in the standard path's PrepareChatContext flow). Done
	// here so the streaming client's reasoning panel sees the
	// graph_traversal decision regardless of which orchestrator runs.
	// With agentQuestions the turn may be left to the agent, which must not
	// have sent anything: the event then waits for the route.
	if !agentQuestions {
		emitGraphDecision(collectEmit, graphDec)
	}

	// Phase 3 §F: when the master switch is on AND the query is the
	// complex_reasoning class AND the caller didn't ask for an explicit
	// Enhance pass, route to the agentic loop. Otherwise fall through
	// to the existing 2-step RunDeepChat. (The streaming-mode predicate
	// is implicit here — tryDeepChat is only invoked from the streaming
	// branch of SendMessage.)
	var chatCtx *ChatContext
	var err error

	agenticEnabled := ChatAgenticEnabled(ctx, h.siteConfigReader)
	planExecuteEnabled := ChatPlanExecuteEnabled(ctx, h.siteConfigReader)
	supervisorEnabled := ChatSupervisorEnabled(ctx, h.siteConfigReader)
	driftEnabled := ChatDriftEnabled(ctx, h.siteConfigReader)
	longContextEnabled := ChatLongContextEnabled(ctx, h.siteConfigReader)
	corpusTableEnabled := ChatCorpusTableEnabled(ctx, h.siteConfigReader)

	// In-chat document comparison takes top priority over every orchestrator
	// (including corpus-table) — an explicit attachment + modes is an
	// unambiguous user intent, so it should never be hijacked by a query
	// classifier. attachmentStore being non-nil is the infrastructure guard.
	comparisonReady := h.attachmentStore != nil &&
		willRunComparison(CompareEnabled(ctx, h.siteConfigReader), body.AttachmentID, body.ComparisonModes)

	// The full precedence ladder now lives in SelectOrchestrator
	// (orchestrator_select.go) — this call site only resolves inputs.
	// Rationale for each gate, preserved from the original inline ladder:
	//   - corpus-table: two-stage gate (keyword classifier + optional LLM
	//     confirm). The comparison gate short-circuits it so the
	//     classifier — and especially the optional confirm LLM call — never
	//     runs on comparison turns.
	//   - drift: full iterative DRIFT takes priority over the other
	//     orchestrators, but only for global-synthesis queries (its primer
	//     is wasted on narrow lookups). Narrow gate → it rarely intercepts;
	//     everything else falls through to
	//     supervisor/plan-execute/agentic/standard unchanged.
	//   - longcontext (W3-R5): the System-2 wide-retrieval route, promoted
	//     from a PrepareChatContext-internal branch — which the streaming
	//     path never reaches — to a real orchestrator. Same narrow
	//     global-synthesis gate as drift, and below it: DRIFT is the more
	//     specific answer for those queries when its KG communities exist.
	//   - supervisor: Phase 3 §3.2 supervisor takes priority over both
	//     plan-execute and agentic when the gate is on. Plan §3.2 ship
	//     gate: "non-regression on lookup/enumeration; ≥ 2 pp gain on
	//     complex_reasoning MRR or nDCG" — only the eval harness can decide
	//     whether the gate flips, so this gate stays per-deployment opt-in.
	orchIn := OrchestratorInputs{
		QueryType:             queryType,
		EnhanceRequested:      body.Enhance != "",
		ComparisonReady:       comparisonReady,
		CorpusTableEnabled:    corpusTableEnabled,
		CorpusChunksAvailable: h.corpusChunks != nil,
		IsCorpusQuery:         IsCorpusComparisonQuery(searchQuery, lang),
		CorpusRouterLLMOn:     ChatCorpusTableRouterLLMEnabled(ctx, h.siteConfigReader),
		DriftEnabled:          driftEnabled,
		IsGlobalSynthesis:     IsGlobalSynthesisQuery(searchQuery),
		LongContextEnabled:    longContextEnabled,
		SupervisorEnabled:     supervisorEnabled,
		PlanExecuteEnabled:    planExecuteEnabled,
		AgenticEnabled:        agenticEnabled,
		TopicAgentQuestions:   agentQuestions,
	}

	// W6-R6: the operator's per-query orchestrator policy, resolved once per
	// turn by SendMessage (resolveTurnPolicy) — it also gates whether this
	// function is reached at all for a non-complex turn. Re-deciding it HERE
	// rather than reusing turnPol.gate is deliberate: only this call site
	// knows the comparison / corpus-table arms, and W6-R16 requires
	// those to win over any rule.
	//
	// The corpus-table confirmation is an LLM call; SelectOrchestrator
	// invokes this at most once, and only after every higher-priority gate
	// has already failed and the cheap keyword classifier has already
	// matched — preserving the original short-circuit that kept this call
	// off the hot path.
	orch, policyDec := SelectOrchestratorWithPolicy(orchIn, turnPol.policy, turnPol.signals, func() bool {
		return ai.ConfirmCorpusComparison(ctx, h.aiResolver, searchQuery, kbID, lang, ChatCorpusTableModel(ctx, h.siteConfigReader))
	})
	if orch == OrchTopicAgent {
		// The agent answers from the standard path's search: nothing ran or
		// failed here, so nothing is emitted or counted.
		return false, nil
	}
	if agentQuestions {
		emitGraphDecision(collectEmit, graphDec)
	}

	// policyRule is what agent_decisions.policy_rule records: the rule that
	// actually PINNED the route. A matched-but-not-applied prefer rule left
	// the ladder in charge, so it must stay NULL on the row — the trajectory
	// event below is where that near-miss is visible.
	var policyRule *int
	if policyDec.Applied {
		idx := policyDec.RuleIndex
		policyRule = &idx
	}
	if policyDec.Matched {
		idx := policyDec.RuleIndex
		decision, reason := policyDec.Orchestrator, "rule matched (mode="+policyDec.Mode+")"
		if !policyDec.Applied {
			decision = "fallthrough"
			reason = "prefer rule matched but " + policyDec.Orchestrator + " is disabled"
		}
		emitTrajectory(collectEmit, TrajectoryEvent{
			Stage:      "orchestrator_policy",
			Decision:   decision,
			Reason:     reason,
			Mode:       policyDec.Mode,
			PolicyRule: &idx,
		}, nil)
		if !policyDec.Applied && stream.live {
			stream.policyNearMissSent = true
		}
	}

	// The `considered` denominator for rag_longcontext_route_total: the
	// operator gate is on and the turn was eligible, but the keyword
	// classifier did not fire. `fired` is recorded inside RunLongContextChat.
	if longContextEnabled && orchIn.complexAndUnenhanced() && !orchIn.IsGlobalSynthesis {
		observability.RecordLongContextRoute("considered", "")
	}

	logctx.From(ctx).Info("rag.deep_chat.dispatch",
		"supervisor_enabled", supervisorEnabled,
		"plan_execute_enabled", planExecuteEnabled,
		"agentic_enabled", agenticEnabled,
		"drift_enabled", driftEnabled,
		"longcontext_enabled", longContextEnabled,
		"corpus_table_enabled", corpusTableEnabled,
		"query_type", queryType,
		"enhance", body.Enhance,
		"will_run_comparison", orch == OrchComparison,
		"will_run_corpus_table", orch == OrchCorpusTable,
		"will_run_drift", orch == OrchDrift,
		"will_run_longcontext", orch == OrchLongContext,
		"will_run_supervisor", orch == OrchSupervisor,
		"will_run_plan_execute", orch == OrchPlanExecute,
		"will_run_agentic", orch == OrchAgentic,
		"orchestrator", string(orch),
	)

	plateau := ResolvePlateauConfig(ctx, h.siteConfigReader)
	// Phase 2 §2.1: wire the MCP tool dispatcher into the plan-execute
	// orchestrator only when (a) the handler was constructed with a
	// dispatcher AND (b) the site_config gate is on. Either condition
	// being false leaves the orchestrator on the legacy direct-search
	// path so the rollout stays per-deployment opt-in.
	var planExecuteTools ToolDispatcher
	if h.toolDispatcher != nil && ChatUseMCPTools(ctx, h.siteConfigReader) {
		planExecuteTools = h.toolDispatcher
	}

	switch orch {
	case OrchComparison:
		userID := ""
		if u := auth.UserFromContext(ctx); u != nil {
			userID = u.ID
		}
		cmpParams := ComparisonChatParams{
			KbID:            kbID,
			ChatID:          chatID,
			Language:        lang,
			Model:           CompareModel(ctx, h.siteConfigReader),
			Modes:           body.ComparisonModes,
			MaxSections:     CompareMaxSections(ctx, h.siteConfigReader),
			Concurrency:     CompareConcurrency(ctx, h.siteConfigReader),
			PeersPerSection: ComparePeersPerSection(ctx, h.siteConfigReader),
		}
		structured := func(c context.Context, prompt, system, kb, model string, spec *ai.StructuredSpec) (string, error) {
			res, gerr := ai.GenerateCompletionStructured(c, h.aiResolver, prompt, system, kb, model, spec)
			if gerr != nil {
				return "", gerr
			}
			return res.Content, nil
		}
		cmpDeps := ComparisonDeps{Store: h.attachmentStore, Search: h.searchService.Search, Structured: structured}
		var cmpFindings []Finding
		chatCtx, cmpFindings, err = RunComparisonChat(ctx, cmpDeps, body.AttachmentID, userID, cmpParams, collectEmit)
		if err == nil && chatCtx != nil {
			// Drive the post-dispatch streamer to emit a prose SUMMARY over the
			// findings. The streamer (below) feeds chatCtx.SystemPrompt +
			// body.Message to ai.StreamCompletionWithHistory and ignores
			// chatCtx.Context, so the findings text is embedded into the system
			// prompt here (ComparisonSummaryPrompt's wording refers to "the
			// following findings"). The structured findings were already streamed
			// as a comparisonFindings event; this prose is the gist.
			chatCtx.SystemPrompt = comparisonSummaryPromptFor(lang, cmpFindings)
		}

	case OrchCorpusTable:
		chatCtx, err = RunCorpusTableChat(ctx, h.aiResolver, h.searchService, h.corpusChunks, CorpusTableParams{
			KbID:           kbID,
			Query:          searchQuery,
			Language:       lang,
			FileIDs:        body.SelectedFileIDs,
			KbSystemPrompt: kbSystemPrompt,
			Model:          ChatCorpusTableModel(ctx, h.siteConfigReader),
			MaxFiles:       ChatCorpusTableMaxFiles(ctx, h.siteConfigReader),
			Concurrency:    ChatCorpusTableConcurrency(ctx, h.siteConfigReader),
		}, collectEmit)

	case OrchDrift:
		driftParams := DriftChatParams{
			KbID:            kbID,
			Query:           searchQuery,
			Language:        lang,
			CurrentDateLine: dateLine,
			FileIDs:         body.SelectedFileIDs,
			KbSystemPrompt:  kbSystemPrompt,
			PlanningModel:   ResolveFastTierModel(ctx, h.siteConfigReader, "chat_drift_model"),
			MaxFollowups:    ChatDriftMaxFollowups(ctx, h.siteConfigReader),
			PrimerTopK:      ChatDriftPrimerTopK(ctx, h.siteConfigReader),
			SearchTopK:      ChatDriftSearchTopK(ctx, h.siteConfigReader),
			GraphChunkIDs:   graphChunkIDs,
			BridgeChunks:    bridgeChunks,
			HyPESearch:      HyPESearchEnabled(ctx, h.siteConfigReader),
		}
		chatCtx, err = RunDriftChat(ctx, h.aiResolver, h.searchService, driftParams, collectEmit)

	case OrchLongContext:
		// Knobs are resolved inside RunLongContextChat from h.siteConfigReader
		// (the per-KB-overlaid reader SendMessage installed via forKB), so the
		// per-KB `chat_longcontext_mode` override is honoured. Only the fields
		// that come from THIS request are set here.
		chatCtx, err = RunLongContextChat(ctx, h.aiResolver, h.searchService, h.siteConfigReader, LongContextParams{
			KbID:            kbID,
			Query:           searchQuery,
			Language:        lang,
			CurrentDateLine: dateLine,
			KbSystemPrompt:  kbSystemPrompt,
			FileIDs:         body.SelectedFileIDs,
			RawQuery:        rawQuery,
			GraphChunkIDs:   graphChunkIDs,
			BridgeChunks:    bridgeChunks,
			HyPESearch:      HyPESearchEnabled(ctx, h.siteConfigReader),
			Emit:            collectEmit,
		})

	case OrchSupervisor:
		// Resolved HERE, not at wiring time: h is the per-KB handler
		// (SendMessage swapped it via forKB before calling tryDeepChat),
		// so this reader carries the KB's kb_site_configs overrides. The
		// router's own cfgFn only ever sees the global reader.
		var tabularCfg *TabularRouterConfig
		if h.siteConfigReader != nil {
			cfg := ResolveTabularRouterConfig(ctx, h.siteConfigReader)
			tabularCfg = &cfg
		}
		// Resolve the conflict knobs only behind the master flag: the OFF
		// path (the default everywhere) then costs one bool read instead of
		// four config lookups per Supervisor turn. The zero value skips the
		// pass, which is exactly what an OFF flag means.
		var conflictCfg ConflictConfig
		if ChatConflictSurfacingEnabled(ctx, h.siteConfigReader) {
			conflictCfg = ResolveConflictConfig(ctx, h.siteConfigReader)
		}
		supervisorParams := SupervisorChatParams{
			KbID:            kbID,
			Query:           searchQuery,
			Language:        lang,
			CurrentDateLine: dateLine,
			FileIDs:         body.SelectedFileIDs,
			KbSystemPrompt:  kbSystemPrompt,
			PlanningModel:   EnrichmentModel(ctx, h.siteConfigReader),
			GraphChunkIDs:   graphChunkIDs,
			BridgeChunks:    bridgeChunks,
			HyPESearch:      HyPESearchEnabled(ctx, h.siteConfigReader),
			MultiSpecialist: ChatSupervisorMultiSpecialist(ctx, h.siteConfigReader),
			TabularRouter:   h.tabularRouter,
			RawQuery:        rawQuery,

			TabularRouterConfig:      tabularCfg,
			SufficientContextEnabled: ChatSufficientContextEnabled(ctx, h.siteConfigReader),
			SufficientContextModel:   ResolveFastTierModel(ctx, h.siteConfigReader, "chat_sufficient_context_model"),
			ConflictConfig:           conflictCfg,
			FileDates:                h.fileDates,
		}
		chatCtx, err = RunSupervisorChat(ctx, h.aiResolver, h.searchService, supervisorParams, collectEmit)

	case OrchPlanExecute:
		planningModel := ChatPlanExecuteModel(ctx, h.siteConfigReader)
		if planningModel == "" {
			planningModel = EnrichmentModel(ctx, h.siteConfigReader)
		}
		planExecuteParams := PlanExecuteParams{
			KbID:            kbID,
			Query:           searchQuery,
			Language:        lang,
			CurrentDateLine: dateLine,
			FileIDs:         body.SelectedFileIDs,
			KbSystemPrompt:  kbSystemPrompt,
			PlanningModel:   planningModel,
			MaxSubQueries:   ChatPlanExecuteMaxSubQueries(ctx, h.siteConfigReader),
			MaxIterations:   ChatPlanExecuteMaxIterations(ctx, h.siteConfigReader),
			TokenBudget:     ChatPlanExecuteTokenBudget(ctx, h.siteConfigReader),
			Plateau:         plateau,
			Tools:           planExecuteTools,
			// W6-R16: a "plan_execute_dag" policy rule is plan-execute with
			// the DAG pinned on for this turn — the name has no
			// chat.Orchestrator of its own. OR, never override: a
			// deployment with chat_plan_execute_dag already on keeps it.
			DAG:           ChatPlanExecuteDAG(ctx, h.siteConfigReader) || policyDec.ForceDAG,
			MaxDAGDepth:   ChatPlanExecuteMaxDAGDepth(ctx, h.siteConfigReader),
			MaxDAGNodes:   ChatPlanExecuteMaxDAGNodes(ctx, h.siteConfigReader),
			GraphChunkIDs: graphChunkIDs,
			BridgeChunks:  bridgeChunks,
			HyPESearch:    HyPESearchEnabled(ctx, h.siteConfigReader),
		}
		// AP-B3: tool-aware planner. Only meaningful when DAG is on
		// AND a dispatcher is wired AND the gate is set. Catalog is
		// rebuilt per request so admin tool-config changes take effect
		// on the next chat without restart. ToolRunner adapts the
		// existing dispatcher into the executor's interface.
		if planExecuteParams.DAG && ChatPlanExecuteToolAware(ctx, h.siteConfigReader) {
			if mcpDisp, ok := planExecuteTools.(*MCPDispatcher); ok && mcpDisp != nil {
				planExecuteParams.ToolAware = true
				planExecuteParams.ToolCatalog = mcpDisp.PlanToolCatalog(kbID)
				planExecuteParams.ToolRunner = mcpDisp
			} else {
				logctx.From(ctx).Warn("plan_execute: tool-aware gate is on but dispatcher is not MCPDispatcher; falling back to legacy planner")
			}
		}

		// AP-D3: inter-level critic. Wired only when DAG mode is
		// also on (the critic operates on DAG levels). The model
		// override falls back to the planning model, which itself
		// falls back to the default chat model — three-layer resolution.
		if planExecuteParams.DAG && ChatPlanExecuteDAGIterative(ctx, h.siteConfigReader) {
			criticModel := ChatPlanExecuteDAGIterativeModel(ctx, h.siteConfigReader)
			if criticModel == "" {
				criticModel = planningModel
			}
			planExecuteParams.DAGCritic = newAIDAGCritic(h.aiResolver, kbID, lang, criticModel)
		}
		chatCtx, err = RunPlanExecuteChat(ctx, h.aiResolver, h.searchService, planExecuteParams, collectEmit)

	case OrchAgentic:
		agenticParams := AgenticChatParams{
			KbID:            kbID,
			Query:           searchQuery,
			Language:        lang,
			CurrentDateLine: dateLine,
			FileIDs:         body.SelectedFileIDs,
			KbSystemPrompt:  kbSystemPrompt,
			PlanningModel:   EnrichmentModel(ctx, h.siteConfigReader),
			MaxHops:         ChatAgenticMaxHops(ctx, h.siteConfigReader),
			Plateau:         plateau,
			GraphChunkIDs:   graphChunkIDs,
			BridgeChunks:    bridgeChunks,
			HyPESearch:      HyPESearchEnabled(ctx, h.siteConfigReader),
		}
		chatCtx, err = RunAgenticChat(ctx, h.aiResolver, h.searchService, agenticParams, collectEmit)

	case OrchStandard:
		chatCtx, err = RunDeepChat(ctx, h.aiResolver, h.searchService, deepParams, collectEmit)
	default:
		// Defensive: an unrecognized Orchestrator value must never leave
		// chatCtx nil — fall back to the same 2-step research path standard
		// turns use.
		chatCtx, err = RunDeepChat(ctx, h.aiResolver, h.searchService, deepParams, collectEmit)
	}
	if err != nil {
		// Agentic or deep chat failed — fall through to standard path.
		return false, nil
	}

	// Resolve source dates before committing to the streaming answer. A
	// failed legacy question insert still falls through to the standard path.
	enrichSourceDates(ctx, h.fileDates, chatCtx.Sources)
	var enhancedQuery *string
	if chatCtx.EnhancedQuery != "" {
		enhancedQuery = &chatCtx.EnhancedQuery
	}
	userMsg, err := h.resolveTurnUserMessage(ctx, AddMessageParams{
		ChatID:        chatID,
		Role:          "user",
		Content:       body.Message,
		IsEnhanced:    enhancedQuery != nil,
		EnhancedQuery: enhancedQuery,
		AttachmentIDs: newAttachmentIDs(ctx),
	}, anchor)
	if err != nil {
		return false, nil
	}
	return true, h.executeStreamingAnswer(ctx, stream, chatResponseParams{
		span: span, chatID: chatID, kbID: kbID, lang: lang, userMessage: body.Message,
		reasoningLevel: reasoningLevel, webSearch: body.WebSearch, userMsgID: userMsg.ID,
		chatCtx: chatCtx, bufferedTrajectory: progressEvents, history: answerHistory,
		queryType: queryType, isGlobalSynthesis: orchIn.IsGlobalSynthesis, policyRule: policyRule,
		deepOrchestrator: &orch,
	})
}

func (h *Handler) recordDeepPathDecision(ctx context.Context, p chatResponseParams, started time.Time) {
	// Phase 1 §1.4: log the orchestrator's outcome row for the admin
	// metrics panel. agentOutcomeFromEvents maps the trajectory's
	// terminal `answer` stage to the closed-enum outcome label.
	mode := "standard"
	switch *p.deepOrchestrator {
	case OrchComparison:
		mode = "comparison"
	case OrchCorpusTable:
		mode = "corpus_table"
	case OrchDrift:
		mode = "drift"
	case OrchLongContext:
		mode = "longcontext"
	case OrchSupervisor:
		mode = "supervisor"
	case OrchPlanExecute:
		mode = "plan_execute"
	case OrchAgentic:
		mode = "agentic"
	}
	outcome, hops, rounds := agentOutcomeFromEvents(p.bufferedTrajectory)
	if outcome == "" {
		outcome = "answered"
	}
	if mode == "agentic" {
		rounds = 0
	} else {
		hops = 0
	}
	h.recordAgentDecision(ctx, p.kbID, mode, outcome, hops, rounds, time.Since(started).Milliseconds(), p.policyRule)

}
