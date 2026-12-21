//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/research"
)

func webCall(id string) []ai.StreamChunk {
	return []ai.StreamChunk{{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: "web_search", Arguments: `{"query":"weather giessen"}`}}}, {FinishReason: "tool_calls", Done: true}}
}

type countingWebSearch struct{ calls atomic.Int32 }

func (s *countingWebSearch) SearchWith(context.Context, string, research.SearchOptions) ([]research.WebPage, error) {
	s.calls.Add(1)
	return []research.WebPage{{URL: "https://wetter.example/giessen", Title: "Wetter Gießen", Content: "Sonnig, 4 Grad.", FetchedAt: time.Now()}}, nil
}

func pendingTool(t *testing.T, f *asyncAgentFixture, wire, tool string) map[string]any {
	t.Helper()
	require.Contains(t, wire, `"reason":"tool_approval"`)
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	entry := state["interrupts"].([]any)[0].(map[string]any)
	require.Equal(t, tool, entry["metadata"].(map[string]any)["tool"])
	return entry
}

func declaredTools(req ai.ChatRequest) []string {
	var out []string
	for _, tl := range req.Tools {
		out = append(out, tl.Function.Name)
	}
	return out
}

// web_search in an agent chat without a topic: it asks per chat by
// default; allow in this chat runs it now and later without a card; "ask
// always" asks again despite the allowance and offers none; deny returns a
// result to the model; block takes the tool away. Its page is a cited
// source with its URL.
func TestAgentWebSearchApprovalLevels(t *testing.T) {
	search := &countingWebSearch{}
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		webCall("w1"), agentTextTurn("Sonnig [1]."),
		webCall("w2"), agentTextTurn("Immer noch sonnig [1]."),
		webCall("w3"), agentTextTurn("Morgen sonnig."),
		webCall("w4"), agentTextTurn("Ohne Websuche."),
		agentTextTurn("Kein Werkzeug."),
	}}
	var mu sync.Mutex
	levels := map[string]ToolLevel{}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		cfg["web_search_enabled"] = "true"
		cfg["google_search_api_key"] = "key"
		cfg["google_search_cx"] = "cx"
		d.WebSearch = search
		d.lookupAgent = func(id string) (AgentDefinition, bool) {
			def, ok := LookupAgent(id)
			mu.Lock()
			defer mu.Unlock()
			for k, v := range levels {
				def.ToolLevels[k] = v
			}
			return def, ok
		}
	})
	setLevel := func(l ToolLevel) {
		mu.Lock()
		defer mu.Unlock()
		levels["web_search"] = l
	}

	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Wie ist das Wetter?"))
	require.Equal(t, 200, resp.StatusCode, wire)
	f.chatID = resp.Header.Get("X-Chat-Id")
	entry := pendingTool(t, f, wire, "web_search")
	require.True(t, entry["metadata"].(map[string]any)["allowChat"].(bool))
	require.Zero(t, search.calls.Load(), "nothing searched before approval")
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	require.Contains(t, wire, "Sonnig")
	require.Contains(t, wire, "https://wetter.example/giessen")
	require.EqualValues(t, 1, search.calls.Load())
	var sources string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT sources::text FROM messages WHERE chat_id=$1 AND role='ai' ORDER BY created_at DESC LIMIT 1`, f.chatID).Scan(&sources))
	require.Contains(t, sources, `"url": "https://wetter.example/giessen"`)

	// The chat allowance runs the next call without a card.
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Und jetzt?"))
	require.NotContains(t, wire, `"reason":"tool_approval"`)
	require.Contains(t, wire, "Immer noch sonnig")
	require.EqualValues(t, 2, search.calls.Load())

	// "Ask always" ignores the stored allowance and offers none. A chat
	// scope sent anyway approves this one call and stores nothing; deny is a
	// result the model answers from.
	setLevel(ToolAsk)
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Morgen?"))
	entry = pendingTool(t, f, wire, "web_search")
	require.False(t, entry["metadata"].(map[string]any)["allowChat"].(bool))
	resp, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, "Morgen sonnig")
	require.EqualValues(t, 3, search.calls.Load())
	history := readQuestionApprovals(t, f)
	require.Equal(t, "once", history[len(history)-1][0].Scope, "the transcript records the scope that took effect")
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Übermorgen?"))
	entry = pendingTool(t, f, wire, "web_search")
	_, wire = answerCode(t, f, entry, map[string]any{"approved": false})
	require.Contains(t, wire, "Ohne Websuche")
	require.EqualValues(t, 3, search.calls.Load())
	reqs := client.requests()
	raw, err := json.Marshal(reqs[len(reqs)-1].Messages)
	require.NoError(t, err)
	require.Contains(t, string(raw), "denied")

	// Block takes the tool away from the model.
	setLevel(ToolBlock)
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Und danach?"))
	require.Contains(t, wire, "Kein Werkzeug")
	reqs = client.requests()
	require.NotContains(t, declaredTools(reqs[len(reqs)-1]), "web_search")
	require.Contains(t, strings.Join(declaredTools(reqs[0]), ","), "kb_search,topic_search,recommend_topic", "the user's topics without an attached one (Atlas#357)")
}
