package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/mcp"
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

// topicTestRetriever searches topics a and b of an agent chat without a topic;
// views says which the user may search (nil: errTopicNotFound), hide which
// hide their citations. Every chunk carries its topic's id in its content.
func topicTestRetriever(views map[string]error, hide map[string]bool) *AgentRetriever {
	return &AgentRetriever{
		Topics: true,
		checkView: func(_ context.Context, kbID string) error {
			err, ok := views[kbID]
			if !ok {
				return errTopicNotFound
			}
			return err
		},
		topicName:    func(_ context.Context, kbID string) string { return "Name " + kbID[:4] },
		seeCitations: func(_ context.Context, kbID string) bool { return !hide[kbID] },
		prepare: func(_ context.Context, p ChatContextParams) (*ChatContext, error) {
			chunks := []vector.SearchChunk{{ID: "chunk-" + p.KbID, FileID: "file-" + p.KbID, FileName: p.KbID + ".pdf", Content: "From " + p.KbID}}
			sources, text := buildChatSourcesAndContext(chunks)
			return &ChatContext{SystemPrompt: "SYSTEM " + p.KbID, Sources: sources, Context: text, FinalChunks: chunks}, nil
		},
	}
}

const (
	topicA = "aaaaaaaa-0000-4000-8000-000000000001"
	topicB = "bbbbbbbb-0000-4000-8000-000000000002"
	topicC = "cccccccc-0000-4000-8000-000000000003"
)

// kb_search with topic ids searches each topic on its own, names it, and
// numbers its sources with the topic's id. A topic the user cannot open says
// so without content; one they have not joined is refused. The prompt of a
// chat without a topic stays the agent's own. Oracle: the result text and the
// sources, written out by hand.
func TestAgentRetrieverSearchesSeveralTopics(t *testing.T) {
	r := topicTestRetriever(map[string]error{topicA: nil, topicB: errTopicNotJoined}, nil)
	res, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"mensa","topicIds":["`+topicA+`","`+topicB+`","`+topicC+`"]}`))
	require.NoError(t, err)
	require.Contains(t, res.Text, `Topic "Name aaaa" (`+topicA+"):\n")
	require.Contains(t, res.Text, "From "+topicA)
	require.Contains(t, res.Text, `Topic "Name bbbb" (`+topicB+"):\n"+agentTopicNotJoinedText)
	require.Contains(t, res.Text, "Topic "+topicC+":\n"+agentTopicNotFoundText)
	require.NotContains(t, res.Text, "From "+topicB)
	require.NotContains(t, res.Text, "From "+topicC)
	require.Len(t, res.Chunks, 1)
	src := r.Sources()
	require.Len(t, src, 1)
	require.Equal(t, topicA, src[0].KBID)
	require.Equal(t, 1, src[0].Index)
	require.Empty(t, r.SystemPrompt(), "no floor in a chat without a topic")
	require.False(t, r.CitationsHidden())
}

// Without topic ids a chat without a topic is told to find topics first; more
// than three ids, or one that is no id, is refused before any search.
func TestAgentRetrieverTopicIDsChecked(t *testing.T) {
	r := topicTestRetriever(map[string]error{topicA: nil}, nil)
	for args, want := range map[string]string{
		`{"query":"q"}`: agentNoTopicText,
		`{"query":"q","topicIds":["` + topicA + `","` + topicB + `","` + topicC + `","dddddddd-0000-4000-8000-000000000004"]}`: agentTooManyTopicsText,
		`{"query":"q","topicIds":["mensa"]}`: agentBadTopicIDText,
	} {
		res, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(args))
		require.NoError(t, err)
		require.Equal(t, want, res.Text, args)
	}
	require.Empty(t, r.Sources())
}

// A searched topic that hides its citations from the user hides the turn's.
func TestAgentRetrieverHidesCitationsOfATopic(t *testing.T) {
	r := topicTestRetriever(map[string]error{topicA: nil, topicB: nil}, map[string]bool{topicB: true})
	_, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"q","topicIds":["`+topicA+`"]}`))
	require.NoError(t, err)
	require.False(t, r.CitationsHidden())
	_, err = r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"q","topicIds":["`+topicB+`"]}`))
	require.NoError(t, err)
	require.True(t, r.CitationsHidden())
}

// A topic withdrawn mid-turn loses its own sources' text; another topic's stay.
func TestWithdrawnTopicDropsOnlyItsOwnSources(t *testing.T) {
	views := map[string]error{topicA: nil, topicB: nil}
	r := topicTestRetriever(views, nil)
	_, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"q","topicIds":["`+topicA+`","`+topicB+`"]}`))
	require.NoError(t, err)
	views[topicB] = errTopicWithdrawn
	res, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"again","topicIds":["`+topicB+`"]}`))
	require.NoError(t, err)
	require.Contains(t, res.Text, agentTopicWithdrawnText)
	src := r.Sources()
	require.Equal(t, "From "+topicA, src[0].Content)
	require.Equal(t, ChatSource{Index: 2, FileName: topicB + ".pdf", KBID: topicB}, src[1])
}

// Dropping one topic removes only the results of the calls that searched it:
// another topic's results, of the same turn or an earlier one, stay. Oracle:
// each call's topic ids, written out by hand.
func TestDroppedTopicRedactsOnlyItsCalls(t *testing.T) {
	r := topicTestRetriever(map[string]error{topicA: nil, topicB: nil}, nil)
	r.dropTopicEvidence(topicB, false, "")
	call := func(id string, topics ...any) *genai.Part {
		return &genai.Part{FunctionCall: &genai.FunctionCall{ID: id, Name: "kb_search", Args: map[string]any{"query": "q", "topicIds": topics}}}
	}
	resp := func(id string) *genai.Part {
		return &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: id, Name: "kb_search", Response: map[string]any{"result": "found " + id}}}
	}
	req := &model.LLMRequest{Contents: []*genai.Content{
		{Role: "model", Parts: []*genai.Part{call("a", topicA), call("b", topicB), call("ab", topicA, topicB)}},
		{Role: "user", Parts: []*genai.Part{resp("a"), resp("b"), resp("ab"), resp("unknown")}},
	}}
	_, err := r.redactDroppedResults(nil, req)
	require.NoError(t, err)
	got := map[string]any{}
	for _, p := range req.Contents[1].Parts {
		got[p.FunctionResponse.ID] = p.FunctionResponse.Response["result"]
	}
	require.Equal(t, map[string]any{"a": "found a", "b": agentTopicDroppedText, "ab": agentTopicDroppedText, "unknown": agentTopicDroppedText}, got)
}

// In a result of several topics only the dropped topic's part and chunks go;
// a part that only refused stays. Oracle: the result written out by hand.
func TestDroppedTopicRedactsOnlyItsPart(t *testing.T) {
	views := map[string]error{topicA: nil, topicB: nil, topicC: errTopicNotJoined}
	r := topicTestRetriever(views, nil)
	res, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"q","topicIds":["`+topicA+`","`+topicB+`","`+topicC+`"]}`))
	require.NoError(t, err)
	r.dropTopicEvidence(topicB, false, "")
	r.dropTopicEvidence(topicC, false, "")
	req := &model.LLMRequest{Contents: []*genai.Content{
		{Role: "model", Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "c", Name: "kb_search",
			Args: map[string]any{"query": "q", "topicIds": []any{topicA, topicB, topicC}}}}}},
		{Role: "user", Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{ID: "c", Name: "kb_search",
			Response: map[string]any{"result": res.Text, "chunks": res.Chunks}}}}},
	}}
	_, err = r.redactDroppedResults(nil, req)
	require.NoError(t, err)
	got := req.Contents[1].Parts[0].FunctionResponse.Response
	text, _ := got["result"].(string)
	require.Contains(t, text, "From "+topicA)
	require.NotContains(t, text, "From "+topicB)
	require.Contains(t, text, `Topic "Name bbbb" (`+topicB+"):\n"+agentTopicGoneText)
	require.Contains(t, text, `Topic "Name cccc" (`+topicC+"):\n"+agentTopicNotJoinedText)
	chunks, _ := got["chunks"].([]mcp.ResultChunk)
	require.Len(t, chunks, 1)
	require.Equal(t, "From "+topicA, chunks[0].Content)
}

// A search without topic ids searched the chat's topic set: when one of those
// topics is dropped later (the user left it), its part of the result goes and
// the other topic's stays. Oracle: the result written out by hand.
func TestDroppedTopicRedactsADefaultSearch(t *testing.T) {
	r := topicTestRetriever(map[string]error{topicA: nil, topicB: nil}, nil)
	r.Preferred = []string{topicA, topicB}
	res, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"q"}`))
	require.NoError(t, err)
	require.Contains(t, res.Text, "From "+topicB)
	r.dropTopicEvidence(topicB, false, "")
	req := &model.LLMRequest{Contents: []*genai.Content{
		{Role: "model", Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "d", Name: "kb_search", Args: map[string]any{"query": "q"}}}}},
		{Role: "user", Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{ID: "d", Name: "kb_search",
			Response: map[string]any{"result": res.Text, "chunks": res.Chunks}}}}},
	}}
	_, err = r.redactDroppedResults(nil, req)
	require.NoError(t, err)
	text, _ := req.Contents[1].Parts[0].FunctionResponse.Response["result"].(string)
	require.Contains(t, text, "From "+topicA)
	require.NotContains(t, text, "From "+topicB)
}

// A topic that is gone mid-turn (deleted, or hidden from the user) drops what
// the turn found in it before.
func TestTopicNotFoundMidTurnDropsItsEvidence(t *testing.T) {
	views := map[string]error{topicA: nil}
	r := topicTestRetriever(views, nil)
	_, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"q","topicIds":["`+topicA+`"]}`))
	require.NoError(t, err)
	delete(views, topicA)
	_, err = r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"again","topicIds":["`+topicA+`"]}`))
	require.NoError(t, err)
	require.Empty(t, r.Sources()[0].Content)
}

// A topic the chat's set cannot take (it is full) gives the search no
// evidence: every later read checks citation rights by the set. Oracle: the
// refusal text and no source.
func TestFullTopicSetRefusesANewTopic(t *testing.T) {
	r := topicTestRetriever(map[string]error{topicA: nil}, nil)
	r.onSearched = func(context.Context, string) error { return errTooManyChatTopics }
	res, err := r.Dispatch(t.Context(), "", "kb_search", json.RawMessage(`{"query":"q","topicIds":["`+topicA+`"]}`))
	require.NoError(t, err)
	require.Contains(t, res.Text, agentChatTopicsFullText)
	require.NotContains(t, res.Text, "From "+topicA)
	require.Empty(t, res.Chunks)
	require.Empty(t, r.Sources())
}
