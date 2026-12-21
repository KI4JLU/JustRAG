package chat

import (
	"context"
	"errors"
	"iter"
	"testing"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
)

type brokenModel struct {
	model.LLM
	fails int
	err   error
	calls int
}

func (m *brokenModel) GenerateContent(context.Context, *model.LLMRequest, bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		m.calls++
		if !yield(&model.LLMResponse{Partial: true, Content: genai.NewContentFromText("half", genai.RoleModel)}, nil) {
			return
		}
		if m.calls <= m.fails {
			yield(nil, m.err)
			return
		}
		yield(&model.LLMResponse{Content: genai.NewContentFromText("whole", genai.RoleModel)}, nil)
	}
}

// Oracle: a call that breaks off is repeated and only a complete one is passed
// on; a refusal of the provider is final, and so is the last attempt.
func TestRetryModel(t *testing.T) {
	old := subagentRetryDelay
	subagentRetryDelay = time.Millisecond
	t.Cleanup(func() { subagentRetryDelay = old })
	lost, refused := errors.New("read: operation timed out"), &ai.APIError{StatusCode: 400}
	for name, tc := range map[string]struct {
		fails int
		err   error
		calls int
		ok    bool
	}{
		"first try": {0, nil, 1, true}, "lost twice": {2, lost, 3, true}, "lost for good": {9, lost, 3, false}, "refused": {9, refused, 1, false},
	} {
		m := &brokenModel{fails: tc.fails, err: tc.err}
		var texts []string
		var got error
		for r, err := range (&retryModel{LLM: m}).GenerateContent(t.Context(), nil, true) {
			if err != nil {
				got = err
				continue
			}
			texts = append(texts, r.Content.Parts[0].Text)
		}
		if m.calls != tc.calls || (got == nil) != tc.ok || tc.ok && (len(texts) != 1 || texts[0] != "whole") || !tc.ok && len(texts) != 0 {
			t.Errorf("%s: %d calls, texts %v, error %v", name, m.calls, texts, got)
		}
	}
}
