package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/eval"
)

func sse(frames ...string) string {
	var sb strings.Builder
	for _, f := range frames {
		sb.WriteString("data: " + f + "\n\n")
	}
	sb.WriteString("data: [DONE]\n\n")
	return sb.String()
}

func src(idx int, file string) string {
	return fmt.Sprintf(`{"index":%d,"fileName":"%s.pdf","fileId":"id-%s","score":0.5}`, idx, file, file)
}

func TestReadTurnUsesLastSourcesFrame(t *testing.T) {
	body := sse(
		`{"sources":[`+src(1, "a")+`,`+src(2, "b")+`],"chatId":"c1"}`,
		`{"content":"A [1], "}`,
		`{"sources":[`+src(1, "a")+`,`+src(2, "b")+`,`+src(3, "c")+`]}`,
		`{"content":"B [3]"}`,
		`{"aiMessageId":"m1"}`,
	)
	got, err := readTurn(strings.NewReader(body), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer != "A [1], B [3]" || got.ChatID != "c1" || got.AnswerID != "m1" {
		t.Fatalf("got %+v", got)
	}
	if len(got.Cited) != 2 || got.Cited[0].FileName != "a.pdf" || got.Cited[1].FileName != "c.pdf" || got.Cited[1].FileID != "id-c" {
		t.Fatalf("cited %+v", got.Cited)
	}
}

func TestReadTurnCitationForms(t *testing.T) {
	body := sse(
		`{"sources":[`+src(1, "a")+`,`+src(2, "b")+`,`+src(3, "c")+`]}`,
		`{"content":"x [3, S. 4] y [2, 1] z [3] [9]"}`,
	)
	got, err := readTurn(strings.NewReader(body), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range got.Cited {
		names = append(names, c.FileName)
	}
	if strings.Join(names, ",") != "c.pdf,b.pdf,a.pdf" {
		t.Fatalf("cited %v", names)
	}
}

func TestReadTurnReplacesText(t *testing.T) {
	body := sse(
		`{"content":"first "}`,
		`{"content":"draft"}`,
		`{"replaceText":"replaced"}`,
		`{"content":" more"}`,
		`{"agentTrajectory":{"stage":"refine_complete","refined_text":"refined"}}`,
		`{"agentTrajectory":{"stage":"answer"}}`,
	)
	got, err := readTurn(strings.NewReader(body), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer != "refined" {
		t.Fatalf("got %+v", got)
	}
	got, err = readTurn(strings.NewReader(sse(`{"content":"x"}`, `{"refinedAnswer":"y"}`)), time.Now())
	if err != nil || got.Answer != "y" {
		t.Fatalf("refinedAnswer: %+v %v", got, err)
	}
}

func TestReadTurnErrorFrame(t *testing.T) {
	got, err := readTurn(strings.NewReader(sse(`{"content":"a"}`, `{"error":"boom"}`)), time.Now())
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err %v", err)
	}
	if got.Answer != "a" {
		t.Fatalf("got %+v", got)
	}
	if _, err := readTurn(strings.NewReader(`data: {"content":"a"}`+"\n"), time.Now()); err == nil {
		t.Fatal("missing [DONE] must fail")
	}
}

// fakeServer answers every chat request with one source and an answer that
// cites it. It records the decoded request bodies.
type fakeServer struct {
	mu   sync.Mutex
	reqs []map[string]any
	fail func(n int, msg string) int // returns an HTTP status != 0 to fail
}

func (f *fakeServer) handler(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	n := len(f.reqs)
	f.mu.Unlock()
	msg, _ := req["message"].(string)
	if r.Header.Get("Authorization") != "Bearer tok" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.fail != nil {
		if st := f.fail(n, msg); st != 0 {
			w.WriteHeader(st)
			return
		}
	}
	chatID, _ := req["chatId"].(string)
	if chatID == "" {
		chatID = fmt.Sprintf("chat-%d", n)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, sse(
		`{"sources":[`+src(1, "doc")+`],"chatId":"`+chatID+`"}`,
		`{"content":"Answer [1]"}`,
		fmt.Sprintf(`{"aiMessageId":"ans-%d"}`, n),
	))
}

func newClient(ts *httptest.Server) *client {
	return &client{base: ts.URL, token: "tok", http: ts.Client()}
}

func goldenRows() []eval.Question {
	return []eval.Question{
		{ID: "q1", Question: "one", KbID: "kb-own", Language: "de", MustCiteFileNames: []string{"doc.pdf"}},
		{ID: "conv", KbID: "kb-own", Language: "de", Turns: []eval.Turn{
			{Question: "t1", Kind: eval.TurnKindCorpus, MustCiteFileNames: []string{"doc.pdf"}},
			{Question: "t2", Kind: eval.TurnKindPronounRef, MustCiteFileNames: []string{"other.pdf"}},
		}},
	}
}

func TestConversationKeepsChat(t *testing.T) {
	fs := &fakeServer{}
	ts := httptest.NewServer(http.HandlerFunc(fs.handler))
	defer ts.Close()
	reps, err := run(context.Background(), newClient(ts), goldenRows(), "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(reps) != 3 || reps[0].Question.ID != "q1" || reps[1].Question.ID != "conv#t1" || reps[2].Question.ID != "conv#t2" {
		t.Fatalf("order %+v", reps)
	}
	if len(fs.reqs) != 3 {
		t.Fatalf("requests %d", len(fs.reqs))
	}
	if fs.reqs[0]["chatId"] != nil && fs.reqs[0]["chatId"] != "" {
		t.Fatalf("first turn carries chatId: %v", fs.reqs[0])
	}
	if fs.reqs[1]["chatId"] != nil && fs.reqs[1]["chatId"] != "" {
		t.Fatalf("new conversation must start a new chat: %v", fs.reqs[1])
	}
	if fs.reqs[2]["chatId"] != "chat-2" || fs.reqs[2]["parentMessageId"] != "ans-2" {
		t.Fatalf("second turn %v", fs.reqs[2])
	}
	if fs.reqs[0]["kb"] != nil {
		t.Fatal("kb goes in the URL only")
	}
	if reps[0].Retrieved[0].FileName != "doc.pdf" || reps[0].Metrics.RecallAtK != 1 || reps[2].Metrics.RecallAtK != 0 {
		t.Fatalf("scoring %+v / %+v", reps[0], reps[2])
	}
	if reps[0].Judge == nil || reps[0].Judge.Answer != "Answer [1]" {
		t.Fatalf("judge %+v", reps[0].Judge)
	}
}

func TestKBOverride(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		fmt.Fprint(w, sse(`{"content":"x","chatId":"c","aiMessageId":"m"}`))
	}))
	defer ts.Close()
	rows := goldenRows()[:1]
	if _, err := run(context.Background(), newClient(ts), rows, "", 1); err != nil {
		t.Fatal(err)
	}
	reps, err := run(context.Background(), newClient(ts), rows, "kb-over", 1)
	if err != nil {
		t.Fatal(err)
	}
	if paths[0] != "/api/kb/kb-own/chat" || paths[1] != "/api/kb/kb-over/chat" || reps[0].Question.KbID != "kb-over" {
		t.Fatalf("paths %v kb %q", paths, reps[0].Question.KbID)
	}
}

func TestRunContinuesAfterFailure(t *testing.T) {
	fs := &fakeServer{fail: func(n int, msg string) int {
		if msg == "one" || msg == "t1" {
			return http.StatusInternalServerError
		}
		return 0
	}}
	ts := httptest.NewServer(http.HandlerFunc(fs.handler))
	defer ts.Close()
	rows := append(goldenRows(), eval.Question{ID: "q3", Question: "three", KbID: "kb-own", Language: "de", MustCiteFileNames: []string{"doc.pdf"}})
	reps, err := run(context.Background(), newClient(ts), rows, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(reps) != 4 {
		t.Fatalf("reports %d", len(reps))
	}
	if !strings.Contains(reps[0].Error, "500") {
		t.Fatalf("q1 %+v", reps[0])
	}
	if !strings.Contains(reps[1].Error, "500") || reps[2].Error != "earlier turn failed" {
		t.Fatalf("conversation %q / %q", reps[1].Error, reps[2].Error)
	}
	if reps[3].Error != "" || reps[3].Metrics.RecallAtK != 1 {
		t.Fatalf("q3 %+v", reps[3])
	}
	if len(fs.reqs) != 3 {
		t.Fatalf("requests %d: failed conversation must not send turn 2", len(fs.reqs))
	}
}

func TestUnauthorizedStops(t *testing.T) {
	fs := &fakeServer{fail: func(n int, msg string) int {
		if n == 2 {
			return http.StatusUnauthorized
		}
		return 0
	}}
	ts := httptest.NewServer(http.HandlerFunc(fs.handler))
	defer ts.Close()
	rows := append(goldenRows(), eval.Question{ID: "q3", Question: "three", KbID: "kb-own", Language: "de", MustCiteFileNames: []string{"doc.pdf"}})
	reps, err := run(context.Background(), newClient(ts), rows, "", 1)
	if err == nil || !strings.Contains(err.Error(), "token expired") {
		t.Fatalf("err %v", err)
	}
	if len(fs.reqs) != 2 {
		t.Fatalf("requests %d, want the run to stop", len(fs.reqs))
	}
	if len(reps) != 2 || reps[0].Error != "" || !strings.Contains(reps[1].Error, "token expired") {
		t.Fatalf("reports %+v", reps)
	}
}

func TestParallelKeepsOrderAndTurnsSequential(t *testing.T) {
	fs := &fakeServer{}
	ts := httptest.NewServer(http.HandlerFunc(fs.handler))
	defer ts.Close()
	var rows []eval.Question
	for i := 0; i < 6; i++ {
		rows = append(rows, eval.Question{ID: fmt.Sprintf("q%d", i), Question: "x", KbID: "k", Language: "de", MustCiteFileNames: []string{"doc.pdf"}})
	}
	rows = append(rows, goldenRows()[1])
	reps, err := run(context.Background(), newClient(ts), rows, "", 4)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if reps[i].Question.ID != fmt.Sprintf("q%d", i) {
			t.Fatalf("order at %d: %s", i, reps[i].Question.ID)
		}
	}
	if reps[7].Question.ID != "conv#t2" || reps[7].Error != "" {
		t.Fatalf("turn 2 %+v", reps[7])
	}
}

type fakeCompleter struct{}

func (fakeCompleter) Complete(_ context.Context, prompt, _ string) (string, error) {
	return `{"winner":"A","reasoning":"r"}`, nil
}

func TestReportReadableByEval(t *testing.T) {
	fs := &fakeServer{}
	ts := httptest.NewServer(http.HandlerFunc(fs.handler))
	defer ts.Close()
	reps, err := run(context.Background(), newClient(ts), goldenRows(), "", 1)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "r.json")
	if err := writeReport(path, "golden.jsonl", reps); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var a, c eval.Report
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(a.Questions) != 3 || a.GoldenPath != "golden.jsonl" || a.Aggregate.Count != 3 || a.K < 1 {
		t.Fatalf("report %+v", a)
	}
	res, err := eval.RunPairwise(context.Background(), fakeCompleter{}, &a, &c, "de")
	if err != nil {
		t.Fatal(err)
	}
	if res == nil {
		t.Fatal("no pairwise result")
	}
}

func TestBlankAnswerIsError(t *testing.T) {
	got, err := readTurn(strings.NewReader(sse(`{"content":"  \n"}`)), time.Now())
	if err == nil || !strings.Contains(err.Error(), "empty answer") {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func idServer(frames func(n int) []string) (*httptest.Server, *int) {
	n := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		fmt.Fprint(w, sse(frames(n)...))
	}))
	return ts, &n
}

func TestMissingIDsFailTurn(t *testing.T) {
	for name, frames := range map[string][]string{
		"chatId":      {`{"content":"a"}`, `{"aiMessageId":"m"}`},
		"aiMessageId": {`{"content":"a","chatId":"c"}`},
	} {
		ts, n := idServer(func(int) []string { return frames })
		reps, err := run(context.Background(), newClient(ts), goldenRows()[1:], "", 1)
		ts.Close()
		if err != nil || len(reps) != 2 {
			t.Fatalf("%s: %v %d", name, err, len(reps))
		}
		if !strings.Contains(reps[0].Error, "chatId or aiMessageId") || reps[1].Error != "earlier turn failed" || *n != 1 {
			t.Fatalf("%s: %q / %q, requests %d", name, reps[0].Error, reps[1].Error, *n)
		}
	}
	ts, _ := idServer(func(int) []string { return []string{`{"content":"a"}`} })
	defer ts.Close()
	reps, _ := run(context.Background(), newClient(ts), goldenRows()[:1], "", 1)
	if reps[0].Error == "" {
		t.Fatal("single question without ids must fail")
	}
}

func TestSummarizeWarnsWithoutCitations(t *testing.T) {
	cited := questionResult{QuestionReport: eval.QuestionReport{Retrieved: []eval.RetrievedChunk{{FileID: "f"}}}}
	plain := questionResult{}
	failed := questionResult{QuestionReport: eval.QuestionReport{Error: "x"}}
	var b bytes.Buffer
	summarize(&b, []questionResult{plain, failed})
	if !strings.Contains(b.String(), "1 of 2 failed") || !strings.Contains(b.String(), "warning") {
		t.Fatalf("out %q", b.String())
	}
	b.Reset()
	summarize(&b, []questionResult{plain, cited})
	if strings.Contains(b.String(), "warning") {
		t.Fatalf("out %q", b.String())
	}
	b.Reset()
	summarize(&b, []questionResult{failed})
	if strings.Contains(b.String(), "warning") {
		t.Fatalf("all failed must not warn: %q", b.String())
	}
}

const (
	agentStart = `{"agentTrajectory":{"stage":"decision","decision":"agent_dispatch","reason":"Agent bearbeitet die Frage"}}`
	toolCall   = `{"agentTrajectory":{"stage":"decision","decision":"agent_tool_call","reason":"kb_search"}}`
)

// The Supervisor sends the same decision, document mode another reason, and
// the normal chat's tools the same calls: none of them is the question agent.
func TestReadTurnSeesTheAgent(t *testing.T) {
	step := func(decision, reason string) string {
		return fmt.Sprintf(`{"agentTrajectory":{"stage":"decision","decision":"%s","reason":"%s"}}`, decision, reason)
	}
	for _, c := range []struct {
		name   string
		frames []string
		agent  bool
		calls  int
	}{
		{"agent", []string{agentStart, toolCall, step("agent_tool_call_result", "kb_search"), toolCall, step("agent_tool_call", "code_exec_files")}, true, 2},
		{"agent in English, no tool", []string{step("agent_dispatch", "Agent is working on the question")}, true, 0},
		{"supervisor", []string{step("agent_dispatch", "researcher"), toolCall}, false, 0},
		{"document mode", []string{step("agent_dispatch", "Agent prüft die Dokumente"), toolCall}, false, 0},
		{"normal chat", []string{toolCall}, false, 0},
	} {
		got, err := readTurn(strings.NewReader(sse(append(c.frames, `{"content":"x"}`)...)), time.Now())
		if err != nil || got.AgentAnswered != c.agent || got.ToolCalls != c.calls {
			t.Errorf("%s: agent %v, %d calls, %v; want %v, %d", c.name, got.AgentAnswered, got.ToolCalls, err, c.agent, c.calls)
		}
	}
}

// Who answered is printed and stays out of the report: an agent trace without
// a count of model calls would lower cmd/eval's mean_llm_calls.
func TestSummaryCountsAgentAnswers(t *testing.T) {
	ts, _ := idServer(func(n int) []string {
		frames := []string{`{"content":"a","chatId":"c","aiMessageId":"m"}`}
		switch n {
		case 1:
			return append([]string{agentStart, toolCall, toolCall}, frames...)
		case 3:
			return []string{agentStart, toolCall, `{"error":"boom"}`}
		}
		return frames
	})
	defer ts.Close()
	reps, err := run(context.Background(), newClient(ts), goldenRows(), "", 1)
	if err != nil || len(reps) != 3 {
		t.Fatalf("%d reports, %v", len(reps), err)
	}
	if !reps[0].agentAnswered || reps[0].toolCalls != 2 || reps[1].agentAnswered || reps[2].agentAnswered {
		t.Fatalf("results %+v", reps)
	}
	var b bytes.Buffer
	summarize(&b, reps)
	if !strings.Contains(b.String(), "agent answered 1 of 3, 2 tool calls\n") {
		t.Fatalf("out %q", b.String())
	}
	if rep := buildReport("g", reps); rep.Questions[0].Agent != nil || rep.Aggregate.MeanLLMCalls != nil {
		t.Fatalf("report %+v", rep)
	}
}

func TestWriteReportTightensExistingMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeReport(path, "golden.jsonl", nil); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
}
