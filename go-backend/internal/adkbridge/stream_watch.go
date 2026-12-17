package adkbridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/ai"
)

// ErrStreamCut: a limit of the StreamWatch ended the stream.
var ErrStreamCut = errors.New("adkbridge: model call cut off")

// StreamWatch observes and bounds the streams of a Model (Model.WatchStreams).
type StreamWatch struct {
	// NoTextLimit cuts a call that has not written any answer text (more than
	// whitespace) for that long since it was made, whatever else arrives:
	// reasoning, tool arguments, whitespace, keep-alives. StreamIdleLimit does
	// not see those, because every byte resets it. 0 = no limit.
	NoTextLimit time.Duration
	// MaxToolArgBytes cuts a call whose tool arguments grow past it, also one
	// that has written text. 0 = no limit.
	MaxToolArgBytes int
	// OnEnd, when set, is called once when a model call has ended, failed or
	// was no longer read.
	OnEnd func(StreamStats)
}

// StreamStats says what a stream delivered, without any of its text.
type StreamStats struct {
	// FinishReason is the provider's own; "" when none arrived.
	FinishReason string
	// ToolsOffered: the request had tools.
	ToolsOffered bool
	// TextRunes is the length of the answer text, ThoughtRunes that of the
	// reasoning. HasText: the answer text is more than whitespace.
	TextRunes, ThoughtRunes int
	HasText                 bool
	// ToolDeltas counts the pieces of tool calls, ToolArgBytes their
	// arguments.
	ToolDeltas, ToolArgBytes int
	// Err is what ended the stream early; nil when it ran to its end.
	Err error
}

// WatchStreams returns m with w on its streams.
func (m *Model) WatchStreams(w StreamWatch) *Model {
	out := *m
	out.watch = &w
	return &out
}

// watchedStream applies a StreamWatch to one stream. Its zero watch does nothing.
type watchedStream struct {
	StreamWatch
	stats  StreamStats
	cancel context.CancelCauseFunc // of the stream's context
	noText *time.Timer             // nil without a limit
}

// watch starts the limits of w (nil = none) on a call whose context cancel
// ends.
func (w *StreamWatch) watch(toolsOffered bool, cancel context.CancelCauseFunc) *watchedStream {
	s := &watchedStream{stats: StreamStats{ToolsOffered: toolsOffered}, cancel: cancel}
	if w == nil {
		return s
	}
	s.StreamWatch = *w
	if w.NoTextLimit > 0 {
		s.noText = time.AfterFunc(w.NoTextLimit, s.cutNoText)
	}
	return s
}

func (s *watchedStream) cutNoText() {
	s.cancel(fmt.Errorf("%w: no answer text for %s", ErrStreamCut, s.NoTextLimit))
}

// addText reports whether text may be shown: the first text that comes just as
// the limit cuts the stream would stay a fragment.
func (s *watchedStream) addText(text string) bool {
	if !s.stats.HasText && strings.TrimSpace(text) != "" {
		if s.noText != nil && !s.noText.Stop() {
			s.cutNoText() // the timer may not have got that far
			return false
		}
		s.stats.HasText = true
	}
	s.stats.TextRunes += utf8.RuneCountInString(text)
	return true
}

func (s *watchedStream) addThought(text string) {
	s.stats.ThoughtRunes += utf8.RuneCountInString(text)
}

func (s *watchedStream) addToolDelta(d ai.ToolCallDelta) {
	s.stats.ToolDeltas++
	s.stats.ToolArgBytes += len(d.Arguments)
	if s.MaxToolArgBytes > 0 && s.stats.ToolArgBytes > s.MaxToolArgBytes {
		s.cancel(fmt.Errorf("%w: tool arguments over %d bytes", ErrStreamCut, s.MaxToolArgBytes))
	}
}

// failure is what ended the stream of ctx: the limit that cut it, else err.
func (s *watchedStream) failure(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); errors.Is(cause, ErrStreamCut) {
		err = cause
	}
	s.stats.Err = err
	return err
}

// end stops the limits and reports the stream.
func (s *watchedStream) end() {
	if s.noText != nil {
		s.noText.Stop()
	}
	if s.OnEnd != nil {
		s.OnEnd(s.stats)
	}
}
