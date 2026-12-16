package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/vector"
)

// sandboxOn makes a wired turn offer code_exec with the conversation's
// document mounted.
func sandboxOn(o topicWiringOpts) topicWiringOpts {
	o.agentOn, o.seeCitation = true, true
	o.executor = codeexec.NewExecutor(nil, nil, nil, nil)
	o.settings = map[string]*string{"chat_code_exec_enabled": strPtr("true")}
	return o
}

// Earlier code outputs count when their answer is on the turn's branch. The
// answer being regenerated, its siblings and other branches do not.
func TestTopicAgentEarlierOutputsFollowTheBranch(t *testing.T) {
	const question, answer = "Wie hoch ist die Summe?", "Es waren 7.777,77 €."
	ran := func(reason, out string) []TrajectoryEvent {
		return []TrajectoryEvent{{Stage: "decision", Decision: "agent_tool_call_result", Reason: reason, Output: out}}
	}
	row := func(id, role string, steps []TrajectoryEvent) MessageRow {
		return MessageRow{ID: id, ChatID: "chat1", Role: role, Content: "x", Trajectory: steps}
	}
	for name, tc := range map[string]struct {
		history []MessageRow
		regen   *regenerateTurn
		flagged bool
	}{
		"code on the branch":       {history: []MessageRow{row("q1", "user", nil), row("a1", "ai", ran("code_exec", "7777.77\n"))}},
		"calculator on the branch": {history: []MessageRow{row("q1", "user", nil), row("a1", "ai", ran("calculator", "7777.77"))}},
		"another tool's output":    {history: []MessageRow{row("q1", "user", nil), row("a1", "ai", ran("kb_search", "7777.77"))}, flagged: true},
		"not on the branch":        {history: []MessageRow{row("q1", "user", nil), row("a1", "ai", nil)}, flagged: true},
		"regenerated, earlier answer": {
			history: []MessageRow{row("a2", "ai", nil)},
			regen:   &regenerateTurn{UserMsg: row("q2", "user", nil), HistoryRows: []MessageRow{row("a1", "ai", ran("code_exec", "7777.77"))}}},
		"regenerated, the replaced answer": {
			history: []MessageRow{row("q2", "user", nil), row("a2", "ai", ran("code_exec", "7777.77"))},
			regen:   &regenerateTurn{UserMsg: row("q2", "user", nil), HistoryRows: []MessageRow{row("a1", "ai", nil)}}, flagged: true},
	} {
		t.Run(name, func(t *testing.T) {
			msgID := "q1" // has the document
			if tc.regen != nil {
				msgID = "q2"
			}
			tw, fc := documentWiring(t, topicWiringOpts{agentOn: true, store: &parityStore{history: tc.history}}, &conversationFiles{msgID: msgID})
			fc.turns = [][]ai.StreamChunk{agentTextTurn(answer)}
			out := runKBChat(t, tw, question, nil, func(in *kbChatInput) { in.anchor.Regenerate = tc.regen })
			if !strings.Contains(out, "7.777,77") {
				t.Fatalf("the agent did not answer:\n%s", out)
			}
			if got := strings.Contains(out, "Nicht per Code berechnet"); got != tc.flagged {
				t.Errorf("flagged = %v, want %v:\n%s", got, tc.flagged, out)
			}
		})
	}
}

// growingTopic gets another ready file after the first listing.
type growingTopic struct {
	mu     sync.Mutex
	first  []TopicFile
	later  []TopicFile
	listed bool
}

func (g *growingTopic) ListReadyFiles(context.Context, string) ([]TopicFile, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.listed {
		return g.later, nil
	}
	g.listed = true
	return g.first, nil
}

// A file that becomes ready during the turn does not join an explicit
// selection: neither the inlined rules nor the tools show it.
func TestTopicAgentKeepsSelection(t *testing.T) {
	const a, b = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	topic := func() *growingTopic {
		return &growingTopic{first: []TopicFile{{ID: a, Name: "a.pdf"}}, later: []TopicFile{{ID: a, Name: "a.pdf"}, {ID: b, Name: "b.pdf"}}}
	}
	chunks := map[string][]vector.FileChunkRow{a: {{Content: "Inhalt A"}}, b: {{Content: "Inhalt B"}}}

	for _, selected := range [][]string{{a}, nil} {
		fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Fertig.")}}
		tw := newTopicWiring(t, topicWiringOpts{agentOn: true, chunks: chunks, agent: fc, seeCitation: true})
		g := topic()
		g.listed = selected == nil // without a selection the first listing is the rules'
		tw.h.topicFiles = g
		tw.send(t, sendMessageRequest{Message: "Was gilt?", SelectedFileIDs: selected})
		req := requestJSON(firstAgentRequest(t, fc))
		if !strings.Contains(req, "Inhalt A") || strings.Contains(req, "Inhalt B") != (selected == nil) {
			t.Errorf("selected %v: inlined A %v, B %v", selected, strings.Contains(req, "Inhalt A"), strings.Contains(req, "Inhalt B"))
		}
	}

	// The tools, with nothing inlined.
	for name, tc := range map[string]struct {
		tool, args string
		selected   []string
		res        mcp.ToolResult
		dispatched string // "" = the tool must not run
		seen       bool   // the model gets the result
	}{
		"search is limited":          {"kb_search", `{"query":"x"}`, []string{a}, mcp.ToolResult{Text: "RESULT"}, `"file_ids":["` + a + `"]`, true},
		"search of the selected":     {"kb_search", `{"query":"x","file_ids":["` + b + `","` + a + `"]}`, []string{a}, mcp.ToolResult{Text: "RESULT"}, `"file_ids":["` + a + `"]`, true},
		"search of another file":     {"kb_search", `{"query":"x","file_ids":["` + b + `"]}`, []string{a}, mcp.ToolResult{Text: "RESULT"}, "", false},
		"outline of the selected":    {"document_outline", `{"file_id":"` + a + `"}`, []string{a}, mcp.ToolResult{Text: "RESULT"}, a, true},
		"outline of another file":    {"document_outline", `{"file_id":"` + b + `"}`, []string{a}, mcp.ToolResult{Text: "RESULT"}, "", false},
		"chunk of the selected":      {"chunk_read", `{"chunk_id":"c"}`, []string{a}, mcp.ToolResult{Chunks: []mcp.ResultChunk{{ID: "c", FileID: a, Content: "RESULT"}}}, `"c"`, true},
		"chunk of another file":      {"chunk_read", `{"chunk_id":"c"}`, []string{a}, mcp.ToolResult{Text: "RESULT", Chunks: []mcp.ResultChunk{{ID: "c", FileID: b, Content: "RESULT"}}}, `"c"`, false},
		"no selection, search":       {"kb_search", `{"query":"x"}`, nil, mcp.ToolResult{Text: "RESULT"}, `"query":"x"`, true},
		"no selection, outline of b": {"document_outline", `{"file_id":"` + b + `"}`, nil, mcp.ToolResult{Text: "RESULT"}, b, true},
	} {
		t.Run(name, func(t *testing.T) {
			var got string
			reg := mcp.NewRegistry()
			reg.RegisterBuiltin(mcp.Tool{Name: tc.tool, Description: tc.tool, InputSchema: json.RawMessage(`{"type":"object"}`), Origin: "builtin",
				Handler: mcp.ToolHandlerFunc(func(_ context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
					got = string(raw)
					return tc.res, nil
				})})
			fc := &agentFakeClient{turns: [][]ai.StreamChunk{topicToolTurn("c1", tc.tool, tc.args), agentTextTurn("Fertig.")}}
			tw := newTopicWiring(t, topicWiringOpts{agentOn: true, inlineLimit: "0", agent: fc, seeCitation: true, reg: reg})
			tw.h.topicFiles = topic()
			tw.send(t, sendMessageRequest{Message: "Was gilt?", SelectedFileIDs: tc.selected})
			if !strings.Contains(got, tc.dispatched) || (tc.dispatched == "") != (got == "") {
				t.Errorf("dispatched %q, want %q", got, tc.dispatched)
			}
			if tc.selected == nil && strings.Contains(got, "file_ids") {
				t.Errorf("limited without a selection: %s", got)
			}
			raw, _ := lastToolMessage(t, fc)
			if strings.Contains(raw, "RESULT") != tc.seen {
				t.Errorf("the model read %s", raw)
			}
		})
	}
}

const unreadDE = "\n\n⚠ Das angehängte Dokument wurde nicht per Code ausgewertet. Bitte die Angaben prüfen."

// An answer with figures that no program computed must not look like a
// finished check.
func TestTopicAgentMarksUnreadDocument(t *testing.T) {
	code := topicToolTurn("c", "code_exec", `{"code":"print(1)"}`)
	for name, tc := range map[string]struct {
		turns  [][]ai.StreamChunk
		lang   string
		noCode bool
		want   string // what follows the answer
	}{
		"figure":                {turns: [][]ai.StreamChunk{agentTextTurn("Es sind 14 Buchungen.")}, want: unreadDE},
		"english":               {turns: [][]ai.StreamChunk{agentTextTurn("There are 14 bookings.")}, lang: "en", want: "\n\n⚠ The attached document was not evaluated by code. Please check the details."},
		"thanks":                {turns: [][]ai.StreamChunk{agentTextTurn("Gern geschehen!")}},
		"only citations":        {turns: [][]ai.StreamChunk{agentTextTurn("Das regelt die Satzung [1], [2, 3].")}},
		"code ran":              {turns: [][]ai.StreamChunk{code, agentTextTurn("Es sind 14 Buchungen.")}},
		"no sandbox":            {turns: [][]ai.StreamChunk{agentTextTurn("Es sind 14 Buchungen.")}, noCode: true},
		"before the other note": {turns: [][]ai.StreamChunk{agentTextTurn("Summe 812,40 €.")}, want: unreadDE + "\n\n⚠ Nicht per Code berechnet: 812,40 €"},
	} {
		t.Run(name, func(t *testing.T) {
			files, chunks := smallTopic()
			fc := &agentFakeClient{turns: tc.turns}
			o := sandboxOn(topicWiringOpts{files: files, chunks: chunks, agent: fc})
			if tc.noCode {
				o.executor = nil
			}
			tw := newTopicWiring(t, o)
			out := tw.send(t, sendMessageRequest{Message: "Bitte prüfen", Language: tc.lang})
			got := storedAnswer(t, tw.h.store).Content
			if i := strings.Index(got, "\n\n⚠"); (i < 0 && tc.want != "") || (i >= 0 && got[i:] != tc.want) {
				t.Errorf("stored answer = %q, want it to end with %q", got, tc.want)
			}
			if strings.Contains(out, "⚠") != (tc.want != "") {
				t.Errorf("the note did not stream as stored:\n%s", out)
			}
		})
	}
}

// answerServer is an endpoint that answers with text and, if refuse is set,
// turns down every request that must call a tool.
func answerServer(t *testing.T, text string, refuse bool) *adkbridge.Model {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if refuse && strings.Contains(string(raw), `"tool_choice":"required"`) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		c, _ := json.Marshal(text)
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%s},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", c)
	}))
	t.Cleanup(srv.Close)
	return adkbridge.NewModel(nil, "m", adkbridge.WithAnswerThinking(&ai.ResolvedConfig{BaseURL: srv.URL, APIKey: "k"}))
}

// An endpoint that refuses the forced call never opens the document, so even
// an answer without figures ("no irregularities") is marked.
func TestTopicAgentMarksRefusedFirstCall(t *testing.T) {
	for _, refuse := range []bool{true, false} {
		files, chunks := smallTopic()
		tw := newTopicWiring(t, sandboxOn(topicWiringOpts{files: files, chunks: chunks}))
		m := answerServer(t, "Keine Auffälligkeiten.", refuse)
		tw.h.topicAgent.modelFor = func(context.Context, string, string) (*adkbridge.Model, error) { return m, nil }
		tw.send(t, sendMessageRequest{Message: "Bitte prüfen"})
		if got := storedAnswer(t, tw.h.store).Content; strings.HasSuffix(got, unreadDE) != refuse {
			t.Errorf("refused %v: stored answer = %q", refuse, got)
		}
	}
}

// stallingModel opens a stream, sends first and then nothing more.
func stallingModel(t *testing.T, first string) *adkbridge.Model {
	t.Helper()
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, first)
		w.(http.Flusher).Flush()
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) })
	return adkbridge.NewModel(nil, "m", adkbridge.WithAnswerThinking(&ai.ResolvedConfig{BaseURL: srv.URL, APIKey: "k"}))
}

// A provider that stops sending ends the turn with the usual error frame.
func TestTopicAgentStalledModelEndsTurn(t *testing.T) {
	const delta = `data: {"choices":[{"index":0,"delta":{"content":"Ich "}}]}` + "\n\n"
	for name, tc := range map[string]struct {
		sent               string
		first, idle, total time.Duration
	}{
		"silent from the start": {"", 100 * time.Millisecond, time.Hour, time.Hour},
		"stops in the answer":   {delta, time.Hour, 100 * time.Millisecond, time.Hour},
		"over the total limit":  {delta, time.Hour, time.Hour, 100 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			files, chunks := smallTopic()
			tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, seeCitation: true})
			m := stallingModel(t, tc.sent)
			tw.h.topicAgent.modelFor = func(context.Context, string, string) (*adkbridge.Model, error) { return m, nil }
			tw.h.topicAgent.firstByteLimit, tw.h.topicAgent.idleLimit, tw.h.topicAgent.totalLimit = tc.first, tc.idle, tc.total
			done := make(chan string, 1)
			go func() { done <- tw.send(t, sendMessageRequest{Message: "Bitte prüfen"}) }()
			select {
			case out := <-done:
				if !strings.Contains(out, `"error":"failed to run AI stream"`) || !strings.HasSuffix(out, "data: [DONE]\n\n") {
					t.Errorf("turn not ended with the error frame:\n%s", out)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the turn still waits for the provider")
			}
		})
	}
}

// manyCalls is one response with n calls of kb_search; round makes their ids
// unique.
func manyCalls(round string, n int) []ai.StreamChunk {
	var deltas []ai.ToolCallDelta
	for i := range n {
		deltas = append(deltas, ai.ToolCallDelta{Index: i, ID: fmt.Sprintf("%s-%d", round, i), Name: "kb_search", Arguments: `{"query":"x"}`})
	}
	return []ai.StreamChunk{{ToolCallDeltas: deltas}, {FinishReason: "tool_calls", Done: true}}
}

// The calls of a turn are limited, however many one response asks for; a
// refused one answers the model (run with -race).
func TestTopicAgentLimitsToolCalls(t *testing.T) {
	const limit = 24
	for name, turns := range map[string][][]ai.StreamChunk{
		"one response":   {manyCalls("a", limit+6), agentTextTurn("Fertig.")},
		"several rounds": {manyCalls("a", 10), manyCalls("b", 10), manyCalls("c", 10), agentTextTurn("Fertig.")},
	} {
		t.Run(name, func(t *testing.T) {
			fc := &agentFakeClient{turns: turns}
			var rec topicRecorder
			res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), topicAgentTestParams(false), rec.onContent, rec.onStep)
			if err != nil {
				t.Fatal(err)
			}
			if res.ToolCalls != limit || res.ToolCounts["kb_search"] != limit || rec.calls() != limit {
				t.Errorf("calls = %d, run %d, shown %d, want %d", res.ToolCalls, res.ToolCounts["kb_search"], rec.calls(), limit)
			}
			reqs := fc.requests()
			last := reqs[len(reqs)-1]
			refused := 0
			for _, m := range last.Messages {
				if m.Role == "tool" && strings.Contains(m.Content, "budget spent") {
					refused++
				}
			}
			if refused != 6 {
				t.Errorf("the model was told of %d refused calls, want 6", refused)
			}
			if len(last.Tools) != 0 {
				t.Errorf("tools still offered: %v", toolNames(last))
			}
		})
	}
}

// The step limit and the last round are unchanged: a round may hold several
// calls.
func TestTopicAgentParallelCallsInLastRound(t *testing.T) {
	var turns [][]ai.StreamChunk
	for i := range topicAgentMaxSteps - 1 {
		turns = append(turns, manyCalls(fmt.Sprint("round", i), 1))
	}
	fc := &agentFakeClient{turns: append(turns, manyCalls("last", 2), agentTextTurn("Fertig."))}
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), topicAgentTestParams(false), rec.onContent, rec.onStep)
	if err != nil || res.ToolCalls != topicAgentMaxSteps+1 || !slices.Equal(rec.content, []string{"Fertig."}) {
		t.Errorf("err %v, %d calls, content %q", err, res.ToolCalls, rec.content)
	}
}

// When the agent cannot start, a reformat question is answered as with the
// mode off: from the previous answer, without a search.
func TestTopicAgentFallbackKeepsTransformRoute(t *testing.T) {
	for i := range 4 {
		on, early := i&1 == 1, i&2 == 2
		tw, _ := documentWiring(t, topicWiringOpts{agentOn: on, modelErr: errors.New("no model"),
			settings: map[string]*string{"chat_sse_early_open_enabled": strPtr(strconv.FormatBool(early))}}, &conversationFiles{msgID: "q1"})
		out := runKBChat(t, tw, "Kannst du das als Tabelle erstellen?", nil, nil)
		if n := tw.searches.Load(); n != 0 || !strings.Contains(out, "Standard answer") || strings.Count(out, "data: [DONE]") != 1 || storedQuestions(tw) != 1 {
			t.Errorf("agent on %v, early open %v: %d searches, %d questions stored:\n%s", on, early, n, storedQuestions(tw), out)
		}
	}
}
