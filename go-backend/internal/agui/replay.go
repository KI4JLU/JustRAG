package agui

import (
	"encoding/json"
	"slices"
	"strings"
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

	// QuestionReplies are the user's answers by tool call and question, null
	// for a skipped call. Private checkpoint data like ToolDecisions.
	QuestionReplies map[string]map[string]string `json:"questionReplies,omitempty"`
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

// delegationCard is what the server itself put on the card of a call that
// starts a sub-agent: its agent and tool names and its grant key, nothing the
// model wrote. Without them the reader would approve unnamed tools. nil for
// any other tool, whose payload holds the call's arguments.
func delegationCard(tool, confirmation any) map[string]any {
	name, _ := tool.(string)
	if name != "Agent" && !strings.HasPrefix(name, "delegate_") {
		return nil
	}
	raw, err := json.Marshal(confirmation)
	if err != nil {
		return nil
	}
	var c struct {
		Payload struct {
			Agent    string   `json:"agent"`
			Plugin   string   `json:"plugin"`
			Tools    []string `json:"tools"`
			PerCall  bool     `json:"perCall"`
			GrantKey string   `json:"grantKey"`
		} `json:"payload"`
	}
	if json.Unmarshal(raw, &c) != nil || c.Payload.GrantKey == "" {
		return nil
	}
	card := map[string]any{"agent": c.Payload.Agent, "tools": c.Payload.Tools, "perCall": c.Payload.PerCall, "grantKey": c.Payload.GrantKey}
	if c.Payload.Plugin != "" {
		card["plugin"] = c.Payload.Plugin
	}
	return card
}

// InterruptsWithoutArguments returns the interrupts as a reader without the
// KB's seeCitations capability sees them: a tool approval names the tool and
// keeps its ids, but neither the call's arguments nor the confirmation's
// payload — a search query is the model's argument and can name a source.
// The originals are not changed.
func InterruptsWithoutArguments(in []types.Interrupt) []types.Interrupt {
	if in == nil {
		return nil
	}
	out := make([]types.Interrupt, len(in))
	for i, it := range in {
		out[i] = it
		if it.Reason != "tool_approval" || it.Metadata == nil {
			continue
		}
		meta := make(types.Metadata, len(it.Metadata))
		for k, v := range it.Metadata {
			meta[k] = v
		}
		if request, ok := it.Metadata["request"].(map[string]any); ok {
			kept := map[string]any{}
			if call, ok := request["originalFunctionCall"].(map[string]any); ok {
				kept["originalFunctionCall"] = map[string]any{"id": call["id"], "name": call["name"], "args": map[string]any{}}
			}
			if card := delegationCard(it.Metadata["tool"], request["toolConfirmation"]); card != nil {
				kept["toolConfirmation"] = map[string]any{"payload": card}
			}
			meta["request"] = kept
		} else {
			delete(meta, "request")
		}
		out[i].Metadata = meta
	}
	return out
}

// WithoutArguments is the state with its interrupts as InterruptsWithoutArguments gives them.
func (s ReplayState) WithoutArguments() ReplayState {
	s.Interrupts = InterruptsWithoutArguments(s.Interrupts)
	return s
}
