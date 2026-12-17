package adkbridge

import (
	"strings"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/ai"
)

// StreamWatch observes the streams of a Model (Model.WatchStreams).
type StreamWatch struct {
	// OnEnd, when set, is called once when a stream that opened has ended or
	// the consumer stopped reading it.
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

func (s *StreamStats) addText(text string) {
	s.TextRunes += utf8.RuneCountInString(text)
	s.HasText = s.HasText || strings.TrimSpace(text) != ""
}

func (s *StreamStats) addThought(text string) { s.ThoughtRunes += utf8.RuneCountInString(text) }

func (s *StreamStats) addToolDelta(d ai.ToolCallDelta) {
	s.ToolDeltas++
	s.ToolArgBytes += len(d.Arguments)
}
