//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/research"
)

// hangingSearch is a topicSearch whose named query never ends on its first try.
type hangingSearch struct {
	topicSearch
	query   string
	hung    atomic.Bool
	started chan struct{}
}

func (s *hangingSearch) SearchWith(ctx context.Context, query string, o research.SearchOptions) ([]research.WebPage, error) {
	if query == s.query && !s.hung.Swap(true) {
		close(s.started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.topicSearch.SearchWith(ctx, query, o)
}

func childSearch(id, query string) ai.ToolCallDelta {
	raw, _ := json.Marshal(map[string]string{"query": query})
	return ai.ToolCallDelta{ID: id, Name: "web_search", Arguments: string(raw)}
}

func resumeCall(id, resume, prompt string) ai.ToolCallDelta {
	raw, _ := json.Marshal(map[string]string{"description": "Thema B", "prompt": prompt, "resume": resume})
	return ai.ToolCallDelta{ID: id, Name: agentToolName, Arguments: string(raw)}
}

// startAndCrash runs the question until search hangs and a2 has finished its
// other searches, and kills the turn as the sweep does for a server that is gone.
// The results of a1 and of the calls in saved are kept by then.
func startAndCrash(t *testing.T, f *asyncAgentFixture, search *hangingSearch, finished int, saved ...string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Recherchiere"))
	}()
	select {
	case <-search.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the third search never started")
	}
	saved = append(saved, "a1")
	require.Eventually(t, func() bool {
		return f.pool.QueryRow(t.Context(), `SELECT c.id::text FROM chats c WHERE c.user_id=$1 AND $4=(
			SELECT count(DISTINCT e.details->>'call_id') FROM harness_plugin_events e WHERE e.chat_id=c.id AND e.kind=$2 AND e.details->>'call_id'=ANY($3))`, f.userID, toolResultKind, saved, len(saved)).Scan(&f.chatID) == nil
	}, 10*time.Second, 20*time.Millisecond)
	// B's other searches are saved and shown as well.
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND details->>'call_id'='a2'
			AND (details ? 'result_of' OR details #>> '{step,decision}'='agent_tool_call_result')`, f.chatID) == 2*finished
	}, 10*time.Second, 20*time.Millisecond)
	failTurn(t, f)
	<-done
}

// Oracle (JustRAG#369): sub-agent A is done, B has finished two searches, one
// of them next to the one the server dies in. The retry gives A's report, B
// goes on with its two results and an open call marked as interrupted, and only
// the third search runs again. Every search, source and row is there once.
func TestRetryResumesAnInterruptedSubagent(t *testing.T) {
	for name, tc := range map[string]struct {
		again ai.ToolCallDelta
		task  string
	}{
		"by its id":        {resumeCall("a3", "a2", "Nenne auch das Datum."), "Nenne auch das Datum."},
		"by its id alone":  {resumeCall("a3", "a2", ""), ""},
		"by the same task": {agentCall("a3", "Thema B", "beta"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			search := &hangingSearch{query: "b3", started: make(chan struct{})}
			model := &subagentModel{}
			model.turns = [][]ai.StreamChunk{
				toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta")),
				toolCalls(tc.again),
				agentTextTurn("Both."),
			}
			var resumed atomic.Pointer[ai.ChatRequest]
			model.child = func(_ context.Context, prompt string, step int, req ai.ChatRequest) []ai.StreamChunk {
				if prompt == "alpha" {
					if step == 0 {
						return toolCalls(childSearch("s", "a"))
					}
					return agentTextTurn("report alpha")
				}
				switch step {
				case 0:
					return toolCalls(childSearch("s", "b1"))
				case 1:
					return toolCalls(childSearch("s", "b2"), childSearch("s2", "b3"))
				case 2:
					resumed.Store(&req)
					return toolCalls(childSearch("s", "b3"))
				}
				return agentTextTurn("report beta")
			}
			f := newSubagentFixture(t, model, search, map[string]ToolLevel{"web_search": ToolAllow})
			startAndCrash(t, f, search, 2)
			require.Equal(t, 2, f.count(t, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2 AND details->>'call_id'='a2' AND details ? 'result_of'`, f.chatID, subagentWorkKind))

			resp, wire := retryAnswer(t, f, chatMessages(t, f)[1].ID)
			require.Equal(t, http.StatusOK, resp.StatusCode, wire)
			require.Contains(t, wire, "Both.")
			_, results := toolResults(t, model.requests()[1])
			require.Equal(t, "report alpha", results["a1"]["result"])
			require.Contains(t, results["a2"]["error"], `resume "a2"`)
			_, results = toolResults(t, model.requests()[2])
			require.Equal(t, "report beta", results["a3"]["result"])

			req := resumed.Load()
			require.NotNil(t, req, "the sub-agent started over")
			var got []string
			for _, m := range req.Messages {
				if m.Role == "tool" {
					got = append(got, m.Content)
				}
			}
			require.Len(t, got, 3)
			require.Contains(t, got[0], "https://example.org/b1")
			require.Contains(t, got[1], "https://example.org/b2")
			require.Contains(t, got[2], interruptedCallText)
			texts := userTexts(*req)
			require.Equal(t, "beta", texts[0])
			require.Equal(t, strings.TrimSpace(subagentResumeText+"\n\n"+tc.task), texts[len(texts)-1])

			require.EqualValues(t, 4, search.calls.Load(), "a, b1, b2 and b3 once each")
			messages := chatMessages(t, f)
			require.Len(t, messages, 2)
			last := messages[1]
			require.Len(t, last.Sources, 4)
			nested, settled := byCall(last.Trajectory)
			require.Equal(t, map[string]string{"a1": "agent_tool_call_result", "a2": "agent_tool_call_failed", "a3": "agent_tool_call_result"}, settled)
			queries := func(call string) (out []string) {
				for _, s := range nested[call] {
					if s.Decision == "agent_tool_call" {
						out = append(out, s.Query)
					}
				}
				return out
			}
			require.Equal(t, []string{"b1", "b2", "b3"}, queries("a2"))
			require.Equal(t, []string{"b3"}, queries("a3"))
			outcomes := func(call string) (out []string) {
				for _, s := range nested[call] {
					if s.Decision != "agent_tool_call" {
						out = append(out, s.Decision)
					}
				}
				return out
			}
			require.Equal(t, []string{"agent_tool_call_result", "agent_tool_call_result"}, outcomes("a2"), "b1 and b2, not b3")
			require.Equal(t, []string{"agent_tool_call_result"}, outcomes("a3"))
			require.Zero(t, f.count(t, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND kind=ANY($2)`, f.chatID, []string{subagentWorkKind, toolResultKind}))
		})
	}
}

// Oracle: a sub-agent that is interrupted again while it goes on keeps the work
// of both runs, and a value that names no saved work starts nothing.
func TestRetryResumesASubagentTwice(t *testing.T) {
	search := &hangingSearch{query: "b2", started: make(chan struct{})}
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta")),
		toolCalls(resumeCall("a3", "a2", "Weiter.")),
		toolCalls(resumeCall("x", "a2", "Weiter.")),
		toolCalls(resumeCall("a4", "a3", "Weiter.")),
		agentTextTurn("Done."),
	}
	second := make(chan struct{})
	var hung atomic.Bool
	var last atomic.Pointer[ai.ChatRequest]
	model.child = func(ctx context.Context, prompt string, step int, req ai.ChatRequest) []ai.StreamChunk {
		if prompt == "alpha" {
			return agentTextTurn("report alpha")
		}
		switch step {
		case 0:
			return toolCalls(childSearch("s1", "b1"))
		case 1, 2:
			return toolCalls(childSearch("s2", "b2"))
		}
		if !hung.Swap(true) {
			close(second)
			<-ctx.Done()
			return []ai.StreamChunk{{Done: true, Err: ctx.Err()}}
		}
		last.Store(&req)
		return agentTextTurn("report beta")
	}
	f := newSubagentFixture(t, model, search, map[string]ToolLevel{"web_search": ToolAllow})
	startAndCrash(t, f, search, 1)

	done := make(chan struct{})
	failed := chatMessages(t, f)[1].ID
	go func() {
		defer close(done)
		retryAnswer(t, f, failed)
	}()
	select {
	case <-second:
	case <-time.After(10 * time.Second):
		t.Fatal("the resumed sub-agent never went on")
	}
	failTurn(t, f)
	<-done

	_, wire := retryAnswer(t, f, chatMessages(t, f)[1].ID)
	require.Contains(t, wire, "Done.")
	_, results := toolResults(t, model.requests()[4])
	require.Equal(t, noSavedWorkText, results["x"]["error"], "a3 took a2's work over")
	require.Equal(t, "report beta", results["a4"]["result"])
	require.NotNil(t, last.Load())
	var got []string
	for _, m := range last.Load().Messages {
		if m.Role == "tool" {
			got = append(got, m.Content)
		}
	}
	require.Len(t, got, 3)
	require.Contains(t, got[0], "https://example.org/b1")
	require.Contains(t, got[1], interruptedCallText)
	require.Contains(t, got[2], "https://example.org/b2")
	require.EqualValues(t, 2, search.calls.Load())
}

// Oracle: two interrupted sub-agents with the same task are taken over one by
// one, each with its own work. A run that was given up adds nothing any more,
// and a new question drops what is left.
func TestInterruptedWorkIsClaimedOnceAndDropped(t *testing.T) {
	search := &hangingSearch{query: "b3", started: make(chan struct{})}
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta")),
		agentTextTurn("Next."),
	}
	model.child = func(_ context.Context, prompt string, _ int, _ ai.ChatRequest) []ai.StreamChunk {
		if prompt == "alpha" {
			return agentTextTurn("report alpha")
		}
		return toolCalls(childSearch("s1", "b1"), childSearch("s2", "b3"))
	}
	f := newSubagentFixture(t, model, search, map[string]ToolLevel{"web_search": ToolAllow})
	startAndCrash(t, f, search, 1)
	ctx := t.Context()
	var turnID string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT id::text FROM chat_turns WHERE chat_id=$1`, f.chatID).Scan(&turnID))
	saved := func() int {
		return f.count(t, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2`, f.chatID, subagentWorkKind)
	}
	progress := &turnProgress{store: &PGStore{pool: f.pool}, turnID: turnID, book: &AgentRetriever{}, resumable: true}
	before := saved()
	late := &subagentWork{progress: progress, callID: "a2", actor: "atlas/" + generalPurposeType}
	late.finished(ctx, "late")
	require.Equal(t, before, saved(), "the turn had failed")

	// A twin of a2's work, as if it had two calls with one task.
	_, err := f.pool.Exec(ctx, `INSERT INTO harness_plugin_events(chat_id,actor,kind,details) SELECT chat_id,actor,kind,jsonb_set(details,'{call_id}','"twin"')
		FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2 AND details->>'call_id'='a2'`, f.chatID, subagentWorkKind)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `UPDATE harness_plugin_events SET details=details||'{"interrupted":true}' WHERE chat_id=$1 AND kind=$2`, f.chatID, subagentWorkKind)
	require.NoError(t, err)
	w, err := newSubagentWork(ctx, progress, "n0", late.actor, "", "beta", "")
	require.NoError(t, err)
	require.False(t, w.resumed(), "a turn that was given up claims nothing")
	_, err = f.pool.Exec(ctx, `UPDATE chat_turns SET status='running', reason=NULL, finished_at=NULL, completion_revision=0 WHERE id=$1`, turnID)
	require.NoError(t, err)
	other, err := newSubagentWork(ctx, progress, "n0", late.actor, "another revision", "beta", "")
	require.NoError(t, err)
	require.False(t, other.resumed())
	got := make(chan bool, 2)
	for _, id := range []string{"n1", "n2"} {
		go func() {
			w, err := newSubagentWork(ctx, progress, id, late.actor, "", "beta", "")
			got <- err == nil && w.resumed()
		}()
	}
	require.True(t, <-got)
	require.True(t, <-got)
	_, err = f.pool.Exec(ctx, `UPDATE chat_turns SET status='failed', reason='interrupted', finished_at=now(), completion_revision=7 WHERE id=$1`, turnID)
	require.NoError(t, err)

	require.NotZero(t, saved())
	_, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Etwas anderes"))
	require.Contains(t, wire, "Next.")
	require.Zero(t, saved())
}

// savedWorkFixture is a running turn of a fresh chat with nothing saved.
func savedWorkFixture(t *testing.T, model *subagentModel) (*asyncAgentFixture, *turnProgress) {
	t.Helper()
	search := &hangingSearch{query: "b2", started: make(chan struct{})}
	if model.child == nil {
		model.child = func(_ context.Context, prompt string, _ int, _ ai.ChatRequest) []ai.StreamChunk {
			if prompt == "alpha" {
				return agentTextTurn("report alpha")
			}
			return toolCalls(childSearch("s1", "b1"), childSearch("s2", "b2"))
		}
	}
	f := newSubagentFixture(t, model, search, map[string]ToolLevel{"web_search": ToolAllow})
	startAndCrash(t, f, search, 1)
	var turnID string
	require.NoError(t, f.pool.QueryRow(t.Context(), `UPDATE chat_turns SET status='running', reason=NULL, finished_at=NULL, completion_revision=0 WHERE chat_id=$1 RETURNING id::text`, f.chatID).Scan(&turnID))
	_, err := f.pool.Exec(t.Context(), `DELETE FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2`, f.chatID, subagentWorkKind)
	require.NoError(t, err)
	return f, &turnProgress{store: &PGStore{pool: f.pool}, turnID: turnID, book: &AgentRetriever{}, resumable: true}
}

func firstSubagentBatch() []ai.StreamChunk {
	return toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta"))
}

// Oracle: a claim restores the claimed task's work only, also when another
// actor's saved work has the new call's id.
func TestClaimRestoresOnlyTheClaimedWork(t *testing.T) {
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{firstSubagentBatch()}
	f, progress := savedWorkFixture(t, model)
	ctx := t.Context()
	save := func(id, actor, text string) {
		w := &subagentWork{progress: progress, callID: id, actor: actor}
		w.task(ctx, text, genai.NewContentFromText(text, genai.RoleUser))
		w.finished(ctx, "report "+text)
	}
	save("same", "plugin/other", "secret")
	save("old", "atlas/x", "mine")
	_, err := f.pool.Exec(ctx, `UPDATE harness_plugin_events SET details=details||'{"interrupted":true}' WHERE chat_id=$1 AND kind=$2`, f.chatID, subagentWorkKind)
	require.NoError(t, err)
	w, err := newSubagentWork(ctx, progress, "same", "atlas/x", "", "", "old")
	require.NoError(t, err)
	require.Equal(t, []string{"mine"}, w.tasks)
	require.Len(t, w.contents, 2)
	require.Equal(t, "report mine", w.report())

	// A sub-agent that cannot start gives it back under the id the model knows.
	w.release(ctx)
	_, err = newSubagentWork(ctx, progress, "third", "atlas/x", "", "", "same")
	require.ErrorIs(t, err, errNoSavedWork)
	again, err := newSubagentWork(ctx, progress, "third", "atlas/x", "", "", "old")
	require.NoError(t, err)
	require.Equal(t, "report mine", again.report())
}

// Oracle: a result that could not be saved is saved when it is reported again,
// and then once.
func TestUnsavedResultIsSavedAgain(t *testing.T) {
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{firstSubagentBatch()}
	f, progress := savedWorkFixture(t, model)
	ctx := t.Context()
	w := &subagentWork{progress: progress, callID: "c", actor: "atlas/x"}
	w.message(ctx, &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "e1", Name: "Edit"}}}})
	saved := func() int {
		return f.count(t, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2 AND details ? 'result_of'`, f.chatID, subagentWorkKind)
	}
	turnID := progress.turnID
	progress.turnID = "no uuid" // every write fails
	w.result(ctx, "e1", map[string]any{"result": "ok"})
	require.Zero(t, saved())
	progress.turnID = turnID
	for range 2 {
		w.result(ctx, "e1", map[string]any{"result": "ok"})
		require.Equal(t, 1, saved())
	}
}

// Oracle: a complete report whose result was lost is given again, unless the
// main agent has more instructions: those are worked on.
func TestResumeOfACompleteReport(t *testing.T) {
	for name, tc := range map[string]struct{ prompt, want string }{
		"alone":                  {"", "report beta"},
		"with the same task":     {"beta", "report beta"},
		"with more instructions": {"Nenne auch das Datum.", "report with date"},
	} {
		t.Run(name, func(t *testing.T) {
			search := &hangingSearch{query: "b2", started: make(chan struct{})}
			model := &subagentModel{}
			model.turns = [][]ai.StreamChunk{firstSubagentBatch(), toolCalls(resumeCall("a3", "a2", tc.prompt)), agentTextTurn("Done.")}
			var asked atomic.Pointer[ai.ChatRequest]
			model.child = func(_ context.Context, prompt string, step int, req ai.ChatRequest) []ai.StreamChunk {
				if prompt == "alpha" {
					return agentTextTurn("report alpha")
				}
				if step == 0 {
					return toolCalls(childSearch("s1", "b1"), childSearch("s2", "b2"))
				}
				asked.Store(&req)
				return agentTextTurn("report with date")
			}
			f := newSubagentFixture(t, model, search, map[string]ToolLevel{"web_search": ToolAllow})
			startAndCrash(t, f, search, 1)
			raw, err := json.Marshal(subagentWorkRow{CallID: "a2", Done: true, Content: genai.NewContentFromText("report beta", genai.RoleModel)})
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), `INSERT INTO harness_plugin_events(chat_id,actor,kind,details) VALUES($1,$2,$3,$4)`, f.chatID, "atlas/"+generalPurposeType, subagentWorkKind, string(raw))
			require.NoError(t, err)
			_, wire := retryAnswer(t, f, chatMessages(t, f)[1].ID)
			require.Contains(t, wire, "Done.")
			_, results := toolResults(t, model.requests()[2])
			require.Equal(t, tc.want, results["a3"]["result"])
			if tc.want == "report beta" {
				require.Nil(t, asked.Load())
				return
			}
			texts := userTexts(*asked.Load())
			require.Equal(t, subagentMoreText+"\n\n"+tc.prompt, texts[len(texts)-1])
			require.Contains(t, fmt.Sprint(asked.Load().Messages), "report beta")
		})
	}
}

// longHangingSearch is a hangingSearch with pages that fill a tool result.
type longHangingSearch struct{ *hangingSearch }

func (s longHangingSearch) SearchWith(ctx context.Context, query string, o research.SearchOptions) ([]research.WebPage, error) {
	pages, err := s.hangingSearch.SearchWith(ctx, query, o)
	for i := range 4 {
		if err == nil {
			pages = append(pages, research.WebPage{URL: fmt.Sprintf("https://example.org/%s/%d", query, i), Title: query,
				Content: truncateBytes(strings.Repeat("Filler text of the page.\n", 2000), o.MaxBytes), FetchedAt: time.Now()})
		}
	}
	return pages, err
}

// Oracle: parallel results share one budget (fitBatch), also when a crash left
// each of them saved on its own: the retry's first request and the resumed
// sub-agent's keep to it, and name the files with the full texts.
func TestRetryFitsRestoredResults(t *testing.T) {
	t.Run("once", func(t *testing.T) { testRetryFitsRestoredResults(t, false) })
	t.Run("after a retry that died at once", func(t *testing.T) { testRetryFitsRestoredResults(t, true) })
}

// takeOverAndCrash is a retry whose server dies between its admission and its
// first step: the failed run's events are its own, and it failed like that one.
func takeOverAndCrash(t *testing.T, f *asyncAgentFixture) {
	t.Helper()
	ctx := t.Context()
	var runID string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT r.id::text FROM agent_runs r JOIN chat_turns t ON t.id=r.chat_turn_id WHERE t.chat_id=$1`, f.chatID).Scan(&runID))
	tx, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // committed below
	events, err := runEvents(ctx, tx, f.userID, f.chatID, []string{runID})
	require.NoError(t, err)
	saved, pages, err := savedToolResults(ctx, tx, f.chatID)
	require.NoError(t, err)
	resumable, err := resumableSubagents(ctx, tx, f.chatID)
	require.NoError(t, err)
	closing, interrupted, _ := closeOpenCalls(events, saved, resumable)
	require.NoError(t, keepSubagentWork(ctx, tx, f.chatID, interrupted))
	require.NoError(t, appendClosing(ctx, tx, f.userID, f.chatID, runID, events, closing, pages))
	require.NoError(t, dropSavedWork(ctx, tx, f.chatID, toolResultKind))
	require.NoError(t, tx.Commit(ctx))
}

func testRetryFitsRestoredResults(t *testing.T, crashAgain bool) {
	search := &hangingSearch{query: "b3", started: make(chan struct{})}
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta"), childSearch("w1", "m1"), childSearch("w2", "m2")),
		toolCalls(resumeCall("a3", "a2", "")),
		agentTextTurn("Both."),
	}
	var resumed atomic.Pointer[ai.ChatRequest]
	model.child = func(_ context.Context, prompt string, step int, req ai.ChatRequest) []ai.StreamChunk {
		switch {
		case prompt == "alpha":
			return agentTextTurn("report alpha " + strings.Repeat("a long finding ", 1200))
		case step == 0:
			return toolCalls(childSearch("s1", "b1"), childSearch("s2", "b2"), childSearch("s3", "b3"))
		}
		resumed.CompareAndSwap(nil, &req)
		return agentTextTurn("report beta")
	}
	set := withResults(t, longHangingSearch{search}, nil)
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: model.stream}, func(d *AgentChatDeps) { set(d) })
	startAndCrash(t, f, search, 2, "w1", "w2")
	if crashAgain {
		takeOverAndCrash(t, f)
	}

	resp, wire := retryAnswer(t, f, chatMessages(t, f)[1].ID)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.NotNil(t, resumed.Load(), "the sub-agent started over")
	require.Zero(t, f.count(t, `SELECT count(*) FROM adk_events WHERE session_id=$1 AND body->'customMetadata' ? $2`, f.chatID, resultPagesKey))
	// Each page has its file, with the address a later answer cites.
	require.Zero(t, f.count(t, `SELECT count(*) FROM harness_saved_results WHERE chat_id=$1 AND tool='web_search' AND url=''`, f.chatID))
	for name, tc := range map[string]struct {
		req ai.ChatRequest
		cut int
	}{"main agent": {model.requests()[1], 3}, "sub-agent": {*resumed.Load(), 2}} {
		total, files, web := 0, 0, 0
		for _, m := range tc.req.Messages {
			if m.Role == "tool" {
				total += len(m.Content)
				files += strings.Count(m.Content, "parallel results were too long together. Full text: ")
				web += strings.Count(m.Content, "parallel results were too long together. Full text: [")
			}
		}
		require.LessOrEqual(t, total, minBatchBytes, name)
		require.Greater(t, total, minBatchBytes*3/4, name)
		require.Equal(t, tc.cut, files, name)
		require.Equal(t, 2, web, "%s: web results name their pages, by number", name)
	}
}
