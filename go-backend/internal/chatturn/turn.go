// Package chatturn admits, runs, and replays request-independent chat turns.
package chatturn

import (
	"context"
	"errors"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agui"
)

// Kind selects the turn's runtime budget.
type Kind string

const (
	RAG   Kind = "rag"
	Agent Kind = "agent"
)

// Status is the durable state of a turn and its answer.
type Status string

const (
	Running  Status = "running"
	Finished Status = "finished"
	Stopped  Status = "stopped"
	Failed   Status = "failed"
)

// Reason is set only for a failed turn.
type Reason string

const (
	Error       Reason = "error"
	Timeout     Reason = "timeout"
	Interrupted Reason = "interrupted"
)

// Snapshot pairs an answer's persisted text with its inclusive replay cursor.
type Snapshot struct {
	ID                  string                     `json:"id"`
	ChatID              string                     `json:"chatId"`
	QuestionMessageID   string                     `json:"questionMessageId"`
	AnswerMessageID     string                     `json:"answerMessageId"`
	ClientRequestID     string                     `json:"clientRequestId"`
	Kind                Kind                       `json:"kind"`
	Status              Status                     `json:"status"`
	Reason              Reason                     `json:"reason,omitempty"`
	StartedAt           time.Time                  `json:"startedAt"`
	DeadlineAt          time.Time                  `json:"deadlineAt"`
	CancelRequestedAt   *time.Time                 `json:"cancelRequestedAt,omitempty"`
	FinishedAt          *time.Time                 `json:"finishedAt,omitempty"`
	CompletionRevision  int64                      `json:"completionRevision"`
	Cursor              int64                      `json:"cursor"`
	Content             string                     `json:"content"`
	PostResponsePending bool                       `json:"postResponsePending,omitempty"`
	AGUI                *agui.ReplayState          `json:"-"`
	StateSnapshot       *events.StateSnapshotEvent `json:"stateSnapshot,omitempty"`
	ApprovalPending     bool                       `json:"approvalPending,omitempty"`
	projectedContent    *string
}

// Admission describes a validated send. InsertQuestion writes a new question
// using the supplied transaction. A regenerate instead supplies the resolved
// user message ID. An approval resume can resolve its original question in
// InsertQuestion. CreateChat is used only when ChatID is empty. The callbacks
// must restrict their side effects to the supplied transaction. RecordUsage
// runs in that transaction only for a newly admitted turn. StartAgent
// optionally links an AG-UI run inside admission.
// CheckAccess runs during generation and post-response work. An error stops
// the current work.
type Admission struct {
	UserID, ChatID, ClientRequestID string
	Kind                            Kind
	RegenerateQuestionID            string
	CreateChat                      func(context.Context, pgx.Tx) (string, error)
	InsertQuestion                  func(context.Context, pgx.Tx, string) (string, error)
	RecordUsage                     func(context.Context, pgx.Tx) error
	StartAgent                      func(context.Context, pgx.Tx, Snapshot) (agui.ReplayState, error)
	CheckAccess                     func(context.Context, Snapshot) error
}

// BusyError identifies the running turn in the requested chat.
type BusyError struct{ TurnID string }

func (e *BusyError) Error() string { return "a turn is already running in this chat" }

// LimitError reports that the user has filled all available turn slots.
type LimitError struct{}

func (*LimitError) Error() string { return "too many chat turns are running; wait for one to finish" }

var (
	// ErrDisabled means global configuration forbids new asynchronous turns.
	ErrDisabled = errors.New("async chat turns are disabled")
	// ErrConfigUnavailable means the async admission flag could not be read.
	ErrConfigUnavailable = errors.New("chat turn configuration temporarily unavailable")
	// ErrDraining means this server is shutting down.
	ErrDraining = errors.New("chat turn runner is draining")
	// ErrNotFound means the scoped chat, turn, or question does not exist.
	ErrNotFound = errors.New("chat turn resource not found")

	errLeaseLost = errors.New("chat turn lease lost")
)

type lease struct {
	id, token string
}

type progress struct {
	cursor    int64
	content   string
	projected *string
	agent     *agui.ReplayState
}

type ending struct {
	status    Status
	reason    Reason
	answer    AnswerWriter
	postUntil *time.Time
}

// StateChange identifies a committed admission, terminal transition, or read.
// An empty TurnID identifies a read acknowledgement.
type StateChange struct {
	UserID, ChatID, TurnID string
	Status                 Status
	CompletionRevision     int64
}

// StateChangeHook observes committed transitions. Implementations must
// respect ctx and may be called concurrently. Delivery is best-effort.
type StateChangeHook interface {
	StatesChanged(ctx context.Context, changes []StateChange)
}

// StateChangeFunc adapts a function to StateChangeHook. A nil function is a no-op.
type StateChangeFunc func(ctx context.Context, change StateChange)

func (f StateChangeFunc) StatesChanged(ctx context.Context, changes []StateChange) {
	if f == nil {
		return
	}
	for _, change := range changes {
		if ctx.Err() != nil {
			return
		}
		f(ctx, change)
	}
}
