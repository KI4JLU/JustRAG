package agui

import (
	"slices"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"

	"github.com/justrag/go-backend/internal/codeexec"
)

// MessageEvent identifies the persisted assistant message after a committed answer.
const MessageEvent = "justrag.message.v1"

// ContextStartedEvent and ContextFinishedEvent track a live summarizer call.
const (
	ContextStartedEvent  = "justrag.context_compaction_started.v1"
	ContextFinishedEvent = "justrag.context_compaction_finished.v1"
)

// ToolApprovalEvent records automatic use of a chat-scoped tool grant.
const ToolApprovalEvent = "justrag.tool_approval.v1"

// ReplayState is the protocol state saved beside a detached run's text.
type ReplayState struct {
	ContextCompacting bool `json:"contextCompacting,omitempty"`
	// Claimed tool interrupts and their decisions, committed at resume admission.
	// Private checkpoint data, including for a queued or stopped resume.
	ToolDecisions           map[string]string     `json:"toolDecisions,omitempty"`
	AutoApprovedToolCallIDs []string              `json:"autoApprovedToolCallIds,omitempty"`
	Files                   []codeexec.OutputFile `json:"files,omitempty"`
	StepLimit               int                   `json:"stepLimit,omitempty"`
	RunID                   string                `json:"runId"`
	ParentRunID             string                `json:"parentRunId"`
	Started                 bool                  `json:"started,omitempty"`
	Step                    string                `json:"step,omitempty"`
	ReasoningID             string                `json:"reasoningId,omitempty"`
	ReasoningOpen           bool                  `json:"reasoningOpen,omitempty"`
	OpenToolArgs            []string              `json:"openToolArgs,omitempty"`
	HasText                 bool                  `json:"hasText,omitempty"`
	TextOpen                bool                  `json:"textOpen,omitempty"`
	OpenToolCallIDs         []string              `json:"openToolCallIds,omitempty"`
	Interrupts              []types.Interrupt     `json:"interrupts,omitempty"`
}

// Track applies the parts of an event needed to recover an in-flight run.
func (s *ReplayState) Track(ev events.Event) {
	if ev.Type() == events.EventTypeRunStarted {
		s.Started = true
		return
	}
	switch e := ev.(type) {
	case *events.CustomEvent:
		switch e.Name {
		case ContextStartedEvent:
			s.ContextCompacting = true
		case ContextFinishedEvent:
			s.ContextCompacting = false
		case ToolApprovalEvent:
			value, _ := e.Value.(map[string]any)
			if id, _ := value["toolCallId"].(string); id != "" && value["automatic"] == true && !slices.Contains(s.AutoApprovedToolCallIDs, id) {
				s.AutoApprovedToolCallIDs = append(s.AutoApprovedToolCallIDs, id)
			}
		}
	case *events.StepStartedEvent:
		s.Step = e.StepName
	case *events.StepFinishedEvent:
		s.Step = ""
	case *events.ReasoningStartEvent:
		s.ReasoningID = e.MessageID
	case *events.ReasoningMessageStartEvent:
		s.ReasoningOpen = true
	case *events.ReasoningMessageEndEvent:
		s.ReasoningOpen = false
	case *events.ReasoningEndEvent:
		s.ReasoningID = ""
	case *events.TextMessageStartEvent:
		s.TextOpen = true
	case *events.TextMessageContentEvent:
		s.HasText = true
	case *events.TextMessageEndEvent:
		s.TextOpen = false
	case *events.ToolCallStartEvent:
		if !slices.Contains(s.OpenToolCallIDs, e.ToolCallID) {
			s.OpenToolCallIDs = append(s.OpenToolCallIDs, e.ToolCallID)
			s.OpenToolArgs = append(s.OpenToolArgs, e.ToolCallID)
		}
	case *events.ToolCallEndEvent:
		if i := slices.Index(s.OpenToolArgs, e.ToolCallID); i >= 0 {
			s.OpenToolArgs = slices.Delete(s.OpenToolArgs, i, i+1)
		}
	case *events.ToolCallResultEvent:
		if i := slices.Index(s.OpenToolCallIDs, e.ToolCallID); i >= 0 {
			s.OpenToolCallIDs = slices.Delete(s.OpenToolCallIDs, i, i+1)
		}
	}
}

// Terminal renders the committed outcome as an AG-UI suffix. An unfinished
// tool gets a terminal result without recording a tool response in ADK history.
func (s ReplayState) Terminal(threadID, answerID, status, reason string, at time.Time) []events.Event {
	var out []events.Event
	if !s.Started {
		var parent *string
		if s.ParentRunID != "" {
			parent = &s.ParentRunID
		}
		out = append(out, runStartedEvent(threadID, s.RunID, parent))
	}
	if s.ReasoningOpen {
		out = append(out, events.NewReasoningMessageEndEvent(s.ReasoningID))
	}
	if s.ReasoningID != "" {
		out = append(out, events.NewReasoningEndEvent(s.ReasoningID))
	}
	if s.TextOpen {
		out = append(out, events.NewTextMessageEndEvent(answerID))
	}
	if s.Step != "" {
		out = append(out, events.NewStepFinishedEvent(s.Step))
	}
	if s.StepLimit > 0 {
		out = append(out, events.NewCustomEvent("justrag.step_limit_reached.v1", events.WithValue(map[string]int{"limit": s.StepLimit})))
	}
	switch status {
	case "finished":
		if len(s.Interrupts) > 0 {
			out = append(out, events.NewRunFinishedEventWithOptions(threadID, s.RunID, events.WithInterruptOutcome(s.Interrupts)))
		} else {
			if s.HasText || len(s.Files) > 0 {
				out = append(out, events.NewCustomEvent(MessageEvent,
					events.WithValue(map[string]string{"aiMessageId": answerID, "chatId": threadID})))
			}
			if len(s.Files) > 0 {
				out = append(out, events.NewCustomEvent("justrag.files.v1", events.WithValue(s.Files)))
			}
			out = append(out, events.NewRunFinishedEventWithOptions(threadID, s.RunID, events.WithSuccessOutcome()))
		}
	default:
		for _, id := range s.OpenToolCallIDs {
			if slices.Contains(s.OpenToolArgs, id) {
				out = append(out, events.NewToolCallEndEvent(id))
			}
			out = append(out, events.NewToolCallResultEvent(s.RunID+":"+id, id, `{"error":"cancelled"}`))
		}
		message := "run failed"
		if status == "stopped" {
			message, reason = "run stopped", "stopped"
		}
		out = append(out, events.NewRunErrorEvent(message, events.WithErrorCode(reason)))
	}
	for _, event := range out {
		event.GetBaseEvent().SetTimestamp(at.UnixMilli())
	}
	return out
}

// Snapshot translates checkpointed protocol state into a replacement event
// for a client recovering after a gap.
func (s ReplayState) Snapshot(status, reason string, approvalPending bool) *events.StateSnapshotEvent {
	state := map[string]any{"runId": s.RunID, "status": status}
	if s.ParentRunID != "" {
		state["parentRunId"] = s.ParentRunID
	}
	if reason != "" {
		state["reason"] = reason
	}
	switch status {
	case "running":
		if s.ContextCompacting {
			state["contextCompacting"] = true
		}
		state["started"] = s.Started
		state["step"] = s.Step
		state["reasoningId"] = s.ReasoningID
		state["reasoningOpen"] = s.ReasoningOpen
		state["openToolArgs"] = s.OpenToolArgs
		state["textOpen"] = s.TextOpen
		state["openToolCallIds"] = s.OpenToolCallIDs
	case "stopped", "failed":
		state["cancelledToolCallIds"] = s.OpenToolCallIDs
	}
	if s.StepLimit > 0 {
		state["step_limit_reached"] = map[string]int{"limit": s.StepLimit}
	}
	if status == "finished" && len(s.Files) > 0 {
		state["files"] = s.Files
	}
	if len(s.AutoApprovedToolCallIDs) > 0 {
		state["autoApprovedToolCallIds"] = s.AutoApprovedToolCallIDs
	}
	if approvalPending {
		state["interrupts"] = s.Interrupts
	}
	return events.NewStateSnapshotEvent(state)
}
