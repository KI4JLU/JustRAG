package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
)

// TopicAgentDeps are what a topic in agent mode (chat_topic_agent_enabled)
// needs to answer with tools: the tool registry and the model factory.
type TopicAgentDeps struct {
	Registry *mcp.Registry
	Models   *adkbridge.ModelFactory
	// modelFor replaces Models in tests.
	modelFor func(ctx context.Context, kbID, reasoning string) (*adkbridge.Model, error)
}

// WithTopicAgent wires the topic agent's dependencies.
func WithTopicAgent(d TopicAgentDeps) HandlerOption {
	return func(h *Handler) { h.topicAgent = d }
}

// topicAgentParams is one answer of the topic agent.
type topicAgentParams struct {
	KbID, ChatID, UserID, Reasoning string
	// Instruction is the compiled topic prompt with the date line and the
	// inlined rules; runTopicAgent appends prompts.TopicAgentBlock and
	// Manifest.
	Instruction string
	// Manifest lists the files the sandbox mounts (codeTurnFor); empty
	// without a code turn.
	Manifest string
	History  []ai.ChatHistoryEntry
	Question string
	Scope    adkbridge.Scope
	// CodeTurn is the turn's sandbox; nil = no code_exec.
	CodeTurn *codeexec.Turn
	// SourceBase is the number of sources the turn already has (inlined
	// rules, attachments); chunks kb_search or chunk_read return are
	// numbered after them.
	SourceBase int
	// OnSources, when set, gets every source the run numbered so far each
	// time a tool result adds new ones, before the model reads that result.
	OnSources func([]ChatSource)
	// OnStart, when set, is called once the agent is built, right before
	// its run starts: past it the caller has committed the turn to the
	// agent (it may emit frames), so no failure falls back any more.
	OnStart func()
}

// topicAgentResult is what the number check and the usage ledger need.
type topicAgentResult struct {
	// CodeOutputs is the full stdout of each successful code_exec run, in
	// order (the stored trajectory keeps only a capped copy).
	CodeOutputs []string
	// Steps counts model calls, ToolCalls the tool calls that ran.
	Steps, ToolCalls int
	// ToolCounts counts the calls per tool.
	ToolCounts map[string]int
	// Sources are the chunks kb_search and chunk_read returned, numbered
	// SourceBase+1… in the order they were first seen.
	Sources []ChatSource
}

const (
	// topicAgentMaxSteps caps the model calls that may use tools; one more
	// call without tools has to answer (and, when the run ends without an
	// answer, one retry of it).
	topicAgentMaxSteps = 12
	// topicAgentOutputCap caps a tool step's Output (and code_exec's Args)
	// in the trajectory, in bytes.
	topicAgentOutputCap = 16 << 10
	topicAgentApp       = "topic_agent"
	topicAgentName      = "topic_agent"
	// topicAgentStepsSpentText is the result of a tool call past the step
	// budget (the tool does not run).
	topicAgentStepsSpentText = "Step budget spent: answer now with what you have."
)

// topicAgentTools is the agent's tool allowlist; code_exec only with a
// code turn.
var topicAgentTools = []string{"kb_search", "chunk_read", "document_outline", "calculator", "code_exec"}

// errTopicAgentNoAnswer: the agent failed before its first content token.
var errTopicAgentNoAnswer = errors.New("chat: topic agent produced no answer")

// errTopicAgentNotStarted: the agent could not be built (model, tools,
// session, runner), so OnStart was not called and nothing was emitted; the
// caller may still answer another way. It always comes with
// errTopicAgentNoAnswer.
var errTopicAgentNotStarted = errors.New("chat: topic agent not started")

var errTopicAgentStepLimit = errors.New("chat: topic agent step limit reached")

// runTopicAgent answers one turn with the topic agent on ADK. Answer text
// streams through content; each tool call becomes one trajectory step
// (stage "topic_agent_tool"). It returns errTopicAgentNoAnswer when it
// fails before the first content token, and also errTopicAgentNotStarted
// when it fails before the run starts (OnStart not called).
func (h *Handler) runTopicAgent(ctx context.Context, p topicAgentParams, content func(string), step trajectoryEmit) (topicAgentResult, error) {
	var res topicAgentResult
	m, err := h.topicAgentModel(ctx, p.KbID, p.Reasoning)
	if err != nil {
		return res, fmt.Errorf("%w: %w: %w", errTopicAgentNotStarted, errTopicAgentNoAnswer, err)
	}
	tools, err := h.topicAgentToolset(ctx, p.KbID, p.CodeTurn != nil)
	if err != nil {
		return res, fmt.Errorf("%w: %w: %w", errTopicAgentNotStarted, errTopicAgentNoAnswer, err)
	}
	run := &topicAgentRun{step: step, sourceBase: p.SourceBase, onSources: p.OnSources}
	instruction := topicAgentInstruction(p)
	a, err := llmagent.New(llmagent.Config{
		Name:        topicAgentName,
		Description: "Answers a topic question step by step with tools.",
		Model:       m,
		// A provider, not Instruction: the topic prompt and the attachment
		// names may hold braces, which Instruction would treat as state
		// placeholders.
		InstructionProvider:  func(agent.ReadonlyContext) (string, error) { return instruction, nil },
		Tools:                tools,
		BeforeModelCallbacks: []llmagent.BeforeModelCallback{run.beforeModel},
		BeforeToolCallbacks:  []llmagent.BeforeToolCallback{run.beforeTool},
		AfterToolCallbacks:   []llmagent.AfterToolCallback{run.afterTool},
	})
	if err != nil {
		return res, fmt.Errorf("%w: %w: %w", errTopicAgentNotStarted, errTopicAgentNoAnswer, err)
	}
	sessions := session.InMemoryService()
	sessionID, err := seedTopicAgentSession(ctx, sessions, p.UserID, p.History)
	if err != nil {
		return res, fmt.Errorf("%w: %w: %w", errTopicAgentNotStarted, errTopicAgentNoAnswer, err)
	}
	r, err := runner.New(runner.Config{AppName: topicAgentApp, Agent: a, SessionService: sessions})
	if err != nil {
		return res, fmt.Errorf("%w: %w: %w", errTopicAgentNotStarted, errTopicAgentNoAnswer, err)
	}

	runCtx := adkbridge.WithScope(ctx, p.Scope)
	if p.CodeTurn != nil {
		runCtx = codeexec.WithTurn(runCtx, p.CodeTurn)
	}
	if p.OnStart != nil {
		p.OnStart()
	}
	wrote := false    // the turn wrote text (whitespace alone does not count)
	answered := false // the last response wrote text and called no tool
	retrying := false // the final retry runs; its tool calls are ignored
	streamed := false // the current model response already streamed partials
	respText := false // the current model response wrote anything
	respReal := false // the current model response wrote more than whitespace
	separate := false // a blank line is owed before the next text
	write := func(text string) {
		if separate {
			content("\n\n")
			separate = false
		}
		respText = true
		if strings.TrimSpace(text) != "" {
			wrote, respReal = true, true
		}
		content(text)
	}
	show := func(c *genai.Content, partial bool) {
		text := answerText(c)
		if partial {
			if text != "" {
				streamed = true
				write(text)
			}
			return
		}
		// The final response repeats what its partials streamed; only a
		// response without partials is shown from it.
		if !streamed && text != "" {
			write(text)
		}
		// Text written next to tool calls (a preamble) is set off from the
		// next response's text by a blank line, emitted only before more
		// text, so never at the start or the end of the answer.
		called := hasFunctionCall(c)
		if respText && called {
			separate = true
		}
		answered = respReal && (retrying || !called)
		streamed, respText, respReal = false, false, false
	}
	var runErr error
	for ev, err := range r.Run(runCtx, p.UserID, sessionID, genai.NewContentFromText(p.Question, genai.RoleUser),
		agent.RunConfig{StreamingMode: agent.StreamingModeSSE}) {
		if err != nil {
			runErr = err
			break
		}
		if ev == nil || ev.Author != topicAgentName {
			continue
		}
		show(ev.Content, ev.Partial)
	}
	// The run ended without an answer (an empty last response, or one that
	// still called a tool past the budget): ask once more, without tools. The
	// model is called directly, so this can neither run a tool nor loop.
	if !answered && (runErr == nil || errors.Is(runErr, errTopicAgentStepLimit)) {
		if req := run.finalRetry(ctx); req != nil {
			logctx.From(ctx).Warn("chat.topic_agent.no_answer_retry", "chat_id", p.ChatID, "kb_id", p.KbID,
				"steps", run.result().Steps, "step_limit", runErr != nil, "preamble", wrote)
			retrying = true
			var retryErr error
			for resp, err := range m.GenerateContent(runCtx, req, true) {
				if err != nil {
					retryErr = err
					break
				}
				if resp != nil {
					show(resp.Content, resp.Partial)
				}
			}
			if retryErr != nil || answered {
				runErr = retryErr
			}
		}
	}
	res = run.result()
	if runErr == nil && !answered {
		runErr = errors.New("empty answer")
	}
	if runErr != nil {
		if !wrote {
			return res, fmt.Errorf("%w: %w", errTopicAgentNoAnswer, runErr)
		}
		return res, fmt.Errorf("chat: topic agent: %w", runErr)
	}
	return res, nil
}

func (h *Handler) topicAgentModel(ctx context.Context, kbID, reasoning string) (*adkbridge.Model, error) {
	if h.topicAgent.modelFor != nil {
		return h.topicAgent.modelFor(ctx, kbID, reasoning)
	}
	if h.topicAgent.Models == nil {
		return nil, errors.New("chat: topic agent not configured")
	}
	return h.topicAgent.Models.For(ctx, kbID, "", reasoning)
}

// topicAgentToolset returns the allowlisted tools the registry has for the
// KB. A missing tool is skipped (debug log), not fatal.
func (h *Handler) topicAgentToolset(ctx context.Context, kbID string, withCode bool) ([]tool.Tool, error) {
	reg := h.topicAgent.Registry
	if reg == nil {
		return nil, errors.New("chat: topic agent has no tool registry")
	}
	names := make([]string, 0, len(topicAgentTools))
	for _, n := range topicAgentTools {
		if n == "code_exec" && !withCode {
			continue
		}
		if _, ok := reg.Get(kbID, n); !ok {
			logctx.From(ctx).Debug("topic_agent.tool_skipped", "tool", n, "kb_id", kbID)
			continue
		}
		names = append(names, n)
	}
	return adkbridge.RegistryTools(reg, kbID, names)
}

// topicAgentInstruction is the caller's instruction, then the agent block,
// then the sandbox manifest.
func topicAgentInstruction(p topicAgentParams) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(p.Instruction, "\n"))
	b.WriteString("\n\n")
	b.WriteString(prompts.TopicAgentBlock)
	if m := strings.TrimSpace(p.Manifest); m != "" {
		b.WriteString("\n\n")
		b.WriteString(m)
	}
	return b.String()
}

// seedTopicAgentSession creates the turn's in-memory session with the prior
// conversation as user / agent events.
func seedTopicAgentSession(ctx context.Context, sessions session.Service, userID string, history []ai.ChatHistoryEntry) (string, error) {
	created, err := sessions.Create(ctx, &session.CreateRequest{AppName: topicAgentApp, UserID: userID})
	if err != nil {
		return "", err
	}
	s := created.Session
	at := time.Now().Add(-time.Duration(len(history)+1) * time.Millisecond)
	for i, e := range history {
		if strings.TrimSpace(e.Content) == "" {
			continue
		}
		// Anything but a user message ("ai", "assistant") is a model turn.
		author, role := topicAgentName, genai.Role(genai.RoleModel)
		if e.Role == "user" {
			author, role = "user", genai.RoleUser
		}
		ev := transcriptEvent(fmt.Sprintf("history-%d", i), author, role, e.Content, at.Add(time.Duration(i)*time.Millisecond))
		if err := sessions.AppendEvent(ctx, s, ev); err != nil {
			return "", err
		}
	}
	return s.ID(), nil
}

// answerText is the visible text of a model content (no thoughts).
func answerText(c *genai.Content) string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range c.Parts {
		if p != nil && !p.Thought {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// topicAgentRun is the per-turn state of the callbacks: the step budget,
// the tool steps, the code outputs and the retrieved chunks.
type topicAgentRun struct {
	step       trajectoryEmit
	sourceBase int
	onSources  func([]ChatSource)

	mu          sync.Mutex
	modelCalls  int
	lastReq     *model.LLMRequest // the last model call, for finalRetry
	toolCalls   int
	toolCounts  map[string]int
	codeOutputs []string
	sources     []ChatSource
	sourceNum   map[string]int // chunk key → source number
}

func (r *topicAgentRun) result() topicAgentResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	counts := make(map[string]int, len(r.toolCounts))
	for k, v := range r.toolCounts {
		counts[k] = v
	}
	return topicAgentResult{
		CodeOutputs: append([]string(nil), r.codeOutputs...),
		Steps:       r.modelCalls,
		ToolCalls:   r.toolCalls,
		ToolCounts:  counts,
		Sources:     append([]ChatSource(nil), r.sources...),
	}
}

// numberChunks gives every chunk a source number (the same chunk keeps its
// number across calls) and returns the chunks as the model sees them, with
// that number, and every source numbered so far when this call added one
// (nil otherwise).
func (r *topicAgentRun) numberChunks(chunks []mcp.ResultChunk) (shown []map[string]any, all []ChatSource) {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := len(r.sources)
	if r.sourceNum == nil {
		r.sourceNum = map[string]int{}
	}
	out := make([]map[string]any, 0, len(chunks))
	for _, c := range chunks {
		key := c.ID
		if key == "" {
			key = c.FileID + "\x00" + c.Content
		}
		n, ok := r.sourceNum[key]
		if !ok {
			n = r.sourceBase + len(r.sources) + 1
			r.sourceNum[key] = n
			r.sources = append(r.sources, ChatSource{
				Index: n, FileName: c.FileName, FileID: c.FileID, Content: c.Content, Score: c.Score, ChunkID: c.ID,
			})
		}
		out = append(out, map[string]any{"source": n, "id": c.ID, "file_name": c.FileName, "content": c.Content})
	}
	if len(r.sources) > before {
		all = append([]ChatSource(nil), r.sources...)
	}
	return out, all
}

func (r *topicAgentRun) spent() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.modelCalls > topicAgentMaxSteps
}

// withoutTools is cfg for a call that has to answer: no tools, and the system
// instruction says so. cfg itself is not changed. The instruction exists in
// this request only, never in the conversation.
func withoutTools(cfg *genai.GenerateContentConfig) *genai.GenerateContentConfig {
	var out genai.GenerateContentConfig
	if cfg != nil {
		out = *cfg
	}
	out.Tools, out.ToolConfig = nil, nil
	sys := &genai.Content{}
	if out.SystemInstruction != nil {
		sys.Role = out.SystemInstruction.Role
		sys.Parts = slices.Clone(out.SystemInstruction.Parts)
	}
	sys.Parts = append(sys.Parts, genai.NewPartFromText("\n"+prompts.TopicAgentFinalBlock))
	out.SystemInstruction = sys
	return &out
}

// finalRetry returns the last model call again, without tools, and counts it
// as a step; nil when the run made none or the turn was cancelled (ADK may
// end a cancelled run without an error).
func (r *topicAgentRun) finalRetry(ctx context.Context) *model.LLMRequest {
	if ctx.Err() != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastReq == nil {
		return nil
	}
	r.modelCalls++
	req := *r.lastReq
	req.Config = withoutTools(req.Config)
	return &req
}

// beforeModel counts the call. Past topicAgentMaxSteps the call goes
// without tools and with prompts.TopicAgentFinalBlock; a call after that one
// ends the run.
func (r *topicAgentRun) beforeModel(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	r.mu.Lock()
	r.modelCalls++
	n := r.modelCalls
	if n <= topicAgentMaxSteps+1 {
		last := *req // before the final block is added
		r.lastReq = &last
	}
	r.mu.Unlock()
	switch {
	case n > topicAgentMaxSteps+1:
		r.mu.Lock()
		r.modelCalls-- // not made
		r.mu.Unlock()
		return nil, errTopicAgentStepLimit
	case n > topicAgentMaxSteps:
		req.Config = withoutTools(req.Config)
	}
	return nil, nil
}

// beforeTool counts a call, or refuses it once the budget is spent.
func (r *topicAgentRun) beforeTool(_ agent.Context, _ tool.Tool, _ map[string]any) (map[string]any, error) {
	if r.spent() {
		return map[string]any{"error": topicAgentStepsSpentText}, nil
	}
	r.mu.Lock()
	r.toolCalls++
	r.mu.Unlock()
	return nil, nil
}

// topicAgentCiteNote tells the model how to cite the numbered chunks.
const topicAgentCiteNote = "Cite a chunk by its source number in square brackets, e.g. [3]."

// afterTool records the call as a trajectory step and keeps code_exec's
// stdout. Stdout and arguments are logged at debug level only.
func (r *topicAgentRun) afterTool(ctx agent.Context, t tool.Tool, args, result map[string]any, err error) (map[string]any, error) {
	if e, _ := result["error"].(string); e == topicAgentStepsSpentText {
		return nil, nil
	}
	name := t.Name()
	_, hasErr := result["error"]
	failed := err != nil || hasErr
	text, _ := result["result"].(string)
	code, _ := args["code"].(string)
	logctx.From(ctx).Debug("topic_agent.tool", "tool", name, "failed", failed, "args", args, "output", text)
	observability.RecordTopicAgentToolCall(name)
	r.mu.Lock()
	if r.toolCounts == nil {
		r.toolCounts = map[string]int{}
	}
	r.toolCounts[name]++
	if name == "code_exec" && !failed {
		r.codeOutputs = append(r.codeOutputs, text)
	}
	r.mu.Unlock()
	// Retrieved chunks become numbered sources of the answer, so a citation
	// of one resolves like a citation of the inlined rules.
	var replaced map[string]any
	if chunks, ok := result["chunks"].([]mcp.ResultChunk); ok && len(chunks) > 0 && !failed {
		replaced = make(map[string]any, len(result)+1)
		for k, v := range result {
			replaced[k] = v
		}
		shown, all := r.numberChunks(chunks)
		replaced["chunks"] = shown
		replaced["cite"] = topicAgentCiteNote
		if all != nil && r.onSources != nil {
			r.onSources(all)
		}
	}
	if r.step == nil {
		return replaced, nil
	}
	details := map[string]any{"tool": name, "failed": failed}
	if name == "code_exec" {
		details["args"] = capTopicAgentOutput(code)
		if !failed {
			details["output"] = capTopicAgentOutput(text)
		}
	} else {
		q, _ := args["query"].(string)
		details["query"] = truncatePreview(strings.TrimSpace(q), 200)
		// Without the ids the bridge injected: they are not the model's.
		shown := make(map[string]any, len(args))
		for k, v := range args {
			if k != "kb_id" && k != "chat_id" {
				shown[k] = v
			}
		}
		raw, _ := json.Marshal(shown)
		details["args"] = previewArgs(string(raw))
	}
	r.step("topic_agent_tool", "agent_tool_call", name, details)
	return replaced, nil
}

func hasFunctionCall(c *genai.Content) bool {
	if c == nil {
		return false
	}
	for _, p := range c.Parts {
		if p != nil && p.FunctionCall != nil {
			return true
		}
	}
	return false
}

// capTopicAgentOutput caps s to topicAgentOutputCap bytes, the "…" marking
// a cut included, on a rune boundary.
func capTopicAgentOutput(s string) string {
	if len(s) <= topicAgentOutputCap {
		return s
	}
	return truncatePreview(s, topicAgentOutputCap-len("…"))
}
