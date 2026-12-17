package chatturn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/codeexec"
)

const (
	batchFrames = 64
	batchBytes  = 256 << 10
)

// Frame carries an existing JSON SSE payload. Data must be safe to show to a
// reader without the KB's seeCitations capability. WithCitations may supply
// the full payload for an authorized reader. WithoutCitationsOnly omits it
// for authorized readers. ProjectedText tracks the restricted snapshot.
type Frame struct {
	Data                 any
	WithCitations        any
	WithoutCitationsOnly bool
	ProjectedText        *TextUpdate
	AgentEvent           events.Event // unfiltered event for protocol checkpoints
}

// TextUpdate applies the guard-safe text from a frame to the saved answer.
// Replace is used when a later frame replaces the previously displayed text.
type TextUpdate struct {
	Text    string
	Replace bool
}

const omitCitedPayload = "-"

// AnswerWriter updates the admitted answer within a fenced transaction.
type AnswerWriter func(ctx context.Context, tx pgx.Tx, answerID string) error

type commitRequest struct {
	answer     AnswerWriter
	content    string
	postBudget time.Duration
	interrupts []types.Interrupt
	files      []codeexec.OutputFile
	reply      chan commitResult
}

type commitResult struct {
	ctx context.Context
	err error
}

type emission struct {
	frame
	text       TextUpdate
	projected  *TextUpdate
	agentEvent events.Event
}

// Sink queues work output for the runner. Emit is safe for concurrent calls;
// callers that require a particular frame order must emit in that order.
type Sink struct {
	ctx     context.Context
	commit  chan commitRequest
	promote chan chan error

	mu         sync.Mutex
	pending    []emission
	bytes      int
	closed     bool
	wake       chan struct{}
	space      chan struct{}
	postWriter AnswerWriter
}

func newSink(ctx context.Context) *Sink {
	return &Sink{ctx: ctx, wake: make(chan struct{}, 1), commit: make(chan commitRequest), promote: make(chan chan error)}
}

// PromoteToAgent sets the agent deadline before multi-step work starts.
func (s *Sink) PromoteToAgent(ctx context.Context) error {
	reply := make(chan error, 1)
	select {
	case s.promote <- reply:
		return <-reply
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Commit settles the final answer and, if it won against cancellation,
// returns the context for bounded post-response work on the same sink.
// Restricted text is accumulated from the numbered frames.
func (s *Sink) Commit(ctx context.Context, content string, write AnswerWriter, postBudget time.Duration) (context.Context, error) {
	return s.requestCommit(ctx, commitRequest{answer: write, content: content, postBudget: postBudget})
}

// CompleteAgent commits the answer or pause without a post-response window.
func (s *Sink) CompleteAgent(ctx context.Context, write AnswerWriter, interrupts []types.Interrupt, files []codeexec.OutputFile) error {
	_, err := s.requestCommit(ctx, commitRequest{answer: write, interrupts: interrupts, files: files})
	return err
}

func (s *Sink) requestCommit(ctx context.Context, req commitRequest) (context.Context, error) {
	req.reply = make(chan commitResult, 1)
	select {
	case s.commit <- req:
		result := <-req.reply
		return result.ctx, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Sink) beginPost(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ctx = ctx
}

// SetPostAnswerWriter supplies the metadata for the final post-response
// answer. The runner applies it only when the executor completes successfully.
func (s *Sink) SetPostAnswerWriter(write AnswerWriter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.postWriter = write
}

func (s *Sink) postAnswerWriter() AnswerWriter {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.postWriter
}

// Emit queues one frame and its corresponding visible text change together.
// It returns on cancellation or when the runner seals the answer.
func (s *Sink) Emit(f Frame, text TextUpdate) error {
	data, err := encodeFrame(f.Data)
	if err != nil {
		return err
	}
	cited, err := encodeFrame(f.WithCitations)
	if err != nil {
		return err
	}
	if data == "" && cited == "" {
		return errors.New("chat turn frame has no payload")
	}
	switch {
	case f.WithoutCitationsOnly:
		cited = omitCitedPayload
	case data == cited:
		cited = ""
	}
	entry := emission{frame: frame{data: data, withCitations: cited}, text: text, agentEvent: f.AgentEvent}
	if f.ProjectedText != nil {
		update := *f.ProjectedText
		entry.projected = &update
	}
	if len(data)+len(cited)+entryOverhead > streamBytes {
		entry.frame = frame{gap: true}
	}
	size := len(entry.data) + len(entry.withCitations) + len(text.Text)
	if entry.projected != nil {
		size += len(entry.projected.Text)
	}
	for {
		s.mu.Lock()
		ctx := s.ctx
		if s.closed || ctx.Err() != nil {
			s.mu.Unlock()
			return context.Canceled
		}
		if len(s.pending) == 0 || (len(s.pending) < batchFrames && s.bytes+size <= batchBytes) {
			s.pending = append(s.pending, entry)
			s.bytes += size
			s.mu.Unlock()
			return nil
		}
		if s.space == nil {
			s.space = make(chan struct{})
		}
		space := s.space
		s.mu.Unlock()
		select {
		case s.wake <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-space:
		}
	}
}

func encodeFrame(data any) (string, error) {
	if data == nil {
		return "", nil
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return "", fmt.Errorf("encode chat turn frame: %w", err)
	}
	return string(encoded), nil
}

func (s *Sink) take(seal bool) []emission {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch := s.pending
	s.pending, s.bytes = nil, 0
	s.closed = seal
	if s.space != nil {
		close(s.space)
		s.space = nil
	}
	return batch
}
