package chat

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/prompts"
)

// ---------------------------------------------------------------------------
// Topic agent mode for questions (chat_topic_agent_questions_enabled).
//
// The standard path prepares the turn as always, up to the search results and
// the stored question; answerQuestionWithTopicAgent then takes the place of the
// answer call. The agent may answer at once, search again or compute. One that
// cannot be built leaves the turn to the normal answer, with nothing searched
// or stored twice.
// ---------------------------------------------------------------------------

// answerQuestionWithTopicAgent answers the prepared turn p with the topic
// agent; ap brings the user, the file selection and the earlier outputs.
// handled is false only when the agent could not be built: nothing was written
// and p is unchanged.
func (h *Handler) answerQuestionWithTopicAgent(ctx context.Context, stream *chatStream, p chatResponseParams, ap topicAgentParams) (handled bool, err error) {
	started := time.Now()
	ctx = context.WithValue(ctx, topicAgentTurnKey{}, true)
	if err := promoteTopicAgentTurn(ctx, stream); err != nil {
		return true, err
	}
	p.chatCtx = questionContext(p.chatCtx, p.lang)
	ap.Questions = true
	h.addCodeTurn(ctx, &ap)
	return h.runTopicAgentTurn(ctx, stream, p, ap, 0, started)
}

// questionContext is cc for the agent: a copy, in which a notice that too
// little was found asks for another search instead of a refusal.
func questionContext(cc *ChatContext, lang string) *ChatContext {
	out := *cc
	out.Sources = slices.Clone(cc.Sources)
	for _, notice := range []string{prompts.ChatAbstainNotice(lang), prompts.ChatLowConfidenceNotice(lang)} {
		out.SystemPrompt = strings.Replace(out.SystemPrompt, notice, prompts.TopicAgentSearchAgainNotice(lang), 1)
	}
	return &out
}

// selectedFileScope keeps the agent to the files the user selected; nil
// without a selection. Unlike document mode it needs no check against the
// topic's files: nothing is inlined.
func selectedFileScope(selected []string) *topicFileScope {
	if len(selected) == 0 {
		return nil
	}
	return &topicFileScope{ids: slices.Clone(selected)}
}
