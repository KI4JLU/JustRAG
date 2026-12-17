package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/usage"
)

// MessageEvent is the CUSTOM event naming the persisted AI message of a
// completed agent-chat turn: {"aiMessageId", "chatId"}.
const MessageEvent = agui.MessageEvent

// agentChatStore is the slice of *PGStore the agent-chat hooks use.
type agentChatStore interface {
	GetChatByID(ctx context.Context, chatID string) (*ChatRow, error)
	CreateChatWithID(ctx context.Context, id, kbID, userID, title string) (*ChatRow, error)
	DeleteChat(ctx context.Context, chatID string) error
	LastMessageID(ctx context.Context, chatID string) (*string, error)
	agentTurnQuestion(ctx context.Context, chatID, runID string) (*string, error)
	addAgentQuestion(ctx context.Context, runID string, p AddMessageParams) (*MessageRow, error)
	AddMessage(ctx context.Context, p AddMessageParams) (*MessageRow, error)
	agentAnswerSteps(ctx context.Context, chatID string) ([]TrajectoryEvent, error)
}

// agentChatHooks maps AG-UI threads onto chats (threadId = chat id) and
// persists a turn's messages. One instance per request: it holds the
// request's retriever (whose sources the AI message carries) and the state
// carried from TurnStarted to TurnFinished.
type agentChatHooks struct {
	// resumed are the interrupts a resumed turn claimed; admission sets them.
	resumed []adkbridge.OpenInterrupt
	// retry is the failed run a retry took over; admission sets it.
	retry *agentRetry
	store agentChatStore
	usage usage.Recorder // may be nil
	// historyChanged, when set, re-announces the chat's history state after a
	// resume claimed its pause (may be nil).
	historyChanged func(ctx context.Context, userID, chatID string)
	retriever      *AgentRetriever
	model          string

	// newThread: ResolveThread minted the id; TurnStarted creates the chat
	// (Ruling P2-R9 — no chat exists for a request that never starts).
	newThread bool
	// userMsgID is the user message TurnStarted wrote ("" on a resume).
	userMsgID string
	// started is when this run began; the stored answer says how long it took.
	started time.Time
	// threadID and parentMsgID anchor the floor retrieval's condenser:
	// the resolved chat and the message this turn's question replies to
	// (nil on a new thread or a resume — nothing to condense against).
	threadID    string
	parentMsgID *string
}

var _ agui.TurnHooks = (*agentChatHooks)(nil)

// ResolveThread returns a fresh id for a new thread without creating
// anything, and otherwise the canonical id of a chat the caller owns in
// this KB. Any other id — including a fresh id from an earlier request that
// never started — is agui.ErrThreadNotFound.
func (h *agentChatHooks) ResolveThread(ctx context.Context, sc adkbridge.Scope, threadID, _ string) (string, error) {
	if threadID == "" {
		h.newThread = true
		return uuid.NewString(), nil
	}
	u, err := uuid.Parse(threadID)
	if err != nil {
		return "", agui.ErrThreadNotFound
	}
	id := u.String()
	c, err := h.store.GetChatByID(ctx, id)
	if err != nil {
		return "", err
	}
	// A chat started in a preview (chats.preview_role) is not continued
	// here: the agent chat would answer it with the caller's own rights.
	if c == nil || c.UserID != sc.UserID || c.AgentID != sc.AgentID || c.PreviewRole != nil {
		return "", agui.ErrThreadNotFound
	}
	// A retry of a threadless zero-KB request can arrive after this agent
	// thread acquired a resource. Attach rechecks the current reader access.
	if c.KbID != sc.KBID {
		if sc.AgentID == "" {
			return "", agui.ErrThreadNotFound
		}
		if sc.KBID != "" {
			return "", errAgentKBMismatch
		}
	}
	h.threadID = id
	return id, nil
}

// TurnStarted creates a new thread's chat, stores the user message and
// records the turn in the usage ledger. A resume (userText "") does none of
// that: its question is already stored and its turn already counted.
func (h *agentChatHooks) TurnStarted(ctx context.Context, sc adkbridge.Scope, threadID, runID, userText string) error {
	h.started = time.Now()
	if userText == "" {
		// A resume continues a turn already counted (Ruling P2-R14).
		return nil
	}
	if err := h.storeUserMessage(ctx, sc, threadID, runID, userText); err != nil {
		return err
	}
	if h.usage != nil {
		h.usage.Record(ctx, usage.Event{
			KbID:     sc.KBID,
			UserID:   sc.UserID,
			APIKeyID: auth.APIKeyIDFromContext(ctx),
			Surface:  usage.SurfaceWeb,
		})
	}
	return nil
}

// ResumeClaimed runs after a resume's claim committed: the pause is closed,
// so open history views drop their "needs input" mark.
func (h *agentChatHooks) ResumeClaimed(ctx context.Context, sc adkbridge.Scope, threadID string) {
	if h.historyChanged != nil {
		h.historyChanged(ctx, sc.UserID, threadID)
	}
}

func agentQuestionParams(threadID, text string, parent *string) AddMessageParams {
	return AddMessageParams{ChatID: threadID, Role: "user", Content: text, ParentMessageID: parent}
}

func (h *agentChatHooks) storeUserMessage(ctx context.Context, sc adkbridge.Scope, threadID, runID, userText string) error {
	var parent *string
	if h.newThread {
		if _, err := h.store.CreateChatWithID(ctx, threadID, sc.KBID, sc.UserID, chatTitle(userText)); err != nil {
			return err
		}
	} else {
		var err error
		if parent, err = h.store.LastMessageID(ctx, threadID); err != nil {
			return err
		}
	}
	msg, err := h.store.addAgentQuestion(ctx, runID, agentQuestionParams(threadID, userText, parent))
	if err != nil {
		if h.newThread {
			// No empty chat for a turn that never ran.
			if derr := h.store.DeleteChat(context.WithoutCancel(ctx), threadID); derr != nil {
				logctx.From(ctx).Warn("agentchat: delete chat after failed user message", "chat_id", threadID, "error", derr)
			}
		}
		return err
	}
	h.userMsgID = msg.ID
	h.threadID, h.parentMsgID = threadID, parent
	return nil
}

// TurnFinished stores the answer of a completed turn and names it to the
// client. An interrupted, failed or cancelled turn stores nothing more:
// its user message is already stored.
func (h *agentChatHooks) TurnFinished(ctx context.Context, _ adkbridge.Scope, threadID string, out agui.TurnOutput) ([]events.Event, error) {
	if out.Status != adkbridge.RunCompleted {
		return nil, nil
	}
	// The answer is worth more than its step list: a failed read leaves the steps out.
	steps, err := h.store.agentAnswerSteps(ctx, threadID)
	if err != nil {
		logctx.From(ctx).Warn("agentchat: read answer steps", "chat_id", threadID, "error", err)
	}
	content, steps := answerOrLastNote(out.Text, steps)
	if content == "" {
		return nil, nil
	}
	parent, err := h.answerParent(ctx, threadID)
	if err != nil {
		return nil, err
	}
	var reasoning *string
	if out.Reasoning != "" {
		reasoning = &out.Reasoning
	}
	var sources []ChatSource
	if h.retriever != nil {
		sources = h.retriever.Sources()
	}
	steps = append(steps, workedStep(h.started))
	var diagnostics *answerDiagnostics
	if !h.started.IsZero() {
		diagnostics = &answerDiagnostics{Model: h.model, DurationMS: time.Since(h.started).Milliseconds()}
	}
	msg, err := h.store.AddMessage(ctx, AddMessageParams{
		ChatID:          threadID,
		Role:            "ai",
		Content:         content,
		Sources:         sources,
		Reasoning:       reasoning,
		ParentMessageID: parent,
		Trajectory:      steps,
		Diagnostics:     diagnostics,
	})
	if err != nil {
		return nil, fmt.Errorf("agentchat: store answer: %w", err)
	}
	return []events.Event{events.NewCustomEvent(MessageEvent,
		events.WithValue(map[string]any{"aiMessageId": msg.ID, "chatId": threadID}))}, nil
}

func (s *PGStore) addAgentQuestion(ctx context.Context, runID string, p AddMessageParams) (*MessageRow, error) {
	var msg *MessageRow
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		msg, err = s.AddMessageTx(ctx, tx, p)
		if err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `UPDATE agent_runs SET question_message_id = $3
			WHERE id = $1 AND thread_id = $2 AND status = 'running'`, runID, p.ChatID, msg.ID)
		if err != nil {
			return fmt.Errorf("link inline agent question: %w", err)
		}
		if result.RowsAffected() == 0 {
			return adkbridge.ErrRunNotRunning
		}
		return nil
	})
	return msg, err
}

// answerParent is this run's question. Old inline pauses may lack a link.
func (h *agentChatHooks) answerParent(ctx context.Context, threadID string) (*string, error) {
	if h.userMsgID != "" {
		id := h.userMsgID
		return &id, nil
	}
	if _, parent := adkbridge.SessionRun(ctx); parent != "" {
		question, err := h.store.agentTurnQuestion(ctx, threadID, parent)
		if question != nil || err != nil {
			return question, err
		}
	}
	return h.store.LastMessageID(ctx, threadID)
}

type agentChatQuery interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *PGStore) agentTurnQuestion(ctx context.Context, chatID, runID string) (*string, error) {
	return linkedAgentQuestion(ctx, s.pool, chatID, runID)
}

func linkedAgentQuestion(ctx context.Context, db agentChatQuery, chatID, runID string) (*string, error) {
	var id *string
	err := db.QueryRow(ctx, `SELECT COALESCE(t.question_message_id, r.question_message_id)::text
		FROM agent_runs r LEFT JOIN chat_turns t ON t.id = r.chat_turn_id
		WHERE r.id = $1 AND r.thread_id = $2`, runID, chatID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find linked agent question: %w", err)
	}
	return id, nil
}

// AgentWorkedStage is the trajectory stage that carries how long the agent
// worked on an answer (DurationMs). It is the last step of the answer.
const AgentWorkedStage = "agent_worked"

// workedStep is the agent_worked step of a run that began at started; a run
// without a known start reports no duration.
func workedStep(started time.Time) TrajectoryEvent {
	step := TrajectoryEvent{Stage: AgentWorkedStage}
	if !started.IsZero() {
		step.DurationMs = max(time.Since(started).Milliseconds(), 1)
	}
	return step
}

// pausedWorkedSQL reads the time the paused runs of an agent answer worked:
// the agent_worked step of the latest answer to the same question before it.
// In an agent chat every such sibling is an earlier run of the same turn (a
// run that stopped for a decision, whether or not it wrote text first):
// regenerate and edit open a branch chat instead. That step already counts
// the runs before it (a resumed run that pauses again stores the sum), so
// only the latest is read.
const pausedWorkedSQL = `
SELECT COALESCE((
	SELECT (e->>'duration_ms')::bigint
	FROM messages a JOIN messages cur ON cur.id = $1::uuid
	CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(a.trajectory) = 'array' THEN a.trajectory ELSE '[]'::jsonb END) e
	WHERE a.chat_id = cur.chat_id AND a.role = 'ai' AND a.id <> cur.id
	  AND a.parent_message_id IS NOT DISTINCT FROM cur.parent_message_id AND a.created_at < cur.created_at
	  AND e->>'stage' = '` + AgentWorkedStage + `'
	ORDER BY a.created_at DESC LIMIT 1), 0)::bigint`

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// pausedWorkedMs is how long the answer's paused runs worked together, so a resumed
// answer's agent_worked step counts the whole work, not the wait for the decision.
func pausedWorkedMs(ctx context.Context, db rowQuerier, answerID string) (int64, error) {
	var ms int64
	if err := db.QueryRow(ctx, pausedWorkedSQL, answerID).Scan(&ms); err != nil {
		return 0, fmt.Errorf("agentchat: paused work time: %w", err)
	}
	return ms, nil
}

// AgentSkillLoadStage is the trajectory stage of one skill the agent loaded
// for an answer; Query carries the skill's name.
const AgentSkillLoadStage = "agent_skill_load"

// agentAnswerSteps lists the skills and tool calls of the answer that is
// about to be stored: see answerSteps.
func (s *PGStore) agentAnswerSteps(ctx context.Context, chatID string) ([]TrajectoryEvent, error) {
	return answerSteps(ctx, s.pool, chatID, nil)
}

type skillStepQuery interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}
