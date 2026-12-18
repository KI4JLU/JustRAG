package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/vector"
)

var topicStateChunk = []vector.SearchChunk{{ID: "6f2c0b8e-0000-4000-8000-0000000000aa", FileID: "f1", FileName: "mensa.pdf",
	Content: "Die Mensa öffnet um elf."}}

// A topic withdrawn or left while its search runs: nothing the search found
// reaches the result, the sources or the prompt, and kb_search says why.
// Oracle: the refusal texts of topicRefusal.
func TestAgentRetrieverRechecksTopicAfterSearch(t *testing.T) {
	for name, c := range map[string]struct {
		refusal error
		text    string
	}{
		"withdrawn":  {errTopicWithdrawn, agentTopicWithdrawnText},
		"not joined": {errTopicNotJoined, agentTopicNotJoinedText},
	} {
		t.Run(name, func(t *testing.T) {
			var refused error
			r := &AgentRetriever{
				checkView: func(context.Context, string) error { return refused },
				prepare: func(context.Context, ChatContextParams) (*ChatContext, error) {
					refused = c.refusal // happens during the search
					sources, text := buildChatSourcesAndContext(topicStateChunk)
					return &ChatContext{SystemPrompt: "SYSTEM\n\nCONTEXT:\n" + text, Sources: sources, Context: text, FinalChunks: topicStateChunk}, nil
				},
			}
			res, err := r.Dispatch(t.Context(), "kb", "kb_search", json.RawMessage(`{"query":"mensa"}`))
			require.NoError(t, err)
			require.Equal(t, c.text, res.Text)
			require.Empty(t, res.Chunks)
			require.Empty(t, r.Sources())
			require.Empty(t, r.SystemPrompt())
		})
	}
}

// A paused answer resumed after its topic was withdrawn or left keeps its
// numbering, but no chunk of the topic: the prompt is the agent's own, the
// topic's sources keep only number and file name, web pages stay whole.
// Oracle: the restored sources, written out by hand.
func TestResumedAnswerDropsUnavailableTopicEvidence(t *testing.T) {
	for _, instruction := range []string{topicWithdrawnInstruction, topicNotJoinedInstruction, topicUpdatedInstruction} {
		r := &AgentRetriever{}
		r.prompt = "SYSTEM\n\nCONTEXT:\n[1] Die Mensa öffnet um elf."
		r.sources = []ChatSource{
			{Index: 1, FileID: "f1", FileName: "mensa.pdf", Content: "Die Mensa öffnet um elf.", ChunkID: "c1"},
			{Index: 2, URL: "https://example.org", FileName: "Example", Content: "Web."},
		}
		_, err := NewAgentFlow(AgentFlowDeps{Model: adkbridge.NewModel(&agentFakeClient{}, "gemma"), Retriever: r, Instruction: "AGENT", ResumeAnswer: true, TopicInstruction: instruction})
		require.NoError(t, err)
		if instruction == topicUpdatedInstruction {
			require.Equal(t, "Die Mensa öffnet um elf.", r.Sources()[0].Content, "an available topic keeps its evidence")
			continue
		}
		require.Equal(t, "AGENT", r.SystemPrompt())
		require.Equal(t, []ChatSource{
			{Index: 1, FileName: "mensa.pdf"},
			{Index: 2, URL: "https://example.org", FileName: "Example", Content: "Web."},
		}, r.Sources())
	}
}
