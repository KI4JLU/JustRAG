export interface MessageSource {
    index?: number;  // 1-based citation number
    fileName: string;
    fileId?: string;
    content: string;
    score: number;
    pages?: number[];
    nodeKind?: string;
    // A chat attachment (or library file) cited as a source: set instead of
    // fileId. Its content is a 600-character snippet.
    userFileId?: string;
    // A web page the agent read (web_search / web_fetch): its address.
    // fileName holds the page title, createdAt the fetch time; no fileId.
    url?: string;
    // The topic an agent chat's kb_search found it in (Atlas#357): its
    // preview and download follow that topic's rights.
    kbId?: string;
    // Freshness (Wave-3 Task 5/6): the underlying file's created_at, and — RSS
    // origins only — its published_at. Both omitted on the wire when unset:
    // old messages predate this enrichment, and non-RSS files have no
    // publishedAt at all. Display publishedAt ?? createdAt.
    createdAt?: string;
    publishedAt?: string;
}

// CitationStatus is one entry in MessageVerification.citations — produced
// by the deterministic n-gram validator, or (method: 'span') by the
// Wave-3 span verifier. `n` is the 1-based citation number as it appears
// in the answer ([3] → n=3). Discriminated union enforces the backend
// invariant: verified=true has no reason, verified=false always carries
// one of the stable keys "out_of_range" / "no_overlap". `span` is present
// only for method 'span': RUNE offsets (Unicode code points, end
// exclusive) into the corresponding `sources[n-1].content` — convert with
// `Array.from(content)` before slicing, never `content.slice`, since JS
// strings index UTF-16 code units.
export type CitationStatus =
    | { n: number; verified: true; method?: 'ngram' | 'semantic' | 'span'; span?: { start: number; end: number } }
    | { n: number; verified: false; reason: 'out_of_range' | 'no_overlap' };

// FlaggedClaimStatus is one entry produced by the Phase 3 §3.3
// factuality verifier. The `reason` is a closed enum mirroring the
// backend: unsupported / contradicted / out_of_scope. cited_n is the
// 1-based citation number the answer attached to this claim, or 0
// when the claim has no [N] citation.
export interface FlaggedClaimStatus {
    claim_text: string;
    reason: 'unsupported' | 'contradicted' | 'out_of_scope';
    cited_n?: number;
}

// FactualityVerification is the on-disk shape persisted under
// MessageVerification.factuality. A nil/undefined pointer means the
// verifier did NOT run; an empty flagged_claims array means it ran
// and the answer was clean.
export interface FactualityVerification {
    flagged_claims: FlaggedClaimStatus[];
}

// ChunkRelevanceStatus mirrors the backend ai.ChunkRelevance (ISREL):
// per-source relevance verdicts from the AP-D2 Self-RAG verifier.
export interface ChunkRelevanceStatus {
    n: number;
    verdict: 'relevant' | 'partially_relevant' | 'irrelevant';
}

// UsefulnessStatus mirrors the backend ai.UsefulnessVerdict (ISUSE):
// whether the answer actually addresses the question.
export interface UsefulnessStatus {
    verdict: 'yes' | 'partial' | 'no';
    reason: string;
}

// SelfRAGVerification is the AP-D2 unified-verifier shape persisted under
// MessageVerification.self_rag. When present it REPLACES `factuality` — the
// two are mutually exclusive in the post-response path — and the flagged
// claims live under `issup` (mirroring the backend JSON tags isrel/issup/isuse).
export interface SelfRAGVerification {
    isrel: ChunkRelevanceStatus[];
    issup: FlaggedClaimStatus[];
    isuse: UsefulnessStatus;
}

export interface MessageVerification {
    verified: boolean;          // LLM factchecker verdict; default false when factcheck didn't run
    score: number;              // 0-100; 0 when factcheck didn't run
    issues: string[];           // empty when factcheck didn't run
    citations?: CitationStatus[]; // present only when the n-gram validator ran
    factuality?: FactualityVerification | null; // present only when the verifier ran
    self_rag?: SelfRAGVerification | null; // present only when Self-RAG ran; replaces `factuality`
}

// TrajChunkRef is the per-step chunk preview surfaced to the trajectory
// panel. The full chunk content lives on the existing `sources` SSE event;
// this carries just enough metadata to render "found 3 chunks from these
// files" without doubling the SSE payload.
export interface TrajChunkRef {
    idx: number;
    file_name: string;
    score: number;
}

// TrajectoryEvent is the unified envelope for streaming agentic-chat
// progress to the frontend. The orchestrators (agentic_chat,
// plan_execute_chat) and the standard CRAG path each emit one event per
// decision point; the step timeline above the answer
// (components/agentSteps) renders them, the reasoning among them.
//
// Stage values:
//   plan             Plan-and-Execute planner emitted a sub-query list
//   iterate          Plan-and-Execute iterate stage ran one round
//   hop              Agentic-chat ran one hop
//   decision         CRAG branch decision (proceed/rewrite/abstain) or other
//                    non-search reasoning step
//   answer           Orchestrator finished and is about to hand off to the LLM
//   refine_start     AP-A2 factuality gate decided to refine; carries the
//                    chosen mode (surgical|holistic) and the trigger count.
//                    Frontend paints "Korrigiert nach Faktencheck …" while the
//                    refine LLM call runs.
//   refine_complete  Refine call finished. Carries the word-level diff (added/
//                    removed/kept chunks), the mode that ran, and the v2
//                    verifier's residual claim count. ClaimsAfter = -1 is the
//                    sentinel for "v2 verifier errored — keep the refined
//                    text but flag the verdict as unknown".
//   reasoning        Not an event: the marker of where the model's thinking
//                    began among the steps (stored by the backend, inserted
//                    live by useChatStream). Its text is Message.reasoning.
//   …                the full list is TrajectoryEvent's doc in
//                    go-backend/internal/chat/trajectory.go; every stage the
//                    UI labels is in components/agentSteps/buildSteps.ts.
export interface DiffChunk {
    kind: 'added' | 'removed' | 'kept';
    text: string;
}
export interface TrajectoryEvent {
    stage: 'plan' | 'iterate' | 'hop' | 'decision' | 'answer' | 'refine_start' | 'refine_complete' | string;
    step?: number;
    query?: string;
    queries?: string[];
    chunks?: TrajChunkRef[];
    decision?: string;
    reason?: string;
    findings?: number;
    mode?: 'surgical' | 'holistic' | string;
    diff?: DiffChunk[];
    claims_before?: number;
    claims_after?: number;
    // refine_complete: full refined answer with original whitespace/newlines.
    // Set whenever the refine pass actually changed the answer. Use this to
    // rebuild message content — the word-level diff is newline-lossy.
    refined_text?: string;
    // answer_degenerate_guard: the configured run limit
    // (chat_answer_degenerate_run_limit) and the length the repeated run had
    // reached when the guard cut the completion, both in runes. Omitted by the
    // backend when zero, so both are optional.
    limit?: number;
    run_length?: number;
    // agent_worked: how long the agent worked on the answer, in ms.
    duration_ms?: number;
    // longcontext_reduce: findings the token budget cut from the tail.
    dropped?: number;
    // orchestrator_policy: the 0-based chat_orchestrator_policy rule index.
    policy_rule?: number;
    /** An answer-time tool call's argument preview (agent_tool_call). */
    args?: string;
    /** The topic ids a recommend_topic call recommends: join buttons above the composer. */
    topics?: string[];
    /** An agent chat tool call's id (agent_tool_call and its result): the
     *  step row shows the call's approval by it. */
    tool_call_id?: string;
    /** The Agent or delegate_ call a sub-agent's step belongs to; its tool_call_id is unique only within that call. */
    parent_call_id?: string;
    /** An agent chat reasoning event's thinking text: one per stretch of thinking. */
    text?: string;
    /** A TodoWrite call's task list (agent_tool_call): the whole list as the call set it; absent when empty. */
    todos?: AgentTodo[];
    /** An AskUserQuestion call's question texts (agent_tool_call). */
    questions?: string[];
    /** The user's answer per question, on the call's result; absent when skipped. */
    answers?: Record<string, string>;
}

/** One item of the agent's task list, in Claude's TodoWrite shape. */
export interface AgentTodo {
    content: string;
    /** The task in present continuous form, shown while it is in progress. */
    activeForm: string;
    status: 'pending' | 'in_progress' | 'completed';
}

export interface TableColumn {
    key: string;
    label: string;
    type: 'string' | 'number' | 'date';
    deriveFrom?: string;
}

export interface StructuredTable {
    columns: TableColumn[];
    rows: Array<Record<string, unknown>>;
    truncated: boolean;
    totalFiles: number;
}

/** An uploaded question attachment or a file generated with an agent answer. */
export interface MessageAttachment {
    userFileId: string;
    name: string;
    mime: string;
    size: number;
    /** The prompt-injection screen flagged the file (once per library file, Atlas#246). */
    injectionFlag?: boolean;
    injectionDetail?: InjectionDetail;
}

/**
 * A prompt-injection finding, snake_case verbatim from the Go Finding JSON
 * (internal/promptsafety). snippet is untrusted document text: render it as
 * data (a tooltip), never as markup.
 */
export interface InjectionDetail {
    rule?: string;
    position?: number;
    snippet?: string;
    screened_at?: string;
}

export type ChatTurnStatus = 'running' | 'finished' | 'stopped' | 'failed';
export type ChatTurnReason = 'error' | 'timeout' | 'interrupted';

export interface ChatTurnSummary {
    id: string;
    status: ChatTurnStatus;
    reason: ChatTurnReason | null;
    revision: number;
    /** The agent paused this finished turn for the user's answer; reading the chat keeps it. */
    approvalPending?: boolean;
    seq?: number;
}

export interface ChatTurnEvent {
    chatId: string;
    kbId: string | null;
    turn: ChatTurnSummary | null;
    unread: boolean;
    manualUnread?: boolean;
    manualUnreadRevision?: number;
    seq?: number;
}

export interface ToolApproval {
    runId: string;
    toolCallId: string;
    tool: string;
    interruptId?: string;
    approved: boolean;
    scope: 'once' | 'chat';
    automatic: boolean;
}

export interface Message {
    /** Ephemeral label for the agent chat's existing typing indicator. */
    pluginActivity?: import('../chatTurns/pluginActivity').PluginActivity;
    toolApprovals?: ToolApproval[];
    /** Client-only action on a branch whose regenerate send failed. */
    retryRegenerate?: boolean;
    id?: string;              // DB UUID, undefined during streaming
    /** When the message was written (ISO); set locally for a message of this session. */
    createdAt?: string;
    /** Client-side render key: the temp id a streamed message was created
     *  under, kept when `id` is remapped to the DB UUID so its row does not
     *  remount (and replay its entrance animation). Unset for loaded messages. */
    renderKey?: string;
    /** Display only (agent chat): the paused runs' text `content` starts with; the run's own text follows it. */
    carriedText?: string;
    parentMessageId?: string; // Parent in tree
    role: 'user' | 'ai';
    content: string;
    sources?: MessageSource[];
    // Library references on questions and agent answers (GET /api/chats/{id}/messages).
    attachments?: MessageAttachment[];
    structured_table?: StructuredTable | null;
    isEnhanced?: boolean;
    reasoning?: string;
    followUpQuestions?: string[];
    turnStatus?: ChatTurnStatus;
    turnReason?: ChatTurnReason | null;
    /** A running async answer that waits for one of the user's turn slots. */
    turnQueued?: boolean;
    /** A running async answer: when its work started (epoch ms, from the turn snapshot). */
    turnWorkStartedAt?: number;
    childIds?: string[];      // Computed client-side
    feedback?: 'positive' | 'negative' | null;
    feedbackComment?: string;
    feedbackUpdatedAt?: string;
    /** Why a negative feedback was given (FEEDBACK_REASONS). */
    feedbackReason?: FeedbackReason;
    /** The giver let the topic's owners see question and answer. */
    feedbackShared?: boolean;
    isDeepSearch?: boolean;
    verification?: MessageVerification | null;
    traceId?: string | null;
    // The answer's agent steps: one entry per orchestrator decision point
    // (plan/iterate/hop/decision/answer/…), plus a `reasoning` marker where
    // the model's thinking began. Live from the `agentTrajectory` SSE events
    // (useChatStream), after a reload from the stored `trajectory` of the
    // message (GET /api/chats/{id}/messages). Undefined when the turn had no
    // steps.
    trajectory?: TrajectoryEvent[];
    // Conflicting-sources report (Wave 5, chat_conflict_surfacing_enabled):
    // populated live from the `conflicts` SSE frame (useChatStream, right
    // after `sources`) and from the persisted `conflicts` column on reload
    // (useChat.handleSelectChat). Bare array on every surface — the backend
    // omits the key entirely when the turn's report is empty, so this stays
    // undefined rather than an empty array in that case.
    conflicts?: MessageConflict[];
}

// MessageConflict is one entry in Message.conflicts, produced when the
// conflict-surfacing pass finds two cited sources disagreeing on a claim.
// `sourceA`/`sourceB` are 1-based citation indices into the same `sources`
// array the FE already renders (same convention as CitationStatus.n);
// `fileA`/`fileB` are the two files' names for display. `kind` distinguishes
// an outright contradiction from one source being superseded by a newer one;
// `newer` names which side is more recent when known ('a' -> fileA,
// 'b' -> fileB, 'unknown' -> not determinable).
export interface MessageConflict {
    claim: string;
    sourceA: number;
    sourceB: number;
    kind: 'contradiction' | 'superseded';
    newer: 'a' | 'b' | 'unknown';
    fileA: string;
    fileB: string;
}

export interface User {
    id: string;
    username: string;
    role: string;
    firstName?: string;
    lastName?: string;
    email?: string;
    authMethod?: string;
    /** A seed account (`admin`, `ilias-lfassistant`): the deployment sets its password. */
    systemAccount?: boolean;
}

// KbRole is the caller's role on a KB, per kb_members: 'view' < 'edit' <
// 'admin' < 'owner'. A KnowledgeBase.myRole of undefined means the caller has
// no kb_members row — an implicit viewer on a published global KB.
export type KbRole = 'view' | 'edit' | 'admin' | 'owner';

// KbAssignableRole is the subset a share/invite dialog may grant, mirroring
// the backend's kbaccess.Assignable check on PUT /members/{userId} and
// POST /members/bulk. 'owner' is deliberately absent: ownership moves only
// through the explicit transfer endpoint, never through a role picker.
export type KbAssignableRole = 'view' | 'edit' | 'admin';

// KbMember is one row of GET /api/kb/{id}/members' `members` array (Task 9,
// consumed by MembersModal). firstName/lastName mirror the nullable DB
// columns; role is never absent — every member row has one.
export interface KbMember {
    userId: string;
    username: string;
    firstName?: string | null;
    lastName?: string | null;
    role: KbRole;
    createdAt: string;
}

// KbInviteLink mirrors one element of GET /api/kb/{id}/invite-links' `links`
// array (kbinvites.Link). The token is returned in full on every read — the
// link has to stay re-copyable, which is why it is stored in plaintext
// server-side.
export interface KbInviteLink {
    id: string;
    kbId: string;
    token: string;
    role: KbAssignableRole;
    label: string | null;
    createdByName: string | null;
    createdAt: string;
    redemptionCount: number;
    lastUsedAt: string | null;
}

export interface KnowledgeBase {
    id: string;
    name: string;
    description: string | null;
    userId: string | null;
    createdAt: string;
    ownerFirstName?: string | null;
    ownerLastName?: string | null;
    ownerUsername?: string | null;
    isPro: boolean;
    isGlobal?: boolean;
    isPublished?: boolean;
    headerText?: string | null;
    examplePrompts?: string | null;
    language?: 'en' | 'de';
    systemPrompt?: string | null;
    // Card information-scent metadata (improvement #6) — returned by the KB list
    // endpoints so Home cards can show size + freshness without a per-card fetch.
    fileCount?: number;
    failedFileCount?: number;
    processingFileCount?: number;
    turnCount?: number;
    lastActivityAt?: string | null;
    /** The caller's own last turn in the KB (any surface); absent when they never used it. What „Genutzt" shows. */
    myLastActivityAt?: string | null;
    // Oldest file's effective date, MIN(COALESCE(published_at, created_at)),
    // omitted when the KB has no files. No card surface reads it since the
    // freshness chip was replaced by the „Aktualisiert" line; kept because the
    // list endpoints still send it.
    oldestFileAt?: string;
    // When content was last successfully ingested (API.md): the latest ingest
    // time of a `completed` or `partial` file — ingest time, not the
    // document's own date. Omitted while no file has been ingested. Backs the
    // card's „Aktualisiert" line.
    lastIngestedAt?: string;
    // Caller's own role + total member count — returned by the same list
    // endpoints (Task 8). myRole is undefined for an implicit viewer with no
    // kb_members row (e.g. a published global KB nobody explicitly joined).
    myRole?: KbRole;
    memberCount?: number;
    // The caller's own topic filters, joined into GET /api/kb,
    // GET /api/kb/global and GET /api/kb/{id} (migration 0077). They are on
    // the payload rather than behind a per-card request because the chip row
    // filters client-side off one response. userCategoryIds are the CALLER's
    // private categories (GET /api/kb-user-categories) — unrelated to the
    // admin-curated catalog taxonomy in KbCategory. Both are optional here
    // because the API-key surfaces never carry them (API.md); every
    // session-facing KB row, PATCH and POST /api/kb included, does.
    isFavorite?: boolean;
    userCategoryIds?: string[];
    /** The catalog category the topic's title card shows (GET /api/kb card field); absent when none. */
    category?: KbCategory | null;
    /** The start page's colours, the card's cover band (GET /api/kb card field); absent = none. */
    colors?: { from: string; to: string } | null;
    // visibility is the stored truth since migration 0065; isGlobal above is
    // the derived mirror kept for API compatibility.
    visibility?: 'private' | 'public';
    // Per-KB source permissions (migration 0089, API.md "Source permissions").
    // Written by a KB admin through PATCH /api/kb/{id}; absent on the API-key
    // surfaces. viewer* apply to the view role, editor* to the edit role.
    viewerSeeSources?: boolean;
    viewerPreviewSources?: boolean;
    viewerDownloadSources?: boolean;
    viewerSeeCitations?: boolean;
    editorSeeSources?: boolean;
    editorAddSources?: boolean;
    editorPreviewSources?: boolean;
    editorDownloadSources?: boolean;
    editorSeeCitations?: boolean;
    // The caller's own resolved permissions on this KB, computed by the
    // backend from role + flags so the client never re-derives the ladder.
    capabilities?: KbCapabilities;
    // The caller's resolved role (API.md "Source permissions"): unlike
    // myRole also for an implicit role. Set wherever capabilities is.
    effectiveRole?: KbRole;
    /** Where effectiveRole comes from: a kb_members row, a published public KB, the system role. */
    roleOrigin?: KbRoleOrigin;
    /** Who added the caller's kb_members row; absent when nobody else did. */
    roleGrantedBy?: { firstName?: string | null; lastName?: string | null; username: string; role?: KbRole | null } | null;
    /** GET /api/kb/{id} answered with X-KB-Preview-Role: the role effectiveRole and capabilities were resolved as. */
    previewRole?: KbPreviewRole;
    /**
     * The caller joined this public topic themselves and it is not published
     * at the moment: their chats stay readable, but the chat routes refuse
     * with kb_not_published_readonly until it is published again.
     */
    chatReadOnly?: boolean;
    /** When the public topic was released again after being offline; absent if that never happened. */
    republishedAt?: string;
}

export type KbRoleOrigin = 'member' | 'public' | 'systemAdmin' | 'superadmin';

/** The roles a KB admin or owner can preview a KB as (X-KB-Preview-Role). */
export type KbPreviewRole = 'view' | 'edit';

/** The per-KB source flags a KB admin can switch (PATCH /api/kb/{id}). */
export type KbSourceFlag =
    | 'viewerSeeSources'
    | 'viewerPreviewSources'
    | 'viewerDownloadSources'
    | 'viewerSeeCitations'
    | 'editorSeeSources'
    | 'editorAddSources'
    | 'editorPreviewSources'
    | 'editorDownloadSources'
    | 'editorSeeCitations';

export type KbSourceFlags = Record<KbSourceFlag, boolean>;

/** GET /api/kb… `capabilities`: what the CALLER may do with this KB's sources. */
export interface KbCapabilities {
    seeSources: boolean;
    addSources: boolean;
    /** Open a source in the in-app preview; downloadSources includes it. */
    previewSources: boolean;
    downloadSources: boolean;
    seeCitations: boolean;
    manageSources: boolean;
}

export interface SafeAIConfig {
    id: string;
    name: string;
    provider: string;
    is_active: boolean;
    chat_models: string[];
    embedding_models: string[];
    rerank_models: string[];
    tts_models: string[];
    reasoning_models: string[];
}

export interface FileEntry {
    id: string;
    name: string;
    type: string;
    status: 'pending' | 'processing' | 'completed' | 'error';
    progress: number;
    origin: string;
    createdAt: string;
    /** The library file this KB copy belongs to (library-backed rows only). */
    userFileId?: string;
    selected?: boolean;
    rssFeedId?: string;
    confluenceSourceId?: string | null;
    gitRepoSourceId?: string | null;
    /** The web source (a crawl or one fetched page) a page's copy belongs to. */
    webSourceId?: string | null;
    errorStage?: string;
    errorMessage?: string;
    currentStage?: string;
    stageIndex?: number;
    stageTotal?: number;
    stageDetail?: string;
    // Ingest prompt-injection screening verdict (migration 0072, W5-R8).
    // Advisory only: a flagged file was ingested, chunked and is retrieved
    // exactly like any other — the flag says the document carries
    // instruction-shaped text, nothing more. Only files from external
    // sources (rss/confluence/git/crawl) are ever screened; own uploads
    // never are, so injectionFlag is always false for them.
    injectionFlag?: boolean;
    // Snake_case field names verbatim from the Go Finding struct's JSON
    // tags (go-backend/internal/promptsafety/screen.go) — do not camelCase
    // them. snippet is untrusted, document-derived text: render it as data
    // (a tooltip), never as markup and never back into a prompt.
    injectionDetail?: {
        rule?: string;
        position?: number;
        snippet?: string;
        screened_at?: string;
    };
}

// Tabular file detail (Phase 4) — mirrors tabular.FileTabularDTO / TableDTO /
// ColumnDTO (go-backend/internal/tabular/report_dto.go) as served by
// GET /api/kb/{id}/files/{fileId}/tabular. Field names are snake_case
// verbatim from the Go JSON tags — do not camelCase them. Optionality
// mirrors each Go field's `omitempty` tag exactly (go-backend/internal/tabular/types.go).
export interface TabularColumn {
    original: string;
    name: string;
    type: string;
    role?: string;
    description?: string;
    shadow_of?: string;
    shadow_column?: string;
    null_count: number;
    distinct_count: number;
    coercion_failed: number;
    samples?: string[];
    value_set?: string[];
    lookup?: TabularLookup;
}

// A column's link to a lookup table of the same file (tabular.LookupRef):
// without `via` the column holds codes whose name is `label` where `key`
// equals the code; with `via` it holds an already looked-up value keyed by
// that column. `source` says how the ingest found it ("heuristic" = inferred).
export interface TabularLookup {
    table: string;
    key: string;
    label: string;
    via?: string;
    source: 'formula' | 'validation' | 'heuristic';
}

export interface TabularTable {
    sheet_index: number;
    region_index: number;
    sheet_name: string;
    table_name: string;
    sheet_kind: string;
    hidden: boolean;
    header_row: number; // -1 = none
    row_count: number;
    columns: TabularColumn[];
}

// One page of a materialized table — GET
// /api/kb/{id}/files/{fileId}/tabular/rows (kb.TabularRowsDTO). Columns by SQL
// name, cells as SQL text (null for NULL). `id` is the _rowid (ingest order,
// not the Excel row). `matched` counts the rows passing search and the
// empty-row filter; empty_rows / empty_columns come with offset 0 only.
export interface TabularRow {
    id: number;
    empty: boolean;
    cells: (string | null)[];
}

export interface TabularRows {
    table_name: string;
    sheet_name: string;
    columns: string[];
    rows: TabularRow[];
    row_count: number;
    matched: number;
    empty_rows?: number;
    empty_columns?: string[];
    offset: number;
    limit: number;
}

// TabularSheetReport mirrors tabular.SheetReport. Note: dropped_columns is an
// INT COUNT, not a list (Ruling R71) — the Go field is `DroppedColumns int`.
export interface TabularSheetReport {
    name: string;
    kind: string;
    hidden: boolean;
    header_row: number;
    columns: number;
    rows_read: number;
    rows_materialised: number;
    rows_embedded: number;
    rows_past_cap: number;
    formula_cells_empty: number;
    coercion_failures: number;
    used_llm: boolean;
    dropped_columns: number;
    notes?: string[];
    tables?: string[];
}

export interface TabularParseReport {
    version: number;
    materialised: boolean;
    sheets: TabularSheetReport[];
}

export interface TabularFileDetail {
    report: TabularParseReport | null;
    tables: TabularTable[];
}

/** One topic of an agent chat (PUT/DELETE /api/chats/{id}/topics/{kbId}). */
export interface ChatTopic {
    kbId: string;
    /** Picked by the user in the composer, or searched by the agent. */
    addedBy: 'user' | 'agent';
    /** The user stopped using it: still listed, no longer preferred. */
    stopped?: boolean;
}

export interface ChatEntry {
    turn?: ChatTurnSummary | null;
    unread?: boolean;
    manualUnread?: boolean;
    manualUnreadRevision?: number;
    seq?: number;
    id: string;
    kbId: string;
    userId: string;
    title: string;
    agentId?: string;
    agentName?: string;
    /** An agent chat's topics (Atlas#357), in the order they were added. */
    topics?: ChatTopic[];
    canSend?: boolean;
    sendDisabledReason?: 'agent_unavailable' | 'step_limit_reached';
    // Research reports are library files since migration 0133; the worker
    // moves the old 'research' / 'academic-research' chats (hyphen, API.md)
    // into the library, and history hides one it has not moved yet.
    type?: 'chat' | 'agent' | 'library' | 'research' | 'academic_research' | 'academic-research';
    createdAt: string;
    updatedAt: string;
    /** The role the chat was started in (a starter question with a role,
     *  API.md "Behavior: roles and rules"); absent for a chat in the KB's
     *  active role. */
    roleId?: string | null;
    /** The role a KB admin previewed the topic as when they started the chat
     *  (X-KB-Preview-Role); the chat is always shown as that role. */
    previewRole?: KbPreviewRole | null;
    /** Set on a chat made by branching (Verzweigen, a new answer, an edited
     *  question): the chat it was copied from, which may have been deleted
     *  since. Absent on an ordinary chat. */
    branchedFromChatId?: string | null;
    /** The chat lists only: when the user pinned the chat in the history;
     *  absent for a chat that is not pinned. */
    pinnedAt?: string | null;
    /** The chat lists only: a pinned chat's place in the user's own order
     *  (1 = first); absent for one pinned since the order was last saved. */
    pinPosition?: number | null;
    /** The chat lists only: the user's section a kept chat is filed in;
     *  absent for one in the built-in „Angepinnt" and for a chat not kept. */
    sectionId?: string | null;
}

/** One of the user's own sections of the chat history (GET /api/chat-sections). */
export interface ChatSection {
    id: string;
    name: string;
    createdAt: string;
}

/** A row of GET /api/chats: a chat with the topic it belongs to, as the caller sees it now. */
export interface ChatListEntry extends ChatEntry {
    kbName: string;
    kbVisibility: 'private' | 'public' | '';
    /** The caller's effective role on the topic. */
    kbRole: 'view' | 'edit' | 'admin' | 'owner' | '';
    /** On a staged topic the caller joined themselves: readable and deletable, not continued or renamed. */
    chatReadOnly?: boolean;
}

export interface FlashcardItem {
    front: string;
    back: string;
}

export interface ChartContentData {
    description?: string;
    type: string;
    config: Record<string, unknown>;
    series?: Record<string, unknown>[];
}

export interface PresentationContentData {
    filePath?: string;
    markdown?: string;
    summary?: string;
}

export interface PodcastContentData {
    filePath?: string;
    audioPath?: string;
    script?: string;
}

export interface AnalysisContentData {
    text?: string;
    markdown?: string;
    summary?: string;
}

export interface AbstractContentData {
    text: string;
    abstractType: 'academic' | 'executive';
}

export interface QuizItem {
    question: string;
    options: string[];
    answerIndex: number;
    explanation?: string;
}

interface GeneratedContentBase {
    id: string;
    kbId: string;
    userId: string;
    title: string;
    createdAt: string;
}

export type GeneratedContent = GeneratedContentBase & (
    | { type: 'flashcards'; content: FlashcardItem[]; }
    | { type: 'presentation'; content: PresentationContentData; }
    | { type: 'chart'; content: ChartContentData; }
    | { type: 'podcast'; content: PodcastContentData; }
    | { type: 'analysis'; content: AnalysisContentData; }
    | { type: 'abstract'; content: AbstractContentData; }
    | { type: 'research'; content: AnalysisContentData; }
    | { type: 'briefing_doc'; content: AnalysisContentData; }
    | { type: 'faq'; content: AnalysisContentData; }
    | { type: 'study_guide'; content: AnalysisContentData; }
    | { type: 'timeline'; content: AnalysisContentData; }
    | { type: 'quiz'; content: QuizItem[]; }
);

/**
 * Automatic syncs run only inside an admin-configured night window, which is
 * why the shared select's labels say "nachts" rather than naming a time.
 */
export type SyncSchedule = 'manual' | 'daily' | 'weekly';

export interface RssFeed {
    id: string;
    kbId: string;
    url: string;
    title: string | null;
    syncSchedule: SyncSchedule;
    nextSyncAt: string | null;
    /** `syncing` is never sent by the backend: the client sets it while a poll it asked for is running. */
    status: 'active' | 'syncing' | 'paused' | 'error';
    errorMessage: string | null;
    consecutiveFailures: number;
    lastPolledAt: string | null;
    itemCount: number;
    fetchFullText: boolean;
    createdAt: string;
}

// ============================================================================
// Confluence Types
// ============================================================================

export interface ConfluenceConnection {
    id: string;
    userId: string;
    token: string; // masked
    displayName: string | null;
    status: 'active' | 'error';
    errorMessage: string | null;
    lastVerifiedAt: string | null;
    createdAt: string;
}

/** Why a Confluence source cannot sync, derived by the backend from its credential. */
export type ConfluenceSourceIssue = 'connection_missing' | 'connection_error';

export interface ConfluenceSource {
    id: string;
    kbId: string;
    /** null once the connection was removed: the source keeps its pages and reports `issue`. */
    connectionId: string | null;
    /** null = the credential is fine. */
    issue: ConfluenceSourceIssue | null;
    spaceKey: string;
    rootPageId: string | null;
    rootPageTitle: string | null;
    /** The space's name in Confluence, refreshed by every sync. */
    spaceName?: string | null;
    /** The name the user gave the source; it wins over the page and space names. */
    displayName?: string | null;
    includeAttachments: boolean;
    syncSchedule: SyncSchedule;
    nextSyncAt: string | null;
    status: 'active' | 'syncing' | 'error' | 'paused';
    errorMessage: string | null;
    consecutiveFailures: number;
    lastSyncedAt: string | null;
    pageCount: number;
    syncProgress: number;
    syncTotal: number;
    createdAt: string;
}

export interface GitRepoSource {
    id: string;
    kbId: string;
    repoUrl: string;
    isPrivate: boolean;
    branch: string | null;
    hasToken: boolean;
    syncSchedule: SyncSchedule;
    nextSyncAt: string | null;
    status: 'active' | 'syncing' | 'error' | 'paused';
    errorMessage: string | null;
    consecutiveFailures: number;
    lastSyncedAt: string | null;
    lastCommitSha: string | null;
    fileCount: number;
    syncProgress: number;
    syncTotal: number;
    createdAt: string;
}

/**
 * A topic's web source (`GET /api/kb/{id}/web-sources`): a crawl's pages or
 * one fetched page (a web search result, an added URL), synced like a feed.
 */
export interface WebSource {
    id: string;
    kbId: string;
    kind: 'crawl' | 'page';
    /** The crawl's start address, or the page's own. */
    url: string;
    syncSchedule: SyncSchedule;
    status: 'active' | 'syncing' | 'error' | 'paused';
    lastSyncedAt: string | null;
    nextSyncAt: string | null;
    createdAt: string;
    pageCount: number;
}

export interface ConfluenceSpace {
    key: string;
    name: string;
    type: string;
}

export interface ConfluencePage {
    id: string;
    title: string;
    version?: { number: number; when: string };
}

export interface ConfluencePageWithPath {
    id: string;
    title: string;
    ancestorTitles: string[];
}

export interface ConfluenceConnectionInfo {
    connection: ConfluenceConnection | null;
    baseUrl: string | null;
    enabled: boolean;
}

// ============================================================================
// Data Explorer Types
// ============================================================================

export interface FileSchema {
    columns: { name: string; type: string }[];
    rowCount: number;
    preview: Record<string, unknown>[];
}

export interface DataExplorerConfig {
    chartType: 'bar' | 'line' | 'area' | 'pie' | 'scatter';
    title: string;
    description?: string;
    query: {
        groupBy?: string;
        groupByTransform?: { fn: 'DATE_TRUNC'; unit: 'year' | 'quarter' | 'month' | 'week' | 'day'; alias?: string };
        aggregations: { column: string; fn: 'SUM' | 'AVG' | 'COUNT' | 'MIN' | 'MAX'; alias?: string }[];
        filters?: { column: string; op: string; value: string | number | boolean }[];
        orderBy?: { column: string; direction: 'ASC' | 'DESC' };
        limit?: number;
    };
    display: {
        xAxis?: string;
        yAxis?: string[];
        nameKey?: string;
        valueKey?: string;
    };
}

export interface DataExplorerQueryResult {
    columns: { name: string; type: string }[];
    rows: Record<string, unknown>[];
    totalRows: number;
    truncated: boolean;
}

export type KbConfigFieldType = 'bool' | 'int' | 'float' | 'string' | 'enum';

export interface KbConfigField {
  key: string;
  type: KbConfigFieldType;
  group: string;
  label: string;
  help: string;
  min?: number;
  max?: number;
  enum?: string[];
  requiresReingest?: boolean;
}

export interface KbConfigValue {
  override: string | null;
  global: string | null;
  effective: string | null;
}

export interface KbSettingsResponse {
  registry: KbConfigField[];
  values: Record<string, KbConfigValue>;
}

// GET /api/kb/catalog row — membership and favorite are caller-specific.
export interface KbCatalogEntry {
    id: string;
    name: string;
    description?: string | null;
    joined: boolean;
    myRole: KbRole | null;
    /** The caller may chat in it now: a member (system admins and
     *  superadmins join a published topic like everyone else). Absent from
     *  an older server. */
    canOpen?: boolean;
    categoryIds: string[];
    isFavorite: boolean;
    userCategoryIds: string[];
    /** The start page's colours, drawn as the card's cover band; null = none. */
    colors?: { from: string; to: string } | null;
    fileCount?: number;
    lastIngestedAt?: string | null;
    /** Display name of the person who created the topic; null when unknown. */
    createdBy?: string | null;
    /** Display names of the topic's admins, longest-serving first. */
    admins?: string[];
    /** Everyone with a membership: joined readers plus the people who run the topic. */
    memberCount?: number;
}

// GET /api/admin/kb-categories row — system-admin only; used to render the
// catalog's optional filter chips.
export interface KbCategory {
    id: string;
    name: string;
    sortOrder: number;
    /** Palette slot 1..9 (`--color-category-N`), fixed per category (migration 0093). */
    colorSlot?: number | null;
    /** The colour an admin picked (`#rrggbb`, migration 0096); drawn instead of the slot. */
    color?: string | null;
}

// GET /api/kb-user-categories row — the caller's OWN categories, the chips
// between "Favoriten" and the "+" in the shell's filter row. Same shape as
// KbCategory but a different table and a different rule: KbCategory is one
// system-admin-curated taxonomy over public KBs, these belong to one user and
// may point at any topic that user can see. POST/PATCH take { name, sortOrder };
// assignment is PUT/DELETE /api/kb/{id}/user-categories/{catId}.
export interface KbUserCategory {
    id: string;
    name: string;
    sortOrder: number;
}

// --- KB workflow canvas (GET /api/kb/{id}/workflow) ---

export type WorkflowLane = 'lookup' | 'enumeration' | 'complex_reasoning';

/** Three-state, because some stages depend on query CONTENT, not query type. */
export type NodeActivation = 'active' | 'conditional' | 'inactive';

/** Where a resolved config value came from. */
export type ValueOrigin = 'kb' | 'global' | 'default';

export interface WorkflowNodeData {
  id: string;
  label: string;
  group: string;
  help: string;
  keys: string[];
  alwaysOn: boolean;
  llmCalls: number;
  latencyMs: number;
  activation: NodeActivation;
  /** 'flag_off' | 'lane_skipped' | 'orchestrator_bypass' | 'superseded_by:self_rag' */
  reason?: string;
  /** Long German prose explaining a conditional/inactive state. May be a paragraph. */
  condition?: string;
  values: Record<string, string>;
  origins: Record<string, ValueOrigin>;
  editable: boolean;
}

export interface WorkflowEdge {
  from: string;
  to: string;
  label: string;
  loop: boolean;
  maxIterations: number;
}

export interface OrchestratorCandidate {
  orchestrator: string;
  activation: NodeActivation;
  condition?: string;
}

// The workflow projection's `fields` map carries the SAME registry rows the
// flat settings panel gets: both are serialised from siteconfig.KBConfigField
// (go-backend/internal/siteconfig/registry.go), field for field, tag for tag.
// These were two hand-maintained mirrors of one Go struct — adding a registry
// field would have updated one and silently left the other stale, which is the
// exact drift this whole surface exists to prevent. Aliases, not copies: there
// is one shape, and it can only be described once.
//
// The workflow-local names are kept because the whole workflow/ directory
// imports them, and because a future divergence (should the projection ever
// send a narrower row) then has one obvious place to happen — replace the
// alias with a real declaration and the comment explaining why.
export type WorkflowFieldType = KbConfigFieldType;

export type WorkflowConfigField = KbConfigField;

export interface WorkflowGraph {
  lane: WorkflowLane;
  nodes: WorkflowNodeData[];
  edges: WorkflowEdge[];
  orchestrators: OrchestratorCandidate[];
  estLlmCalls: number;
  estLatencyMs: number;
  fields: Record<string, WorkflowConfigField>;
  /** The id recorded in the KB's `workflow_preset` marker, or "" if the KB
   * was never set up from a preset. Meaningless on its own — see
   * presetBaseKnown before reading it. */
  presetBase: string;
  /** False only when presetBase names a preset that no longer exists
   * (renamed or removed) — true for BOTH "no base at all" (presetBase === "")
   * and "based on a preset that still exists". A canvas that ignores this
   * third state cannot tell "you conform" (0 deviations, real bundle behind
   * it) from "there is nothing to conform to" (a stale id, no bundle at all)
   * — see go-backend/internal/pipeline/project.go's PresetBaseKnown doc. */
  presetBaseKnown: boolean;
  /** Bundle keys whose per-KB override no longer matches presetBase's
   * bundle. Only meaningful when presetBaseKnown is true and presetBase is
   * non-empty; empty otherwise. */
  deviations: string[];
}

// --- Workflow presets (GET /api/workflow/presets, POST/GET .../workflow/preset) ---

/** One preset's projected cost on one lane. Mirrors go-backend's LaneCost. */
export interface WorkflowLaneCost {
  estLlmCalls: number;
  estLatencyMs: number;
}

/**
 * A curated preset plus its cost, per lane. Costs is keyed by lane rather
 * than collapsed to one number because the lanes genuinely disagree on
 * price — on the complex lane in particular, "research" and "standard"
 * project the SAME total (NodeOrchestrator is a flat cost regardless of
 * which orchestrator wins), so a single number would make "Recherche" look
 * no more expensive than "Standard" for the one lane it exists for. See
 * go-backend/internal/pipeline/presets_cost.go's PricedPreset doc.
 */
export interface WorkflowPreset {
  id: string;
  label: string;
  description: string;
  bundle: Record<string, string>;
  costs: Record<WorkflowLane, WorkflowLaneCost>;
}

/** The result of applying (or previewing) a preset.
 *
 * Three numbers, because "what does this cost me?" has three honest answers
 * and only reporting the first understated every first-time apply (see
 * go-backend/internal/pipeline/preset_apply.go's ApplyResult):
 *
 *  - `overwrites` — bundle keys the KB EXPLICITLY set to a value the apply
 *    changes: exactly what the admin personally loses. Zero for a KB that
 *    never overrode anything, which is the common case.
 *  - `effective` — bundle keys whose EFFECTIVE value changes, i.e. what the
 *    KB will actually answer differently on. Not bounded by `overwrites`: a
 *    KB with no overrides still changes behaviour wherever the deployment
 *    global disagrees with the bundle.
 *  - `pinned` — how many settings the apply freezes as per-KB rows (the
 *    bundle size; the provenance marker is not counted). Those stop following
 *    the deployment defaults afterwards.
 */
export interface WorkflowPresetApplyResult {
  preset: string;
  label: string;
  overwrites: string[];
  effective: string[];
  pinned: number;
}

/* ---------------------------------------------------------------------------
 * GET /api/search — the shell header's global search (card KI-837).
 *
 * Mirrors the `### Search` section of API.md as it stands on
 * `feat/search-backend` (KI-835/836/840/841), i.e. `internal/search`'s
 * `Response` / `TopicHit` / `SourceHit` / `ChatHit` / `MessageHit`. Written
 * from that document, not from the Go structs, so a drift between the two
 * shows up as a review question rather than being silently copied.
 * ------------------------------------------------------------------------- */

/** How a topic, source or chat hit matched `q`. Message hits carry none. */
export type SearchMatch = 'prefix' | 'substring' | 'fuzzy';

/** `chats.type` as `chats[].type` and `messages[].chatType` report it (API.md). */
export type SearchChatType = 'chat' | 'agent';

export interface SearchTopicHit {
  id: string;
  name: string;
  /** Description (or header text) head, cut at 160 characters; null when both are empty. */
  description: string | null;
  visibility: string;
  /** The caller's effective KB role: view, edit, admin or owner. */
  role: string;
  match: SearchMatch;
}

export interface SearchSourceHit {
  id: string;
  name: string;
  type: string;
  kbId: string;
  kbName: string;
  match: SearchMatch;
}

export interface SearchChatHit {
  id: string;
  title: string;
  type: SearchChatType;
  kbId: string;
  kbName: string;
  /** RFC 3339. */
  updatedAt: string;
  match: SearchMatch;
}

export interface SearchMessageHit {
  id: string;
  chatId: string;
  chatTitle: string;
  chatType: SearchChatType;
  kbId: string;
  kbName: string;
  /** `messages.role` as stored: `ai`, not `assistant` (API.md). */
  role: 'user' | 'ai';
  /**
   * PLAIN TEXT, never HTML. Each matched word is wrapped in U+E000 (start)
   * and U+E001 (end); split on them and render text nodes.
   */
  snippet: string;
  /** RFC 3339. */
  createdAt: string;
}

export interface SearchResponse {
  query: string;
  /** The canonicalised scope, or null for a global search. */
  kbId: string | null;
  topics: SearchTopicHit[];
  sources: SearchSourceHit[];
  chats: SearchChatHit[];
  messages: SearchMessageHit[];
}

/** A section of the „Thema-Einstellungen" window (KbSettingsDialog). */
export type KbSettingsSection = 'start' | 'behavior' | 'roles' | 'members' | 'versions' | 'feedback' | 'publication';

/** Reasons a negative answer feedback can carry (backend chat.FeedbackReasons). */
export const FEEDBACK_REASONS = ['wrong', 'incomplete', 'outdated', 'wrong_source', 'off_topic', 'technical'] as const;
export type FeedbackReason = (typeof FEEDBACK_REASONS)[number];

/** The extras a feedback comment carries beside the rating. */
export const TECHNICAL_KINDS = ['truncated', 'formatting', 'language', 'source_link', 'other'] as const;
export type TechnicalKind = (typeof TECHNICAL_KINDS)[number];

export interface FeedbackDetails {
    reason?: FeedbackReason;
    copyChat?: boolean;
    named?: boolean;
    technicalKind?: TechnicalKind;
}
