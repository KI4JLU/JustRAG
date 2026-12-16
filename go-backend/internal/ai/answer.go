package ai

import (
	"context"
	"errors"
	"strings"
	"time"
)

// unaryAnswerTemperature is the sampling temperature of an answer returned in
// one piece.
const unaryAnswerTemperature = 0.2

// unaryCompletionTimeout bounds one attempt of a completion returned in one
// piece: Client.ChatCompletion and the collected stream of GenerateAnswer.
const unaryCompletionTimeout = 120 * time.Second

// collectAnswerTimeout is unaryCompletionTimeout; a var only so tests can
// lower it.
var collectAnswerTimeout = unaryCompletionTimeout

// errEmptyAnswerStream is a stream that ended without an error and without any
// output: the streamed form of a response without choices.
var errEmptyAnswerStream = errors.New("ai: answer stream ended without output")

// GenerateAnswer generates a user-facing answer and returns it in one piece,
// for the surfaces that do not stream. effort is the reasoning level of the
// turn, as StreamCompletionWithHistory takes it:
//
//   - "" is GenerateCompletionWithHistory without reasoning, its request
//     unchanged (ctx may carry WithoutThinking);
//   - any other level collects the answer stream, so the request asks for
//     reasoning and the thinking budget applies exactly as on the streaming
//     surfaces. A unary request does neither: a model that does not think by
//     default would never think, and one that does would think without limit.
//
// Nothing reaches the client before the answer is complete, so a stream that
// fails is retried as a whole, on the same terms as the unary completions. The
// stream reports no token usage; those fields stay zero.
func GenerateAnswer(ctx context.Context, resolver *ConfigResolver, history []ChatHistoryEntry, prompt, systemPrompt, kbID, effort string) (*CompletionResult, error) {
	if effort == "" {
		return GenerateCompletionWithHistory(ctx, resolver, history, prompt, systemPrompt, kbID, false)
	}
	const maxAttempts = 3
	backoff := retryBaseDelay(ctx)
	for attempt := 1; ; attempt++ {
		result, err := collectAnswer(ctx, resolver, history, prompt, systemPrompt, kbID, effort)
		if err == nil {
			return result, nil
		}
		if ctx.Err() != nil || attempt == maxAttempts || !retryableCompletionError(err) {
			return nil, err
		}
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
		backoff *= 2
	}
}

// collectAnswer runs one answer stream to its end, for at most
// collectAnswerTimeout: a stream has no limit of its own. An aborted stream is
// an error: its text is truncated output.
func collectAnswer(ctx context.Context, resolver *ConfigResolver, history []ChatHistoryEntry, prompt, systemPrompt, kbID, effort string) (*CompletionResult, error) {
	ctx, cancel := context.WithTimeout(ctx, collectAnswerTimeout)
	defer cancel()
	events, err := StreamCompletionWithHistory(ctx, resolver, history, prompt, systemPrompt, kbID, effort, unaryAnswerTemperature)
	if err != nil {
		return nil, err
	}
	var content, reasoning strings.Builder
	for event := range events {
		content.WriteString(event.Content)
		reasoning.WriteString(event.Reasoning)
		if event.Err != nil {
			err = event.Err
		}
	}
	// A cancelled or timed-out stream may close without its terminal event.
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if content.Len() == 0 && reasoning.Len() == 0 {
		return nil, errEmptyAnswerStream
	}
	return &CompletionResult{
		Content:   trimAnswer(content.String()),
		Reasoning: strings.TrimSpace(reasoning.String()),
	}, nil
}

// trimAnswer drops the blank lines the closed thinking leaves before the
// answer, and trailing whitespace. The first line keeps its indentation: it
// may open an indented code block.
func trimAnswer(s string) string {
	s = strings.TrimRight(s, " \t\r\n")
	for {
		line, rest, found := strings.Cut(s, "\n")
		if !found || strings.TrimSpace(line) != "" {
			return s
		}
		s = rest
	}
}
