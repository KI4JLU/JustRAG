package chat

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/trace"

	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
)

// chatStream selects the frame sink and answer writer for the shared executor.
// Only the HTTP sink opens or retains a ResponseWriter.
type chatStream struct {
	w     http.ResponseWriter
	http  *httputil.SSEStream
	live  bool
	async *asyncChatStream
	// policyNearMissSent: a live frame already told that a prefer rule could
	// not apply (tryDeepChat sent it), so the standard path must not repeat it.
	policyNearMissSent bool
}

type asyncChatStream struct {
	mu       sync.Mutex
	sink     *chatturn.Sink
	filter   *CitationFilter
	turn     chatturn.Snapshot
	messages turnMessageStore
	enhanced *string
}

func (s *chatStream) openEarly(ctx context.Context) {
	s.live = true
	if s.async == nil {
		s.start(ctx)
		_, _ = s.http.Write([]byte(": open\n\n"))
		s.http.Flush()
	}
}

func (s *chatStream) start(ctx context.Context) {
	if s.async == nil && s.http == nil {
		s.http = httputil.StartSSE(ctx, s.w)
	}
}

func (s *chatStream) stop() {
	if s.http != nil {
		s.http.Stop()
	}
}

func (s *chatStream) emit(ctx context.Context, data any) {
	update, _ := frameText(data)
	if s.async == nil {
		writeSSE(ctx, s.http, data)
		return
	}
	s.async.emit(ctx, data, update)
}

func (s *asyncChatStream) emit(ctx context.Context, data any, update chatturn.TextUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trajectoryRecorderFrom(ctx).observe(data)

	projected := s.filter.Frames(data)
	// The filter can flush held text before the current frame. The held
	// text belongs only to restricted readers, who have yet to see it.
	for len(projected) > 1 {
		s.queue(ctx, chatturn.Frame{
			Data: projected[0], WithoutCitationsOnly: true, ProjectedText: projectedText(projected[0]),
		}, chatturn.TextUpdate{})
		projected = projected[1:]
	}
	var restricted any
	if len(projected) == 1 {
		restricted = projected[0]
	}
	projectedUpdate := projectedText(restricted)
	if projectedUpdate == nil && update.Text != "" {
		// If the filter is holding a text fragment, the restricted snapshot
		// must stay at the text its reader has seen.
		projectedUpdate = &chatturn.TextUpdate{}
	}
	s.queue(ctx, chatturn.Frame{Data: restricted, WithCitations: data, ProjectedText: projectedUpdate}, update)
}

func projectedText(data any) *chatturn.TextUpdate {
	update, ok := frameText(data)
	if !ok {
		return nil
	}
	return &update
}

func frameText(data any) (chatturn.TextUpdate, bool) {
	switch frame := data.(type) {
	case map[string]string:
		if text, ok := frame["replaceText"]; ok {
			return chatturn.TextUpdate{Text: text, Replace: true}, true
		}
		if text, ok := frame["content"]; ok {
			return chatturn.TextUpdate{Text: text}, true
		}
	case map[string]any:
		if step, ok := frame["agentTrajectory"].(TrajectoryEvent); ok && step.RefinedText != "" {
			return chatturn.TextUpdate{Text: step.RefinedText, Replace: true}, true
		}
	}
	return chatturn.TextUpdate{}, false
}

func (s *asyncChatStream) flushProjection(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, frame := range s.filter.Flush() {
		s.queue(ctx, chatturn.Frame{Data: frame, WithoutCitationsOnly: true, ProjectedText: projectedText(frame)}, chatturn.TextUpdate{})
	}
}

func (s *asyncChatStream) queue(ctx context.Context, f chatturn.Frame, update chatturn.TextUpdate) {
	if err := s.sink.Emit(f, update); err != nil && ctx.Err() == nil {
		logctx.From(ctx).Debug("chat.send: stream turn frame", "error", err, "turn_id", s.turn.ID)
	}
}

func (s *chatStream) done(ctx context.Context) {
	if s.async == nil {
		writeSSEDone(ctx, s.http)
		return
	}
	s.async.flushProjection(ctx)
}

func (s *chatStream) fail(ctx context.Context, message string, err error) error {
	s.emit(ctx, map[string]string{"error": message})
	return fmt.Errorf("%s: %w", message, err)
}

func (s *chatStream) saveAnswer(ctx context.Context, store Store, p AddMessageParams) (context.Context, string, error) {
	if s.async == nil {
		row, err := store.AddMessage(ctx, p)
		if err != nil {
			return ctx, "", err
		}
		return ctx, row.ID, nil
	}
	var traceID *string
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		id := sc.TraceID().String()
		traceID = &id
	}
	s.async.flushProjection(ctx)
	postCtx, err := s.async.sink.Commit(ctx, p.Content, func(ctx context.Context, tx pgx.Tx, id string) error {
		return s.async.messages.SettleTurnAnswer(ctx, tx, id, p, traceID, s.async.enhanced)
	}, postResponseTimeout)
	if err != nil {
		return ctx, "", err
	}
	// Keep the executor's auth, tracing and trajectory values while using
	// the runner's post-response deadline instead of the model deadline.
	return withPostResponseContext(ctx, postCtx), s.async.turn.AnswerMessageID, nil
}

func (s *chatStream) pipelineError(ctx context.Context, w http.ResponseWriter, message string, err error) error {
	// s.http is set once a stream started (a topic-agent attempt that fell
	// back): its headers may be out, so the error goes into the stream.
	if s != nil && (s.live || s.async != nil || s.http != nil) {
		defer s.done(ctx)
		return s.fail(ctx, message, err)
	}
	httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, message)
	return err
}

type postResponseContextKey struct{}

type postResponseContext struct {
	context.Context
	values context.Context
}

func (ctx postResponseContext) Value(key any) any { return ctx.values.Value(key) }

func withPostResponseContext(values, deadline context.Context) context.Context {
	return context.WithValue(postResponseContext{Context: deadline, values: values}, postResponseContextKey{}, true)
}

func isTurnPostResponse(ctx context.Context) bool {
	bounded, _ := ctx.Value(postResponseContextKey{}).(bool)
	return bounded
}
