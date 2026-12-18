package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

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

// A search that finds the topic withdrawn mid-turn takes what earlier searches
// of the turn found with it: the floor's context, the sources' text, and every
// kb_search result the next model request carries. Other tool results stay.
// Oracle: the refusal instruction and texts, written out by hand.
func TestRefusedSearchDropsEarlierTopicEvidence(t *testing.T) {
	var refused error
	r := &AgentRetriever{
		checkView: func(context.Context, string) error { return refused },
		prepare: func(context.Context, ChatContextParams) (*ChatContext, error) {
			sources, text := buildChatSourcesAndContext(topicStateChunk)
			return &ChatContext{SystemPrompt: "SYSTEM\n\nCONTEXT:\n" + text, Sources: sources, Context: text, FinalChunks: topicStateChunk}, nil
		},
	}
	_, err := NewAgentFlow(AgentFlowDeps{Model: adkbridge.NewModel(&agentFakeClient{}, "gemma"), Retriever: r, Instruction: "AGENT"})
	require.NoError(t, err)
	first, err := r.Dispatch(t.Context(), "kb", "kb_search", json.RawMessage(`{"query":"mensa"}`))
	require.NoError(t, err)
	require.NotEmpty(t, first.Chunks)

	refused = errTopicWithdrawn
	res, err := r.Dispatch(t.Context(), "kb", "kb_search", json.RawMessage(`{"query":"mensa again"}`))
	require.NoError(t, err)
	require.Equal(t, agentTopicWithdrawnText, res.Text)
	require.Equal(t, "AGENT"+topicWithdrawnInstruction, r.SystemPrompt())
	require.Equal(t, []ChatSource{{Index: 1, FileName: "mensa.pdf"}}, r.Sources())

	kept := map[string]any{"result": "web page"}
	req := &model.LLMRequest{Contents: []*genai.Content{
		{Role: "model", Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "kb_search"}}}},
		{Role: "user", Parts: []*genai.Part{
			{FunctionResponse: &genai.FunctionResponse{ID: "c1", Name: "kb_search", Response: map[string]any{"result": first.Text}}},
			{FunctionResponse: &genai.FunctionResponse{ID: "c2", Name: "web_fetch", Response: kept}},
			{FunctionResponse: &genai.FunctionResponse{ID: "c3", Name: "kb_search", Response: map[string]any{"result": agentTopicWithdrawnText}}},
		}},
	}}
	original := req.Contents[1]
	_, err = r.redactDroppedResults(nil, req)
	require.NoError(t, err)
	parts := req.Contents[1].Parts
	require.Equal(t, "c1", parts[0].FunctionResponse.ID)
	require.Equal(t, map[string]any{"result": agentTopicDroppedText}, parts[0].FunctionResponse.Response)
	require.Equal(t, kept, parts[1].FunctionResponse.Response)
	require.Equal(t, agentTopicWithdrawnText, parts[2].FunctionResponse.Response["result"], "the refusal stays")
	require.Equal(t, first.Text, original.Parts[0].FunctionResponse.Response["result"], "the session's own event is not changed")
}
