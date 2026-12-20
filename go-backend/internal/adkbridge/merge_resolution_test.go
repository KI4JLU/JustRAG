package adkbridge

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
)

// stallClient sends chunks, then nothing until the call is cancelled.
// setupBlocks: StreamChatCompletion itself waits for the cancel and fails.
type stallClient struct {
	fakeClient
	chunks      []ai.StreamChunk
	setupBlocks bool
}

func (c *stallClient) StreamChatCompletion(ctx context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	if c.setupBlocks {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ch := make(chan ai.StreamChunk)
	go func() {
		defer close(ch)
		for _, chunk := range c.chunks {
			select {
			case ch <- chunk:
			case <-ctx.Done():
				return
			}
		}
		<-ctx.Done()
		select { // as a provider does: the cut connection fails the read
		case ch <- ai.StreamChunk{Err: ctx.Err()}:
		case <-time.After(time.Second):
		}
	}()
	return ch, nil
}

// Oracle: the silence limit (stack) and the stream watch (development) both
// bound one call. Whichever fires first names the error, the watch reports that
// error once in OnEnd, and a call that finishes trips neither.
func TestSilenceAndStreamWatchTogether(t *testing.T) {
	const short, long = 60 * time.Millisecond, 10 * time.Second
	thought := ai.StreamChunk{ReasoningContent: "hm"}
	for name, tc := range map[string]struct {
		client          ChatClient
		silence, noText time.Duration
		want            error // nil: no error at all
	}{
		"silent before the first chunk": {&stallClient{}, short, long, ErrModelSilent},
		"silent while connecting":       {&stallClient{setupBlocks: true}, short, long, ErrModelSilent},
		"silent after reasoning":        {&stallClient{chunks: []ai.StreamChunk{thought}}, short, long, ErrModelSilent},
		"no text, reasoning goes on":    {&endlessClient{chunk: thought}, long, short, ErrStreamCut},
		"answers":                       {&fakeClient{turns: [][]ai.StreamChunk{textTurn("hello")}}, short, short, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var ends []StreamStats
			m := NewModel(tc.client, "m", WithSilence(tc.silence)).
				WatchStreams(StreamWatch{NoTextLimit: tc.noText, OnEnd: func(s StreamStats) { ends = append(ends, s) }})
			req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var got error
			for _, err := range m.GenerateContent(ctx, req, true) {
				got = errors.Join(got, err)
			}
			if ctx.Err() != nil {
				t.Fatal("only the turn's deadline ended the call")
			}
			if tc.want == nil && got != nil || tc.want != nil && !errors.Is(got, tc.want) {
				t.Fatalf("err = %v, want %v", got, tc.want)
			}
			if tc.want != nil && errors.Is(got, ErrModelSilent) && errors.Is(got, ErrStreamCut) {
				t.Fatalf("err = %v names both limits", got)
			}
			if len(ends) != 1 {
				t.Fatalf("OnEnd called %d times", len(ends))
			}
			if tc.want == nil && ends[0].Err != nil || tc.want != nil && !errors.Is(ends[0].Err, tc.want) {
				t.Errorf("OnEnd err = %v, want %v", ends[0].Err, tc.want)
			}
		})
	}
}

// Oracle: a watched copy of a Model (WatchStreams) shares the tool-call ids of
// the original, as the StreamIdleLimit copy does: an id reserved on one is not
// given out by the other.
func TestWatchedCopySharesCallIDs(t *testing.T) {
	dup := []ai.StreamChunk{
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "dup", Name: "kb_search", Arguments: `{"query":"a"}`}}},
		{FinishReason: "tool_calls", Done: true},
	}
	m := NewModel(&fakeClient{turns: [][]ai.StreamChunk{dup, dup}}, "m")
	w := m.WatchStreams(StreamWatch{})
	m.ReserveCallIDs("dup")
	if _, f := genStream(t, w); f.Content.Parts[0].FunctionCall.ID == "dup" {
		t.Fatal("the watched copy gave out an id reserved on the original")
	}
	if _, f := genStream(t, m.StreamIdleLimit(time.Minute, time.Minute).WatchStreams(StreamWatch{})); f.Content.Parts[0].FunctionCall.ID == "dup" {
		t.Fatal("a watched idle-limit copy gave out a reserved id")
	}
}
