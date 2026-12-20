package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatattach"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/vector"
)

// ---------------------------------------------------------------------------
// Wiring of the topic agent into the topic chat (chat_topic_agent_enabled):
// SendMessage end to end with a fake standard-path model (classifier, answer),
// a fake agent model (adkbridge over agentFakeClient), a counting searcher and
// the topic's files.
// ---------------------------------------------------------------------------

// The agent's events on the wire, as web/src/components/agentSteps/buildSteps.ts
// reads them.
const (
	topicAgentStartFrame = `"stage":"decision","decision":"agent_dispatch"`
	topicAgentCallFrame  = `"decision":"agent_tool_call"`
)

const topicWiringRules = "Regel: Belege werden monatlich geprüft."

type topicWiringOpts struct {
	agentOn     bool
	inlineLimit string // chat_topic_agent_inline_kb_tokens; "" = default
	files       []TopicFile
	chunks      map[string][]vector.FileChunkRow
	agent       adkbridge.ChatClient
	reg         *mcp.Registry
	settings    map[string]*string
	seeCitation bool
	executor    *codeexec.Executor
	store       Store
	failSearch  bool
	attachments chatattach.Store
	// modelErr makes the agent's model resolution fail: the agent cannot
	// be built.
	modelErr error
	// noDocument leaves the conversation of an agentOn turn without the
	// attached document that the agent needs to answer at all.
	noDocument bool
	// complex is the classifier's verdict, condensed its rewrite of a
	// follow-up question.
	complex   bool
	condensed string
	// matches is the reply of the enumeration pre-pass.
	matches string
	// replies are further replies of the standard-path model, by system prompt.
	replies map[string]string
}

type topicWiring struct {
	h          *Handler
	searches   atomic.Int32
	classifier atomic.Int32
	answers    atomic.Int32
	factcheck  atomic.Int32
	followUps  atomic.Int32
	// seeCitations is the reader's seeCitations (and seeSources) flag.
	seeCitations bool
	// docs are the conversation's documents send puts on the context.
	docs *turnDocuments

	mu       sync.Mutex
	requests []string // what the standard-path model was asked
}

// topicWiringDoc is the document attached to the conversation by default.
const topicWiringDoc = "auszug.pdf"

// topicWiringConfig serves the standard-path model and an embedder (the
// embedder has no admin-set size, as in production: the topic rules find
// the chunk table by probing).
type topicWiringConfig struct{ baseURL string }

func (s topicWiringConfig) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p1", Name: "test", APIKey: "k", BaseURL: s.baseURL}, nil
}

func (s topicWiringConfig) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "fake-model"}, {Name: "embedder", IsEmbedding: true}}, nil
}

type topicCountingSearcher struct {
	tw    *topicWiring
	chunk vector.SearchChunk
	fail  bool
}

func (s topicCountingSearcher) Search(context.Context, string, string, int, vector.SearchOptions) (*vector.SearchResult, error) {
	s.tw.searches.Add(1)
	if s.fail {
		return nil, errors.New("scripted search failure")
	}
	return &vector.SearchResult{Chunks: []vector.SearchChunk{s.chunk}}, nil
}

func (s topicCountingSearcher) ExpandNeighbors(_ context.Context, c []vector.SearchChunk, _ int, _, _ string) []vector.SearchChunk {
	return c
}

func newTopicWiring(t *testing.T, o topicWiringOpts) *topicWiring {
	t.Helper()
	tw := &topicWiring{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req parityModelRequest
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		tw.mu.Lock()
		tw.requests = append(tw.requests, string(raw))
		tw.mu.Unlock()
		if req.Stream {
			tw.answers.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			parityToken(w, "Standard answer [1].", "")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		if reply, ok := o.replies[req.Messages[0].Content]; ok {
			parityReply(w, reply)
			return
		}
		switch req.Messages[0].Content {
		case prompts.QueryClassifierPrompt("de"):
			tw.classifier.Add(1)
			parityReply(w, fmt.Sprintf(`{"isComplex":%v}`, o.complex))
		case prompts.ConversationCondenseSystem("de"):
			parityReply(w, cmp.Or(o.condensed, `{"findings":[]}`))
		case prompts.EnumerationExtractionSystem("de"):
			parityReply(w, cmp.Or(o.matches, `{"findings":[]}`))
		case prompts.FollowUpQuestionsSystem("de"):
			tw.followUps.Add(1)
			parityReply(w, "[]")
		case prompts.FactCheckSystemPrompt("de"):
			tw.factcheck.Add(1)
			parityReply(w, `{"verified":true,"score":1,"issues":[]}`)
		default:
			parityReply(w, `{"findings":[]}`)
		}
	}))
	t.Cleanup(srv.Close)

	settings := map[string]*string{
		"chat_async_turns_enabled":    strPtr("false"),
		"chat_date_awareness_enabled": strPtr("false"),
		"citation_validation_enabled": strPtr("false"),
		"factcheck_in_chat":           strPtr("false"),
	}
	if o.agentOn {
		settings["chat_topic_agent_enabled"] = strPtr("true")
	}
	if o.inlineLimit != "" {
		settings["chat_topic_agent_inline_kb_tokens"] = strPtr(o.inlineLimit)
	}
	for k, v := range o.settings {
		settings[k] = v
	}
	if o.reg == nil {
		o.reg = topicAgentRegistry(t)
	}
	if o.agent == nil {
		o.agent = &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Agent answer.")}}
	}
	if o.chunks == nil {
		o.chunks = map[string][]vector.FileChunkRow{}
	}
	if o.store == nil {
		o.store = &parityStore{}
	}
	agent := o.agent
	search := topicCountingSearcher{tw: tw, chunk: vector.SearchChunk{ID: "c1", FileID: "f9", FileName: "retrieved.md", Content: "retrieved text", Grade: ai.GradeRelevant}, fail: o.failSearch}
	opts := []HandlerOption{
		WithSiteConfigReader(&fakeSiteConfigReader{values: settings}),
		WithCorpusChunks(&fakeTopicChunks{byFile: o.chunks, tables: []int{1024, 2560}}),
		WithTopicFileLister(fakeTopicFiles{files: o.files}),
		WithTopicAgent(TopicAgentDeps{Registry: o.reg, modelFor: func(context.Context, string, string) (*adkbridge.Model, error) {
			if o.modelErr != nil {
				return nil, o.modelErr
			}
			return adkbridge.NewModel(agent, "gemma"), nil
		}}),
	}
	if o.executor != nil {
		opts = append(opts, WithCodeExecutor(o.executor))
	}
	if o.attachments != nil {
		opts = append(opts, WithAttachmentStore(o.attachments))
	}
	tw.h = NewHandler(o.store, ai.NewConfigResolver(topicWiringConfig{baseURL: srv.URL + "/v1/"}), search, opts...)
	// One token per byte keeps the inline limits readable.
	tw.h.attachTokens.countFn = func(_ context.Context, _ *ai.ResolvedConfig, _, text string) (int, error) {
		return len(text), nil
	}
	tw.seeCitations = o.seeCitation
	if o.agentOn && !o.noDocument {
		tw.docs = testTurnDocs(100_000, 200_000, doc("A1", topicWiringDoc, "Auszug", 6))
	}
	return tw
}

func (tw *topicWiring) send(t *testing.T, body sendMessageRequest) string {
	t.Helper()
	if body.ChatID == "" {
		body.ChatID = "chat1"
	}
	if body.Language == "" {
		body.Language = "de"
	}
	payload, _ := json.Marshal(body)
	r := withKBAccess(injectUser(httptest.NewRequest(http.MethodPost, "/api/kb/kb1/chat?stream=true", strings.NewReader(string(payload))), "user1"),
		"kb1", kbaccess.RoleView, kbaccess.SourcePermissions{ViewerSeeCitations: tw.seeCitations, ViewerSeeSources: tw.seeCitations})
	r.SetPathValue("id", "kb1")
	r = r.WithContext(withTurnDocuments(r.Context(), tw.docs))
	w := httptest.NewRecorder()
	tw.h.SendMessage(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	return w.Body.String()
}

// sendWithDocs runs one streaming turn that carries the documents td.
func (tw *topicWiring) sendWithDocs(t *testing.T, td *turnDocuments, message string) string {
	t.Helper()
	ctx := withTurnDocuments(kbaccess.WithAccess(
		auth.WithUser(context.Background(), &auth.Claims{ID: "user1", Role: "user"}),
		&kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1", Sources: kbaccess.SourcePermissions{ViewerSeeCitations: true}}, Role: kbaccess.RoleView}), td)
	w := httptest.NewRecorder()
	if err := tw.h.executeKBChat(tw.h.withTurnRecorders(ctx), w, kbChatInput{
		body: sendMessageRequest{Message: message, Language: "de"}, chatID: "chat1", kbID: "kb1", userID: "user1",
	}, &chatStream{w: w}); err != nil {
		t.Fatalf("executeKBChat: %v\n%s", err, w.Body.String())
	}
	return w.Body.String()
}

// sseFrames decodes every JSON data frame of an SSE body.
func topicSSEFrames(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatalf("frame %q: %v", data, err)
		}
		out = append(out, m)
	}
	return out
}

func firstSourcesFrame(t *testing.T, body string) []any {
	t.Helper()
	for _, f := range topicSSEFrames(t, body) {
		if s, ok := f["sources"]; ok {
			list, _ := s.([]any)
			return list
		}
	}
	t.Fatalf("no sources frame in:\n%s", body)
	return nil
}

func sourceNames(list []any) []string {
	var out []string
	for _, s := range list {
		m, _ := s.(map[string]any)
		name, _ := m["fileName"].(string)
		out = append(out, name)
	}
	return out
}

func storedAnswer(t *testing.T, s Store) AddMessageParams {
	t.Helper()
	var ws *wiringStore
	switch st := s.(type) {
	case *parityStore:
		ws = &st.wiringStore
	case *topicRoleStore:
		ws = &st.wiringStore
	}
	var answers []AddMessageParams
	for _, p := range ws.added {
		if p.Role == "ai" {
			answers = append(answers, p)
		}
	}
	if len(answers) != 1 {
		t.Fatalf("stored %d answers, want 1: %+v", len(answers), ws.added)
	}
	return answers[0]
}

func firstAgentRequest(t *testing.T, fc interface{ requests() []ai.ChatRequest }) ai.ChatRequest {
	t.Helper()
	reqs := fc.requests()
	if len(reqs) == 0 {
		t.Fatal("the agent model was never called")
	}
	return reqs[0]
}

func requestJSON(req ai.ChatRequest) string {
	raw, _ := json.Marshal(req)
	return string(raw)
}

func smallTopic() ([]TopicFile, map[string][]vector.FileChunkRow) {
	return []TopicFile{{ID: "f1", Name: "regeln.pdf"}},
		map[string][]vector.FileChunkRow{"f1": {{Content: topicWiringRules}}}
}

// R3: with the flag off the turn takes the standard path — classifier and
// search run, the agent never does, no agent step is emitted.
func TestTopicAgentOffIsUnchanged(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{}
	tw := newTopicWiring(t, topicWiringOpts{files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})

	if tw.classifier.Load() == 0 || tw.searches.Load() == 0 {
		t.Fatalf("standard path skipped: classifier=%d searches=%d", tw.classifier.Load(), tw.searches.Load())
	}
	if n := len(fc.requests()); n != 0 {
		t.Fatalf("agent model called %d times with the flag off", n)
	}
	if strings.Contains(out, "topic_agent") {
		t.Fatalf("agent step in a flag-off turn:\n%s", out)
	}
	if !strings.Contains(out, "Standard answer") {
		t.Fatalf("no standard answer:\n%s", out)
	}
}

// A small topic is answered from its inlined rules: no search, no
// classifier, the opening sources are the rule files and the attached document, and the agent's
// instruction carries the rule text.
func TestTopicAgentOnSkipsRetrieval(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Monatlich [1].")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})

	if tw.searches.Load() != 0 || tw.classifier.Load() != 0 || tw.answers.Load() != 0 {
		t.Fatalf("standard path ran: searches=%d classifier=%d answers=%d", tw.searches.Load(), tw.classifier.Load(), tw.answers.Load())
	}
	if got := sourceNames(firstSourcesFrame(t, out)); !slices.Equal(got, []string{"regeln.pdf", topicWiringDoc}) {
		t.Fatalf("opening sources = %v, want the rules and the document", got)
	}
	reqs := fc.requests()
	if len(reqs) == 0 || !strings.Contains(requestJSON(reqs[0]), topicWiringRules) {
		t.Fatalf("agent instruction lacks the rules: %v", reqs)
	}
	if !strings.Contains(requestJSON(reqs[0]), "step by step with tools") {
		t.Fatal("agent instruction lacks the agent block")
	}
	if !strings.Contains(out, "Monatlich [1].") {
		t.Fatalf("agent answer not streamed:\n%s", out)
	}
	if got := storedAnswer(t, tw.h.store).Content; got != "Monatlich [1]." {
		t.Fatalf("stored content = %q", got)
	}
}

// R8: an inlined rule file's whole text stays in the prompt; the streamed
// and stored source carries a capped snippet.
func TestTopicAgentCapsInlineSources(t *testing.T) {
	long := strings.Repeat("Regel ", 400) // 2400 runes
	files := []TopicFile{{ID: "f1", Name: "regeln.pdf"}}
	chunks := map[string][]vector.FileChunkRow{"f1": {{Content: long}}}
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Ok [1].")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt?"})

	src := firstSourcesFrame(t, out)
	if len(src) != 2 {
		t.Fatalf("sources = %v", src)
	}
	content, _ := src[0].(map[string]any)["content"].(string)
	if n := utf8.RuneCountInString(content); n > librarySourceSnippetRunes+1 {
		t.Fatalf("streamed source content has %d runes, want ≤ %d", n, librarySourceSnippetRunes+1)
	}
	stored := storedAnswer(t, tw.h.store).Sources
	if len(stored) != 2 || utf8.RuneCountInString(stored[0].Content) > librarySourceSnippetRunes+1 {
		t.Fatalf("stored source not capped: %d sources", len(stored))
	}
	if !strings.Contains(requestJSON(firstAgentRequest(t, fc)), long) {
		t.Fatal("prompt lost the full rule text")
	}
}

// R8: a reader without seeCitations gets neither the inlined rule sources
// nor citation markers on the agent path, as on the standard path.
func TestTopicAgentHidesSourcesWithoutSeeCitations(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Monatlich [1].")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: false})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})

	// The reader's own attachment is no topic source; it stays visible.
	if got := sourceNames(firstSourcesFrame(t, out)); !slices.Equal(got, []string{topicWiringDoc}) {
		t.Fatalf("restricted reader got sources %v", got)
	}
	if strings.Contains(out, "regeln.pdf") || strings.Contains(out, "[1]") || strings.Contains(out, topicWiringRules) {
		t.Fatalf("restricted reader sees attribution:\n%s", out)
	}
	if !strings.Contains(out, "Monatlich") {
		t.Fatalf("answer missing:\n%s", out)
	}
}

// A topic over the inline limit inlines nothing: only the attached document in
// the opening frame, kb_search offered. The chunks kb_search returned become numbered
// sources after the turn's own, streamed and stored.
func TestTopicAgentLargeTopicNoInline(t *testing.T) {
	files, chunks := smallTopic()
	reg := mcp.NewRegistry()
	schema := json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}}}`)
	reg.RegisterBuiltin(mcp.Tool{Name: "kb_search", Description: "search", InputSchema: schema, Origin: "builtin",
		Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) {
			return mcp.ToolResult{Chunks: []mcp.ResultChunk{{ID: "k1", FileID: "f1", FileName: "regeln.pdf", Content: "Belege monatlich"}}}, nil
		})})
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		topicToolTurn("call-1", "kb_search", `{"query":"Belege"}`),
		agentTextTurn("Monatlich [2]."),
	}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, inlineLimit: "5", files: files, chunks: chunks, agent: fc, reg: reg, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})

	if got := sourceNames(firstSourcesFrame(t, out)); !slices.Equal(got, []string{topicWiringDoc}) {
		t.Fatalf("opening sources = %v, want only the document", got)
	}
	reqs := fc.requests()
	if len(reqs) < 2 || !slices.Contains(toolNames(reqs[0]), "kb_search") {
		t.Fatalf("kb_search not offered: %v", reqs)
	}
	if strings.Contains(requestJSON(reqs[0]), topicWiringRules) {
		t.Fatal("a topic over the limit was inlined")
	}
	if !strings.Contains(requestJSON(reqs[1]), `\"source\":2`) {
		t.Fatalf("kb_search result carries no source number: %s", requestJSON(reqs[1]))
	}
	var last []any
	for _, f := range topicSSEFrames(t, out) {
		if s, ok := f["sources"].([]any); ok {
			last = s
		}
	}
	if got := sourceNames(last); !slices.Equal(got, []string{topicWiringDoc, "regeln.pdf"}) {
		t.Fatalf("final sources = %v, want the document and the searched chunk", got)
	}
	stored := storedAnswer(t, tw.h.store).Sources
	if len(stored) != 2 || stored[1].Index != 2 || stored[1].Content != "Belege monatlich" {
		t.Fatalf("stored sources = %+v", stored)
	}
	if tw.searches.Load() != 0 {
		t.Fatal("the standard search ran")
	}
}

// A reformat follow-up goes to the agent, not to the transform route.
func TestTopicAgentReformatTurnGoesToAgent(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("| a | b |")}}
	store := &parityStore{history: []MessageRow{{ID: parityParent, ChatID: "chat1", Role: "ai", Content: "Vorherige Antwort."}}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true, store: store})
	out := tw.send(t, sendMessageRequest{Message: "kannst du das als Tabelle erstellen?", ParentMessageID: parityParent})

	if len(fc.requests()) == 0 {
		t.Fatal("agent did not run")
	}
	if strings.Contains(out, "transform_followup") {
		t.Fatalf("transform route ran:\n%s", out)
	}
	if !strings.Contains(requestJSON(firstAgentRequest(t, fc)), "Vorherige Antwort.") {
		t.Fatal("agent did not see the previous answer")
	}
}

// failingAgentClient serves its scripted turns, then fails every call.
type failingAgentClient struct{ *agentFakeClient }

func (f failingAgentClient) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	f.mu.Lock()
	done := len(f.turns) == 0
	f.mu.Unlock()
	if done {
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()
		return nil, errors.New("scripted agent model failure")
	}
	return f.agentFakeClient.StreamChatCompletion(ctx, req)
}

// An agent that cannot be built (here: its model does not resolve) has
// emitted nothing, so the turn is answered on the standard path, with the
// question stored once.
func TestTopicAgentFallbackWhenAgentCannotBeBuilt(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{}
	before := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback"))
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		modelErr: errors.New("no model")})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})

	if len(fc.requests()) != 0 {
		t.Fatalf("agent model called %d times", len(fc.requests()))
	}
	if !strings.Contains(out, "Standard answer") || tw.answers.Load() != 1 {
		t.Fatalf("standard path did not answer:\n%s", out)
	}
	if strings.Contains(out, topicAgentStartFrame) || strings.Contains(out, topicAgentCallFrame) || strings.Contains(out, `"error"`) {
		t.Fatalf("fallback leaked agent steps or an error:\n%s", out)
	}
	if n := strings.Count(out, "data: [DONE]"); n != 1 {
		t.Fatalf("[DONE] written %d times", n)
	}
	ans := storedAnswer(t, tw.h.store)
	for _, s := range ans.Trajectory {
		if s.Decision == "agent_dispatch" || s.Decision == "agent_tool_call" {
			t.Fatalf("stored agent step after fallback: %+v", s)
		}
	}
	if users := storedQuestions(tw); users != 1 {
		t.Fatalf("stored %d questions, want 1", users)
	}
	if got := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback")) - before; got != 1 {
		t.Fatalf("fallback metric delta = %v, want 1", got)
	}
}

// R15: once the agent started (start step emitted), a model failure ends the
// turn like a failed stream: error frame and [DONE], no standard answer, the
// question stored once.
func TestTopicAgentModelErrorAfterStartEndsTurn(t *testing.T) {
	files, chunks := smallTopic()
	fc := failingAgentClient{&agentFakeClient{turns: [][]ai.StreamChunk{
		topicToolTurn("call-1", "kb_search", `{"query":"Belege"}`),
	}}}
	beforeFallback := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback"))
	beforeError := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("error"))
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		reg: kbSearchRegistry("agentchunk.pdf", "Agent chunk")})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})

	start := strings.Index(out, topicAgentStartFrame)
	step := strings.Index(out, topicAgentCallFrame)
	fail := strings.Index(out, `"error":"failed to run AI stream"`)
	if start < 0 || step < 0 || fail < 0 || !(start < step && step < fail) {
		t.Fatalf("want start step, tool step, error frame in order (%d, %d, %d):\n%s", start, step, fail, out)
	}
	if !strings.HasSuffix(out, "data: [DONE]\n\n") || strings.Count(out, "data: [DONE]") != 1 {
		t.Fatalf("turn not ended once:\n%s", out)
	}
	if strings.Contains(out, "Standard answer") || tw.answers.Load() != 0 || tw.searches.Load() != 0 {
		t.Fatalf("fell back after the agent started:\n%s", out)
	}
	if users := storedQuestions(tw); users != 1 {
		t.Fatalf("stored %d questions, want 1", users)
	}
	if got := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback")) - beforeFallback; got != 0 {
		t.Fatalf("fallback metric delta = %v, want 0", got)
	}
	if got := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("error")) - beforeError; got != 1 {
		t.Fatalf("error metric delta = %v, want 1", got)
	}
}

// An empty answer is asked once more; that answer streams and is stored once.
func TestTopicAgentEmptyAnswerRetryIsStoredOnce(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{emptyTurn(), agentTextTurn("Belege sind Pflicht.")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})
	if strings.Count(out, "Belege sind Pflicht.") != 1 || strings.Contains(out, `"error"`) || strings.Count(out, "data: [DONE]") != 1 {
		t.Fatalf("answer not streamed once:\n%s", out)
	}
	if n := strings.Count(out, topicAgentStartFrame); n != 1 {
		t.Fatalf("start steps = %d, want 1", n)
	}
	if got := storedAnswer(t, tw.h.store).Content; got != "Belege sind Pflicht." {
		t.Fatalf("stored answer = %q", got)
	}
	if n := len(tw.h.store.(*parityStore).added); n != 2 || storedQuestions(tw) != 1 {
		t.Fatalf("stored %d messages (%d questions), want one question and one answer", n, storedQuestions(tw))
	}
}

// Empty twice: exactly one retry, then the error frame.
func TestTopicAgentEmptyTwiceEndsWithError(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{emptyTurn(), emptyTurn(), agentTextTurn("dritter Versuch")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})
	if n := len(fc.requests()); n != 2 {
		t.Fatalf("model calls = %d, want 2", n)
	}
	if !strings.Contains(out, `"error":"failed to run AI stream"`) || !strings.HasSuffix(out, "data: [DONE]\n\n") || strings.Count(out, "data: [DONE]") != 1 {
		t.Fatalf("turn not ended with an error:\n%s", out)
	}
	if tw.answers.Load() != 0 || storedQuestions(tw) != 1 {
		t.Fatalf("standard answers = %d, questions = %d", tw.answers.Load(), storedQuestions(tw))
	}
}

// A preamble followed by two empty responses is a mid-stream failure, not an
// answer.
func TestTopicAgentPreambleThenEmptyEndsWithError(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		preambleToolTurn("call-1", "Ich suche."), emptyTurn(), emptyTurn(), agentTextTurn("dritter Versuch"),
	}}
	before := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("error"))
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		reg: kbSearchRegistry("agentchunk.pdf", "Agent chunk")})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})
	if n := len(fc.requests()); n != 3 {
		t.Fatalf("model calls = %d, want 3", n)
	}
	if strings.Count(out, "Ich suche.") != 1 || !strings.Contains(out, `"error":"failed to run AI stream"`) || strings.Count(out, "data: [DONE]") != 1 {
		t.Fatalf("turn not ended with one error:\n%s", out)
	}
	if tw.answers.Load() != 0 || storedQuestions(tw) != 1 {
		t.Fatalf("standard answers = %d, questions = %d", tw.answers.Load(), storedQuestions(tw))
	}
	if got := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("error")) - before; got != 1 {
		t.Fatalf("error metric delta = %v, want 1", got)
	}
}

func storedQuestions(tw *topicWiring) int {
	users := 0
	for _, p := range tw.h.store.(*parityStore).added {
		if p.Role == "user" {
			users++
		}
	}
	return users
}

// An amount no code printed gets the note, streamed last and stored.
func TestTopicAgentNoteIsPersisted(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Die Summe beträgt 1.234,56 €.")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Wie hoch ist die Summe?"})

	const note = "\n\n⚠ Nicht per Code berechnet: 1.234,56 €"
	var last string
	for _, f := range topicSSEFrames(t, out) {
		if c, ok := f["content"].(string); ok {
			last = c
		}
	}
	if last != note {
		t.Fatalf("last content frame = %q, want the note", last)
	}
	if got := storedAnswer(t, tw.h.store).Content; !strings.HasSuffix(got, note) {
		t.Fatalf("stored content = %q", got)
	}
}

// Without an executor code_exec is not offered, and the turn still answers.
func TestTopicAgentWithoutSandbox(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Ohne Rechnung.")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		settings: map[string]*string{"chat_code_exec_enabled": strPtr("true")}})
	out := tw.send(t, sendMessageRequest{Message: "Wie hoch ist die Summe?"})

	if slices.Contains(toolNames(firstAgentRequest(t, fc)), "code_exec") {
		t.Fatal("code_exec offered without a sandbox")
	}
	if !strings.Contains(out, `"aiMessageId"`) {
		t.Fatalf("turn did not finish:\n%s", out)
	}
}

// With an executor and the switch on, code_exec is offered and the
// instruction lists the sandbox files.
func TestTopicAgentWithSandboxOffersCode(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Gerechnet.")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		executor: codeexec.NewExecutor(nil, nil, nil, nil),
		settings: map[string]*string{"chat_code_exec_enabled": strPtr("true")}})
	tw.send(t, sendMessageRequest{Message: "Wie hoch ist die Summe?"})

	if !slices.Contains(toolNames(firstAgentRequest(t, fc)), "code_exec") {
		t.Fatal("code_exec not offered with a sandbox")
	}
}

// The agent reads the attached documents the way the standard answer does
// (shapeAnswer's documents block) plus the sandbox manifest.
func TestTopicAgentSeesAttachmentText(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Gelesen [2].")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		executor: codeexec.NewExecutor(nil, nil, nil, nil),
		settings: map[string]*string{"chat_code_exec_enabled": strPtr("true")}})
	td := testTurnDocs(100_000, 200_000, doc("A1", "kontoauszug.pdf", "Buchung Miete 700,00", 10))
	ctx := withTurnDocuments(kbaccess.WithAccess(
		auth.WithUser(context.Background(), &auth.Claims{ID: "user1", Role: "user"}),
		&kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1", Sources: kbaccess.SourcePermissions{ViewerSeeCitations: true}}, Role: kbaccess.RoleView}), td)
	ctx = tw.h.withTurnRecorders(ctx)
	w := httptest.NewRecorder()
	if err := tw.h.executeKBChat(ctx, w, kbChatInput{
		body: sendMessageRequest{Message: "Was steht im Auszug?", Language: "de"}, chatID: "chat1", kbID: "kb1", userID: "user1",
	}, &chatStream{w: w}); err != nil {
		t.Fatalf("executeKBChat: %v\n%s", err, w.Body.String())
	}
	first := requestJSON(firstAgentRequest(t, fc))
	want := renderDocuments("en", td.all)
	raw, _ := json.Marshal(want)
	if !strings.Contains(first, strings.Trim(string(raw), `"`)) {
		t.Fatalf("agent request lacks the documents block:\n%s", first)
	}
	if !strings.Contains(first, "/work/in/A1_kontoauszug.pdf.md") {
		t.Fatalf("agent request lacks the manifest:\n%s", first)
	}
	if got := sourceNames(firstSourcesFrame(t, w.Body.String())); !slices.Equal(got, []string{"regeln.pdf", "kontoauszug.pdf"}) {
		t.Fatalf("sources = %v, want the rules then the attachment", got)
	}
}

// topicRoleStore answers the chat's role prompt (the role the chat was
// started in), which differs from the topic's active role.
type topicRoleStore struct{ parityStore }

func (s *topicRoleStore) GetChatSystemPrompt(_ context.Context, _, chatID string) (*string, error) {
	p := "ROLLE X: Du prüfst Reisekosten."
	if chatID != "chat1" {
		p = "AKTIVE ROLLE"
	}
	return &p, nil
}

func (s *topicRoleStore) GetKBSystemPrompt(context.Context, string) (*string, error) {
	p := "AKTIVE ROLLE"
	return &p, nil
}

func TestTopicAgentUsesChatRole(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Ok.")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true, store: &topicRoleStore{}})
	tw.send(t, sendMessageRequest{Message: "Was gilt?"})

	first := requestJSON(firstAgentRequest(t, fc))
	if !strings.Contains(first, "ROLLE X: Du prüfst Reisekosten.") || strings.Contains(first, "AKTIVE ROLLE") {
		t.Fatalf("agent instruction does not carry the chat's role:\n%s", first)
	}
}

// The agent's tool steps reach the stream and the stored trajectory once
// the answer starts, in order, before the answer text.
func TestTopicAgentStepsPrecedeAnswer(t *testing.T) {
	files, chunks := smallTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		topicToolTurn("call-1", "calculator", `{"expression":"1+1"}`),
		agentTextTurn("Zwei."),
	}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was ist 1+1?"})

	start := strings.Index(out, topicAgentStartFrame+`,"reason":"Agent prüft die Dokumente"`)
	step := strings.Index(out, topicAgentCallFrame)
	answer := strings.Index(out, `"content":"Zwei."`)
	sources := strings.Index(out, `"sources"`)
	if start < 0 || step < 0 || answer < 0 || !(sources < start && start < step && step < answer) {
		t.Fatalf("order sources=%d start=%d step=%d answer=%d:\n%s", sources, start, step, answer, out)
	}
	var steps []string
	for _, s := range storedAnswer(t, tw.h.store).Trajectory {
		steps = append(steps, s.Stage+"/"+s.Decision)
	}
	want := []string{"decision/agent_dispatch", "decision/agent_tool_call", "decision/agent_tool_call_result", AgentWorkedStage + "/"}
	if !slices.Equal(steps, want) {
		t.Fatalf("stored steps = %v, want %v", steps, want)
	}
}

// kbSearchRegistry has kb_search (one chunk of file name, text content) and
// calculator.
func kbSearchRegistry(name, content string) *mcp.Registry {
	reg := mcp.NewRegistry()
	schema := json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}}}`)
	reg.RegisterBuiltin(mcp.Tool{Name: "kb_search", Description: "search", InputSchema: schema, Origin: "builtin",
		Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) {
			return mcp.ToolResult{Chunks: []mcp.ResultChunk{{ID: "k1", FileID: "f7", FileName: name, Content: content}}}, nil
		})})
	return reg
}

// mixedTopicTurn: inlined rules (long) plus one kb_search chunk, then the
// answer citing it.
func mixedTopicTurn(t *testing.T) (*topicWiring, string, string) {
	t.Helper()
	long := strings.Repeat("Regel ", 400)
	files := []TopicFile{{ID: "f1", Name: "regeln.pdf"}}
	chunks := map[string][]vector.FileChunkRow{"f1": {{Content: long}}}
	chunkText := strings.Repeat("Handbuch ", 100) // 900 runes, over the inline cap
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		topicToolTurn("call-1", "kb_search", `{"query":"Belege"}`),
		agentTextTurn("Monatlich [3]."),
	}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		reg: kbSearchRegistry("handbuch.pdf", chunkText)})
	return tw, tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"}), chunkText
}

// R13: the full source list (rules + retrieved chunk) reaches the client
// before the answer text that cites it, since the web client applies a
// sources frame with the next content frame.
func TestTopicAgentSourcesFrameBeforeCitingText(t *testing.T) {
	_, out, _ := mixedTopicTurn(t)
	sawFull := false
	for _, f := range topicSSEFrames(t, out) {
		if s, ok := f["sources"].([]any); ok && slices.Equal(sourceNames(s), []string{"regeln.pdf", topicWiringDoc, "handbuch.pdf"}) {
			sawFull = true
		}
		if _, ok := f["content"]; ok {
			if !sawFull {
				t.Fatalf("content before the full sources frame:\n%s", out)
			}
			return
		}
	}
	t.Fatalf("no content frame:\n%s", out)
}

// Mixed sources: rules are 1 (capped), the document 2, the retrieved chunk is 3 with its
// content as the standard path keeps a KB chunk (uncapped).
func TestTopicAgentMixedSources(t *testing.T) {
	tw, _, chunkText := mixedTopicTurn(t)
	stored := storedAnswer(t, tw.h.store).Sources
	if len(stored) != 3 {
		t.Fatalf("stored sources = %+v", stored)
	}
	if stored[0].Index != 1 || stored[0].FileName != "regeln.pdf" || utf8.RuneCountInString(stored[0].Content) > librarySourceSnippetRunes+1 {
		t.Fatalf("rules source = %+v", stored[0])
	}
	if stored[2].Index != 3 || stored[2].FileName != "handbuch.pdf" || stored[2].Content != chunkText {
		t.Fatalf("retrieved source = %+v", stored[2])
	}
}

// R14: the judges that read only the KB context (factcheck here) skip an
// agent turn; follow-up questions still run. The flag-off turn shows the
// counter works.
func TestTopicAgentSkipsKBJudges(t *testing.T) {
	files, chunks := smallTopic()
	on := map[string]*string{"factcheck_in_chat": strPtr("true")}
	off := newTopicWiring(t, topicWiringOpts{files: files, chunks: chunks, seeCitation: true, settings: on})
	off.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})
	waitFor(t, func() bool { return off.factcheck.Load() > 0 }, "factcheck on a standard turn")

	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Monatlich [1].")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true, settings: on})
	tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})
	if tw.factcheck.Load() != 0 {
		t.Fatal("factcheck judged an agent turn")
	}
	if tw.followUps.Load() == 0 {
		t.Fatal("follow-up questions skipped on an agent turn")
	}
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func twoFileTopic() ([]TopicFile, map[string][]vector.FileChunkRow) {
	return []TopicFile{{ID: "f1", Name: "regeln.pdf"}, {ID: "f2", Name: "anhang.pdf", Partial: true}},
		map[string][]vector.FileChunkRow{"f1": {{Content: topicWiringRules}}, "f2": {{Content: "Anhang"}}}
}

// R12b: a selection leaving out a topic file is served by the standard path.
func TestTopicAgentBypassedForSelectedFiles(t *testing.T) {
	files, chunks := twoFileTopic()
	fc := &agentFakeClient{}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?", SelectedFileIDs: []string{"f1"}})
	if len(fc.requests()) != 0 || !strings.Contains(out, "Standard answer") {
		t.Fatalf("agent ran on a narrowed-selection turn (%d calls):\n%s", len(fc.requests()), out)
	}
}

// R12b: the web client always sends the selected files; a selection of
// every topic file (any order, duplicates, unknown extras) keeps agent mode.
func TestTopicAgentKeptWhenEveryFileSelected(t *testing.T) {
	files, chunks := twoFileTopic()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Agent answer.")}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?", SelectedFileIDs: []string{"f2", "x9", "f1", "f2"}})
	if len(fc.requests()) == 0 || tw.searches.Load() != 0 || !strings.Contains(out, "Agent answer.") {
		t.Fatalf("agent mode dropped for a full selection:\n%s", out)
	}
}

// R12: a document comparison run is served by the comparison orchestrator.
func TestTopicAgentBypassedForComparison(t *testing.T) {
	files, chunks := smallTopic()
	store := chatattach.NewInMemoryStore(time.Hour)
	id, err := store.Put(context.Background(), chatattach.Attachment{UserID: "user1", KbID: "kb1", Sections: []string{"Section A"}})
	if err != nil {
		t.Fatal(err)
	}
	fc := &agentFakeClient{}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		attachments: store, settings: map[string]*string{"chat_compare_enabled": strPtr("true")}})
	out := tw.send(t, sendMessageRequest{Message: "Bitte vergleichen", AttachmentID: id, ComparisonModes: []string{"contradiction"}})
	if len(fc.requests()) != 0 {
		t.Fatalf("agent ran on a comparison turn:\n%s", out)
	}
	if !strings.Contains(out, "comparisonFindings") {
		t.Fatalf("comparison did not run:\n%s", out)
	}
}

// cancellingAgentClient cancels the turn on its first call and fails.
type cancellingAgentClient struct {
	*agentFakeClient
	cancel context.CancelFunc
}

func (c cancellingAgentClient) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	c.mu.Unlock()
	c.cancel()
	return nil, context.Canceled
}

// A turn cancelled before the agent's first token ends; it is not answered
// again on the standard path.
func TestTopicAgentCancelledBeforeFirstTokenDoesNotFallBack(t *testing.T) {
	files, chunks := smallTopic()
	ctx, cancel := context.WithCancel(kbaccess.WithAccess(
		auth.WithUser(context.Background(), &auth.Claims{ID: "user1", Role: "user"}),
		&kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1", Sources: kbaccess.SourcePermissions{ViewerSeeCitations: true}}, Role: kbaccess.RoleView}))
	defer cancel()
	fc := cancellingAgentClient{&agentFakeClient{}, cancel}
	before := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback"))
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true})
	w := httptest.NewRecorder()
	_ = tw.h.executeKBChat(tw.h.withTurnRecorders(withTurnDocuments(ctx, tw.docs)), w, kbChatInput{
		body: sendMessageRequest{Message: "Was gilt?", Language: "de"}, chatID: "chat1", kbID: "kb1", userID: "user1",
	}, &chatStream{w: w})
	out := w.Body.String()
	if tw.answers.Load() != 0 || tw.searches.Load() != 0 {
		t.Fatalf("standard path ran after a cancel: answers=%d searches=%d", tw.answers.Load(), tw.searches.Load())
	}
	if !strings.Contains(out, `"error":"AI stream interrupted"`) || !strings.HasSuffix(out, "data: [DONE]\n\n") {
		t.Fatalf("turn not ended:\n%s", out)
	}
	if got := testutil.ToFloat64(observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback")) - before; got != 0 {
		t.Fatalf("cancel counted as fallback")
	}
}

// A standard-path error after a fallback goes into the already started SSE
// stream (error frame + [DONE]), not into an HTTP 500 body.
func TestTopicAgentFallbackPipelineErrorStaysInStream(t *testing.T) {
	files, chunks := smallTopic()
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: &agentFakeClient{}, seeCitation: true,
		failSearch: true, modelErr: errors.New("no model")})
	out := tw.send(t, sendMessageRequest{Message: "Was gilt für Belege und Quittungen?"})
	if !strings.Contains(out, `"error":"failed to prepare context"`) || !strings.HasSuffix(out, "data: [DONE]\n\n") {
		t.Fatalf("pipeline error not in the stream:\n%s", out)
	}
}
