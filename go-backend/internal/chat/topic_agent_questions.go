package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/splitter"
)

// ---------------------------------------------------------------------------
// Topic agent mode for questions (chat_topic_agent_questions_enabled).
//
// The standard path prepares the turn as always, up to the search results and
// the stored question; answerQuestionWithTopicAgent then takes the place of the
// answer call. The agent may answer at once, search again or compute. One that
// cannot be built leaves the turn to the normal answer, with nothing searched
// or stored twice. The checks after the answer run as for a normal one, on
// answerEvidence in place of the search context.
// ---------------------------------------------------------------------------

// answerQuestionWithTopicAgent answers the prepared turn p with the topic
// agent; ap brings the user, the file selection and the earlier outputs.
// handled is false only when the agent could not be built: nothing was written
// and p is unchanged.
func (h *Handler) answerQuestionWithTopicAgent(ctx context.Context, stream *chatStream, p chatResponseParams, ap topicAgentParams) (handled bool, err error) {
	started := time.Now()
	if err := promoteTopicAgentTurn(ctx, stream); err != nil {
		return true, err
	}
	p.chatCtx = questionContext(p.chatCtx, p.lang)
	ap.Questions = true
	h.addCodeTurn(ctx, &ap)
	return h.runTopicAgentTurn(ctx, stream, p, ap, 0, started)
}

// questionContext is cc for the agent, which can search again: a copy whose
// notices ask for that instead of a refusal, and which ends with the ids the
// agent needs to read on from a source.
func questionContext(cc *ChatContext, lang string) *ChatContext {
	out := *cc
	out.Sources = slices.Clone(cc.Sources)
	out.SystemPrompt = agentNotices(cc.SystemPrompt, lang) + sourceIDs(cc.Sources)
	return &out
}

// agentNotices replaces what the normal answer is told about a thin search
// result, each found by the exact text its prompt function produces. At most
// one notice says that nothing was found.
func agentNotices(system, lang string) string {
	again := prompts.TopicAgentSearchAgainNotice(lang)
	lowConfidence := prompts.ChatLowConfidenceNotice(lang)
	system = strings.Replace(system, prompts.ChatAbstainNotice(lang), again, 1)

	noMatches := prompts.EnumerationVerifiedMatchesAddendum(lang, ai.FormatEnumerationMatchesJSON(nil))
	if strings.Contains(system, noMatches) {
		system = strings.Replace(system, lowConfidence, "", 1)
		return strings.Replace(system, noMatches, again, 1)
	}
	system = strings.Replace(system, lowConfidence, prompts.TopicAgentFewResultsNotice(lang), 1)
	// The text after a list that is not empty.
	const list = "\x00"
	_, requirements, _ := strings.Cut(prompts.EnumerationVerifiedMatchesAddendum(lang, list), list)
	return strings.Replace(system, requirements, requirements+prompts.TopicAgentMatchesNote(lang), 1)
}

// sourceIDs lists the chunk and file id of each source that has one; "" when
// none does.
func sourceIDs(sources []ChatSource) string {
	var b strings.Builder
	for _, s := range sources {
		if s.ChunkID == "" && s.FileID == "" {
			continue
		}
		fmt.Fprintf(&b, "\n[%d]", s.Index)
		if s.ChunkID != "" {
			b.WriteString(" chunk_id=" + s.ChunkID)
		}
		if s.FileID != "" {
			b.WriteString(" file_id=" + s.FileID)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n\n" + prompts.TopicAgentSourceIDsHeading + b.String()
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

// answerEvidenceMaxTokens caps what answerEvidence adds to the search context.
const answerEvidenceMaxTokens = 24_000

// answerEvidence is the text a question turn's answer is judged against after
// it streamed: base (the first search's context, never cut), then the later
// sources the answer cites, table (the spreadsheet query's result, which has
// its own heading) and the outputs that were computed. A block that no longer
// fits answerEvidenceMaxTokens is left out whole.
func answerEvidence(base, answer string, later []ChatSource, table string, outputs []string) string {
	var parts []string
	if base != "" {
		parts = append(parts, base)
	}
	left := answerEvidenceMaxTokens
	add := func(block string) {
		block = strings.TrimSpace(block)
		if n := splitter.CountTokens(chunkBlockSeparator + block); block != "" && n <= left {
			left -= n
			parts = append(parts, block)
		}
	}
	cited := map[int]bool{}
	for _, span := range ExtractCitationSpans(answer) {
		for _, n := range span.Numbers {
			cited[n] = true
		}
	}
	for _, s := range later {
		if cited[s.Index] {
			add(renderSourceHeader(s.Index, s.FileName, "", s.NodeKind, s.TreeLevel) + "\n" + s.Content)
		}
	}
	add(table)
	for _, out := range outputs {
		if out = strings.TrimSpace(out); out != "" {
			add("[computed]\n" + out)
		}
	}
	return strings.Join(parts, chunkBlockSeparator)
}
