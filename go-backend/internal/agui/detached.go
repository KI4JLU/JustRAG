package agui

import (
	"context"
	"fmt"
	"iter"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
)

// InputError is a protocol refusal before an async run is admitted.
type InputError struct {
	Status int
	Code   string
}

func (e *InputError) Error() string { return e.Code }

// PrepareInput resolves a fresh message or resume against the server's
// session without claiming an approval.
func PrepareInput(ctx context.Context, appName string, sessions session.Service, runs *adkbridge.RunStore, sc adkbridge.Scope, in *types.RunAgentInput) (*genai.Content, error) {
	if len(in.Resume) == 0 {
		return Input(ctx, in, nil)
	}
	h := handler{cfg: Config{AppName: appName, Sessions: sessions, Runs: runs}}
	msg, refusal := h.resumeInput(ctx, sc.UserID, in)
	if refusal != nil {
		return nil, &InputError{Status: refusal.code, Code: refusal.msg}
	}
	if sc.AgentID != "" {
		for i, entry := range in.Resume {
			p, _ := entry.Payload.(map[string]any)
			response := msg.Parts[i].FunctionResponse
			if response.Name == toolconfirmation.FunctionCallName && response.Response["confirmed"] == true && p["scope"] == "chat" {
				response.Response["scope"] = "chat"
			}
		}
	}
	return msg, nil
}

// Executor is the part of the ADK runner needed by the event translator.
type Executor interface {
	Run(context.Context, string, string, *genai.Content, agent.RunConfig, ...runner.RunOption) iter.Seq2[*session.Event, error]
}

// Run executes ADK and translates its events through the supplied sink.
// The caller owns cancellation, persistence and the terminal wire event.
func Run(ctx context.Context, executor Executor, sc adkbridge.Scope, in types.RunAgentInput, msg *genai.Content, messageID string, emit Emit) (TurnOutput, []types.Interrupt, error) {
	ctx = adkbridge.WithScope(ctx, sc)
	tr, err := newTranslator(in.ThreadID, in.RunID, in.ParentRunID, messageID, emit)
	if err != nil {
		return TurnOutput{}, nil, err
	}
	for ev, err := range executor.Run(ctx, sc.UserID, in.ThreadID, msg, agent.RunConfig{StreamingMode: agent.StreamingModeSSE}) {
		if ctx.Err() != nil {
			return TurnOutput{}, nil, ctx.Err()
		}
		if err != nil {
			return TurnOutput{}, nil, fmt.Errorf("run ADK agent: %w", err)
		}
		if err := tr.Event(ev); err != nil {
			return TurnOutput{}, nil, err
		}
	}
	if ctx.Err() != nil {
		return TurnOutput{}, nil, ctx.Err()
	}
	if err := tr.settle(); err != nil {
		return TurnOutput{}, nil, err
	}
	if tr.textStarted {
		if err := emit(events.NewTextMessageEndEvent(messageID)); err != nil {
			return TurnOutput{}, nil, err
		}
	}
	interrupts := tr.Interrupts()
	out := TurnOutput{RunID: in.RunID, Status: adkbridge.RunCompleted}
	if len(interrupts) > 0 {
		out.Status = adkbridge.RunInterrupted
	}
	out.Text, out.Reasoning, out.Custom = tr.Output()
	return out, interrupts, nil
}
