package chat

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
)

// runProgress runs an independent agent's flow on ctx and returns its events.
func runProgress(t *testing.T, ctx context.Context, fc adkbridge.ChatClient, tools ...tool.Tool) []*session.Event {
	t.Helper()
	a, err := NewAgentFlow(AgentFlowDeps{Model: adkbridge.NewModel(fc, "m"), Instruction: "INSTRUCTION", Tools: tools, MaxToolCalls: maxAgentToolCalls})
	require.NoError(t, err)
	r, err := runner.New(runner.Config{AppName: "agentchat", Agent: a, SessionService: session.InMemoryService(), AutoCreateSession: true})
	require.NoError(t, err)
	var evs []*session.Event
	for ev, err := range r.Run(adkbridge.WithScope(ctx, adkbridge.Scope{UserID: "u1"}), "u1", "s1", genai.NewContentFromText("q", genai.RoleUser), agent.RunConfig{StreamingMode: agent.StreamingModeSSE}) {
		require.NoError(t, err)
		evs = append(evs, ev)
	}
	return evs
}

func toolResponses(evs []*session.Event) (out []map[string]any) {
	for _, ev := range evs {
		if ev.Content == nil {
			continue
		}
		for _, p := range ev.Content.Parts {
			if p.FunctionResponse != nil {
				out = append(out, p.FunctionResponse.Response)
			}
		}
	}
	return out
}

func call(id, name, args string) []ai.StreamChunk {
	return []ai.StreamChunk{{Content: "I try again.", ToolCallDeltas: []ai.ToolCallDelta{{ID: id, Name: name, Arguments: args}}}, {FinishReason: "tool_calls", Done: true}}
}

// Oracle: an agent that makes one call forever runs it six times, is warned
// from the third, refused three times and then ends without tools, even when
// the model goes on asking for them.
func TestLoopingAgentEnds(t *testing.T) {
	fc := &agentFakeClient{}
	for i := range 30 {
		fc.turns = append(fc.turns, call(fmt.Sprint("c", i), "memory_read", `{"key":"a"}`))
	}
	out := toolResponses(runProgress(t, t.Context(), fc, namedTool("memory_read", adkbridge.ApprovalNever)))
	require.Len(t, out, repeatRefuse+repeatStop)
	for i, r := range out {
		switch {
		case i < repeatRefuse:
			require.Equal(t, "ok", r["result"])
			require.Equal(t, i+1 >= repeatNotice, r["notice"] != nil, "call %d", i+1)
		default:
			require.Equal(t, repeatRefusedText, r["error"])
		}
	}
	last := fc.reqs[len(fc.reqs)-1]
	require.Len(t, fc.reqs, repeatRefuse+repeatStop+1)
	require.Empty(t, last.Tools)
	require.Contains(t, last.Messages[0].Content, "INSTRUCTION")
	require.Contains(t, last.Messages[0].Content, repeatStopInstruction)
	require.NotContains(t, fc.reqs[0].Messages[0].Content, repeatStopInstruction)
}

// Oracle: work that makes progress is never refused: other input, another
// result, or the same call again much later.
func TestRepeatGuardLeavesWorkAlone(t *testing.T) {
	same := map[string]any{"result": "x"}
	run := func(g *toolRepeatGuard, name string, args, result map[string]any) int {
		if g.refuse(name, args) {
			return -1
		}
		return g.ran(name, args, result, nil)
	}
	var g toolRepeatGuard
	for i := range 40 {
		require.Equal(t, 1, run(&g, "Read", map[string]any{"file_path": i}, same), "other input")
		require.Equal(t, 1, run(&g, "poll", nil, map[string]any{"result": i}), "other result")
	}
	for i := range 10 {
		require.Equal(t, 1, run(&g, "Read", map[string]any{"file_path": "notes.md"}, same), "much later")
		for j := range repeatWindow + 1 {
			run(&g, "web_search", map[string]any{"query": fmt.Sprint(i, j)}, same)
		}
	}
	// Two calls in turn are a loop too, failures included.
	for i := range repeatRefuse {
		require.Equal(t, i+1, run(&g, "a", map[string]any{"q": "1"}, same))
		require.False(t, g.refuse("b", nil))
		require.Equal(t, i+1, g.ran("b", map[string]any{}, nil, errors.New("failed")))
	}
	require.True(t, g.refuse("a", map[string]any{"q": "1"}))
	require.True(t, g.refuse("b", nil))
	require.False(t, g.stopped())
}

func TestRepeatGuardConcurrent(t *testing.T) {
	b := &toolCallBudget{}
	tl := namedTool("x", adkbridge.ApprovalNever)
	done := make(chan struct{})
	for range 8 {
		go func() {
			defer func() { done <- struct{}{} }()
			for range 50 {
				if out, _ := b.beforeTool(nil, tl, map[string]any{"q": 1}); out == nil {
					_, _ = b.afterTool(nil, tl, map[string]any{"q": 1}, map[string]any{"result": "r"}, nil)
				}
				b.repeats.stopped()
			}
		}()
	}
	for range 8 {
		<-done
	}
	require.True(t, b.repeats.stopped())
}

// deadlineModel calls web_search until it has no tools, then answers.
type deadlineModel struct {
	agentFakeClient
	tools [][]string
}

func (m *deadlineModel) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	var names []string
	for _, tl := range req.Tools {
		names = append(names, tl.Function.Name)
	}
	m.tools = append(m.tools, names)
	time.Sleep(30 * time.Millisecond)
	m.mu.Lock()
	m.turns = [][]ai.StreamChunk{{{Content: "the answer", FinishReason: "stop", Done: true}}}
	if len(names) > 0 {
		m.turns[0] = call(fmt.Sprint("c", len(m.tools)), "web_search", fmt.Sprintf(`{"query":"%d"}`, len(m.tools)))
	}
	m.mu.Unlock()
	return m.agentFakeClient.StreamChatCompletion(ctx, req)
}

// Oracle: near the deadline the agent first keeps only what finishes the
// answer, then nothing, and answers before its time is up.
func TestAgentAnswersBeforeTheDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	m := &deadlineModel{}
	sc := namedTool("web_search", adkbridge.ApprovalNever)
	evs := runProgress(t, ctx, m, sc, namedTool(writeToolName, adkbridge.ApprovalNever), namedTool(sendFileToolName, adkbridge.ApprovalNever))
	require.NoError(t, ctx.Err())
	require.Equal(t, "the answer", evs[len(evs)-1].Content.Parts[0].Text)
	var phases []string
	for i, names := range m.tools {
		p := strings.Join(names, ",")
		if i == 0 || phases[len(phases)-1] != p {
			phases = append(phases, p)
		}
	}
	require.Equal(t, []string{"web_search,Write,SendUserFile", "Write,SendUserFile", ""}, phases)
	require.Contains(t, m.reqs[len(m.reqs)-1].Messages[0].Content, lastCallInstruction)
	refused := toolResponses(evs)
	require.Equal(t, wrapUpToolText, refused[len(refused)-1]["error"])
}

type silentOnce struct {
	model.LLM
	text  string // shown before the silence
	fails int
	calls int
}

func (m *silentOnce) GenerateContent(context.Context, *model.LLMRequest, bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		m.calls++
		if m.calls > m.fails {
			yield(&model.LLMResponse{Content: genai.NewContentFromText("whole", genai.RoleModel)}, nil)
			return
		}
		part := &genai.Part{Text: "thinking", Thought: true}
		if m.text != "" {
			part = genai.NewPartFromText(m.text)
		}
		if yield(&model.LLMResponse{Partial: true, Content: &genai.Content{Parts: []*genai.Part{part}}}, nil) {
			yield(nil, adkbridge.ErrModelSilent)
		}
	}
}

// Oracle: a silent call is repeated once, for the main agent only while the
// user has seen none of its text.
func TestSilentModelIsAskedOnceMore(t *testing.T) {
	old := subagentRetryDelay
	subagentRetryDelay = time.Millisecond
	t.Cleanup(func() { subagentRetryDelay = old })
	for name, tc := range map[string]struct {
		m     silentOnce
		child bool
		calls int
		ok    bool
	}{
		"once": {silentOnce{fails: 1}, false, 2, true}, "for good": {silentOnce{fails: 9}, false, 2, false}, "text shown": {silentOnce{fails: 1, text: "half"}, false, 1, false},
		"sub-agent": {silentOnce{fails: 1, text: "half"}, true, 2, true}, "sub-agent for good": {silentOnce{fails: 9}, true, 2, false},
	} {
		var llm model.LLM = &silenceModel{LLM: &tc.m}
		if tc.child {
			llm = &retryModel{LLM: &tc.m}
		}
		var got error
		for _, err := range llm.GenerateContent(t.Context(), nil, true) {
			got = errors.Join(got, err)
		}
		require.Equal(t, tc.calls, tc.m.calls, name)
		require.Equal(t, tc.ok, got == nil, name)
	}
}

// Oracle: a repeat counts with up to repeatWindow other calls in between.
func TestRepeatWindow(t *testing.T) {
	for between, want := range map[int]int{repeatWindow: 2, repeatWindow + 1: 1} {
		var g toolRepeatGuard
		g.ran("a", nil, nil, nil)
		for i := range between {
			g.ran("b", map[string]any{"i": i}, nil, nil)
		}
		require.Equal(t, want, g.ran("a", nil, nil, nil), "%d calls between", between)
	}
}

// Oracle: a model that only ever asks for tools past their cap, each time with
// other input, ends after three such rounds and the user reads why.
func TestCappedAgentEndsWithAText(t *testing.T) {
	fc := &agentFakeClient{}
	for i := range maxAgentToolCalls + 20 {
		c := call(fmt.Sprint("c", i), "memory_read", fmt.Sprintf(`{"key":"%d"}`, i))
		c[0].Content = ""
		fc.turns = append(fc.turns, c)
	}
	evs := runProgress(t, t.Context(), fc, namedTool("memory_read", adkbridge.ApprovalNever))
	require.Len(t, toolResponses(evs), maxAgentToolCalls+repeatStop)
	require.Equal(t, agentTextsDE.noAnswer, evs[len(evs)-1].Content.Parts[0].Text)
}

// Oracle: a call asked for in time but started too late does not run, while
// the answer's file still goes out.
func TestLateCallsDoNotStart(t *testing.T) {
	var w wrapUp
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	require.Equal(t, working, w.advance(ctx, false))
	require.True(t, w.dispatch(ctx, "web_search"))
	time.Sleep(85 * time.Millisecond)
	require.False(t, w.dispatch(ctx, "web_search"))
	require.True(t, w.dispatch(ctx, sendFileToolName))
}

// Oracle: the text a sub-agent had written when its call broke off for good
// reaches the run, which reports it as a partial result.
func TestCutOffCallKeepsItsText(t *testing.T) {
	m := &silentOnce{fails: 9, text: "half a report"}
	var got error
	for _, err := range (&retryModel{LLM: m}).GenerateContent(t.Context(), nil, true) {
		got = err
	}
	var cut *cutOffError
	require.ErrorAs(t, got, &cut)
	require.ErrorIs(t, got, adkbridge.ErrModelSilent)
	require.Equal(t, "half a report", cut.text)
}
