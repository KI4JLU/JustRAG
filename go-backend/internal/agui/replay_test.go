package agui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/stretchr/testify/require"
)

func TestReplayStateClosesInterruptedEvents(t *testing.T) {
	state := ReplayState{RunID: "run"}
	state.Track(events.NewRunStartedEvent("thread", "run"))
	state.Track(events.NewStepStartedEvent("answer"))
	state.Track(events.NewTextMessageStartEvent("answer"))
	state.Track(events.NewTextMessageContentEvent("answer", "Partial"))
	state.Track(events.NewToolCallStartEvent("completed-call", "complete"))
	state.Track(events.NewToolCallEndEvent("completed-call"))
	state.Track(events.NewToolCallResultEvent("result", "completed-call", "{}"))
	state.Track(events.NewToolCallStartEvent("pending-call", "pending"))

	at := time.UnixMilli(12345)
	suffix := state.Terminal("thread", "answer", "failed", "timeout", at)
	want := []events.EventType{
		events.EventTypeTextMessageEnd, events.EventTypeStepFinished,
		events.EventTypeToolCallEnd, events.EventTypeToolCallResult, events.EventTypeRunError,
	}
	require.Len(t, suffix, len(want))
	for i, ev := range suffix {
		require.Equal(t, want[i], ev.Type())
		require.Equal(t, at.UnixMilli(), *ev.Timestamp())
	}
	res := suffix[3].(*events.ToolCallResultEvent)
	require.Equal(t, "pending-call", res.ToolCallID)
	require.JSONEq(t, `{"error":"cancelled"}`, res.Content)
	require.Equal(t, map[string]any{
		"runId": "run", "status": "failed", "reason": "timeout", "cancelledToolCallIds": []string{"pending-call"},
	}, state.Snapshot("failed", "timeout", false).Snapshot)
}

func TestReplaySnapshotRestoresOpenProtocolState(t *testing.T) {
	// A replacement snapshot must restore what the next reasoning delta,
	// tool args delta and step completion need after earlier frames are gone.
	state := ReplayState{RunID: "run"}
	state.Track(events.NewRunStartedEvent("thread", "run"))
	state.Track(events.NewStepStartedEvent("answer"))
	state.Track(events.NewReasoningStartEvent("thought"))
	state.Track(events.NewReasoningMessageStartEvent("thought", "reasoning"))
	state.Track(events.NewToolCallStartEvent("args-open", "open"))
	state.Track(events.NewToolCallStartEvent("args-ended", "ended"))
	state.Track(events.NewToolCallEndEvent("args-ended"))

	require.Equal(t, map[string]any{
		"runId": "run", "status": "running", "started": true, "textOpen": false,
		"step": "answer", "reasoningId": "thought", "reasoningOpen": true,
		"openToolCallIds": []string{"args-open", "args-ended"}, "openToolArgs": []string{"args-open"},
	}, state.Snapshot("running", "", false).Snapshot)
}

func TestCompactionSnapshot(t *testing.T) {
	s := ReplayState{}
	s.Track(events.NewCustomEvent(ContextStartedEvent))
	if s.Snapshot("running", "", false).Snapshot.(map[string]any)["contextCompacting"] != true {
		t.Fatal("missing live compaction")
	}
	s.Track(events.NewCustomEvent(ContextFinishedEvent))
	if _, ok := s.Snapshot("running", "", false).Snapshot.(map[string]any)["contextCompacting"]; ok {
		t.Fatal("finished compaction still active")
	}
}

// The oracle is what an approval needs without the arguments: its id, the
// call id and the tool's name. The arguments and the confirmation's own
// payload are gone, other interrupts and the originals stay as they were.
func TestInterruptsWithoutArguments(t *testing.T) {
	approval := types.Interrupt{ID: "i1", Reason: "tool_approval", ToolCallID: "c1", Metadata: types.Metadata{
		"tool": "web_search", "allowChat": true,
		"request": map[string]any{
			"originalFunctionCall": map[string]any{"id": "c1", "name": "web_search", "args": map[string]any{"query": "geheim.pdf"}},
			"toolConfirmation":     map[string]any{"hint": "geheim.pdf", "payload": map[string]any{"query": "geheim.pdf"}},
		},
	}}
	input := types.Interrupt{ID: "i2", Reason: "no_evidence", Metadata: types.Metadata{"actions": []any{"web"}}}
	out := InterruptsWithoutArguments([]types.Interrupt{approval, input})
	require.Equal(t, types.Metadata{"tool": "web_search", "allowChat": true, "request": map[string]any{
		"originalFunctionCall": map[string]any{"id": "c1", "name": "web_search", "args": map[string]any{}},
	}}, out[0].Metadata)
	require.Equal(t, "c1", out[0].ToolCallID)
	require.Equal(t, input, out[1])
	require.Contains(t, approval.Metadata["request"].(map[string]any)["originalFunctionCall"].(map[string]any)["args"], "query")
	state := ReplayState{Interrupts: []types.Interrupt{approval}}.WithoutArguments()
	wire, err := json.Marshal(state.Snapshot("finished", "", true))
	require.NoError(t, err)
	require.NotContains(t, string(wire), "geheim")
	terminal, err := json.Marshal(state.Terminal("thread", "answer", "finished", "", time.Now()))
	require.NoError(t, err)
	require.Contains(t, string(terminal), "web_search")
	require.NotContains(t, string(terminal), "geheim")
}

// Oracle: the card of a sub-agent call keeps the server's tool names and grant
// for a reader without citations, and nothing the model wrote; another tool's
// payload goes whole.
func TestDelegationCardSurvivesRedaction(t *testing.T) {
	request := map[string]any{
		"originalFunctionCall": map[string]any{"id": "c", "name": "Agent", "args": map[string]any{"prompt": "secret"}},
		"toolConfirmation":     map[string]any{"hint": "secret", "payload": map[string]any{"agent": "study", "plugin": "Studies", "tools": []string{"code_exec"}, "grantKey": "Agent:1:chat", "query": "secret"}},
	}
	for tool, keeps := range map[string]bool{"Agent": true, "delegate_x": true, "mcp_x": false} {
		out := InterruptsWithoutArguments([]types.Interrupt{{Reason: "tool_approval", Metadata: types.Metadata{"tool": tool, "request": request}}})
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "code_exec") != keeps || strings.Contains(string(raw), "Studies") != keeps {
			t.Errorf("%s: %s", tool, raw)
		}
	}
}
