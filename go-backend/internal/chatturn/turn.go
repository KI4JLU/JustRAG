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
	// Queued marks a running turn that waits for one of the user's slots.
	Queued bool `json:"queued,omitempty"`
	// WorkStartedAt is when a running turn's work started (runFrom): the
	// work log's clock counts from it after a reload. Unset while queued.
	WorkStartedAt    *time.Time `json:"workStartedAt,omitempty"`
	projectedContent *string
	// dequeuedAt is when a queued turn started; zero for a turn that never waited.
	dequeuedAt time.Time
	// leaseUntil is the lease a queued turn's start left; zero means runFrom plus the lease.
	leaseUntil time.Time
}

// runFrom is when work started: admission, or the start of a queued turn.
func (t Snapshot) runFrom() time.Time {
	if t.dequeuedAt.IsZero() {
		return t.StartedAt
	}
	return t.dequeuedAt
}

// Admission describes a validated send. InsertQuestion writes a new question
// using the supplied transaction. A regenerate instead supplies the resolved
// user message ID. An approval resume can resolve its original question in
// InsertQuestion. CreateChat is used only when ChatID is empty. The callbacks
// must restrict their side effects to the supplied transaction. RecordUsage
// runs in that transaction only for a newly admitted turn. StartAgent
// optionally links an AG-UI run inside admission.
// CheckAccess runs during generation and post-response work. ErrAccessDenied
// stops the current work at once, any other error once it persists.
type Admission struct {
	// IndependentAgent uses the agent surface admission gate.
	IndependentAgent                bool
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

// LimitError reports that the user has filled all turn slots and the queue.
type LimitError struct{}

func (*LimitError) Error() string { return "too many chat turns are waiting; wait for one to finish" }

// MaxQueuedPerUser bounds the turns one user can have waiting for a slot.
const MaxQueuedPerUser = 10

var (
	// ErrDisabled means global configuration forbids new asynchronous turns.
	ErrDisabled = errors.New("async chat turns are disabled")
	// ErrConfigUnavailable means the async admission flag could not be read.
	ErrConfigUnavailable = errors.New("chat turn configuration temporarily unavailable")
	// ErrDraining means this server is shutting down.
	ErrDraining = errors.New("chat turn runner is draining")
	// ErrNotFound means the scoped chat, turn, or question does not exist.
	ErrNotFound = errors.New("chat turn resource not found")

	// ErrAccessDenied marks a CheckAccess error that is a definite refusal.
	// The runner retries any other error for a bounded time.
	ErrAccessDenied = errors.New("chat turn access denied")
	// ErrTimeout is returned by work that ran into its own time budget.
	ErrTimeout = errors.New("chat turn time budget exceeded")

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
