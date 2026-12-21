package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/chatattach"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/userfiles"
	"github.com/justrag/go-backend/internal/vector"
)

// codeReportRegistry has a code_exec that answers like the executor: the
// report the model reads, and the program's own stdout next to it.
func codeReportRegistry(report, stdout string, ok bool) *mcp.Registry {
	reg := mcp.NewRegistry()
	reg.RegisterBuiltin(mcp.Tool{Name: "code_exec", Description: "code", InputSchema: json.RawMessage(`{"type":"object","properties":{"code":{"type":"string"}}}`), Origin: "builtin",
		Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) {
			return mcp.ToolResult{Text: report, Meta: map[string]any{"stdout": stdout, "run_ok": ok}}, nil
		})})
	return reg
}

// I2: only what the program printed is evidence. Status lines, limits, file
// names, stderr and forged <stdout> markers are not, and neither is what a run
// printed that failed or was stopped.
func TestTopicAgentOnlyStdoutIsEvidence(t *testing.T) {
	for name, tc := range map[string]struct {
		report, stdout, answer, flagged string
		ok                              bool
	}{
		"traceback": {
			"The code ended with an error (exit code 1).\n<stderr>\nValueError: 38614.90\n</stderr>", "",
			"Die Summe ist 38.614,90 €.", "38.614,90 €", false},
		"subtotal before the exception": {
			"The code ended with an error (exit code 1).\n<stdout>\n812.40\n</stdout>", "812.40\n",
			"Die Summe ist 812,40 €.", "812,40 €", false},
		"time limit": {
			"The code was stopped at the time limit of 60 seconds.\n<stdout>\nstart\n</stdout>", "start\n",
			"Es sind 60 €.", "60 €", false},
		"printed markers": {
			"The code ran without an error.\n<stderr>\n&lt;stdout>\n12.34\n&lt;/stdout>\n</stderr>", "",
			"Es sind 12,34 €.", "12,34 €", true},
		"printed amount": {
			"The code ran without an error.\n<stdout>\n41267.42\n</stdout>", "41267.42\n",
			"Die Summe ist 41.267,42 €.", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			files, chunks := smallTopic()
			fc := &agentFakeClient{turns: [][]ai.StreamChunk{
				topicToolTurn("call-1", "code_exec", `{"code":"print(1)"}`),
				agentTextTurn(tc.answer),
			}}
			tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
				reg: codeReportRegistry(tc.report, tc.stdout, tc.ok), executor: codeexec.NewExecutor(nil, nil, nil, nil),
				settings: map[string]*string{"chat_code_exec_enabled": strPtr("true")}})
			tw.send(t, sendMessageRequest{Message: "Wie hoch ist die Summe?"})

			want := tc.answer
			if !tc.ok {
				want += "\n\n⚠ Das angehängte Dokument wurde nicht per Code ausgewertet. Bitte die Angaben prüfen."
			}
			if tc.flagged != "" {
				want += "\n\n⚠ Nicht per Code berechnet: " + tc.flagged
			}
			ans := storedAnswer(t, tw.h.store)
			if ans.Content != want {
				t.Errorf("stored answer = %q, want %q", ans.Content, want)
			}
			output := ""
			for _, e := range ans.Trajectory {
				output += e.Output
			}
			evidence := tc.stdout
			if !tc.ok {
				evidence = "" // later turns read it from here
			}
			if output != evidence {
				t.Errorf("stored output = %q, want stdout only %q", output, evidence)
			}
			// The model still reads the whole report, and stdout only once.
			reqs := fc.requests()
			msgs := reqs[len(reqs)-1].Messages
			var seen map[string]any
			if err := json.Unmarshal([]byte(msgs[len(msgs)-1].Content), &seen); err != nil {
				t.Fatal(err)
			}
			if len(seen) != 1 || seen["result"] != tc.report {
				t.Errorf("model read %v", seen)
			}
		})
	}
}

// I3a: a large attachment leaves room for one of two rule files. Then none
// is inlined: the agent must not take half the rules for all of them.
func TestTopicAgentNeverInlinesTrimmedRules(t *testing.T) {
	ruleA, ruleB := strings.Repeat("Alpha Regel eins. ", 60), strings.Repeat("Beta Regel zwei. ", 60)
	files := []TopicFile{{ID: "f1", Name: "a.pdf"}, {ID: "f2", Name: "b.pdf"}}
	chunks := map[string][]vector.FileChunkRow{"f1": {{Content: ruleA}}, "f2": {{Content: ruleB}}}
	counts := map[int]bool{}
	// From a window too small for any rule to one that holds everything.
	for window := attachmentOutputReserveTokens + 1000; window <= attachmentOutputReserveTokens+6000; window += 100 {
		fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Ok.")}}
		tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
		td := testTurnDocs(1000, window, doc("A1", "auszug.pdf", "Buchung Miete 700,00", 900))
		out := tw.sendWithDocs(t, td, "Bitte prüfen")

		names := sourceNames(firstSourcesFrame(t, out))
		rules := 0
		for _, n := range names {
			if n == "a.pdf" || n == "b.pdf" {
				rules++
			}
		}
		counts[rules] = true
		first := requestJSON(firstAgentRequest(t, fc))
		if rules == 1 || strings.Contains(first, "Alpha Regel") != (rules == 2) || strings.Contains(first, "Beta Regel") != (rules == 2) {
			t.Fatalf("window %d: %d of 2 rule files inlined (sources %v)", window, rules, names)
		}
		if strings.Contains(out, "attachments_kb_trimmed") {
			t.Fatalf("window %d: the rules were trimmed", window)
		}
	}
	if !counts[0] || !counts[2] {
		t.Fatalf("the windows must cover both outcomes, got %v", counts)
	}
}

// I3b: after an embedder switch a ready file can have its rows in another
// chunk table. The rest of the rules is not the rules.
func TestTopicRulesFileWithoutRowsNeverInlines(t *testing.T) {
	chunks := &fakeTopicChunks{byFile: map[string][]vector.FileChunkRow{"f1": {{Content: "Regel A"}}}}
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "a"}, {ID: "f2", Name: "b"}}, chunks)
	if cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 1000, nil); ok || cc != nil {
		t.Fatalf("inlined without the file that has no rows: %+v", cc)
	}
}

// M1: a tool call's search text can name a source, also when the call failed.
func TestRedactTrajectoryClearsToolQueries(t *testing.T) {
	for _, d := range []string{"agent_tool_call", "agent_tool_call_result", "agent_tool_call_failed"} {
		got := redactTrajectory(TrajectoryEvent{Stage: "decision", Decision: d, Query: "geheim.pdf", Args: "a", Output: "o"}, nil)
		if got.Query != "" || got.Args != "" || got.Output != "" {
			t.Errorf("%s: redacted = %+v", d, got)
		}
	}
	if got := redactTrajectory(TrajectoryEvent{Stage: "search", Query: "frage"}, nil); got.Query != "frage" {
		t.Error("a search step keeps its query")
	}
}

// I1: the files the code wrote are linked to the stored answer, each id once,
// and their names are a step the web app can show.
func TestTopicAgentLinksCodeFilesToAnswer(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Fertig.")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, agent: fc, seeCitation: true})
	turn := codeexec.NewTurn("user1", nil)
	turn.Restore([]userfiles.UserFile{{ID: "o1", Name: "summen.xlsx"}, {ID: "o2", Name: "plot.png"}, {ID: "o1", Name: "kopie.xlsx"}})
	p := topicAgentTestParams(false)
	p.CodeTurn = turn

	w := httptest.NewRecorder()
	ctx := tw.h.withTurnRecorders(context.Background())
	if err := tw.h.executeStreamingAnswer(ctx, &chatStream{w: w}, chatResponseParams{
		span: trace.SpanFromContext(ctx), chatID: "chat1", kbID: "kb1", lang: "de", userMessage: "Bitte prüfen", userMsgID: "q1",
		chatCtx: &ChatContext{}, chatStartTime: time.Now(), agentMode: "topic_agent", topicAgent: &p,
	}); err != nil {
		t.Fatal(err)
	}
	ans := storedAnswer(t, tw.h.store)
	if !slices.Equal(ans.AttachmentIDs, []string{"o1", "o2"}) {
		t.Errorf("linked files = %v, want o1 and o2 once", ans.AttachmentIDs)
	}
	// The files step comes before the closing agent_worked step.
	if n := len(ans.Trajectory); n < 2 || ans.Trajectory[n-1].Stage != AgentWorkedStage {
		t.Fatalf("steps = %+v", ans.Trajectory)
	}
	last := ans.Trajectory[len(ans.Trajectory)-2]
	if last.Stage != "decision" || last.Decision != "agent_tool_call" || last.Args != "summen.xlsx, plot.png, kopie.xlsx" || last.Output != "" {
		t.Errorf("files step = %+v", last)
	}
}

// recordingTx records the statements of a settlement.
type recordingTx struct {
	pgx.Tx
	sql  []string
	args [][]any
}

func (r *recordingTx) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return &insertedMessage{}, nil
}

// insertedMessage is the one row AddMessageTx reads back, with the id "m1".
type insertedMessage struct {
	pgx.Rows
	read bool
}

func (r *insertedMessage) Next() bool                    { first := !r.read; r.read = true; return first }
func (r *insertedMessage) Close()                        {}
func (r *insertedMessage) Err() error                    { return nil }
func (r *insertedMessage) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }
func (r *insertedMessage) FieldDescriptions() (out []pgconn.FieldDescription) {
	row := reflect.TypeFor[messageDBRow]()
	for i := range row.NumField() {
		out = append(out, pgconn.FieldDescription{Name: row.Field(i).Tag.Get("db")})
	}
	return out
}
func (r *insertedMessage) Scan(dest ...any) error {
	*dest[0].(*string) = "m1"
	return nil
}

func (r *recordingTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	r.sql, r.args = append(r.sql, sql), append(r.args, args)
	return pgconn.CommandTag{}, nil
}

// I1: the async path links them too, to the placeholder it fills.
func TestSettleTurnAnswerLinksFiles(t *testing.T) {
	links := func(ids []string) (n int, args []any) {
		tx := &recordingTx{}
		if err := (&PGStore{}).SettleTurnAnswer(context.Background(), tx, "answer1", AddMessageParams{ChatID: "chat1", AttachmentIDs: ids}, nil, nil); err != nil {
			t.Fatal(err)
		}
		for i, sql := range tx.sql {
			if strings.Contains(sql, "INSERT INTO message_attachments") {
				n, args = n+1, tx.args[i]
			}
		}
		return n, args
	}
	n, args := links([]string{"o1", "o2"})
	if n != 1 || args[0] != "answer1" || !slices.Equal(args[1].([]string), []string{"o1", "o2"}) {
		t.Errorf("%d link statements, args %v", n, args)
	}
	if n, _ := links(nil); n != 0 {
		t.Error("an answer without files writes links")
	}
}

// toolRegistry has one tool that always answers res.
func toolRegistry(name string, res mcp.ToolResult, err error) *mcp.Registry {
	reg := mcp.NewRegistry()
	reg.RegisterBuiltin(mcp.Tool{Name: name, Description: name, InputSchema: json.RawMessage(`{"type":"object"}`), Origin: "builtin",
		Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) { return res, err })})
	return reg
}

// lastToolMessage is what the model read of the last tool call.
func lastToolMessage(t *testing.T, fc *agentFakeClient) (raw string, fields map[string]any) {
	t.Helper()
	reqs := fc.requests()
	msgs := reqs[len(reqs)-1].Messages
	raw = msgs[len(msgs)-1].Content
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatalf("tool message %.200q: %v", raw, err)
	}
	return raw, fields
}

// I5: no tool puts more than 16 KiB into the model's context, and only chunks
// the model gets become numbered sources.
func TestTopicAgentCapsToolResults(t *testing.T) {
	run := func(t *testing.T, name string, res mcp.ToolResult) (string, map[string]any, topicAgentResult, [][]ChatSource) {
		t.Helper()
		fc := &agentFakeClient{turns: [][]ai.StreamChunk{topicToolTurn("call-1", name, `{"query":"x","code":"print(1)"}`), agentTextTurn("Ok.")}}
		p := topicAgentTestParams(true)
		p.SourceBase = 2
		var lists [][]ChatSource
		p.OnSources = func(s []ChatSource) { lists = append(lists, s) }
		var rec topicRecorder
		out, err := topicAgentHandler(fc, toolRegistry(name, res, nil)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
		if err != nil {
			t.Fatal(err)
		}
		raw, fields := lastToolMessage(t, fc)
		if len(raw) > topicAgentResultCap {
			t.Errorf("the model reads %d bytes, want at most %d", len(raw), topicAgentResultCap)
		}
		return raw, fields, out, lists
	}

	t.Run("text", func(t *testing.T) {
		_, f, _, _ := run(t, "document_outline", mcp.ToolResult{Text: strings.Repeat("Kapitel <ä>\n", 5000)})
		if f["cut"] == nil || !strings.HasPrefix(f["result"].(string), "Kapitel <ä>\nKapitel") {
			t.Errorf("fields = %.200v", f)
		}
	})
	t.Run("structured", func(t *testing.T) {
		_, f, _, _ := run(t, "calculator", mcp.ToolResult{Text: "kurz", Structured: json.RawMessage(`["` + strings.Repeat("y", 40_000) + `"]`)})
		if f["cut"] == nil || f["result"] != "kurz" {
			t.Errorf("fields = %.200v", f)
		}
	})
	t.Run("chunks", func(t *testing.T) {
		var chunks []mcp.ResultChunk
		for i := range 20 {
			chunks = append(chunks, mcp.ResultChunk{ID: fmt.Sprint("k", i), FileID: "f", FileName: "a.pdf", Content: strings.Repeat("z", 3000)})
		}
		_, f, out, lists := run(t, "kb_search", mcp.ToolResult{Chunks: chunks})
		shown := f["chunks"].([]any)
		if len(shown) != 5 || f["cut"] == nil {
			t.Fatalf("%d chunks shown, cut = %v", len(shown), f["cut"])
		}
		if len(out.Sources) != len(shown) || len(lists) != 1 || len(lists[0]) != len(shown) {
			t.Fatalf("%d sources, %v lists for %d shown chunks", len(out.Sources), len(lists), len(shown))
		}
		for i, c := range shown {
			if c.(map[string]any)["source"] != float64(3+i) || out.Sources[i].Index != 3+i || out.Sources[i].ChunkID != chunks[i].ID {
				t.Errorf("chunk %d: shown %v, source %d", i, c.(map[string]any)["source"], out.Sources[i].Index)
			}
		}
	})
	t.Run("one huge chunk", func(t *testing.T) {
		_, f, out, _ := run(t, "kb_search", mcp.ToolResult{Chunks: []mcp.ResultChunk{{ID: "k", FileName: "a.pdf", Content: strings.Repeat("\n", 20_000)}}})
		if len(f["chunks"].([]any)) != 1 || f["cut"] == nil || len(out.Sources) != 1 {
			t.Errorf("fields = %.200v, %d sources", f, len(out.Sources))
		}
	})
	t.Run("small", func(t *testing.T) {
		raw, _, _, _ := run(t, "calculator", mcp.ToolResult{Text: "2"})
		if raw != `{"result":"2"}` {
			t.Errorf("a small result changed: %s", raw)
		}
	})
	t.Run("stdout stays whole for the check", func(t *testing.T) {
		stdout := strings.Repeat("zeile\n", 9000) + "Summe 12.50\n"
		_, _, out, _ := run(t, "code_exec", mcp.ToolResult{Text: stdout, Meta: map[string]any{mcp.MetaStdout: stdout, mcp.MetaRunOK: true}})
		if !slices.Equal(out.CodeOutputs, []string{stdout}) {
			t.Error("the number check lost stdout")
		}
	})
}

// I4: a failed call reports as the web app expects it, and a reader without
// citations sees neither code nor output nor search text on the wire.
func TestTopicAgentStepsFailedAndRedacted(t *testing.T) {
	files, chunks := smallTopic()
	send := func(reg *mcp.Registry, tool, args string, see bool) string {
		fc := &agentFakeClient{turns: [][]ai.StreamChunk{topicToolTurn("call-1", tool, args), agentTextTurn("Ok.")}}
		tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: see, reg: reg,
			executor: codeexec.NewExecutor(nil, nil, nil, nil), settings: map[string]*string{"chat_code_exec_enabled": strPtr("true")}})
		return tw.send(t, sendMessageRequest{Message: "Bitte prüfen"})
	}
	code := codeReportRegistry("report GEHEIM-REPORT", "GEHEIM-OUT", true)
	out := send(code, "code_exec", `{"code":"GEHEIM-CODE"}`, true)
	if !strings.Contains(out, `"decision":"agent_tool_call","reason":"code_exec","args":"GEHEIM-CODE"`) ||
		!strings.Contains(out, `"decision":"agent_tool_call_result","reason":"code_exec","output":"GEHEIM-OUT"`) ||
		strings.Contains(out, "GEHEIM-REPORT") {
		t.Errorf("steps:\n%s", out)
	}
	if out = send(code, "code_exec", `{"code":"GEHEIM-CODE"}`, false); strings.Contains(out, "GEHEIM") || !strings.Contains(out, topicAgentCallFrame) {
		t.Errorf("restricted reader:\n%s", out)
	}
	broken := toolRegistry("kb_search", mcp.ToolResult{}, errors.New("db down"))
	if out = send(broken, "kb_search", `{"query":"GEHEIM"}`, true); !strings.Contains(out, `"decision":"agent_tool_call_failed","reason":"kb_search"`) {
		t.Errorf("failed call:\n%s", out)
	}
	if out = send(broken, "kb_search", `{"query":"GEHEIM"}`, false); strings.Contains(out, "GEHEIM") {
		t.Errorf("restricted reader, failed call:\n%s", out)
	}
}

// M3: a question about a compared document needs that document, which only
// the standard path puts into the prompt.
func TestTopicAgentBypassedForComparisonFollowUp(t *testing.T) {
	files, chunks := smallTopic()
	store := chatattach.NewInMemoryStore(time.Hour)
	id, err := store.Put(context.Background(), chatattach.Attachment{UserID: "user1", KbID: "kb1", Sections: []string{"Section A"}})
	if err != nil {
		t.Fatal(err)
	}
	fc := &agentFakeClient{}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		attachments: store, settings: map[string]*string{"chat_compare_enabled": strPtr("true")}})
	out := tw.send(t, sendMessageRequest{Message: "Was steht in Abschnitt A?", AttachmentID: id})
	if len(fc.requests()) != 0 || !strings.Contains(out, "Standard answer") {
		t.Fatalf("agent ran on a comparison follow-up:\n%s", out)
	}
}

// M4: tools of one response run concurrently; each source list must hold the
// one before it.
func TestTopicAgentSourceListsOnlyGrow(t *testing.T) {
	const calls = 50
	var got []int // unsynchronised on purpose: the run serialises onSources
	r := &topicAgentRun{onSources: func(s []ChatSource) {
		if len(s)%2 == 1 {
			time.Sleep(100 * time.Microsecond)
		}
		got = append(got, len(s))
	}}
	r.step = func(string, string, string, map[string]any) {}
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			r.emitStep("agent_tool_call", "kb_search", nil)
			r.modelResult(map[string]any{"chunks": []mcp.ResultChunk{{ID: fmt.Sprint(i), Content: "x"}}}, "")
			r.result()
		})
	}
	wg.Wait()
	if len(got) != calls || !slices.IsSorted(got) || got[calls-1] != calls {
		t.Fatalf("list sizes = %v", got)
	}
}

// A finished answer is saved without a file that is gone by then; a question
// is not: its insert keeps failing on one.
func TestMessageFileLinkStatements(t *testing.T) {
	statement := func(save func(tx pgx.Tx, p AddMessageParams) error) string {
		t.Helper()
		tx := &recordingTx{}
		if err := save(tx, AddMessageParams{ChatID: "chat1", AttachmentIDs: []string{"o1"}}); err != nil {
			t.Fatal(err)
		}
		for _, sql := range tx.sql {
			if strings.Contains(sql, "INSERT INTO message_attachments") {
				return sql
			}
		}
		t.Fatal("no link statement")
		return ""
	}
	add := func(role string) func(pgx.Tx, AddMessageParams) error {
		return func(tx pgx.Tx, p AddMessageParams) error {
			p.Role = role
			_, err := (&PGStore{}).AddMessageTx(context.Background(), tx, p)
			return err
		}
	}
	settle := func(tx pgx.Tx, p AddMessageParams) error {
		return (&PGStore{}).SettleTurnAnswer(context.Background(), tx, "m1", p, nil, nil)
	}
	for name, tc := range map[string]struct {
		save     func(pgx.Tx, AddMessageParams) error
		tolerant bool
	}{"answer": {add("ai"), true}, "settled answer": {settle, true}, "question": {add("user"), false}} {
		sql := statement(tc.save)
		if got := strings.Contains(sql, "JOIN user_files uf") && strings.Contains(sql, "FOR KEY SHARE OF uf"); got != tc.tolerant {
			t.Errorf("%s: skips missing files = %v, want %v:\n%s", name, got, tc.tolerant, sql)
		}
	}
}

// ADK never calls afterTool for a tool it does not know, so a step for it
// would stay open in the web app.
func TestTopicAgentNoStepForUnknownTool(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		topicToolTurn("call-1", "web_search", `{"query":"x"}`), topicToolTurn("call-2", "calculator", `{"expression":"1+1"}`), agentTextTurn("Ok."),
	}}
	var rec topicRecorder
	reg := toolRegistry("calculator", mcp.ToolResult{Text: "2"}, nil)
	if _, err := topicAgentHandler(fc, reg).runTopicAgent(context.Background(), topicAgentTestParams(false), rec.onContent, rec.onStep); err != nil {
		t.Fatal(err)
	}
	if len(rec.steps) != 2 || rec.steps[0].reason != "calculator" || rec.steps[1].reason != "calculator" {
		t.Errorf("steps = %+v, want only the call and result of calculator", rec.steps)
	}
}

// chunk_read returns the requested chunk between its neighbours. The cap drops
// neighbours before it, and cuts it only when it is too large alone.
func TestTopicAgentChunkReadKeepsRequestedChunk(t *testing.T) {
	id := func(i int) string { return fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", i) }
	for name, tc := range map[string]struct {
		runes int // of "<", six bytes each in JSON
		want  []int
		whole bool
	}{
		"neighbours dropped": {800, []int{2, 3, 4}, true},
		"alone":              {1500, []int{3}, true},
		"cut":                {4000, []int{3}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var chunks []mcp.ResultChunk
			for i := range 7 {
				chunks = append(chunks, mcp.ResultChunk{ID: id(i), FileName: "a.pdf", Content: strings.Repeat("<", tc.runes)})
			}
			// The tool takes the id in any spelling.
			args := fmt.Sprintf(`{"chunk_id":%q,"depth":3}`, strings.ToUpper(id(3)))
			fc := &agentFakeClient{turns: [][]ai.StreamChunk{topicToolTurn("call-1", "chunk_read", args), agentTextTurn("Ok.")}}
			var rec topicRecorder
			out, err := topicAgentHandler(fc, toolRegistry("chunk_read", mcp.ToolResult{Chunks: chunks}, nil)).
				runTopicAgent(context.Background(), topicAgentTestParams(false), rec.onContent, rec.onStep)
			if err != nil {
				t.Fatal(err)
			}
			raw, f := lastToolMessage(t, fc)
			var got []string
			for _, s := range out.Sources {
				got = append(got, s.ChunkID)
				if whole := len(s.Content) == tc.runes; whole != tc.whole || s.Content == "" {
					t.Errorf("chunk %s has %d characters", s.ChunkID, len(s.Content))
				}
			}
			var want []string
			for _, i := range tc.want {
				want = append(want, id(i))
			}
			if !slices.Equal(got, want) || len(f["chunks"].([]any)) != len(want) || f["cut"] == nil || len(raw) > topicAgentResultCap {
				t.Errorf("kept %v, want %v; %d bytes, cut %v", got, want, len(raw), f["cut"])
			}
		})
	}
}

// JSONB rejects U+0000, and with it the whole answer.
func TestStepsHaveNoNUL(t *testing.T) {
	var evt TrajectoryEvent
	step := answerToolSteps(func(pl map[string]any) { evt, _ = pl["agentTrajectory"].(TrajectoryEvent) })
	step("decision", "agent_tool_call", "code_exec", map[string]any{"args": "a\x00b", "query": "\x00q", "output": "1\x002\x00"})
	if evt.Args != "ab" || evt.Query != "q" || evt.Output != "12" {
		t.Errorf("event = %q %q %q", evt.Args, evt.Query, evt.Output)
	}
}

// docTurn is a sandbox turn with one mounted document.
func docTurn() *codeexec.Turn {
	turn := codeexec.NewTurn("u1", nil)
	turn.AddDerived(codeexec.DerivedFile{Name: "A1_Auszug.pdf.md", Data: []byte("x")})
	return turn
}

// strictCodeRegistry is topicAgentRegistry with a code_exec that refuses an
// empty program, as the real one does.
func strictCodeRegistry(t *testing.T) *mcp.Registry {
	t.Helper()
	reg := topicAgentRegistry(t, "code_exec")
	reg.RegisterBuiltin(mcp.Tool{Name: "code_exec", Description: "code_exec", InputSchema: json.RawMessage(`{"type":"object"}`), Origin: "builtin",
		Handler: mcp.ToolHandlerFunc(func(_ context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
			var args struct{ Code string }
			if json.Unmarshal(raw, &args) != nil || args.Code == "" {
				return mcp.ToolResult{}, &mcp.VisibleError{Msg: "The code did not run: it is empty."}
			}
			return mcp.ToolResult{Text: "The code ran.", Meta: map[string]any{mcp.MetaStdout: "1\n", mcp.MetaRunOK: args.Code != "1/0"}}, nil
		})})
	return reg
}

// offers names the tools of every request, "!" marking those that must call one.
func offers(fc *agentFakeClient) (out []string) {
	for _, r := range fc.requests() {
		names := toolNames(r)
		slices.Sort(names)
		s := strings.Join(names, " ")
		if r.ToolChoice != nil {
			s = fmt.Sprint(r.ToolChoice, "! ", s)
		}
		out = append(out, s)
	}
	return out
}

// With a document the agent has only code_exec, and must call it, until code
// ran, for two calls at most: a model that had to call some tool computed
// "30-1" with the calculator and never opened the document.
func TestTopicAgentOpensDocumentFirst(t *testing.T) {
	const (
		only = "required! code_exec"
		full = "calculator chunk_read code_exec document_outline kb_search"
		none = "" // the final retry has no tools
	)
	code := topicToolTurn("c", "code_exec", `{"code":"print(1)"}`)
	empty := topicToolTurn("c", "code_exec", `{"code":""}`)
	invalid := topicToolTurn("c", "code_exec", `{"code":`)
	calc := topicToolTurn("c", "calculator", `{"query":"30-1"}`)
	unknown := topicToolTurn("c", "open_file", `{}`)
	crash := topicToolTurn("c", "code_exec", `{"code":"1/0"}`)
	for name, tc := range map[string]struct {
		turn  *codeexec.Turn
		turns [][]ai.StreamChunk
		want  []string
	}{
		"code ran":          {docTurn(), [][]ai.StreamChunk{code, calc, emptyTurn()}, []string{only, full, full, none}},
		"calculator named":  {docTurn(), [][]ai.StreamChunk{calc, calc, calc, emptyTurn()}, []string{only, only, full, full, none}},
		"then code":         {docTurn(), [][]ai.StreamChunk{calc, code, emptyTurn()}, []string{only, only, full, none}},
		"unknown tool":      {docTurn(), [][]ai.StreamChunk{unknown, code, emptyTurn()}, []string{only, only, full, none}},
		"empty code":        {docTurn(), [][]ai.StreamChunk{empty, empty, emptyTurn()}, []string{only, only, full, none}},
		"failed run":        {docTurn(), [][]ai.StreamChunk{crash, code, emptyTurn()}, []string{only, only, full, none}},
		"two failed runs":   {docTurn(), [][]ai.StreamChunk{crash, crash, emptyTurn()}, []string{only, only, full, none}},
		"invalid arguments": {docTurn(), [][]ai.StreamChunk{invalid, code, emptyTurn()}, []string{only, only, full, none}},
		"text only":         {docTurn(), [][]ai.StreamChunk{emptyTurn()}, []string{only, none}},
		"no document":       {codeexec.NewTurn("u1", nil), [][]ai.StreamChunk{calc, emptyTurn()}, []string{full, full, none}},
		"no sandbox this turn": {nil, [][]ai.StreamChunk{calc, emptyTurn()}, []string{
			"calculator chunk_read document_outline kb_search", "calculator chunk_read document_outline kb_search", none}},
	} {
		t.Run(name, func(t *testing.T) {
			fc := &agentFakeClient{turns: append(slices.Clone(tc.turns), agentTextTurn("Ok."))}
			p := topicAgentTestParams(false)
			p.CodeTurn = tc.turn
			var rec topicRecorder
			res, err := topicAgentHandler(fc, strictCodeRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
			if err != nil {
				t.Fatal(err)
			}
			if got := offers(fc); !slices.Equal(got, tc.want) {
				t.Errorf("offered per call:\n%q, want\n%q", got, tc.want)
			}
			// A call from the restricted request runs like any other.
			if name == "code ran" && (res.CodeRuns != 1 || res.ToolCounts["calculator"] != 1) {
				t.Errorf("result = %+v", res)
			}
		})
	}
}

// Turns share the handler and the registry; restricting one must not show in
// another (run with -race).
func TestTopicAgentParallelTurnsKeepTheirTools(t *testing.T) {
	h := topicAgentHandler(nil, strictCodeRegistry(t))
	clients := make([]*agentFakeClient, 8)
	var next atomic.Int32
	h.topicAgent.modelFor = func(context.Context, string, string) (*adkbridge.Model, error) {
		return adkbridge.NewModel(clients[next.Add(1)-1], "gemma"), nil
	}
	for i := range clients {
		clients[i] = &agentFakeClient{turns: [][]ai.StreamChunk{topicToolTurn("c", "code_exec", `{"code":"print(1)"}`), agentTextTurn("Ok.")}}
	}
	var wg sync.WaitGroup
	for range clients {
		wg.Go(func() {
			p := topicAgentTestParams(false)
			p.CodeTurn = docTurn()
			var rec topicRecorder
			if _, err := h.runTopicAgent(context.Background(), p, rec.onContent, rec.onStep); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, fc := range clients {
		if got := offers(fc); !slices.Equal(got, []string{"required! code_exec", "calculator chunk_read code_exec document_outline kb_search"}) {
			t.Errorf("offered per call = %q", got)
		}
	}
}

// The final retry repeats the last request; when that is the first one, it
// must not keep its tool choice.
func TestTopicAgentRetryOfFirstCallNeedsNoTool(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{emptyTurn(), agentTextTurn("Ok.")}}
	p := topicAgentTestParams(false)
	p.CodeTurn = docTurn()
	var rec topicRecorder
	if _, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep); err != nil {
		t.Fatal(err)
	}
	reqs := fc.requests()
	if len(reqs) != 2 || reqs[0].ToolChoice != "required" || reqs[1].ToolChoice != nil || len(reqs[1].Tools) != 0 {
		t.Errorf("%d requests, retry tool_choice %v with %d tools", len(reqs), reqs[len(reqs)-1].ToolChoice, len(reqs[len(reqs)-1].Tools))
	}
}

// An endpoint that does not know tool_choice "required" still answers.
func TestTopicAgentToolChoiceRejectedStillAnswers(t *testing.T) {
	var choices []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		choices = append(choices, body["tool_choice"])
		if n := strings.Count(string(raw), `"type":"function"`); n != 1 || !strings.Contains(string(raw), `"name":"code_exec"`) {
			t.Errorf("a request offers %d tools, want code_exec only: %s", n, raw)
		}
		if body["tool_choice"] != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"content":"Fertig."},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	h := topicAgentHandler(nil, topicAgentRegistry(t))
	h.topicAgent.modelFor = func(context.Context, string, string) (*adkbridge.Model, error) {
		cfg := &ai.ResolvedConfig{BaseURL: srv.URL, APIKey: "k"}
		return adkbridge.NewModel(nil, "m", adkbridge.WithAnswerThinking(cfg)), nil
	}
	p := topicAgentTestParams(false)
	p.CodeTurn = docTurn()
	var rec topicRecorder
	if _, err := h.runTopicAgent(context.Background(), p, rec.onContent, rec.onStep); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(choices, []any{"required", nil}) || strings.Join(rec.content, "") != "Fertig." {
		t.Errorf("tool_choice per request = %v, answer %q", choices, rec.content)
	}
}

// The restricted call works on copies: the config and tool list of ADK and of
// the final retry stay whole, and the retry has no tool config left.
func TestTopicAgentToolConfigIsNotShared(t *testing.T) {
	tl := &genai.Tool{FunctionDeclarations: []*genai.FunctionDeclaration{{Name: "calculator"}, {Name: "code_exec"}, {Name: "kb_search"}}}
	cfg := &genai.GenerateContentConfig{Tools: []*genai.Tool{tl}}
	req := &model.LLMRequest{Config: cfg, Tools: map[string]any{"calculator": 1, "code_exec": 1, "kb_search": 1}}
	r := &topicAgentRun{codeFirst: true}
	if _, err := r.beforeModel(nil, req); err != nil {
		t.Fatal(err)
	}
	if req.Config.ToolConfig == nil || len(req.Config.Tools) != 1 || len(req.Config.Tools[0].FunctionDeclarations) != 1 ||
		req.Config.Tools[0].FunctionDeclarations[0].Name != "code_exec" {
		t.Errorf("request config = %+v", req.Config)
	}
	var names []string
	for _, d := range tl.FunctionDeclarations {
		names = append(names, d.Name)
	}
	if cfg.ToolConfig != nil || len(cfg.Tools) != 1 || cfg.Tools[0] != tl || !slices.Equal(names, []string{"calculator", "code_exec", "kb_search"}) ||
		r.lastReq.Config != cfg || len(req.Tools) != 3 {
		t.Errorf("shared state changed: config %+v, declarations %v, %d tools", cfg, names, len(req.Tools))
	}
	if got := withoutTools(req.Config, "").ToolConfig; got != nil {
		t.Errorf("a call without tools keeps the tool config %v", got)
	}
}
