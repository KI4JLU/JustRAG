package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatattach"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/vector"
)

// The question rule: with chat_topic_agent_questions_enabled on, the topic is
// searched as for a normal answer, and the agent answers from the results.

const (
	questionsKey       = "chat_topic_agent_questions_enabled"
	simpleQuestion     = "Wie hoch ist die Pauschale?"
	questionStartFrame = topicAgentStartFrame + `,"reason":"Agent bearbeitet die Frage"`
)

// questionSearch is the topic's search; it records what was searched.
type questionSearch struct {
	mu      sync.Mutex
	queries []string
	files   [][]string
	chunks  []vector.SearchChunk
}

func (s *questionSearch) Search(_ context.Context, _, query string, _ int, o vector.SearchOptions) (*vector.SearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, query)
	s.files = append(s.files, o.FileIDs)
	return &vector.SearchResult{Chunks: slices.Clone(s.chunks), Graded: true}, nil
}

func (s *questionSearch) ExpandNeighbors(_ context.Context, c []vector.SearchChunk, _ int, _, _ string) []vector.SearchChunk {
	return c
}

func (s *questionSearch) searched() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.queries)
}

// foundChunks are n good hits.
func foundChunks(n int, grade ai.Grade) []vector.SearchChunk {
	var out []vector.SearchChunk
	for i := range n {
		id := string(rune('1' + i))
		out = append(out, vector.SearchChunk{ID: "c" + id, FileID: "f1", FileName: "ordnung.pdf",
			Content: "Fundstelle " + id, Score: 0.9, VectorScore: 0.8, Grade: grade})
	}
	return out
}

// questionWiring is a topic with the question switch on (unless o.settings
// says otherwise) and no attached document.
func questionWiring(t *testing.T, o topicWiringOpts, turns ...[]ai.StreamChunk) (*topicWiring, *agentFakeClient, *questionSearch) {
	t.Helper()
	if len(turns) == 0 {
		turns = [][]ai.StreamChunk{agentTextTurn("Agent answer [1].")}
	}
	fc := &agentFakeClient{turns: turns}
	settings := map[string]*string{questionsKey: strPtr("true")}
	for k, v := range o.settings {
		settings[k] = v
	}
	o.settings, o.agent, o.seeCitation, o.noDocument = settings, fc, true, true
	if o.files == nil {
		o.files, o.chunks = smallTopic()
	}
	tw := newTopicWiring(t, o)
	search := &questionSearch{chunks: foundChunks(3, ai.GradeRelevant)}
	tw.h.searchService = search
	return tw, fc, search
}

func systemMessage(t *testing.T, req ai.ChatRequest) string {
	t.Helper()
	if len(req.Messages) == 0 || req.Messages[0].Role != "system" {
		t.Fatalf("no system message: %+v", req.Messages)
	}
	return req.Messages[0].Content
}

func TestTopicAgentQuestionsSwitchDefaultsOff(t *testing.T) {
	ctx := context.Background()
	if ChatTopicAgentQuestionsEnabled(ctx, &fakeSiteConfigReader{}) || ChatTopicAgentQuestionsEnabled(ctx, nil) {
		t.Fatal("must be off by default")
	}
	if ChatTopicAgentQuestionsEnabled(ctx, &fakeSiteConfigReader{values: map[string]*string{"chat_topic_agent_enabled": strPtr("true")}}) {
		t.Fatal("must not follow the document switch")
	}
	if !ChatTopicAgentQuestionsEnabled(ctx, &fakeSiteConfigReader{values: map[string]*string{questionsKey: strPtr("true")}}) {
		t.Fatal("must be on")
	}
}

// Turns the agent does not take are the same with the switch on, off and
// never set: frames, model requests, stored messages and searches.
func TestTopicAgentQuestionsLeavesOtherTurnsUnchanged(t *testing.T) {
	supervisor := map[string]*string{"chat_supervisor_enabled": strPtr("true")}
	policy := func(orch string) map[string]*string {
		return map[string]*string{"chat_orchestrator_policy": strPtr(`[{"when":{},"orchestrator":"` + orch + `","mode":"force"}]`)}
	}
	compare := chatattach.NewInMemoryStore(time.Hour)
	attID, err := compare.Put(context.Background(), chatattach.Attachment{UserID: "user1", KbID: "kb1", Sections: []string{"Abschnitt A"}})
	if err != nil {
		t.Fatal(err)
	}
	comparing := map[string]*string{"chat_compare_enabled": strPtr("true")}
	type turn struct {
		out      string
		requests []string
		stored   string
		searches []string
		agent    int
	}
	for _, c := range []struct {
		name     string
		settings map[string]*string
		complex  bool
		body     sendMessageRequest
		msgDoc   string // question that carries a document
		marker   string
		// offOnly: the agent takes the turn when the switch is on, so only
		// "false" and "never set" are compared.
		offOnly bool
	}{
		{name: "simple question, switch off", body: sendMessageRequest{Message: simpleQuestion}, marker: "Standard answer", offOnly: true},
		{name: "complex question, switch off", settings: supervisor, complex: true, body: sendMessageRequest{Message: complexQuestion}, marker: "Standard answer", offOnly: true},
		{name: "document attached, document mode off", body: sendMessageRequest{Message: simpleQuestion}, msgDoc: "q1", marker: "beleg.pdf"},
		{name: "reformat", body: sendMessageRequest{Message: reformatQuestion}, marker: `"transform_followup"`},
		{name: "comparison", settings: comparing, body: sendMessageRequest{Message: "Bitte vergleichen", AttachmentID: attID, ComparisonModes: []string{"contradiction"}}, marker: "comparisonFindings"},
		{name: "comparison follow-up", settings: comparing, body: sendMessageRequest{Message: simpleQuestion, AttachmentID: attID}, marker: "Standard answer"},
		{name: "rule standard, simple", settings: policy("standard"), body: sendMessageRequest{Message: simpleQuestion}, marker: "Standard answer"},
		{name: "rule standard, complex", settings: policy("standard"), complex: true, body: sendMessageRequest{Message: complexQuestion}, marker: "Standard answer"},
		{name: "rule supervisor, simple", settings: policy("supervisor"), body: sendMessageRequest{Message: simpleQuestion}, marker: `"decision":"supervisor"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := func(value *string) turn {
				settings := map[string]*string{questionsKey: value}
				for k, v := range c.settings {
					settings[k] = v
				}
				tw, fc, search := questionWiring(t, topicWiringOpts{settings: settings, complex: c.complex, attachments: compare,
					store: &parityStore{history: conversation()}})
				search.chunks = foundChunks(1, ai.GradeRelevant) // a comparison orders its hits at random
				files := &conversationFiles{msgID: c.msgDoc}
				tw.h.attachmentFiles, tw.h.libraryText = files, files
				body := c.body
				body.ParentMessageID = parityParent
				out := tw.send(t, body)
				tw.mu.Lock()
				defer tw.mu.Unlock()
				reqs, searches := slices.Clone(tw.requests), search.searched()
				slices.Sort(reqs) // some calls run side by side
				slices.Sort(searches)
				return turn{out, reqs, storedShape(tw.h.store.(*parityStore).added), searches, len(fc.requests())}
			}
			want := run(nil)
			if !strings.Contains(want.out, c.marker) || len(want.requests) == 0 {
				t.Fatalf("the turn without the switch lacks %q:\n%s", c.marker, want.out)
			}
			values := []string{"false", "true"}
			if c.offOnly {
				values = values[:1]
			}
			for _, v := range values {
				got := run(&v)
				if got.agent != 0 || want.agent != 0 {
					t.Fatalf("switch %s: the agent model was called", v)
				}
				if got.out != want.out {
					t.Errorf("switch %s: frames differ\n got: %s\nwant: %s", v, got.out, want.out)
				}
				if !slices.Equal(got.requests, want.requests) {
					t.Errorf("switch %s: model requests differ\n got: %q\nwant: %q", v, got.requests, want.requests)
				}
				if got.stored != want.stored || !slices.Equal(got.searches, want.searches) {
					t.Errorf("switch %s: stored %s, searched %q\nwant %s, %q", v, got.stored, got.searches, want.stored, want.searches)
				}
			}
		})
	}
}

// Simple and complex questions are searched once, and the agent's first call
// holds what was found. A complex one does not run the Supervisor.
func TestTopicAgentQuestionsAnswersFromTheSearch(t *testing.T) {
	for _, c := range []struct {
		name    string
		message string
		complex bool
	}{{"simple", simpleQuestion, false}, {"complex", complexQuestion, true}} {
		t.Run(c.name, func(t *testing.T) {
			before := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("answered"))
			rec := &fakeDecisionRecorder{}
			tw, fc, search := questionWiring(t, topicWiringOpts{complex: c.complex, executor: codeexec.NewExecutor(nil, nil, nil, nil),
				settings: map[string]*string{"chat_supervisor_enabled": strPtr("true"), "chat_code_exec_enabled": strPtr("true")}})
			tw.h.decisionRecorder = rec
			out := tw.send(t, sendMessageRequest{Message: c.message})

			if got := search.searched(); !slices.Equal(got, []string{c.message}) {
				t.Errorf("searched %q, want the question once", got)
			}
			if tw.classifier.Load() == 0 && c.complex {
				t.Error("the classifier did not run")
			}
			req := firstAgentRequest(t, fc)
			sys := systemMessage(t, req)
			for _, want := range []string{"[1] [Source: ordnung.pdf", "Fundstelle 1", "Fundstelle 3", prompts.TopicAgentQuestionsBlock} {
				if !strings.Contains(sys, want) {
					t.Errorf("the agent's instruction lacks %q", want)
				}
			}
			if strings.Contains(sys, prompts.TopicAgentBlock) || strings.Contains(sys, topicWiringRules) {
				t.Error("the instruction carries the document block or inlined rules")
			}
			// No forced code run: every tool is there from the first call.
			if got := toolNames(req); !slices.Equal(got, []string{"calculator", "chunk_read", "code_exec", "document_outline", "kb_search"}) {
				t.Errorf("tools of the first call = %v", got)
			}
			if tw.answers.Load() != 0 || strings.Count(out, questionStartFrame) != 1 || strings.Contains(out, "supervisor") {
				t.Errorf("want the agent's answer alone:\n%s", out)
			}
			if got := storedAnswer(t, tw.h.store); got.Content != "Agent answer [1]." || len(got.Sources) != 3 {
				t.Errorf("stored answer = %q with %d sources", got.Content, len(got.Sources))
			}
			if storedQuestions(tw) != 1 {
				t.Errorf("stored %d questions, want 1", storedQuestions(tw))
			}
			if got := waitForRecord(t, rec); got.mode != "topic_agent" || got.policyRule != nil {
				t.Errorf("decision row = %+v", got)
			}
			if got := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("answered")) - before; got != 1 {
				t.Errorf("answered metric delta = %v, want 1", got)
			}
		})
	}
}

func TestTopicAgentQuestionsStartStepEnglish(t *testing.T) {
	tw, _, _ := questionWiring(t, topicWiringOpts{})
	if out := tw.send(t, sendMessageRequest{Message: "How high is the flat rate?", Language: "en"}); !strings.Contains(out, `"reason":"Agent is working on the question"`) {
		t.Fatalf("start step:\n%s", out)
	}
}

// Review focus 1: the search runs with the rewritten question, the agent
// answers the user's own words, with the conversation before them.
func TestTopicAgentQuestionsFollowUp(t *testing.T) {
	const rewritten = "Wie hoch ist die Pauschale 2024?"
	tw, fc, search := questionWiring(t, topicWiringOpts{condensed: rewritten, store: &parityStore{history: conversation()}})
	tw.send(t, sendMessageRequest{Message: "Und für 2024?", ParentMessageID: parityParent})

	if got := search.searched(); !slices.Equal(got, []string{rewritten}) {
		t.Errorf("searched %q, want the rewritten question once", got)
	}
	req := firstAgentRequest(t, fc)
	last := req.Messages[len(req.Messages)-1]
	if last.Role != "user" || last.Content != "Und für 2024?" {
		t.Errorf("the agent's question = %+v", last)
	}
	if raw := requestJSON(req); strings.Contains(raw, rewritten) || !strings.Contains(raw, "Vorherige Antwort.") {
		t.Errorf("want the history and not the rewritten question:\n%s", raw)
	}
}

// Review focus 2: when the search finds too little, the agent is told to
// search again and not to refuse; the normal answer after a failed start still
// gets the original notice.
func TestTopicAgentQuestionsNothingFound(t *testing.T) {
	for _, c := range []struct {
		name   string
		chunks []vector.SearchChunk
		notice string
	}{
		{"abstain", foundChunks(3, ai.GradeIrrelevant), prompts.ChatAbstainNotice("de")},
		{"low confidence", foundChunks(1, ai.GradeRelevant), prompts.ChatLowConfidenceNotice("de")},
	} {
		t.Run(c.name, func(t *testing.T) {
			again := prompts.TopicAgentSearchAgainNotice("de")
			crag := map[string]*string{"crag_enabled": strPtr("true")}
			tw, fc, search := questionWiring(t, topicWiringOpts{settings: crag})
			search.chunks = c.chunks
			tw.send(t, sendMessageRequest{Message: simpleQuestion})
			sys := systemMessage(t, firstAgentRequest(t, fc))
			if strings.Count(sys, again) != 1 || strings.Contains(sys, c.notice) {
				t.Errorf("want the search-again notice in place of the other:\n%s", sys)
			}

			tw, _, search = questionWiring(t, topicWiringOpts{settings: crag, modelErr: errors.New("no model")})
			search.chunks = c.chunks
			tw.send(t, sendMessageRequest{Message: simpleQuestion})
			system := answerRequest(t, tw).Messages[0].Content
			if strings.Contains(system, again) || strings.Count(system, c.notice) != 1 {
				t.Errorf("the normal answer does not have its own notice:\n%s", system)
			}
		})
	}
	tw, fc, _ := questionWiring(t, topicWiringOpts{})
	tw.send(t, sendMessageRequest{Message: simpleQuestion})
	if strings.Contains(requestJSON(firstAgentRequest(t, fc)), "Die erste Suche hat") {
		t.Error("search-again notice although enough was found")
	}
}

// answerRequest is the one streaming request of the standard-path model.
func answerRequest(t *testing.T, tw *topicWiring) parityModelRequest {
	t.Helper()
	tw.mu.Lock()
	defer tw.mu.Unlock()
	var found []parityModelRequest
	for _, raw := range tw.requests {
		var req parityModelRequest
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			t.Fatal(err)
		}
		if req.Stream {
			found = append(found, req)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d answer requests, want 1", len(found))
	}
	return found[0]
}

// What a later search finds is numbered after the sources of the first one.
func TestTopicAgentQuestionsSecondSearchContinuesNumbering(t *testing.T) {
	tw, fc, _ := questionWiring(t, topicWiringOpts{reg: kbSearchRegistry("anhang.pdf", "Satz ab 2024")},
		topicToolTurn("call-1", "kb_search", `{"query":"Satz 2024"}`), agentTextTurn("Neu [4]."))
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})

	if reqs := fc.requests(); len(reqs) != 2 || !strings.Contains(requestJSON(reqs[1]), `\"source\":4`) {
		t.Fatalf("the second search is not numbered from 4: %v", reqs)
	}
	stored := storedAnswer(t, tw.h.store).Sources
	if len(stored) != 4 || stored[0].Index != 1 || stored[3].Index != 4 || stored[3].FileName != "anhang.pdf" {
		t.Fatalf("stored sources = %+v", stored)
	}
	if strings.Index(out, "anhang.pdf") > strings.Index(out, "Neu [4].") {
		t.Errorf("the new source arrives after the text citing it:\n%s", out)
	}
}

// Review focus 3: a selection binds the first search and every later one,
// whether it leaves files out or not.
func TestTopicAgentQuestionsKeepsFileSelection(t *testing.T) {
	files, chunks := twoFileTopic()
	for _, c := range []struct {
		name     string
		selected []string
		refused  bool
	}{{"one of two", []string{"f1"}, true}, {"both", []string{"f1", "f2"}, false}, {"none", nil, false}} {
		t.Run(c.name, func(t *testing.T) {
			var asked []string
			reg := mcp.NewRegistry()
			reg.RegisterBuiltin(mcp.Tool{Name: "kb_search", Description: "search", InputSchema: json.RawMessage(`{"type":"object"}`), Origin: "builtin",
				Handler: mcp.ToolHandlerFunc(func(_ context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
					asked = append(asked, string(raw))
					return mcp.ToolResult{Chunks: []mcp.ResultChunk{
						{ID: "k1", FileID: "f1", FileName: "regeln.pdf", Content: "eins"},
						{ID: "k2", FileID: "f2", FileName: "anhang.pdf", Content: "zwei"}}}, nil
				})})
			tw, fc, search := questionWiring(t, topicWiringOpts{files: files, chunks: chunks, reg: reg},
				topicToolTurn("call-1", "kb_search", `{"query":"q","file_ids":["f2"]}`),
				topicToolTurn("call-2", "kb_search", `{"query":"q"}`), agentTextTurn("Ok."))
			tw.send(t, sendMessageRequest{Message: simpleQuestion, SelectedFileIDs: c.selected})

			if !slices.Equal(search.files[0], c.selected) {
				t.Errorf("first search over %v, want %v", search.files[0], c.selected)
			}
			reqs := fc.requests()
			if len(reqs) != 3 {
				t.Fatalf("%d model calls, want 3", len(reqs))
			}
			if got := strings.Contains(requestJSON(reqs[1]), errOutsideSelection.Msg); got != c.refused {
				t.Errorf("search in f2 refused = %v, want %v", got, c.refused)
			}
			if got := strings.Contains(requestJSON(reqs[2]), "anhang.pdf"); got == c.refused {
				t.Errorf("a file outside the selection reached the agent: %v", got)
			}
			wantCalls := 2
			if c.refused {
				wantCalls = 1
			}
			if len(asked) != wantCalls || (c.refused && !strings.Contains(asked[0], `"file_ids":["f1"]`)) {
				t.Errorf("the search tool was asked %q", asked)
			}
		})
	}
}

// The steps of the first search reach the client once and in order, before
// the agent's start step, also when the normal answer takes over.
func TestTopicAgentQuestionsShowsSearchStepsOnce(t *testing.T) {
	for _, early := range []string{"false", "true"} {
		for _, complex := range []bool{false, true} {
			for _, modelErr := range []error{nil, errors.New("no model")} {
				tw, _, _ := questionWiring(t, topicWiringOpts{modelErr: modelErr, complex: complex, settings: map[string]*string{
					"chat_sse_early_open_enabled": &early, "crag_enabled": strPtr("true"), "chat_supervisor_enabled": strPtr("true")}})
				message := simpleQuestion
				if complex {
					message = complexQuestion
				}
				out := tw.send(t, sendMessageRequest{Message: message})
				search, graded, start := `"stage":"retrieval"`, `"decision":"crag_proceed"`, questionStartFrame
				starts, text := 1, "Agent answer"
				if modelErr != nil {
					starts, start, text = 0, `"content":"Standard`, "Standard answer"
				}
				if strings.Count(out, search) != 1 || strings.Count(out, graded) != 1 || strings.Count(out, questionStartFrame) != starts ||
					strings.Count(out, text) != 1 || strings.Count(out, "data: [DONE]") != 1 {
					t.Errorf("early %s, complex %v, %v: want every step once:\n%s", early, complex, modelErr, out)
				}
				if a, b, c := strings.Index(out, search), strings.Index(out, graded), strings.Index(out, start); a > b || b > c {
					t.Errorf("early %s, complex %v, %v: order %d, %d, %d:\n%s", early, complex, modelErr, a, b, c, out)
				}
				var steps []string
				for _, s := range storedAnswer(t, tw.h.store).Trajectory {
					steps = append(steps, s.Stage+"/"+s.Decision)
				}
				want := []string{"retrieval/", "decision/crag_proceed"}
				if modelErr == nil {
					want = append(want, "decision/agent_dispatch")
				}
				if !slices.Equal(steps, want) {
					t.Errorf("early %s, complex %v, %v: stored steps %v, want %v", early, complex, modelErr, steps, want)
				}
			}
		}
	}
}

// tryDeepChat leaves the turn to the agent without a frame: the graph step is
// shown by the path that follows, and a live one could not be taken back.
func TestTopicAgentQuestionsDeepChatEmitsNothing(t *testing.T) {
	for _, questions := range []bool{true, false} {
		tw, _, _ := questionWiring(t, topicWiringOpts{})
		w := httptest.NewRecorder()
		stream := &chatStream{w: w}
		stream.openEarly(context.Background())
		opened := w.Body.String()
		graph := GraphTraversalDecision{Fired: true, Outcome: "fired"}
		handled, err := tw.h.tryDeepChat(wiringCtx("user1"), stream, "chat1", "kb1", "de", "", complexQuestion, "",
			vector.QueryTypeComplexReasoning, "", "", sendMessageRequest{Message: complexQuestion}, turnAnchor{}, graph, nil, nil, nil, turnPolicy{}, questions)
		stream.stop()
		if err != nil || handled == questions {
			t.Fatalf("questions %v: handled = %v, %v", questions, handled, err)
		}
		if questions && w.Body.String() != opened {
			t.Errorf("frames sent:\n%s", w.Body.String())
		}
		if !questions && strings.Count(w.Body.String(), "graph_traversal") != 1 {
			t.Errorf("want the graph step once:\n%s", w.Body.String())
		}
	}
}

// An agent that cannot be built leaves the normal answer: the same request as
// with the switch off, one search, one question, its own decision row.
func TestTopicAgentQuestionsFallback(t *testing.T) {
	before := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback"))
	run := func(value string) (*topicWiring, *questionSearch, string, recordSnapshot) {
		rec := &fakeDecisionRecorder{}
		tw, _, search := questionWiring(t, topicWiringOpts{modelErr: errors.New("no model"), settings: map[string]*string{questionsKey: &value}})
		tw.h.decisionRecorder = rec
		out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
		return tw, search, out, waitForRecord(t, rec)
	}
	tw, search, out, row := run("true")
	off, _, offOut, _ := run("false")
	if out != offOut {
		t.Errorf("frames differ\n got: %s\nwant: %s", out, offOut)
	}
	if got, want := answerRequest(t, tw), answerRequest(t, off); got.Messages[0] != want.Messages[0] || len(got.Messages) != len(want.Messages) {
		t.Errorf("answer requests differ\n got: %+v\nwant: %+v", got, want)
	}
	if n := len(search.searched()); n != 1 || storedQuestions(tw) != 1 {
		t.Errorf("%d searches, %d questions, want one each", n, storedQuestions(tw))
	}
	if row.mode != "crag" {
		t.Errorf("decision row mode = %q, want crag", row.mode)
	}
	if got := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback")) - before; got != 1 {
		t.Errorf("fallback metric delta = %v, want 1", got)
	}
}

// A regenerated question is answered again without being stored again.
func TestTopicAgentQuestionsRegenerate(t *testing.T) {
	for _, modelErr := range []error{nil, errors.New("no model")} {
		tw, fc, search := questionWiring(t, topicWiringOpts{modelErr: modelErr})
		out := runKBChat(t, tw, simpleQuestion, nil, func(in *kbChatInput) {
			in.anchor.Regenerate = &regenerateTurn{UserMsg: MessageRow{ID: "q9", Role: "user", Content: simpleQuestion}, Question: simpleQuestion}
		})
		want := "Agent answer"
		if modelErr != nil {
			want = "Standard answer"
		}
		if !strings.Contains(out, want) || (modelErr == nil) != (len(fc.requests()) > 0) {
			t.Errorf("%v: want %q:\n%s", modelErr, want, out)
		}
		if storedQuestions(tw) != 0 || len(search.searched()) != 1 {
			t.Errorf("%v: %d questions stored, %d searches", modelErr, storedQuestions(tw), len(search.searched()))
		}
		if parent := storedAnswer(t, tw.h.store).ParentMessageID; parent == nil || *parent != "q9" {
			t.Errorf("%v: the answer hangs under %v, want q9", modelErr, parent)
		}
	}
}

// With a document, document mode answers, whatever the question switch says.
func TestTopicAgentQuestionsDocumentModeWins(t *testing.T) {
	for _, value := range []string{"true", "false"} {
		files := &conversationFiles{msgID: "q1"}
		tw, fc, search := questionWiring(t, topicWiringOpts{agentOn: true, store: &parityStore{history: conversation()},
			settings: map[string]*string{questionsKey: &value}})
		tw.h.attachmentFiles, tw.h.libraryText = files, files
		out := tw.send(t, sendMessageRequest{Message: simpleQuestion, ParentMessageID: parityParent})
		sys := systemMessage(t, firstAgentRequest(t, fc))
		if len(search.searched()) != 0 || !strings.Contains(sys, prompts.TopicAgentBlock) || strings.Contains(sys, prompts.TopicAgentQuestionsBlock) {
			t.Errorf("switch %s: not document mode", value)
		}
		if !strings.Contains(out, "Agent prüft die Dokumente") {
			t.Errorf("switch %s: start step:\n%s", value, out)
		}
	}
}

// A topic's own value wins over the global one, both ways.
func TestTopicAgentQuestionsTopicOverridesGlobal(t *testing.T) {
	for _, c := range []struct{ global, topic string }{{"true", "false"}, {"false", "true"}} {
		tw, fc, _ := questionWiring(t, topicWiringOpts{settings: map[string]*string{questionsKey: &c.global}})
		tw.h.kbConfigStore = topicOverrides{questionsKey: &c.topic}
		tw.send(t, sendMessageRequest{Message: simpleQuestion})
		if got := len(fc.requests()) > 0; got != (c.topic == "true") {
			t.Errorf("global %s, topic %s: agent ran = %v", c.global, c.topic, got)
		}
	}
}

// cancelOnQuestion ends the turn's context once the question is stored.
type cancelOnQuestion struct {
	parityStore
	cancel context.CancelFunc
}

func (s *cancelOnQuestion) AddMessage(ctx context.Context, p AddMessageParams) (*MessageRow, error) {
	defer s.cancel()
	return s.parityStore.AddMessage(ctx, p)
}

// An async turn asks for the agent's time limit before the agent starts. No
// runner listens to this sink, so the request ends with the turn's context.
func TestTopicAgentQuestionsAsyncPromotes(t *testing.T) {
	ctx, cancel := context.WithCancel(kbaccess.WithAccess(auth.WithUser(context.Background(), &auth.Claims{ID: "user1", Role: "user"}),
		&kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1"}, Role: kbaccess.RoleView}))
	defer cancel()
	tw, fc, search := questionWiring(t, topicWiringOpts{store: &cancelOnQuestion{cancel: cancel}})
	err := tw.h.executeKBChat(tw.h.withTurnRecorders(ctx), nil, kbChatInput{
		body: sendMessageRequest{Message: simpleQuestion, Language: "de"}, chatID: "chat1", kbID: "kb1", userID: "user1",
	}, &chatStream{async: &asyncChatStream{sink: &chatturn.Sink{}, filter: NewCitationFilter()}})
	if err == nil || !strings.Contains(err.Error(), "set multi-step turn deadline") || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the refused promotion", err)
	}
	if len(search.searched()) != 1 || len(fc.requests()) != 0 {
		t.Fatalf("%d searches, %d agent calls", len(search.searched()), len(fc.requests()))
	}
}
