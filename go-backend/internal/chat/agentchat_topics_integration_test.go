//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/vector"
)

// An agent chat without a topic searches the user's topics (Atlas#357): the
// model finds them with topic_search, searches a joined one with kb_search and
// recommends a public one the user has not joined. The unjoined topic and
// another user's private topic are neither searched nor cited, and the private
// one is never named. A topic that hides its citations from the user hides the
// turn's, on the stream and on reading the chat. Oracle: each topic's chunk
// carries the topic's id, and the tool results and the wire are read for it.
func TestIndependentAgentSearchesUserTopics(t *testing.T) {
	var mu sync.Mutex
	var script []string // the model's tool calls, as JSON {"name":…,"args":…}, then its answer
	var results []string
	var requests []string
	provider := &asyncAgentProvider{stream: func(_ context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		mu.Lock()
		defer mu.Unlock()
		var all strings.Builder
		for _, m := range req.Messages {
			all.WriteString(m.Content + "\n")
		}
		requests = append(requests, all.String())
		if last := req.Messages[len(req.Messages)-1]; last.Role == "tool" {
			results = append(results, last.Content)
		}
		out := make(chan ai.StreamChunk, 1)
		step := len(requests) - 1
		if step < len(script)-1 {
			var call struct {
				Name string          `json:"name"`
				Args json.RawMessage `json:"args"`
			}
			require.NoError(t, json.Unmarshal([]byte(script[step]), &call))
			out <- ai.StreamChunk{FinishReason: "tool_calls", Done: true, ToolCallDeltas: []ai.ToolCallDelta{{ID: fmt.Sprintf("call-%d", step), Name: call.Name, Arguments: string(call.Args)}}}
		} else {
			out <- ai.StreamChunk{Content: script[len(script)-1]}
		}
		close(out)
		return out, nil
	}}
	f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.prepare = func(_ context.Context, p ChatContextParams) (*ChatContext, error) {
			chunks := []vector.SearchChunk{{ID: uuid.NewString(), FileID: p.KbID, FileName: "mensa.pdf", Content: "From " + p.KbID}}
			sources, text := buildChatSourcesAndContext(chunks)
			return &ChatContext{SystemPrompt: "SYSTEM", Sources: sources, Context: text, FinalChunks: chunks}, nil
		}
	})
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	topic := func(name, visibility string, published bool) string {
		t.Helper()
		var id string
		require.NoError(t, f.pool.QueryRow(t.Context(), `INSERT INTO knowledge_bases (name, description, visibility, is_published)
			VALUES ($1, 'Öffnungszeiten der Mensa', $2, $3) RETURNING id::text`, name, visibility, published).Scan(&id))
		t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM knowledge_bases WHERE id=$1`, id) })
		return id
	}
	reader := agentChatUser(t, f.pool)
	joined := topic("Mensa intern", "private", false)
	exec("INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'view')", joined, f.userID, reader)
	exec("UPDATE knowledge_bases SET viewer_see_citations=true WHERE id=$1", joined)
	unjoined := topic("Mensa Speiseplan", "public", true)
	private := topic("Mensa privat", "private", false)
	exec("INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, 'owner')", private, f.userID)

	call := func(name string, args any) string {
		b, err := json.Marshal(map[string]any{"name": name, "args": args})
		require.NoError(t, err)
		return string(b)
	}
	run := func() (string, string) {
		t.Helper()
		mu.Lock()
		requests, results = nil, nil
		script = []string{
			call(topicSearchToolName, map[string]any{"query": "Mensa"}),
			call("kb_search", map[string]any{"query": "Öffnungszeiten", "topicIds": []string{joined, unjoined, private}}),
			call(recommendTopicToolName, map[string]any{"topicIds": []string{unjoined, private}}),
			"Die Mensa öffnet um elf [1].",
		}
		mu.Unlock()
		resp, wire := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", reader, agentUserMsg("", "Wann öffnet die Mensa?"))
		require.Equal(t, http.StatusOK, resp.StatusCode, wire)
		return resp.Header.Get("X-Chat-Id"), wire
	}

	id, wire := run()
	mu.Lock()
	require.Len(t, results, 3, "every tool ran")
	found, searched, recommended := results[0], results[1], results[2]
	all := strings.Join(requests, "\n")
	mu.Unlock()
	require.Contains(t, found, "Topics you can search")
	require.Contains(t, found, joined)
	require.Contains(t, found, "Public topics the user has not joined")
	require.Contains(t, found, unjoined)
	require.NotContains(t, found, private, "another user's private topic is never named")
	require.Contains(t, searched, "From "+joined)
	require.Contains(t, searched, agentTopicNotJoinedText)
	require.Contains(t, searched, agentTopicNotFoundText)
	require.NotContains(t, all, "From "+unjoined)
	require.NotContains(t, all, "From "+private)
	require.NotContains(t, all, "Mensa privat")
	require.Contains(t, recommended, "join button for "+unjoined)
	require.Contains(t, recommended, "Not recommended")
	// The topic's citations are the reader's to see: the answer cites it.
	require.Contains(t, wire, `"kbId":"`+joined+`"`)
	require.Contains(t, wire, "[1]")
	resp, body := surfaceRequest(t, f.server, "/api/chats/"+id+"/messages", reader, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	require.Contains(t, body, `"kbId":"`+joined+`"`)
	require.Contains(t, body, "[1]")
	require.Contains(t, body, `"topics":["`+unjoined+`"`, "the recommendation's step names the topic for its join button")

	// Citations hidden from viewers: the turn hides them on the stream, and the
	// chat's answers hide them on reading (the first one too).
	exec("UPDATE knowledge_bases SET viewer_see_citations=false WHERE id=$1", joined)
	_, wire = run()
	require.NotContains(t, wire, "From "+joined)
	require.NotContains(t, wire, "[1]")
	require.NotContains(t, wire, `"kbId"`)
	resp, body = surfaceRequest(t, f.server, "/api/chats/"+id+"/messages", reader, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	require.NotContains(t, body, `"kbId"`)
	require.NotContains(t, body, "[1]")
	require.Contains(t, body, `"topics":["`+unjoined+`"`, "recommended topics are ids, kept without citations")
	resp, body = surfaceRequest(t, f.server, "/api/chats/"+id+"/context", reader, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	require.NotContains(t, body, "mensa.pdf")

	// Left: the next turn says so and drops what earlier searches of it found.
	exec("UPDATE knowledge_bases SET viewer_see_citations=true WHERE id=$1", joined)
	exec("DELETE FROM kb_members WHERE kb_id=$1 AND user_id=$2", joined, reader)
	mu.Lock()
	script = []string{"Ohne das Thema."}
	requests = nil
	mu.Unlock()
	next := agentUserMsg(id, "Und am Samstag?")
	resp, wire = surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", reader, next)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, requests)
	require.Contains(t, requests[0], "cannot be searched now")
	require.NotContains(t, requests[0], "From "+joined, "the earlier search result is removed")
}

// An agent chat's topic set (Atlas#357): the owner attaches topics they may
// search and stops using them; a stopped topic stays listed and is no longer
// searched by default; a topic the agent searches joins the set as the
// agent's. Oracle: the routes' answers and the searches' topics.
func TestAgentChatTopicSet(t *testing.T) {
	var mu sync.Mutex
	var searched []string
	client := &agentFakeClient{}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.prepare = func(_ context.Context, p ChatContextParams) (*ChatContext, error) {
			mu.Lock()
			searched = append(searched, p.KbID)
			mu.Unlock()
			chunks := []vector.SearchChunk{{ID: uuid.NewString(), FileID: p.KbID, FileName: "f.pdf", Content: "From " + p.KbID}}
			sources, text := buildChatSourcesAndContext(chunks)
			return &ChatContext{Sources: sources, Context: text, FinalChunks: chunks}, nil
		}
	})
	topic := func(name, visibility string, published bool, owner string) string {
		t.Helper()
		var id string
		require.NoError(t, f.pool.QueryRow(t.Context(), `INSERT INTO knowledge_bases (name, visibility, is_published)
			VALUES ($1, $2, $3) RETURNING id::text`, name, visibility, published).Scan(&id))
		if owner != "" {
			_, err := f.pool.Exec(t.Context(), `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, 'owner')`, id, owner)
			require.NoError(t, err)
		}
		t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM knowledge_bases WHERE id=$1`, id) })
		return id
	}
	mine := topic("Eigenes", "private", false, f.userID)
	second := topic("Zweites", "private", false, f.userID)
	public := topic("Offen", "public", true, "")
	other := agentChatUser(t, f.pool)
	foreign := topic("Fremd", "private", false, other)
	const route = "/api/agents/atlas/agui/chat"
	script := func(turns ...[]ai.StreamChunk) {
		client.mu.Lock()
		client.turns = turns
		client.mu.Unlock()
		mu.Lock()
		searched = nil
		mu.Unlock()
	}

	script(agentTextTurn("Hallo."))
	resp, wire := surfaceRequest(t, f.server, route, f.userID, agentUserMsg("", "Hallo"))
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	id := resp.Header.Get("X-Chat-Id")
	path := func(kb string) string { return "/api/chats/" + id + "/topics/" + kb }
	call := func(method, user, kb string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+path(kb), nil)
		require.NoError(t, err)
		req.Header.Set("X-Test-User", user)
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		var b strings.Builder
		_, _ = io.Copy(&b, res.Body)
		return res.StatusCode, b.String()
	}

	code, body := call(http.MethodPut, f.userID, mine)
	require.Equal(t, http.StatusOK, code, body)
	require.JSONEq(t, `{"topics":[{"kbId":"`+mine+`","addedBy":"user"}]}`, body)
	code, body = call(http.MethodPut, f.userID, public)
	require.Equal(t, http.StatusForbidden, code, body)
	require.Contains(t, body, "topic_join_required")
	code, body = call(http.MethodPut, f.userID, foreign)
	require.Equal(t, http.StatusNotFound, code, body)
	require.Contains(t, body, "kb_not_found")
	code, _ = call(http.MethodPut, other, mine)
	require.Equal(t, http.StatusNotFound, code, "another user's chat")
	code, body = call(http.MethodDelete, f.userID, second)
	require.Equal(t, http.StatusNotFound, code, body)
	require.Contains(t, body, "topic_not_attached")

	// Without topic ids kb_search searches the chat's active topics.
	script(agentToolTurn("s1", "q"), agentTextTurn("Eins."))
	resp, wire = surfaceRequest(t, f.server, route, f.userID, agentUserMsg(id, "Frage"))
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	mu.Lock()
	require.Equal(t, []string{mine}, searched)
	mu.Unlock()

	// Stopped, it stays listed and is searched no more by default; a topic the
	// agent names joins the set as its own.
	code, body = call(http.MethodDelete, f.userID, mine)
	require.Equal(t, http.StatusOK, code, body)
	require.JSONEq(t, `{"topics":[{"kbId":"`+mine+`","addedBy":"user","stopped":true}]}`, body)
	script(agentToolTurn("s2", "q"), []ai.StreamChunk{
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "s3", Name: "kb_search", Arguments: `{"query":"q","topicIds":["` + second + `"]}`}}},
		{FinishReason: "tool_calls", Done: true},
	}, agentTextTurn("Zwei."))
	resp, wire = surfaceRequest(t, f.server, route, f.userID, agentUserMsg(id, "Noch eine"))
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	mu.Lock()
	require.Equal(t, []string{second}, searched, "the stopped topic is not searched by default")
	mu.Unlock()
	reqs := client.requests()
	require.Contains(t, reqs[len(reqs)-1].Messages[0].Content, "The user stopped using these topics")
	_, body = surfaceRequest(t, f.server, "/api/chats/"+id, f.userID, nil)
	require.Contains(t, body, `"topics":[{"kbId":"`+mine+`","addedBy":"user","stopped":true},{"kbId":"`+second+`","addedBy":"agent"}]`)

	// The user's attach takes the stop back.
	code, body = call(http.MethodPut, f.userID, mine)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `{"kbId":"`+mine+`","addedBy":"user"}`)
}
