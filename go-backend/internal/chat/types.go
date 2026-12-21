package chat

import (
	"context"
	"encoding/json"
	"time"

	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/notifications"
)

// MessageVerification is the JSON blob persisted on `messages.verification`
// and emitted to the frontend as `{"verification": ...}`.
//
// It carries the editorial verdict from the LLM-based factchecker
// (Verified/Score/Issues — present when factchecking ran) plus the
// deterministic per-citation verdict from the n-gram-based citation
// validator (Citations — present when citation validation ran).
//
// Either subsystem may run independently; the wrapper is emitted whenever
// at least one ran. Fields the inactive subsystem produced are zero-valued
// (Verified=false, Score=0, Issues=nil, Citations=nil) and the frontend
// must treat their absence as "not run", not "failed".
//
// Wire format (matches the existing `verification` SSE payload, extended):
//
//	{
//	  "verified": bool,             // factcheck verdict
//	  "score":    number,           // factcheck 0..100
//	  "issues":   [string],         // factcheck findings
//	  "citations":[                  // citation-validator per-N entries (optional)
//	    {"n": 3, "verified": false, "reason": "no_overlap"},
//	    {"n": 1, "verified": true, "method": "span",
//	     "span": {"start": 19, "end": 48}}   // rune offsets into sources[n-1].content
//	  ]
//	}
type MessageVerification struct {
	Verified  bool             `json:"verified"`
	Score     float64          `json:"score"`
	Issues    []string         `json:"issues"`
	Citations []CitationStatus `json:"citations,omitempty"`
	// Factuality is the Phase 3 §3.3 factuality-verifier verdict —
	// per-claim flags for unsupported / contradicted / out-of-scope
	// passages. Present only when the verifier ran; absent when its
	// site_config is off or the cost gate skipped it for this answer.
	Factuality *FactualityVerification `json:"factuality,omitempty"`
	// Refine carries the AP-A1 refine-gate metadata: the mode picked
	// (surgical|holistic), the count of unsupported/contradicted
	// claims that triggered refine, and the verifier's verdict on the
	// refined text. Present only when chat_factuality_gate_enabled is
	// on AND the verifier produced ≥1 refine-eligible claim. Absent
	// otherwise.
	Refine *RefineStatus `json:"refine,omitempty"`
	// SelfRAG is the AP-D2 unified verifier output (ISREL + ISSUP +
	// ISUSE). Present only when chat_self_rag_enabled is on AND the
	// verifier ran. When present it REPLACES Factuality (above) — the
	// two are mutually exclusive in the post-response path. The
	// frontend reads .SelfRAG when present, otherwise falls back to
	// .Factuality, so the cutover doesn't break existing UI.
	SelfRAG *SelfRAGVerification `json:"self_rag,omitempty"`
}

// SelfRAGVerification is the on-disk JSON shape for AP-D2 verifier
// output. Mirrors ai.SelfRAGResult but uses chat-side types so the
// chat package doesn't import ai for this small shape.
type SelfRAGVerification struct {
	Relevance     []ChunkRelevanceStatus `json:"isrel"`
	FlaggedClaims []FlaggedClaimStatus   `json:"issup"`
	Usefulness    UsefulnessStatus       `json:"isuse"`
}

// ChunkRelevanceStatus mirrors ai.ChunkRelevance on the wire.
type ChunkRelevanceStatus struct {
	N       int    `json:"n"`
	Verdict string `json:"verdict"` // "relevant" | "partially_relevant" | "irrelevant"
}

// UsefulnessStatus mirrors ai.UsefulnessVerdict on the wire.
type UsefulnessStatus struct {
	Verdict string `json:"verdict"` // "yes" | "partial" | "no"
	Reason  string `json:"reason"`
}

// RefineStatus mirrors ai.RefineResult on the chat-side wire so the
// frontend can show "this answer was rewritten after a fact check"
// without importing AI types. Mode is the same closed enum as
// prompts.RefineMode: "surgical" | "holistic". ClaimsBefore counts
// only refine-triggering reasons (unsupported / contradicted) — it
// can differ from len(Factuality.FlaggedClaims) when out_of_scope
// claims also fired. ClaimsAfter is the verifier's second-pass count
// over the same answer, after refine; same filter applies.
type RefineStatus struct {
	Mode         string `json:"mode"`
	ClaimsBefore int    `json:"claims_before"`
	ClaimsAfter  int    `json:"claims_after"`
}

// FactualityVerification is the on-disk JSON shape for the
// factuality-verifier output. The slice may be empty (verifier ran
// and the answer was clean); a nil pointer means "verifier did NOT
// run" — the frontend treats absence and empty differently.
type FactualityVerification struct {
	FlaggedClaims []FlaggedClaimStatus `json:"flagged_claims"`
}

// FlaggedClaimStatus mirrors ai.FlaggedClaim on the chat-side wire so
// the chat package doesn't import ai for this small shape. Reason is
// the same closed enum: "unsupported" | "contradicted" | "out_of_scope".
type FlaggedClaimStatus struct {
	ClaimText string `json:"claim_text"`
	Reason    string `json:"reason"`
	CitedN    int    `json:"cited_n,omitempty"`
}

// ChatRow represents a row from the chats table.
type ChatRow struct {
	*AgentChatAccess `db:"-"`
	agentSteps       int64
	agentPaused      bool
	// Topics are an agent chat's topic set (agent_chat_topics, Atlas#357).
	Topics    []chatTopic `json:"topics,omitempty" db:"-"`
	AgentID   string      `json:"agentId,omitempty" db:"harness_agent_id"`
	ID        string      `json:"id" db:"id"`
	KbID      string      `json:"kbId" db:"kb_id"`
	UserID    string      `json:"userId" db:"user_id"`
	Title     string      `json:"title" db:"title"`
	Type      string      `json:"type" db:"type"`
	CreatedAt time.Time   `json:"createdAt" db:"created_at"`
	UpdatedAt time.Time   `json:"updatedAt" db:"updated_at"`
	// BranchedFromChatID is the chat this one was branched from
	// (POST /api/chats/{id}/branch), nil for an ordinary chat. The history
	// marks a branched chat with the branch icon. The origin may have been
	// deleted since; the id is not a reference to follow.
	BranchedFromChatID *string `json:"branchedFromChatId,omitempty" db:"branched_from_chat_id"`
	// RoleID is the role the chat was started in (a starter question with a
	// role, migration 0092): a catalog template id or one of the KB's own
	// role ids, nil for a chat in the KB's active role. Every turn of the
	// chat answers in it; a role the KB has since deleted falls back to the
	// active role (kbbehavior.SystemPrompt). Branches keep it.
	RoleID *string `json:"roleId,omitempty" db:"role_id"`
	// PreviewRole is the role a KB admin or owner previewed the KB as when
	// they started the chat (kbaccess.PreviewRoleHeader, migration 0108), nil
	// for an ordinary chat. Every turn and every read of the chat's messages
	// is served as that role, capped by kbaccess.PreviewedRole; the history
	// marks the chat. Branches keep it.
	PreviewRole *string `json:"previewRole,omitempty" db:"preview_role"`
	// HasBranches is set by GetChats only (the chat list): true when the chat
	// holds at least two sibling messages — an edited question, a regenerated
	// answer, or a fork made inside the chat before branching opened a new
	// chat — so the history marks those older branched chats too. Every other
	// read leaves it false, and it is omitted from the JSON then.
	HasBranches bool `json:"hasBranches,omitempty" db:"-"`
	// PinnedAt is set by the chat lists only (GetChats, GetAllChats): when
	// the owner pinned the chat in the history (migration 0105), nil and
	// omitted for a chat that is not pinned.
	PinnedAt *time.Time `json:"pinnedAt,omitempty" db:"-"`
	// PinPosition is set by the chat lists only: the pinned chat's place in
	// the owner's own order (1 = first), nil and omitted for a chat pinned
	// since the order was last saved — those come first, newest pin first —
	// and for a chat that is not pinned.
	PinPosition *int `json:"pinPosition,omitempty" db:"-"`
	// SectionID is set by the chat lists only: the user's section a kept
	// chat is filed in (chat_sections, migration 0105), nil and omitted for
	// one in the built-in "Angepinnt" and for a chat that is not kept.
	SectionID *string `json:"sectionId,omitempty" db:"-"`
	// HistoryState is set by chat lookups and history lists, including when there are no turns.
	*chatturn.HistoryState `db:"-"`
}

// MaxPinnedOrder caps the ids of one PUT /api/chats/pin-order, and the kept
// chats GET /api/chats returns: one section's whole order must fit in a
// request, and the list must carry every chat that order can name.
const MaxPinnedOrder = 500

// AllChatsLimit caps the plain history in the legacy list and the size of one
// page. Both response forms count kept chats separately.
const AllChatsLimit = 200

// ChatListRow is a row of GET /api/chats: one of the caller's chats, with the
// topic it belongs to as the caller sees it now.
type ChatListRow struct {
	ChatRow
	// KBName is the topic's name.
	KBName string `json:"kbName"`
	// KBVisibility is "private" or "public".
	KBVisibility string `json:"kbVisibility"`
	// KBRole is the caller's effective role on the topic
	// (kbaccess.EffectiveRole): view, edit, admin or owner.
	KBRole string `json:"kbRole"`
	// ChatReadOnly: the chat lies on a staged topic the caller joined
	// themselves (kbaccess.StagedReadOnly), so it can be read and deleted,
	// not continued or renamed. Omitted otherwise.
	ChatReadOnly bool `json:"chatReadOnly,omitempty"`
}

// BranchResult is a new branch chat and the id of the copy of the message
// it was branched at — the parent the client sends its next turn under (or
// the question it asks to have answered). Empty for an empty branch.
type BranchResult struct {
	ChatRow
	CopiedMessageID string `json:"copiedMessageId,omitempty"`
	// WorkspaceOmitted: the agent's files did not fit the user's workspace
	// quota (copyAgentWorkspace), so the branch starts without them.
	WorkspaceOmitted bool `json:"workspaceOmitted,omitempty"`
}

// MessageRow represents a row from the messages table.
//
// Sources is stored on disk as a JSONB array of ChatSource objects (the
// retrieval result surfaced to the user) and decoded into the typed slice
// when the row is read. Verification is the JSONB blob produced by the
// LLM-based factchecker and the citation validator (see MessageVerification);
// either subsystem may run independently, so a nil pointer means "not run"
// and an empty struct means "ran but found nothing".
//
// Both fields preserve the existing wire format — Sources and Verification
// emit `null` (not omitted) when their underlying JSONB column was NULL or
// the message hasn't run through the corresponding pipeline stage. The
// frontend's `Message` interface depends on that shape (see the web/src/types module).
type MessageRow struct {
	ToolApprovals   []ToolApprovalDecision `json:"toolApprovals,omitempty" db:"-"`
	ID              string                 `json:"id" db:"id"`
	ChatID          string                 `json:"chatId" db:"chat_id"`
	ParentMessageID *string                `json:"parentMessageId" db:"parent_message_id"`
	Role            string                 `json:"role" db:"role"`
	Content         string                 `json:"content" db:"content"`
	// Sources is passed through as stored, not re-encoded from a typed
	// value. Research sessions reuse this column for their
	// findings ([{content, sources, relevanceScore}]), which a []ChatSource
	// round-trip silently truncated. toMessageRow still decodes it into
	// []ChatSource as a validation step, so schema drift is caught.
	Sources           json.RawMessage      `json:"sources" db:"sources"`
	IsEnhanced        bool                 `json:"isEnhanced" db:"is_enhanced"`
	EnhancedQuery     *string              `json:"enhancedQuery" db:"enhanced_query"`
	Reasoning         *string              `json:"reasoning" db:"reasoning"`
	Feedback          *string              `json:"feedback" db:"feedback"`
	FeedbackComment   *string              `json:"feedbackComment,omitempty" db:"feedback_comment"`
	FeedbackUpdatedAt *time.Time           `json:"feedbackUpdatedAt,omitempty" db:"feedback_updated_at"`
	FeedbackReason    *string              `json:"feedbackReason,omitempty" db:"feedback_reason"`
	FeedbackNamed     bool                 `json:"feedbackNamed,omitempty" db:"feedback_named"`
	FeedbackShared    bool                 `json:"feedbackShared,omitempty" db:"feedback_shared"`
	Verification      *MessageVerification `json:"verification" db:"verification"`
	TraceID           *string              `json:"traceId,omitempty" db:"trace_id"`
	TurnStatus        *string              `json:"turnStatus,omitempty"`
	TurnReason        *string              `json:"turnReason,omitempty"`
	StructuredTable   *StructuredTable     `json:"structured_table,omitempty" db:"structured_table"`
	// Conflicts is the W5-R7 conflict / supersession list, computed at
	// answer time (unlike Verification, which is a post-response update),
	// so it is written by AddMessage and never patched afterwards.
	//
	// The BARE ARRAY, deliberately: the SSE frame, the non-streaming
	// response body and a reloaded message all carry the same shape, so a
	// client reads `conflicts[0].claim` on every surface and cannot drift.
	// `omitempty` keeps the key absent for the overwhelming majority of
	// turns, which is what makes "absent means not run" hold.
	Conflicts []MessageConflict `json:"conflicts,omitempty" db:"conflicts"`
	// Trajectory is the answer's agent steps (migration 0102): the
	// TrajectoryEvent list its turn streamed as agentTrajectory frames, in
	// wire order, plus a "reasoning" marker where the model's reasoning
	// began (trajectory_record.go). Written by AddMessage, rewritten once
	// when the post-response tasks add steps. Omitted when the turn had none.
	Trajectory []TrajectoryEvent `json:"trajectory,omitempty" db:"trajectory"`
	// Attachments are the files attached to a user message (migration 0090)
	// or written by code_exec for an AI message, filled by GetMessages; omitted when there are none.
	Attachments []MessageAttachment `json:"attachments,omitempty" db:"-"`
	CreatedAt   time.Time           `json:"createdAt" db:"created_at"`
}

// DecodedSources returns Sources as typed chat sources for the few callers
// that need to read individual fields (as opposed to forwarding the column to
// the client). Returns nil when the column is absent or does not hold chat
// sources — rows loaded through toMessageRow have already been validated, so
// in practice this only yields nil for genuinely empty columns.
func (m MessageRow) DecodedSources() []ChatSource {
	if len(m.Sources) == 0 {
		return nil
	}
	var out []ChatSource
	if err := json.Unmarshal(m.Sources, &out); err != nil {
		return nil
	}
	return out
}

// AddMessageParams collects the inputs for Store.AddMessage. Using a struct
// instead of positional parameters avoids the maintenance hazard of a
// 9-argument signature: callers name the fields they set, defaults stay zero,
// and adding a new column (e.g. another optional pointer) does not force every
// call site to grow another anonymous nil.
type AddMessageParams struct {
	ChatID          string
	Role            string
	Content         string
	Sources         []ChatSource
	IsEnhanced      bool
	EnhancedQuery   *string
	Reasoning       *string
	ParentMessageID *string
	StructuredTable *StructuredTable
	// Conflicts is the W5-R7 conflict list for this turn; empty (the common
	// case) inserts SQL NULL rather than an empty array, so "absent means
	// not run" survives the round trip.
	Conflicts []MessageConflict
	// Trajectory is the turn's agent steps (trajectoryRecorder.stored);
	// empty inserts SQL NULL.
	Trajectory []TrajectoryEvent
	// AttachmentIDs are the user_files ids attached to a user message, in the
	// order the user attached them, or the files the code of an AI message
	// wrote (message_attachments, migration 0090). Written in the same
	// transaction as the message. Every id must already have been checked to
	// belong to the chat's user.
	AttachmentIDs []string
	Diagnostics   *answerDiagnostics
}

// Store is the interface for chat-related database operations.
type Store interface {
	GetChats(ctx context.Context, kbID, userID string) ([]ChatRow, error)
	// GetAllChats returns the user's chats across every topic they can still
	// open, newest activity first: every kept chat, and at most limit of the
	// others. sysRole is the
	// caller's system role, as RequireKBRole reads it.
	GetAllChats(ctx context.Context, userID, sysRole string, limit int) ([]ChatListRow, error)
	// GetChatHistoryPage returns up to Limit+1 plain rows and, on the first
	// page, up to MaxPinnedOrder kept rows, from the same snapshot.
	GetChatHistoryPage(ctx context.Context, userID, sysRole string, page HistoryPageParams) ([]ChatListRow, error)
	GetChatByID(ctx context.Context, chatID string) (*ChatRow, error)
	CreateChat(ctx context.Context, kbID, userID, title string) (*ChatRow, error)
	DeleteChat(ctx context.Context, chatID string) error
	// SetChatPinned keeps chatID at hand in its owner's history, or lets it
	// go: pinned with a nil sectionID files it in the built-in "Angepinnt",
	// with a sectionID in that section of the user's. store.ErrNotFound when
	// the chat or the section does not exist or is not userID's.
	SetChatPinned(ctx context.Context, chatID, userID string, pinned bool, sectionID *string) error
	// SetPinnedOrder saves userID's own order of the chats of one section
	// (nil: the built-in "Angepinnt"): chatIDs front to back. It rewrites
	// that section's whole order: a chat of it that is not listed loses its
	// place, and ids that are not chats of userID in that section are
	// ignored.
	SetPinnedOrder(ctx context.Context, userID string, sectionID *string, chatIDs []string) error
	// UpdateChatTitle renames chatID if userID owns it; store.ErrNotFound
	// when no such chat belongs to the user. Leaves updated_at untouched.
	UpdateChatTitle(ctx context.Context, chatID, userID, title string) error
	// BranchChat copies chatID's conversation from its first message down to
	// messageID into a new chat of the same user and KB, branched from
	// chatID; an empty messageID copies nothing (a branch before the first
	// question). Independent agents also copy their committed session history.
	// A live agent turn or approval returns errAgentBranchBusy. Unsupported
	// chats, foreign chats and messages outside the chat return store.ErrNotFound.
	BranchChat(ctx context.Context, chatID, messageID, userID string) (*BranchResult, error)
	GetChatMessages(ctx context.Context, chatID string) ([]MessageRow, error)
	GetMessageAncestors(ctx context.Context, messageID, chatID string) ([]MessageRow, error)
	AddMessage(ctx context.Context, params AddMessageParams) (*MessageRow, error)
	UpdateMessageFeedback(ctx context.Context, messageID, chatID, userID string, in FeedbackInput) error
	UpdateMessageVerification(ctx context.Context, messageID string, verification *MessageVerification) error
	UpdateMessageContent(ctx context.Context, messageID string, content string) error
	// UpdateMessageTrajectory replaces the stored agent steps of an AI
	// message; an empty list stores SQL NULL.
	UpdateMessageTrajectory(ctx context.Context, messageID string, steps []TrajectoryEvent) error
	UpdateMessageTraceID(ctx context.Context, messageID string, traceID string) error
	GetKBSystemPrompt(ctx context.Context, kbID string) (*string, error)
	// GetChatSystemPrompt is GetKBSystemPrompt in the role chatID was
	// started in (kbbehavior.SystemPrompt); "" is the KB's active role.
	GetChatSystemPrompt(ctx context.Context, kbID, chatID string) (*string, error)
	// ChatRoleRequiresReasoning reports whether the role GetChatSystemPrompt
	// answers in requires reasoning (kbbehavior.RoleRequiresReasoning).
	ChatRoleRequiresReasoning(ctx context.Context, kbID, chatID string) (bool, error)
	// KBHasRole reports whether the KB can answer in roleID: a catalog
	// template or one of its own roles.
	KBHasRole(ctx context.Context, kbID, roleID string) (bool, error)
	// CreateChatWithRole is CreateChat for a chat started in roleID and/or
	// in a preview as previewRole ("" for neither).
	CreateChatWithRole(ctx context.Context, kbID, userID, title, roleID, previewRole string) (*ChatRow, error)
	// StarterContext returns what the starter questions of an empty chat
	// are generated from: the KB's name and up to limit of its documents.
	StarterContext(ctx context.Context, kbID string, limit int) (StarterSource, error)
}

// FeedbackInput is one answer feedback as the giver sent it.
type FeedbackInput struct {
	// Rating is "positive" or "negative"; nil clears the feedback.
	Rating *string
	// Comment is the optional free text (at most maxFeedbackCommentLen runes).
	Comment *string
	// Reason is one of FeedbackReasons, only with a negative rating.
	Reason *string
	// Shared is the giver's consent to show question and answer to the
	// topic's owners and KB admins.
	Shared        bool
	CopyChat      bool
	Named         bool
	TechnicalKind string
	// CitationsHidden: the rater could not see citations. A topic copy
	// still keeps every source, for the KB admins who read it, and records
	// this; a technical copy (read by system admins) drops them.
	CitationsHidden bool
	Receipt         *[]notifications.Created
}

// FeedbackReasons are the reasons a negative answer feedback may carry.
var FeedbackReasons = map[string]bool{
	"wrong": true, "incomplete": true, "outdated": true, "wrong_source": true, "off_topic": true, "technical": true,
}
