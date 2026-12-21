//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/research"
)

// subagentModel scripts the main agent turn by turn and answers every
// sub-agent by its prompt: child gets the prompt and how many model calls
// that sub-agent made before.
type subagentModel struct {
	agentFakeClient
	// main, when it returns chunks, replaces the main agent's scripted turn.
	main  func(req ai.ChatRequest) []ai.StreamChunk
	child func(ctx context.Context, prompt string, step int, req ai.ChatRequest) []ai.StreamChunk
}

func (m *subagentModel) stream(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	if !strings.HasPrefix(req.Messages[0].Content, subagentInstruction) {
		scripted, err := m.StreamChatCompletion(ctx, req)
		if m.main == nil || err != nil {
			return scripted, err
		}
		if chunks := m.main(req); chunks != nil {
			return chunkStream(chunks), nil
		}
		return scripted, nil
	}
	step := 0
	for _, msg := range req.Messages {
		if msg.Role == "assistant" {
			step++
		}
	}
	return chunkStream(m.child(ctx, req.Messages[1].Content, step, req)), nil
}

func chunkStream(chunks []ai.StreamChunk) <-chan ai.StreamChunk {
	out := make(chan ai.StreamChunk, len(chunks))
	for _, c := range chunks {
		out <- c
	}
	close(out)
	return out
}

func toolCalls(calls ...ai.ToolCallDelta) []ai.StreamChunk {
	for i := range calls {
		calls[i].Index = i
	}
	return []ai.StreamChunk{{ToolCallDeltas: calls}, {FinishReason: "tool_calls", Done: true}}
}

func agentCall(id, description, prompt string) ai.ToolCallDelta {
	raw, _ := json.Marshal(map[string]any{"description": description, "prompt": prompt})
	return ai.ToolCallDelta{ID: id, Name: agentToolName, Arguments: string(raw)}
}

func topicCall(query string) ai.ToolCallDelta {
	raw, _ := json.Marshal(map[string]string{"query": query})
	// Every sub-agent uses the same id: rows must not mix by it.
	return ai.ToolCallDelta{ID: "same", Name: "web_search", Arguments: string(raw)}
}

// topicSearch returns one page per query, with the query in its address.
type topicSearch struct{ calls atomic.Int32 }

func (s *topicSearch) SearchWith(_ context.Context, query string, _ research.SearchOptions) ([]research.WebPage, error) {
	s.calls.Add(1)
	return []research.WebPage{{URL: "https://example.org/" + query, Title: query, Content: "About " + query, FetchedAt: time.Now()}}, nil
}

func newSubagentFixture(t *testing.T, model *subagentModel, search WebSearcher, levels map[string]ToolLevel) *asyncAgentFixture {
	return newAsyncAgentFixture(t, &asyncAgentProvider{stream: model.stream}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		for k, v := range map[string]string{"agent_chat_enabled": "true", "web_search_enabled": "true", "google_search_api_key": "key", "google_search_cx": "cx"} {
			cfg[k] = v
		}
		d.WebSearch = search
		d.lookupAgent = func(id string) (AgentDefinition, bool) {
			def, ok := LookupAgent(id)
			for k, v := range levels {
				def.ToolLevels[k] = v
			}
			return def, ok
		}
	})
}

// meet blocks until n callers are in, or ctx ends.
func meet(n int) func(ctx context.Context) bool {
	var in atomic.Int32
	all := make(chan struct{})
	return func(ctx context.Context) bool {
		if in.Add(1) == int32(n) {
			close(all)
		}
		select {
		case <-all:
			return true
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Second):
			return false
		}
	}
}

func toolResults(t *testing.T, req ai.ChatRequest) (ids []string, results map[string]map[string]any) {
	t.Helper()
	results = map[string]map[string]any{}
	for _, m := range req.Messages {
		if m.Role != "tool" {
			continue
		}
		var out map[string]any
		require.NoError(t, json.Unmarshal([]byte(m.Content), &out), m.Content)
		ids = append(ids, m.ToolCallID)
		results[m.ToolCallID] = out
	}
	return ids, results
}

// liveSubagentSteps are the SubagentStepEvent values of an SSE body.
func liveSubagentSteps(t *testing.T, wire string) []TrajectoryEvent {
	t.Helper()
	var out []TrajectoryEvent
	for line := range strings.Lines(wire) {
		data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
		if !ok || !strings.Contains(data, SubagentStepEvent) {
			continue
		}
		var ev struct {
			Name  string          `json:"name"`
			Value TrajectoryEvent `json:"value"`
		}
		require.NoError(t, json.Unmarshal([]byte(data), &ev))
		if ev.Name == SubagentStepEvent {
			out = append(out, ev.Value)
		}
	}
	return out
}

func storedSteps(t *testing.T, f *asyncAgentFixture) (steps []TrajectoryEvent, sources []ChatSource) {
	t.Helper()
	_, wire := surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/messages", f.userID, nil)
	var messages []struct {
		Role       string            `json:"role"`
		Trajectory []TrajectoryEvent `json:"trajectory"`
		Sources    []ChatSource      `json:"sources"`
	}
	require.NoError(t, json.Unmarshal([]byte(wire), &messages), wire)
	last := messages[len(messages)-1]
	require.Equal(t, "ai", last.Role)
	return last.Trajectory, last.Sources
}

// byCall groups nested steps by their call and lists the calls' own results.
func byCall(steps []TrajectoryEvent) (nested map[string][]TrajectoryEvent, settled map[string]string) {
	nested, settled = map[string][]TrajectoryEvent{}, map[string]string{}
	for _, s := range steps {
		switch {
		case s.ParentCallID != "":
			nested[s.ParentCallID] = append(nested[s.ParentCallID], s)
		case s.Reason == agentToolName && s.Decision != "agent_tool_call":
			settled[s.ToolCallID] = s.Decision
		}
	}
	return nested, settled
}

func subagentEnds(t *testing.T, f *asyncAgentFixture) map[string]string {
	t.Helper()
	rows, err := f.pool.Query(t.Context(), `SELECT details->>'call_id', details->>'status' FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2`, f.chatID, subagentEndKind)
	require.NoError(t, err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, status string
		require.NoError(t, rows.Scan(&id, &status))
		out[id] = status
	}
	require.NoError(t, rows.Err())
	return out
}

var citedPage = regexp.MustCompile(`https://example\.org/(\w+)`)

// Oracle: the three sub-agents of one response can only finish when all
// three are running (a barrier); their results reach the main agent in call
// order, a later Agent call sees them, each cites its own page under a number
// no other one has, and the stored steps are the ones the stream showed.
func TestSubagentsRunInParallelAndReload(t *testing.T) {
	barrier := meet(3)
	model := &subagentModel{agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta"), agentCall("a3", "Thema C", "gamma")),
		agentTextTurn("replaced by main"),
		agentTextTurn("Alles [1][2][3]."),
	}}}
	// The main agent writes the report's prompt from the results it was given.
	model.main = func(req ai.ChatRequest) []ai.StreamChunk {
		prompt := "report"
		var got []string
		for _, m := range req.Messages {
			if m.Role == "tool" {
				var out struct{ Result string }
				_ = json.Unmarshal([]byte(m.Content), &out)
				got = append(got, out.Result)
			}
		}
		if len(got) != 3 {
			return nil
		}
		return toolCalls(agentCall("a4", "Bericht", prompt+" "+strings.Join(got, ", ")))
	}
	model.child = func(ctx context.Context, prompt string, step int, req ai.ChatRequest) []ai.StreamChunk {
		switch {
		case strings.HasPrefix(prompt, "report"):
			return agentTextTurn("The report on" + strings.TrimPrefix(prompt, "report"))
		case step == 0:
			if !barrier(ctx) {
				return agentTextTurn("not parallel")
			}
			return toolCalls(topicCall(prompt))
		}
		// The number the tool gave this sub-agent's page.
		content := req.Messages[len(req.Messages)-1].Content
		n := regexp.MustCompile(`\[(\d+)\]`).FindStringSubmatch(content)
		if n == nil || !strings.Contains(content, "https://example.org/"+prompt) {
			return agentTextTurn("no number: " + content)
		}
		return agentTextTurn(fmt.Sprintf("%s [%s]", prompt, n[1]))
	}
	f := newSubagentFixture(t, model, &topicSearch{}, map[string]ToolLevel{"web_search": ToolAllow})
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Recherchiere"))
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	f.chatID = resp.Header.Get("X-Chat-Id")
	require.Contains(t, wire, "Alles [1][2][3].")
	require.NotContains(t, wire, "tool_approval")

	reqs := model.requests()
	require.Len(t, reqs, 3)
	require.Contains(t, declaredTools(reqs[0]), agentToolName)
	ids, results := toolResults(t, reqs[1])
	require.Equal(t, []string{"a1", "a2", "a3"}, ids)
	_, results4 := toolResults(t, reqs[2])
	require.Equal(t, fmt.Sprintf("The report on %s, %s, %s", results["a1"]["result"], results["a2"]["result"], results["a3"]["result"]), results4["a4"]["result"])

	steps, sources := storedSteps(t, f)
	require.Len(t, sources, 3)
	numbers := map[string]int{}
	for i, s := range sources {
		require.Equal(t, i+1, s.Index)
		numbers[citedPage.FindStringSubmatch(s.URL)[1]] = s.Index
	}
	for id, topic := range map[string]string{"a1": "alpha", "a2": "beta", "a3": "gamma"} {
		require.Equal(t, fmt.Sprintf("%s [%d]", topic, numbers[topic]), results[id]["result"])
	}

	live, liveSettled := byCall(liveSubagentSteps(t, wire))
	stored, storedSettled := byCall(steps)
	require.Equal(t, stored, live)
	require.Equal(t, storedSettled, liveSettled)
	require.Len(t, storedSettled, 4)
	callIDs := map[string]bool{}
	for id, topic := range map[string]string{"a1": "alpha", "a2": "beta", "a3": "gamma"} {
		require.NotEmpty(t, stored[id])
		call := stored[id][0].ToolCallID
		require.False(t, callIDs[call], "the provider's id is used once")
		callIDs[call] = true
		require.Equal(t, []TrajectoryEvent{
			{Stage: "decision", Decision: "agent_tool_call", Reason: "web_search", Query: topic, ToolCallID: call, ParentCallID: id},
			{Stage: "decision", Decision: "agent_tool_call_result", Reason: "web_search", ToolCallID: call, ParentCallID: id},
		}, stored[id])
	}
	// Nothing of a sub-agent is in the chat's own history.
	for call := range callIDs {
		require.Zero(t, f.count(t, `SELECT count(*) FROM adk_events WHERE session_id=$1 AND strpos(body::text,$2)>0`, f.chatID, call))
	}
	require.Equal(t, map[string]string{"a1": "ok", "a2": "ok", "a3": "ok", "a4": "ok"}, subagentEnds(t, f))

	_, err := f.pool.Exec(t.Context(), `UPDATE users SET role='admin' WHERE id=$1`, f.userID)
	require.NoError(t, err)
	_, wire = surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/agent-events?limit=100", f.userID, nil)
	var page protocolPage
	require.NoError(t, json.Unmarshal([]byte(wire), &page))
	require.Equal(t, 7, page.Steps["atlas/"+generalPurposeType])
	i := slices.IndexFunc(page.Events, func(e protocolEvent) bool { return e.Type == subagentStepKind && e.Details["call_id"] == "a1" })
	require.GreaterOrEqual(t, i, 0)
	require.Equal(t, map[string]any{"agent": generalPurposeType, "call_id": "a1", "tool": "web_search", "arguments": "alpha"}, page.Events[i].Details)
}

// Oracle: with eight calls in one response, the first six fill every place
// (a barrier of six holds them there) and no seventh ever joins.
func TestSubagentsAreCapped(t *testing.T) {
	full := meet(maxParallelSubagents)
	var running, most, entered atomic.Int32
	model := &subagentModel{}
	var calls []ai.ToolCallDelta
	for i := range 8 {
		calls = append(calls, agentCall(fmt.Sprint("c", i), "Teil", fmt.Sprint("part ", i)))
	}
	model.turns = [][]ai.StreamChunk{toolCalls(calls...), agentTextTurn("Fertig")}
	model.child = func(ctx context.Context, prompt string, _ int, _ ai.ChatRequest) []ai.StreamChunk {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			old := most.Load()
			if n <= old || most.CompareAndSwap(old, n) {
				break
			}
		}
		if entered.Add(1) <= maxParallelSubagents && !full(ctx) {
			return agentTextTurn("not full")
		}
		return agentTextTurn("done " + prompt)
	}
	f := newSubagentFixture(t, model, nil, nil)
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Los"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	require.Contains(t, wire, "Fertig")
	require.EqualValues(t, maxParallelSubagents, most.Load())
	ids, results := toolResults(t, model.requests()[1])
	require.Len(t, ids, 8)
	for i, id := range ids {
		require.Equal(t, fmt.Sprint("c", i), id)
		require.Equal(t, fmt.Sprint("done part ", i), results[id]["result"])
	}
}

// Oracle: web_search asks by default, so each Agent call asks for itself and
// names it. Of three, the two approved run together after the resume, the
// denied one never runs. The call that was finished before the pause is not
// run again, and its source keeps its number.
func TestSubagentApprovalPerCall(t *testing.T) {
	search := &topicSearch{}
	barrier := meet(2)
	var mu sync.Mutex
	started := map[string]int{}
	model := &subagentModel{agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta"), agentCall("a3", "Thema C", "gamma")),
		agentTextTurn("Zwei von drei."),
		toolCalls(agentCall("b1", "Thema D", "delta")),
		agentTextTurn("Ohne Nachfrage."),
	}}}
	model.child = func(ctx context.Context, prompt string, step int, _ ai.ChatRequest) []ai.StreamChunk {
		if step > 0 {
			return agentTextTurn("result " + prompt)
		}
		mu.Lock()
		started[prompt]++
		mu.Unlock()
		if prompt != "delta" && !barrier(ctx) {
			return agentTextTurn("not parallel")
		}
		return toolCalls(topicCall(prompt))
	}
	f := newSubagentFixture(t, model, search, nil)
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Recherchiere"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	require.Equal(t, 3, strings.Count(wire, `"reason":"tool_approval"`), wire)
	require.Empty(t, started)
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	var answers []any
	for _, raw := range state["interrupts"].([]any) {
		entry := raw.(map[string]any)
		meta := entry["metadata"].(map[string]any)
		require.Equal(t, agentToolName, meta["tool"])
		require.Equal(t, true, meta["allowChat"])
		card := meta["request"].(map[string]any)["toolConfirmation"].(map[string]any)["payload"].(map[string]any)
		require.Equal(t, []any{"web_search"}, card["tools"])
		payload := map[string]any{"approved": entry["toolCallId"] != "a2"}
		if entry["toolCallId"] == "a3" {
			payload["scope"] = "chat"
		}
		answers = append(answers, map[string]any{"interruptId": entry["id"], "status": "resolved", "payload": payload})
	}
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, map[string]any{"threadId": f.chatID, "resume": answers})
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "Zwei von drei.")
	require.Equal(t, map[string]int{"alpha": 1, "gamma": 1}, started)
	_, results := toolResults(t, model.requests()[1])
	require.Equal(t, "result alpha", results["a1"]["result"])
	require.Contains(t, results["a2"]["error"], "denied")
	require.Equal(t, "result gamma", results["a3"]["result"])
	require.Equal(t, map[string]string{"a1": "ok", "a3": "ok"}, subagentEnds(t, f))

	// Allowed for the chat: the next one starts without a card.
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Noch eins"))
	require.Contains(t, wire, "Ohne Nachfrage.")
	require.NotContains(t, wire, `"reason":"tool_approval"`)
	require.Equal(t, 1, started["delta"])
}

// Oracle: a sub-agent the chat allows runs at once, next to a web_search that
// pauses the answer. The resume does not run it again, and the page it found
// keeps its number while the resumed search's page gets the next one.
func TestFinishedSubagentSurvivesAPause(t *testing.T) {
	model := &subagentModel{agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{
		toolCalls(agentCall("a0", "Freigabe", "first")), agentTextTurn("Erlaubt."),
		toolCalls(agentCall("a1", "Thema A", "alpha"), ai.ToolCallDelta{ID: "w1", Name: "web_search", Arguments: `{"query":"later"}`}),
		agentTextTurn("Fertig [1][2]."),
	}}}
	var runs atomic.Int32
	model.child = func(_ context.Context, prompt string, step int, _ ai.ChatRequest) []ai.StreamChunk {
		if step == 0 {
			runs.Add(1)
			return toolCalls(topicCall(prompt))
		}
		return agentTextTurn(prompt + " [1]")
	}
	f := newSubagentFixture(t, model, &topicSearch{}, nil)
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Erst eins"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	entry := pendingTool(t, f, wire, agentToolName)
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	require.Contains(t, wire, "Erlaubt.")

	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Beides"))
	entry = pendingTool(t, f, wire, "web_search")
	require.EqualValues(t, 2, runs.Load(), "ran before the pause")
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "once"})
	require.Contains(t, wire, "Fertig [1][2].")
	require.EqualValues(t, 2, runs.Load())
	steps, sources := storedSteps(t, f)
	require.Len(t, sources, 2)
	require.Equal(t, "https://example.org/alpha", sources[0].URL)
	require.Equal(t, "https://example.org/later", sources[1].URL)
	nested, settled := byCall(steps)
	require.Len(t, nested["a1"], 2)
	require.Equal(t, map[string]string{"a1": "agent_tool_call_result"}, settled)
}

// Oracle: a sub-agent that never stops calling tools ends at its own step
// limit with an error result, its last call is offered no tools, and the main
// agent answers.
func TestSubagentStepLimit(t *testing.T) {
	var calls, withoutTools atomic.Int32
	model := &subagentModel{agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Endlos", "loop")), agentTextTurn("Weiter ohne."),
	}}}
	model.child = func(_ context.Context, _ string, step int, req ai.ChatRequest) []ai.StreamChunk {
		calls.Add(1)
		if len(req.Tools) == 0 {
			withoutTools.Add(1)
			return agentTextTurn("as far as I got")
		}
		return toolCalls(ai.ToolCallDelta{Name: "web_search", Arguments: fmt.Sprintf(`{"query":"again%d"}`, step)})
	}
	f := newSubagentFixture(t, model, &topicSearch{}, map[string]ToolLevel{"web_search": ToolAllow})
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Los"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	require.Contains(t, wire, "Weiter ohne.")
	require.EqualValues(t, maxSubagentSteps, calls.Load())
	require.EqualValues(t, 1, withoutTools.Load())
	_, results := toolResults(t, model.requests()[1])
	require.Contains(t, results["a1"]["error"], "step limit")
	require.Equal(t, "as far as I got", results["a1"]["partial_result"])
	require.Equal(t, map[string]string{"a1": subagentStepLimit}, subagentEnds(t, f))
	steps, _ := storedSteps(t, f)
	_, settled := byCall(steps)
	require.Equal(t, map[string]string{"a1": "agent_tool_call_failed"}, settled)
}

// Oracle: stopping the turn ends every running sub-agent (their model calls
// see a cancelled context), records each as stopped, and the main agent makes
// no further call. A reload shows the finished steps and no result.
func TestCancelStopsSubagents(t *testing.T) {
	barrier := meet(2)
	inside := make(chan struct{}, 2)
	var ended atomic.Int32
	model := &subagentModel{agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta")), agentTextTurn("must not run"),
	}}}
	model.child = func(ctx context.Context, prompt string, step int, _ ai.ChatRequest) []ai.StreamChunk {
		if step == 0 {
			barrier(ctx)
			return toolCalls(topicCall(prompt))
		}
		inside <- struct{}{}
		<-ctx.Done()
		ended.Add(1)
		return nil
	}
	f := newSubagentFixture(t, model, &topicSearch{}, map[string]ToolLevel{"web_search": ToolAllow})
	body := make(chan string, 1)
	go func() {
		raw, _ := json.Marshal(agentUserMsg("", "Los"))
		resp, err := f.server.Client().Post(f.server.URL+agentRoute, "application/json", strings.NewReader(string(raw)))
		if err != nil {
			body <- err.Error()
			return
		}
		body <- readAsyncHTTP(t, resp)
	}()
	<-inside
	<-inside
	var turnID string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT chat_id::text, id::text FROM chat_turns WHERE user_id=$1`, f.userID).Scan(&f.chatID, &turnID))
	f.cancel(t, turnID)
	wire := <-body
	require.Contains(t, wire, "run stopped")
	require.Eventually(t, func() bool { return len(subagentEnds(t, f)) == 2 }, 5*time.Second, 20*time.Millisecond)
	require.Equal(t, map[string]string{"a1": subagentStopped, "a2": subagentStopped}, subagentEnds(t, f))
	require.EqualValues(t, 2, ended.Load())
	require.Len(t, model.requests(), 1)
	steps, _ := storedSteps(t, f)
	nested, settled := byCall(steps)
	require.Empty(t, settled)
	require.Len(t, nested["a1"], 2)
	require.Len(t, nested["a2"], 2)
}
