package chat

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// Oracle: a result settles the call before it, not a later one whose provider
// used the id again: that one is open, and its sub-agent can go on.
func TestCloseOpenCallsWithAReusedID(t *testing.T) {
	event := func(p *genai.Part) *session.Event {
		ev := &session.Event{}
		ev.Content = &genai.Content{Parts: []*genai.Part{p}}
		return ev
	}
	call := &genai.Part{FunctionCall: &genai.FunctionCall{ID: "x", Name: agentToolName}}
	again := &genai.Part{FunctionCall: &genai.FunctionCall{ID: "x", Name: agentToolName}}
	done := &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: "x", Name: agentToolName, Response: map[string]any{"result": "ok"}}}
	closing, interrupted, _ := closeOpenCalls([]*session.Event{event(call), event(done), event(again)}, nil, map[string]bool{"x": true})
	require.Len(t, closing, 1)
	require.True(t, interrupted["x"])
	closing, _, finished := closeOpenCalls([]*session.Event{event(call), event(done)}, nil, nil)
	require.Empty(t, closing)
	require.True(t, finished)
}

// Oracle: only a report that was complete counts as one: the last text of a
// sub-agent that hit a limit is its work, and it goes on from there.
func TestRestoredReport(t *testing.T) {
	text := subagentWorkRow{Content: genai.NewContentFromText("half", genai.RoleModel)}
	w := &subagentWork{}
	w.restore([]subagentWorkRow{{Task: "t", Content: genai.NewContentFromText("t", genai.RoleUser)}, text})
	require.True(t, w.resumed())
	require.Empty(t, w.report())
	w = &subagentWork{}
	w.restore([]subagentWorkRow{text, {Done: true, Content: text.Content}})
	require.Len(t, w.contents, 1)
	require.Equal(t, "half", w.report())
}

// Oracle: results are saved by call id alone. Where the id was used twice, the
// saved one can be the first call's, so the open second call has none.
func TestReusedIDTakesNoSavedResult(t *testing.T) {
	event := func(p *genai.Part) *session.Event {
		ev := &session.Event{}
		ev.Content = &genai.Content{Parts: []*genai.Part{p}}
		return ev
	}
	call := func(query string) *session.Event {
		return event(&genai.Part{FunctionCall: &genai.FunctionCall{ID: "x", Name: "web_search", Args: map[string]any{"query": query}}})
	}
	alpha := map[string]any{"result": "alpha"}
	saved := map[string]map[string]any{"x": alpha}
	done := event(&genai.Part{FunctionResponse: &genai.FunctionResponse{ID: "x", Name: "web_search", Response: alpha}})
	closing, _, _ := closeOpenCalls([]*session.Event{call("alpha"), done, call("beta")}, saved, nil)
	require.Len(t, closing, 1)
	require.Equal(t, interruptedCallText, closing[0].Content.Parts[0].FunctionResponse.Response["error"])
	closing, _, _ = closeOpenCalls([]*session.Event{call("alpha")}, saved, nil)
	require.Equal(t, alpha, closing[0].Content.Parts[0].FunctionResponse.Response)
}
