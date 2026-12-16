package chat

import (
	"context"
	"errors"
	"iter"
	"slices"
	"strings"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/logctx"
)

// subagentModelAttempts is how often a sub-agent asks the model for one step.
const subagentModelAttempts = 3

// subagentRetryDelay is the wait before the second attempt; it doubles.
var subagentRetryDelay = 2 * time.Second

// modelAttempts is how often a call that ended with err is made. A silent one
// took minutes, so it gets one more chance only.
func modelAttempts(err error) int {
	if errors.Is(err, adkbridge.ErrModelSilent) {
		return 2
	}
	return subagentModelAttempts
}

// silenceModel repeats the main agent's model call once when the model went
// silent before the user saw any text of it. Reasoning already shown stays. It
// goes around the model that counts the steps, so every attempt counts as one.
type silenceModel struct{ model.LLM }

func (m *silenceModel) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		shown := false
		for attempt := 1; ; attempt++ {
			again := false
			for r, err := range m.LLM.GenerateContent(ctx, req, stream) {
				if errors.Is(err, adkbridge.ErrModelSilent) && attempt == 1 && !shown && ctx.Err() == nil {
					again = true
					break
				}
				shown = shown || hasText(r)
				if !yield(r, err) {
					return
				}
			}
			if !again {
				return
			}
			logctx.From(ctx).Warn("agentchat: silent model call repeated")
		}
	}
}

func hasText(r *model.LLMResponse) bool {
	return r != nil && r.Content != nil && slices.ContainsFunc(r.Content.Parts, func(p *genai.Part) bool { return p != nil && !p.Thought && p.Text != "" })
}

// retryModel repeats a sub-agent's model call that broke off, such as a lost
// connection: minutes of research would be gone with it. Nobody watches a
// sub-agent's text while it is written, so a call is passed on only once it is
// complete, and its partial responses are dropped. It goes around the model
// that counts the steps, so every attempt counts as one.
type retryModel struct{ model.LLM }

func (m *retryModel) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		delay := subagentRetryDelay
		var longest string
		for attempt := 1; ; attempt++ {
			out, text, err := m.complete(ctx, req, stream)
			if len(text) > len(longest) {
				longest = text
			}
			if err != nil && attempt < modelAttempts(err) && ctx.Err() == nil && !errors.Is(err, errAgentStepLimit) && !errors.Is(err, errSubagentTurnEnded) && ai.RetryableError(err) {
				logctx.From(ctx).Warn("agentchat: sub-agent model call repeated", "attempt", attempt, "error", err)
				select {
				case <-time.After(delay):
					delay *= 2
					continue
				case <-ctx.Done():
				}
			}
			for _, r := range out {
				if !yield(r, nil) {
					return
				}
			}
			if err != nil {
				yield(nil, &cutOffError{error: err, text: longest})
			}
			return
		}
	}
}

// cutOffError is the end of a call that broke off for good, with the text the
// model had written by then: a report that is almost complete is worth keeping.
type cutOffError struct {
	error
	text string
}

func (e *cutOffError) Unwrap() error { return e.error }

// complete returns the responses of one call without the partial ones, and the
// visible text of those when the call broke off.
func (m *retryModel) complete(ctx context.Context, req *model.LLMRequest, stream bool) (out []*model.LLMResponse, partial string, err error) {
	var text strings.Builder
	for r, err := range m.LLM.GenerateContent(ai.WithCompleteStream(ctx), req, stream) {
		if err != nil {
			return out, text.String(), err
		}
		switch {
		case r == nil:
		case !r.Partial:
			out = append(out, r)
		case hasText(r):
			for _, p := range r.Content.Parts {
				if p != nil && !p.Thought {
					text.WriteString(p.Text)
				}
			}
		}
	}
	return out, "", nil
}
