package ai

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/logctx"
)

// answerThinkingBudget is the most reasoning tokens an answer may spend when
// the user turned reasoning on: a "medium" budget. A Qwen3-style model on a
// 100k-token context spent 18k tokens thinking before a 2k answer; past this
// budget the thinking is closed and the model answers from what it has (see
// StreamAnswer). A var only so tests can lower it.
var answerThinkingBudget = 4096

// thinkingBudgetCloser is the sentence Qwen's documentation appends when it
// cuts the thinking short, before </think>.
const thinkingBudgetCloser = "Considering the limited time by the user, I have to give the solution based on the thinking directly now."

// AnswerThinkingKwargs returns the chat_template_kwargs of an answer request.
// A non-empty effort switches thinking on (ThinkingChatTemplateKwargs). An
// empty one switches it off for a model the admin flagged as reasoning: a
// Qwen3-style model thinks by default, so a turn with reasoning off would
// otherwise still think, unbounded and unseen. Other models, and an endpoint
// known to reject the field, get nil.
func (c *ResolvedConfig) AnswerThinkingKwargs(model, effort string) map[string]any {
	if c != nil && thinkingKwargsRejected.has(c.BaseURL, model) {
		return nil
	}
	if effort != "" {
		return ThinkingChatTemplateKwargs(effort)
	}
	if c.ThinkingModeWhenOptedOut(model) != ThinkingOff {
		return nil
	}
	return map[string]any{"enable_thinking": false}
}

// StreamAnswer streams the answer completion req on config's endpoint. Over
// Client.StreamChatCompletion it adds two things:
//
//   - an endpoint that rejects chat_template_kwargs (400/422) is asked once
//     more without them and remembered, as the unary completions do;
//   - a turn that asked a reasoning-flagged model for reasoning
//     (req.ReasoningEffort != "") thinks at most answerThinkingBudget tokens.
//     Past that the stream is cancelled and a second request continues the
//     assistant message with the thinking so far plus a closing sentence and
//     </think> (vLLM continue_final_message), so the model answers from it;
//     with prefix caching the long prompt is not computed again. Where that
//     request fails, the model is not a Qwen, or the request must call a tool,
//     the turn is answered with thinking off instead. The caller sees one stream: the reasoning up to
//     the cut, then the answer.
//
// Reasoning counts whether it arrives as reasoning_content (a vLLM reasoning
// parser) or inline in the content between <think> tags. Inline thinking that
// is cut gets its closing tag, so a consumer's ThinkTagFilter takes what
// follows for the answer.
func StreamAnswer(ctx context.Context, config *ResolvedConfig, req ChatRequest) (<-chan StreamChunk, error) {
	client := CachedClient(config.BaseURL, config.APIKey)
	budget := 0
	if req.ReasoningEffort != "" && config.ThinkingModeWhenOptedOut(req.Model) == ThinkingOff {
		budget = answerThinkingBudget
	}
	if budget <= 0 {
		return startAnswerStream(ctx, client, config, req)
	}
	firstCtx, cancelFirst := context.WithCancel(ctx)
	first, err := startAnswerStream(firstCtx, client, config, req)
	if err != nil {
		cancelFirst()
		return nil, err
	}
	out := make(chan StreamChunk, 1)
	// Bare go with its own recover, like the other stream goroutines here: the
	// terminal chunk must be sent while out is still open.
	go func() {
		defer close(out)
		defer cancelFirst()
		defer func() {
			if r := recover(); r != nil {
				slog.Error("thinking budget stream panic recovered", "error", r, "stack", string(debug.Stack()))
				sendTerminal(out, StreamChunk{Done: true, Err: fmt.Errorf("ai: thinking budget stream panic: %v", r)})
			}
		}()
		runBudgetedStream(ctx, cancelFirst, client, config, req, first, budget, out)
	}()
	return out, nil
}

// startAnswerStream opens the stream, retrying once without
// chat_template_kwargs when the endpoint rejects the request as malformed
// (after openToolStream has dropped a required tool choice).
func startAnswerStream(ctx context.Context, client *Client, config *ResolvedConfig, req ChatRequest) (<-chan StreamChunk, error) {
	ch, req, err := openToolStream(ctx, client, req)
	if err == nil || req.ChatTemplateKwargs == nil || !rejectedRequestParams(err) {
		return ch, err
	}
	_, status := FailureClass(err)
	logctx.From(ctx).Info("ai.thinking.kwargs_rejected_retrying_without", "model", req.Model, "upstream_status", status)
	req.ChatTemplateKwargs = nil
	ch, err = client.StreamChatCompletion(ctx, req)
	if err != nil {
		return nil, err
	}
	thinkingKwargsRejected.add(config.BaseURL, req.Model)
	return ch, nil
}

// CompleteAnswer is the unary counterpart of StreamAnswer for a request
// whose chat_template_kwargs came from AnswerThinkingKwargs: an endpoint that
// rejects them (400/422) is asked once more without them and remembered. No
// budget applies: a unary call cannot be cut mid-thinking.
func CompleteAnswer(ctx context.Context, config *ResolvedConfig, req *ChatRequest) (*ChatResponse, error) {
	client := CachedClient(config.BaseURL, config.APIKey)
	resp, err := client.ChatCompletion(ctx, req)
	if err == nil || req.ChatTemplateKwargs == nil || !rejectedRequestParams(err) {
		return resp, err
	}
	_, status := FailureClass(err)
	logctx.From(ctx).Info("ai.thinking.kwargs_rejected_retrying_without", "model", req.Model, "upstream_status", status)
	retry := *req
	retry.ChatTemplateKwargs = nil
	resp, err = client.ChatCompletion(ctx, &retry)
	if err != nil {
		return nil, err
	}
	thinkingKwargsRejected.add(config.BaseURL, req.Model)
	return resp, nil
}

// runBudgetedStream forwards first to out until the thinking ends or exceeds
// budget; in the latter case it cancels first and forwards the continuation.
func runBudgetedStream(ctx context.Context, cancelFirst context.CancelFunc, client *Client, config *ResolvedConfig, req ChatRequest, first <-chan StreamChunk, budget int, out chan StreamChunk) {
	// send gives up when ctx ends, but leaves a terminal chunk with the error
	// first: a consumer still draining out must not mistake the closed channel
	// for a finished answer.
	send := func(c StreamChunk) bool {
		select {
		case out <- c:
			return true
		case <-ctx.Done():
		}
		err := c.Err
		if !c.Done || err == nil {
			err = ctx.Err()
		}
		sendTerminal(out, StreamChunk{Done: true, Err: err})
		return false
	}

	var reasoning strings.Builder
	var tags ThinkTagFilter
	chunks, runes, thinking, inline := 0, 0, true, false
	exhausted := false
	for chunk := range first {
		if thinking {
			thought := chunk.ReasoningContent
			answer := len(chunk.ToolCallDeltas) > 0
			for _, seg := range tags.Process(chunk.Content) {
				thought += seg.Reasoning
				inline = inline || seg.Reasoning != ""
				answer = answer || strings.TrimSpace(seg.Content) != ""
			}
			inline = inline || tags.insideTag
			thinking = !answer
			if thought != "" {
				reasoning.WriteString(thought)
				chunks++
				runes += utf8.RuneCountInString(thought)
			}
		}
		if thinking && !chunk.Done && chunk.FinishReason == "" {
			if !send(chunk) {
				return
			}
			// Inline thinking that has closed is over: the answer follows.
			if reasoningTokens(chunks, runes) >= budget && (!inline || tags.insideTag) {
				exhausted = true
				break
			}
			continue
		}
		if !send(chunk) || chunk.Done {
			return
		}
	}
	if !exhausted {
		return
	}

	// Stop the first request and let its producer goroutine finish.
	cancelFirst()
	for range first {
	}
	if inline && !send(StreamChunk{Content: "</think>"}) {
		return
	}

	cont, how, err := continueAfterBudget(ctx, client, config, req, reasoning.String())
	logctx.From(ctx).Info("ai.thinking.budget_exhausted",
		"model", req.Model, "budget", budget, "reasoning_tokens_est", reasoningTokens(chunks, runes),
		"continued_by", how)
	if err != nil {
		send(StreamChunk{Done: true, Err: fmt.Errorf("ai: answer after thinking budget: %w", err)})
		return
	}
	for chunk := range cont {
		// After the prefill everything is answer: the thinking was closed in
		// the prompt, and a reasoning parser that does not know that may still
		// label it reasoning, so hand it on as content. The thinking-off
		// fallback's reasoning (an endpoint that ignores the switch) stays
		// reasoning.
		if r := chunk.ReasoningContent; r != "" && how == "prefill" {
			chunk.Content = r + chunk.Content
			chunk.ReasoningContent, chunk.Reasoning = "", ""
		}
		if !send(chunk) || chunk.Done {
			return
		}
	}
}

// continueAfterBudget opens the stream that answers after the thinking was
// cut: the continuation of the assistant message where vLLM and a Qwen model
// allow it ("prefill"), otherwise the original request with thinking off
// ("thinking_off"). A request that must call a tool always takes the second
// way: the server constrains that output to a tool call, and continuing a
// message that already has text under that constraint is a combination no
// endpoint promises. Thinking off with a tool choice is the plain request a
// turn without reasoning sends.
func continueAfterBudget(ctx context.Context, client *Client, config *ResolvedConfig, req ChatRequest, reasoning string) (<-chan StreamChunk, string, error) {
	var kwargsOff map[string]any
	if !thinkingKwargsRejected.has(config.BaseURL, req.Model) {
		kwargsOff = map[string]any{"enable_thinking": false}
	}
	if isQwenModel(req.Model) && !mustCallTool(req) {
		cont := req
		cont.Messages = append(slices.Clip(req.Messages), ChatMessage{
			Role:    "assistant",
			Content: "<think>\n" + strings.TrimSpace(reasoning) + "\n\n" + thinkingBudgetCloser + "\n</think>\n\n",
		})
		cont.ReasoningEffort = ""
		// The template renders the closed thinking from the message; the
		// switch only tells the reasoning parser that what follows is answer.
		cont.ChatTemplateKwargs = kwargsOff
		cont.ContinueFinalMessage = true
		noPrompt := false
		cont.AddGenerationPrompt = &noPrompt
		ch, err := client.StreamChatCompletion(ctx, cont)
		if err == nil {
			return ch, "prefill", nil
		}
		if ctx.Err() != nil {
			return nil, "prefill", err
		}
		class, status := FailureClass(err)
		logctx.From(ctx).Warn("ai.thinking.budget_prefill_failed", "model", req.Model, "failure", class, "upstream_status", status)
	}
	fb := req
	fb.ReasoningEffort = ""
	fb.ChatTemplateKwargs = kwargsOff
	ch, _, err := openToolStream(ctx, client, fb)
	return ch, "thinking_off", err
}

// reasoningTokens estimates the tokens of the streamed reasoning: vLLM sends
// about one token per chunk, and English text runs about four characters per
// token; the larger of the two cuts earlier rather than later.
func reasoningTokens(chunks, runes int) int {
	return max(chunks, runes/4)
}

// isQwenModel reports whether the model's chat template is Qwen's, whose
// assistant messages carry the thinking as <think>…</think>.
func isQwenModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "qwen")
}
