package agui

import (
	"testing"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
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
