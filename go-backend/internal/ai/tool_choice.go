package ai

import (
	"context"

	"github.com/justrag/go-backend/internal/logctx"
)

// mustCallTool reports whether req makes the model call some tool.
func mustCallTool(req ChatRequest) bool { return req.ToolChoice == "required" }

type toolChoiceRejectedKey struct{}

// WithToolChoiceRejected has fn called when the endpoint refuses a request of
// ctx because it must call a tool, and is asked again without that demand.
func WithToolChoiceRejected(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, toolChoiceRejectedKey{}, fn)
}

// openToolStream opens the stream of req. An endpoint that answers 400/422 to
// a request that must call a tool is asked once more without tool_choice: the
// answer may then lack the tool call, but there is one. It returns the request
// that was sent last.
//
// The status does not say which field was refused, so tool_choice goes first
// and alone. Only when the request without it is refused too may the caller
// blame chat_template_kwargs: an endpoint that refuses tool_choice, or the two
// together, must not be remembered as one that does not know the thinking
// switch. The rejection itself is not remembered; it costs one request a call.
func openToolStream(ctx context.Context, client *Client, req ChatRequest) (<-chan StreamChunk, ChatRequest, error) {
	ch, err := client.StreamChatCompletion(ctx, req)
	if err == nil || !mustCallTool(req) || !rejectedRequestParams(err) {
		return ch, req, err
	}
	_, status := FailureClass(err)
	logctx.From(ctx).Info("ai.tool_choice_rejected_retrying_without", "model", req.Model, "upstream_status", status)
	if fn, ok := ctx.Value(toolChoiceRejectedKey{}).(func()); ok {
		fn()
	}
	req.ToolChoice = nil
	ch, err = client.StreamChatCompletion(ctx, req)
	return ch, req, err
}
