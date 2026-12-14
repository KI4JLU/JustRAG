package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
}

// topicAgentResult is what the number check and the usage ledger need.
type topicAgentResult struct {
	// CodeOutputs is the full stdout of each successful code_exec run, in
	// order (the stored trajectory keeps only a capped copy).
	CodeOutputs []string
	// Steps counts model calls, ToolCalls the tool calls that ran.
	Steps, ToolCalls int
}

const (
	// topicAgentMaxSteps caps the model calls that may use tools; one more
	// call without tools has to answer.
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

// errTopicAgentNoAnswer: the agent failed before its first content token,
// so the caller may still answer another way.
var errTopicAgentNoAnswer = errors.New("chat: topic agent produced no answer")

var errTopicAgentStepLimit = errors.New("chat: topic agent step limit reached")

// runTopicAgent answers one turn with the topic agent on ADK. Answer text
// streams through content; each tool call becomes one trajectory step
// (stage "topic_agent_tool"). It returns errTopicAgentNoAnswer when it
// fails before the first content token.
func (h *Handler) runTopicAgent(ctx context.Context, p topicAgentParams, content func(string), step trajectoryEmit) (topicAgentResult, error) {
	var res topicAgentResult
	m, err := h.topicAgentModel(ctx, p.KbID, p.Reasoning)
	if err != nil {
		return res, fmt.Errorf("%w: %w", errTopicAgentNoAnswer, err)
	}
	tools, err := h.topicAgentToolset(ctx, p.KbID, p.CodeTurn != nil)
	if err != nil {
		return res, fmt.Errorf("%w: %w", errTopicAgentNoAnswer, err)
	}
	run := &topicAgentRun{step: step}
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
		return res, fmt.Errorf("%w: %w", errTopicAgentNoAnswer, err)
	}
	sessions := session.InMemoryService()
	sessionID, err := seedTopicAgentSession(ctx, sessions, p.UserID, p.History)
	if err != nil {
		return res, fmt.Errorf("%w: %w", errTopicAgentNoAnswer, err)
	}
	r, err := runner.New(runner.Config{AppName: topicAgentApp, Agent: a, SessionService: sessions})
	if err != nil {
		return res, fmt.Errorf("%w: %w", errTopicAgentNoAnswer, err)
	}

	runCtx := adkbridge.WithScope(ctx, p.Scope)
	if p.CodeTurn != nil {
		runCtx = codeexec.WithTurn(runCtx, p.CodeTurn)
	}
	wrote := false
	streamed := false // the current model response already streamed partials
	respText := false // the current model response wrote text
	separate := false // a blank line is owed before the next text
	write := func(text string) {
		if separate {
			content("\n\n")
			separate = false
		}
		wrote, respText = true, true
		content(text)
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
		text := answerText(ev.Content)
		if ev.Partial {
			if text != "" {
				streamed = true
				write(text)
			}
			continue
		}
		// The final response repeats what its partials streamed; only a
		// response without partials is shown from it.
		if !streamed && text != "" {
			write(text)
		}
		// Text written next to tool calls (a preamble) is set off from the
		// next response's text by a blank line, emitted only before more
		// text, so never at the start or the end of the answer.
		if respText && hasFunctionCall(ev.Content) {
			separate = true
		}
		streamed, respText = false, false
	}
	res.CodeOutputs, res.Steps, res.ToolCalls = run.result()
	if runErr == nil && !wrote {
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
// the tool steps and the code outputs.
type topicAgentRun struct {
	step trajectoryEmit

	mu          sync.Mutex
	modelCalls  int
	toolCalls   int
	codeOutputs []string
}

func (r *topicAgentRun) result() ([]string, int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.codeOutputs...), r.modelCalls, r.toolCalls
}

func (r *topicAgentRun) spent() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.modelCalls > topicAgentMaxSteps
}

// beforeModel counts the call. Past topicAgentMaxSteps the call goes
// without tools; a call after that one ends the run.
func (r *topicAgentRun) beforeModel(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	r.mu.Lock()
	r.modelCalls++
	n := r.modelCalls
	r.mu.Unlock()
	switch {
	case n > topicAgentMaxSteps+1:
		r.mu.Lock()
		r.modelCalls-- // not made
		r.mu.Unlock()
		return nil, errTopicAgentStepLimit
	case n > topicAgentMaxSteps && req.Config != nil:
		req.Config.Tools = nil
		req.Config.ToolConfig = nil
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
	if name == "code_exec" && !failed {
		r.mu.Lock()
		r.codeOutputs = append(r.codeOutputs, text)
		r.mu.Unlock()
	}
	if r.step == nil {
		return nil, nil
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
	return nil, nil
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
