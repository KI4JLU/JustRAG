package adkbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/mcp"
)

// fakeClient replays scripted turns and records every request it saw.
type fakeClient struct {
	mu    sync.Mutex
	turns [][]ai.StreamChunk
	reqs  []ai.ChatRequest
}

func (f *fakeClient) next(req ai.ChatRequest) []ai.StreamChunk {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if len(f.turns) == 0 {
		return []ai.StreamChunk{{Content: "(no more turns)", FinishReason: "stop", Done: true}}
	}
	t := f.turns[0]
	f.turns = f.turns[1:]
	return t
}

func (f *fakeClient) ChatCompletion(_ context.Context, req *ai.ChatRequest) (*ai.ChatResponse, error) {
	var ch ai.ChatChoice
	for _, c := range f.next(*req) {
		ch.Message.Content += c.Content
		ch.Message.ReasoningContent += c.ReasoningContent
		for _, d := range c.ToolCallDeltas {
			ch.Message.ToolCalls = append(ch.Message.ToolCalls, ai.ToolCall{ID: d.ID, Type: "function",
				Function: ai.ToolCallFunction{Name: d.Name, Arguments: d.Arguments}})
		}
		if c.FinishReason != "" {
			ch.FinishReason = c.FinishReason
		}
	}
	return &ai.ChatResponse{Choices: []ai.ChatChoice{ch}, Usage: ai.ChatUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}}, nil
}

func (f *fakeClient) StreamChatCompletion(_ context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	chunks := f.next(req)
	ch := make(chan ai.StreamChunk, len(chunks))
	for _, c := range chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

func (f *fakeClient) requests() []ai.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ai.ChatRequest(nil), f.reqs...)
}

// toolTurn streams a tool call split across two deltas, as vLLM does.
func toolTurn(id, name, args string) []ai.StreamChunk {
	half := len(args) / 2
	return []ai.StreamChunk{
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: name, Arguments: args[:half]}}},
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, Arguments: args[half:]}}},
		{FinishReason: "tool_calls", Done: true},
	}
}

func TestStreamingAggregatesThoughtTextAndCalls(t *testing.T) {
	fc := &fakeClient{turns: [][]ai.StreamChunk{{
		{ReasoningContent: "let me "},
		{ReasoningContent: "think"},
		{Content: "Hal"},
		{Content: "lo"},
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, Name: "kb_search", Arguments: `{"query":`}}},
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, Arguments: `"x"}`}}},
		{FinishReason: "tool_calls", Done: true},
	}}}
	m := NewModel(fc, "gemma")
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}

	var partials int
	var final *model.LLMResponse
	for resp, err := range m.GenerateContent(context.Background(), req, true) {
		if err != nil {
			t.Fatal(err)
		}
		if resp.Partial {
			partials++
			continue
		}
		final = resp
	}
	if partials != 4 {
		t.Fatalf("partials = %d, want 4 (2 thought + 2 text)", partials)
	}
	if final == nil || !final.TurnComplete {
		t.Fatal("no complete final response")
	}
	parts := final.Content.Parts
	if len(parts) != 3 || !parts[0].Thought || parts[0].Text != "let me think" || parts[1].Text != "Hallo" {
		t.Fatalf("unexpected parts: %+v", parts)
	}
	fcall := parts[2].FunctionCall
	if fcall == nil || fcall.Name != "kb_search" || fcall.Args["query"] != "x" || fcall.ID == "" {
		t.Fatalf("function call not assembled: %+v", fcall)
	}
}

func TestBuildRequestMapsSystemToolsSchemaAndHistory(t *testing.T) {
	temp := float32(0.2)
	req := &model.LLMRequest{
		Contents: []*genai.Content{
			genai.NewContentFromText("frage", genai.RoleUser),
			{Role: genai.RoleModel, Parts: []*genai.Part{
				{Text: "secret thoughts", Thought: true},
				{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "kb_search", Args: map[string]any{"query": "q"}}},
			}},
			{Role: genai.RoleUser, Parts: []*genai.Part{
				{FunctionResponse: &genai.FunctionResponse{ID: "c1", Name: "kb_search", Response: map[string]any{"result": "r"}}},
			}},
		},
		Config: &genai.GenerateContentConfig{
			SystemInstruction: genai.NewContentFromText("sys", "system"),
			Temperature:       &temp,
			ResponseSchema:    &genai.Schema{Type: genai.TypeObject, Properties: map[string]*genai.Schema{"verdict": {Type: genai.TypeString}}},
			Tools: []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{{
				Name: "kb_search", Description: "d", ParametersJsonSchema: json.RawMessage(`{"type":"object"}`),
			}}}},
			ThinkingConfig: &genai.ThinkingConfig{IncludeThoughts: true},
		},
	}
	got, err := NewModel(&fakeClient{}, "gemma").buildRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	roles := []string{}
	for _, m := range got.Messages {
		roles = append(roles, m.Role)
	}
	if strings.Join(roles, ",") != "system,user,assistant,tool" {
		t.Fatalf("roles = %v", roles)
	}
	if got.Messages[2].Content != "" || len(got.Messages[2].ToolCalls) != 1 {
		t.Fatalf("thoughts must not be replayed; tool call must be: %+v", got.Messages[2])
	}
	if got.Messages[3].ToolCallID != "c1" {
		t.Fatalf("tool response not paired: %+v", got.Messages[3])
	}
	if got.Temperature == nil || *got.Temperature != 0.2 {
		t.Fatalf("temperature = %v, want 0.2", got.Temperature)
	}
	if got.ResponseFormat == nil || got.ResponseFormat.Type != "json_schema" ||
		!strings.Contains(string(got.ResponseFormat.JSONSchema.Schema), `"type":"object"`) {
		t.Fatalf("schema not lower-cased JSON schema: %+v", got.ResponseFormat)
	}
	if len(got.Tools) != 1 || got.ChatTemplateKwargs["enable_thinking"] != true || got.ReasoningEffort == "" {
		t.Fatalf("tools/thinking not mapped: tools=%d kwargs=%v effort=%q", len(got.Tools), got.ChatTemplateKwargs, got.ReasoningEffort)
	}
}

func newRunner(t *testing.T, fc *fakeClient, tools []tool.Tool, svc session.Service) *runner.Runner {
	t.Helper()
	a, err := llmagent.New(llmagent.Config{
		Name:        "kb_agent",
		Model:       NewModel(fc, "gemma"),
		Instruction: "Answer from the knowledge base.",
		Tools:       tools,
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "justrag", Agent: a, SessionService: svc, AutoCreateSession: true})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func fakeSearch(calls *int) DispatchFunc {
	return func(_ context.Context, _ string, _ string, _ json.RawMessage) (mcp.ToolResult, error) {
		*calls++
		return mcp.ToolResult{Text: "Die Mensa öffnet um 11 Uhr. [1]"}, nil
	}
}

func run(t *testing.T, r *runner.Runner, sid string, msg *genai.Content) []*session.Event {
	t.Helper()
	var evs []*session.Event
	for ev, err := range r.Run(WithScope(context.Background(), Scope{UserID: "u1", KBID: "kb", Role: "edit", Capabilities: kbaccess.Capabilities{SeeSources: true, AddSources: true}}), "u1", sid, msg, agent.RunConfig{StreamingMode: agent.StreamingModeSSE}) {
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		evs = append(evs, ev)
	}
	return evs
}

func finalText(evs []*session.Event) string {
	for i := len(evs) - 1; i >= 0; i-- {
		ev := evs[i]
		if ev.Partial || ev.Content == nil {
			continue
		}
		for _, p := range ev.Content.Parts {
			if p.Text != "" && !p.Thought {
				return p.Text
			}
		}
	}
	return ""
}

func TestAgentToolLoopEndToEnd(t *testing.T) {
	fc := &fakeClient{turns: [][]ai.StreamChunk{
		toolTurn("call_1", "kb_search", `{"query":"Mensa"}`),
		{{Content: "Die Mensa öffnet um 11 Uhr [1]."}, {FinishReason: "stop", Done: true}},
	}}
	calls := 0
	search := NewTool(ToolSpec{Name: "kb_search", Description: "search", InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}}}`)}, fakeSearch(&calls))
	r := newRunner(t, fc, []tool.Tool{search}, session.InMemoryService())

	evs := run(t, r, "s1", genai.NewContentFromText("Wann öffnet die Mensa?", genai.RoleUser))
	if calls != 1 {
		t.Fatalf("tool calls = %d", calls)
	}
	if got := finalText(evs); !strings.Contains(got, "11 Uhr") {
		t.Fatalf("final text = %q", got)
	}
	reqs := fc.requests()
	if len(reqs) != 2 {
		t.Fatalf("model rounds = %d", len(reqs))
	}
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if last.Role != "tool" || last.ToolCallID != "call_1" || !strings.Contains(last.Content, "11 Uhr") {
		t.Fatalf("tool result not fed back: %+v", last)
	}
}

// TestApprovalPausesAndResumes is the "approval: always" policy: the tool
// must not run until the user confirms on a follow-up turn.
func TestApprovalPausesAndResumes(t *testing.T) {
	fc := &fakeClient{turns: [][]ai.StreamChunk{
		toolTurn("call_1", "confluence_import", `{"spaceKey":"HRZ"}`),
		{{Content: "Import gestartet."}, {FinishReason: "stop", Done: true}},
	}}
	calls := 0
	imp := NewTool(ToolSpec{Name: "confluence_import", Description: "import", Policy: PolicyFor("confluence_import"),
		InputSchema: json.RawMessage(`{"type":"object","properties":{"spaceKey":{"type":"string"}}}`)}, fakeSearch(&calls))
	svc := session.InMemoryService()
	r := newRunner(t, fc, []tool.Tool{imp}, svc)

	evs := run(t, r, "s1", genai.NewContentFromText("Importiere HRZ", genai.RoleUser))
	if calls != 0 {
		t.Fatal("tool ran before approval")
	}
	var confirmID string
	for _, ev := range evs {
		if ev.Content == nil {
			continue
		}
		for _, p := range ev.Content.Parts {
			if p.FunctionCall != nil && p.FunctionCall.Name == "adk_request_confirmation" {
				confirmID = p.FunctionCall.ID
			}
		}
	}
	if confirmID == "" {
		t.Fatalf("no confirmation request emitted; events: %d", len(evs))
	}

	// The user approves: a FunctionResponse answering the confirmation call.
	approve := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: confirmID, Name: "adk_request_confirmation", Response: map[string]any{"confirmed": true},
	}}}}
	evs = run(t, r, "s1", approve)
	if calls != 1 {
		t.Fatalf("tool calls after approval = %d", calls)
	}
	if got := finalText(evs); !strings.Contains(got, "Import gestartet") {
		t.Fatalf("final text = %q", got)
	}
}

// blockingStreamClient emits chunks until its ctx is cancelled and closes
// done when the producer goroutine exits (as ai.StreamChatCompletion's would).
type blockingStreamClient struct {
	fakeClient
	done chan struct{}
}

func (b *blockingStreamClient) StreamChatCompletion(ctx context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	ch := make(chan ai.StreamChunk)
	go func() {
		defer close(b.done)
		defer close(ch)
		for {
			select {
			case ch <- ai.StreamChunk{Content: "x"}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

// TestStreamEarlyStopReleasesProducer: a consumer that stops iterating must
// cancel the stream so the producer goroutine (and its HTTP body) is freed.
func TestStreamEarlyStopReleasesProducer(t *testing.T) {
	bc := &blockingStreamClient{done: make(chan struct{})}
	m := NewModel(bc, "gemma")
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}
	for resp, err := range m.GenerateContent(context.Background(), req, true) {
		if err != nil {
			t.Fatal(err)
		}
		if resp.Partial {
			break
		}
	}
	select {
	case <-bc.done:
	case <-time.After(time.Second):
		t.Fatal("producer goroutine still running after consumer stopped early")
	}
}

func TestInlineThinkTagsBecomeThoughts(t *testing.T) {
	fc := &fakeClient{turns: [][]ai.StreamChunk{{
		{Content: "<think>abw"}, {Content: "ägen</think>Ant"}, {Content: "wort"}, {FinishReason: "stop", Done: true},
	}}}
	var final *model.LLMResponse
	for resp, err := range NewModel(fc, "m").GenerateContent(context.Background(),
		&model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}, true) {
		if err != nil {
			t.Fatal(err)
		}
		if !resp.Partial {
			final = resp
		}
	}
	p := final.Content.Parts
	if len(p) != 2 || !p[0].Thought || p[0].Text != "abwägen" || p[1].Text != "Antwort" {
		t.Fatalf("parts = %+v", p)
	}
}

func TestMalformedToolArgsReachToolAsSentinel(t *testing.T) {
	fc := &fakeClient{turns: [][]ai.StreamChunk{{
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: `{"query": "unterminated`}}},
		{FinishReason: "tool_calls", Done: true},
	}}}
	var final *model.LLMResponse
	for resp, err := range NewModel(fc, "m").GenerateContent(context.Background(),
		&model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}, true) {
		if err != nil {
			t.Fatal(err)
		}
		final = resp
	}
	args := final.Content.Parts[0].FunctionCall.Args
	if _, ok := args["__invalid_arguments"]; !ok {
		t.Fatalf("args = %v", args)
	}
}

func textTurn(s string) []ai.StreamChunk {
	return []ai.StreamChunk{{Content: s}, {FinishReason: "stop", Done: true}}
}

func runCfg() agent.RunConfig { return agent.RunConfig{StreamingMode: agent.StreamingModeSSE} }

// genStream runs one streamed GenerateContent call and returns its partials
// and final response.
func genStream(t *testing.T, m *Model) (partials []*model.LLMResponse, final *model.LLMResponse) {
	t.Helper()
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
	for resp, err := range m.GenerateContent(context.Background(), req, true) {
		if err != nil {
			t.Fatal(err)
		}
		if resp.Partial {
			partials = append(partials, resp)
		} else {
			final = resp
		}
	}
	return partials, final
}

// Providers that omit tool-call ids must not yield the same minted id in
// two turns of one run: AG-UI toolCallIds and ADK's id pairing need them
// unique across the run.
func TestMintedToolCallIDsAreUniqueAcrossTurns(t *testing.T) {
	noID := []ai.StreamChunk{
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, Name: "kb_search", Arguments: `{"query":"a"}`}}},
		{FinishReason: "tool_calls", Done: true},
	}
	m := NewModel(&fakeClient{turns: [][]ai.StreamChunk{noID, noID}}, "m")
	_, f1 := genStream(t, m)
	_, f2 := genStream(t, m)
	id1, id2 := f1.Content.Parts[0].FunctionCall.ID, f2.Content.Parts[0].FunctionCall.ID
	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("minted ids not unique: %q %q", id1, id2)
	}
}

// A tail the think-tag filter held back until Flush must reach the wire as
// a partial: AG-UI drops the final text once partials were streamed.
func TestFlushedTailIsStreamedAsPartial(t *testing.T) {
	m := NewModel(&fakeClient{turns: [][]ai.StreamChunk{{
		{Content: "a < b, also x <"}, {FinishReason: "stop", Done: true},
	}}}, "m")
	partials, final := genStream(t, m)
	var streamed strings.Builder
	for _, p := range partials {
		for _, part := range p.Content.Parts {
			if !part.Thought {
				streamed.WriteString(part.Text)
			}
		}
	}
	if streamed.String() != "a < b, also x <" || final.Content.Parts[0].Text != "a < b, also x <" {
		t.Fatalf("streamed=%q final=%q", streamed.String(), final.Content.Parts[0].Text)
	}
}

// WatchStreams reports what arrived, with the provider's finish reason, and
// changes nothing of what the model yields.
func TestWatchStreams(t *testing.T) {
	turn := []ai.StreamChunk{
		{ReasoningContent: "hm"}, {Content: "Grüße"},
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "x", Arguments: `{"a":1}`}}},
		{FinishReason: "content_filter", Done: true},
	}
	run := func(watch bool) (out []*model.LLMResponse, stats []StreamStats) {
		m := NewModel(&fakeClient{turns: [][]ai.StreamChunk{turn}}, "gemma")
		if watch {
			m = m.WatchStreams(StreamWatch{OnEnd: func(s StreamStats) { stats = append(stats, s) }})
		}
		for resp, err := range m.GenerateContent(context.Background(), &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}, true) {
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, resp)
		}
		return out, stats
	}
	plain, _ := run(false)
	watched, stats := run(true)
	if !reflect.DeepEqual(plain, watched) {
		t.Error("the watch changed the responses")
	}
	want := StreamStats{FinishReason: "content_filter", TextRunes: 5, ThoughtRunes: 2, HasText: true, ToolDeltas: 1, ToolArgBytes: 7}
	if len(stats) != 1 || stats[0] != want {
		t.Errorf("stats = %+v, want %+v", stats, want)
	}
}

// endlessClient streams chunk until its context ends, as a provider that never
// finishes does.
type endlessClient struct {
	fakeClient
	chunks []ai.StreamChunk // first, once
	chunk  ai.StreamChunk   // then, again and again
}

func (c *endlessClient) StreamChatCompletion(ctx context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	ch := make(chan ai.StreamChunk, 1)
	go func() {
		defer close(ch)
		next := c.chunks
		for {
			chunk := c.chunk
			if len(next) > 0 {
				chunk, next = next[0], next[1:]
			}
			select {
			case ch <- chunk:
			case <-ctx.Done():
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	return ch, nil
}

// A stream without a word of answer text is cut after NoTextLimit, whatever
// else arrives; one that has begun to answer is not.
func TestWatchStreamsCutsInvisibleStreams(t *testing.T) {
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
	for name, chunk := range map[string]ai.StreamChunk{
		"reasoning":      {ReasoningContent: "x"},
		"whitespace":     {Content: "\n"},
		"tool arguments": {ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "x", Arguments: " "}}},
		"nothing":        {},
	} {
		t.Run(name, func(t *testing.T) {
			var stats StreamStats
			m := NewModel(&endlessClient{chunk: chunk}, "gemma").WatchStreams(StreamWatch{NoTextLimit: 40 * time.Millisecond, OnEnd: func(s StreamStats) { stats = s }})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var got error
			for resp, err := range m.GenerateContent(ctx, req, true) {
				if got = err; err == nil && !resp.Partial {
					t.Error("the cut stream gave a final response")
				}
			}
			if !errors.Is(got, ErrStreamCut) || ctx.Err() != nil || !errors.Is(stats.Err, ErrStreamCut) {
				t.Errorf("err = %v, stats = %+v", got, stats)
			}
		})
	}

	t.Run("text", func(t *testing.T) {
		m := NewModel(&endlessClient{chunks: []ai.StreamChunk{{Content: "Ja"}}, chunk: ai.StreamChunk{Content: "."}}, "gemma").
			WatchStreams(StreamWatch{NoTextLimit: 100 * time.Millisecond})
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		for _, err := range m.GenerateContent(ctx, req, true) {
			if errors.Is(err, ErrStreamCut) {
				t.Fatal("a call that writes its answer was cut")
			}
		}
		if ctx.Err() == nil {
			t.Fatal("the stream ended before the limit could have cut it")
		}
	})

	t.Run("large tool arguments", func(t *testing.T) {
		m := NewModel(&endlessClient{chunks: []ai.StreamChunk{{Content: "Ich suche."}},
			chunk: ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "x", Arguments: "0123456789"}}}}, "gemma").
			WatchStreams(StreamWatch{MaxToolArgBytes: 100})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var got error
		for _, err := range m.GenerateContent(ctx, req, true) {
			got = err
		}
		if !errors.Is(got, ErrStreamCut) || ctx.Err() != nil {
			t.Errorf("err = %v", got)
		}
	})
}

// The same over HTTP: keep-alive lines and empty deltas count as bytes, so the
// idle limit never ends such a stream, and nothing of it reaches the bridge.
func TestKeepAlivesOutlastTheIdleLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for r.Context().Err() == nil {
			_, _ = io.WriteString(w, ": ping\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"\"}}]}\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
	}))
	defer srv.Close()
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
	run := func(m *Model) (err error, took time.Duration) {
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		defer cancel()
		start := time.Now()
		for _, e := range m.StreamIdleLimit(150*time.Millisecond, 150*time.Millisecond).GenerateContent(ctx, req, true) {
			err = e
		}
		return err, time.Since(start)
	}
	m := NewModel(ai.NewClient(srv.URL+"/v1/", "k"), "gemma")
	if err, took := run(m); !errors.Is(err, context.DeadlineExceeded) || took < 550*time.Millisecond {
		t.Errorf("idle limit alone: err = %v after %s, want only the turn's deadline to end it", err, took)
	}
	if err, _ := run(m.WatchStreams(StreamWatch{NoTextLimit: 200 * time.Millisecond})); !errors.Is(err, ErrStreamCut) {
		t.Errorf("with NoTextLimit: err = %v", err)
	}
}

// The first text that arrives just as the limit cuts the stream is not shown:
// it would stay a fragment that passes for an answer.
func TestWatchStreamsTextAtTheLimit(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	w := (&StreamWatch{NoTextLimit: time.Nanosecond}).watch(false, cancel)
	<-ctx.Done()
	if w.addText("Ja") || w.stats.HasText || !errors.Is(w.failure(ctx, nil), ErrStreamCut) {
		t.Errorf("stats = %+v", w.stats)
	}
}

// Visible text restarts the limit. A call cut in its answer is told apart from
// one whose text was followed by a tool call, so was no answer.
func TestWatchStreamsCutAfterText(t *testing.T) {
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
	text := ai.StreamChunk{Content: "Ich "}
	args := ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "x", Arguments: " "}}}
	for name, c := range map[string]struct {
		first    []ai.StreamChunk
		loop     ai.StreamChunk
		inAnswer bool
	}{
		"reasoning after text":      {[]ai.StreamChunk{text}, ai.StreamChunk{ReasoningContent: "x"}, true},
		"whitespace after text":     {[]ai.StreamChunk{text}, ai.StreamChunk{Content: "\n"}, true},
		"tool call after text":      {[]ai.StreamChunk{text}, args, false},
		"text again after the call": {[]ai.StreamChunk{text, args, text}, ai.StreamChunk{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewModel(&endlessClient{chunks: c.first, chunk: c.loop}, "gemma").WatchStreams(StreamWatch{NoTextLimit: 50 * time.Millisecond})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var got error
			for _, err := range m.GenerateContent(ctx, req, true) {
				got = err
			}
			if !errors.Is(got, ErrStreamCut) || errors.Is(got, ErrAnswerCut) != c.inAnswer {
				t.Errorf("err = %v, want cut in its answer = %v", got, c.inAnswer)
			}
		})
	}
}

// Silence past the idle limit is a cut for a watched model while its context
// lives; for any other it stays the error it was.
func TestWatchStreamsCountsSilenceAsCut(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"x\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(stop)
	run := func(m *Model, limit time.Duration) (err error) {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
		for _, e := range m.StreamIdleLimit(time.Hour, 100*time.Millisecond).GenerateContent(ctx, req, true) {
			err = e
		}
		return err
	}
	m := NewModel(ai.NewClient(srv.URL+"/v1/", "k"), "gemma")
	watched := m.WatchStreams(StreamWatch{NoTextLimit: time.Hour})
	if err := run(watched, 5*time.Second); !errors.Is(err, ErrStreamCut) || !strings.Contains(err.Error(), "sent nothing for 100ms") {
		t.Errorf("watched: %v", err)
	}
	if err := run(m, 5*time.Second); errors.Is(err, ErrStreamCut) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("not watched: %v", err)
	}
	if err := run(watched, 30*time.Millisecond); errors.Is(err, ErrStreamCut) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the turn is over: %v", err)
	}
}
