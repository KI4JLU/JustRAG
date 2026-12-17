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

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/pgxutil"
)

const (
	// maxParallelSubagents is how many sub-agents of one answer work at the
	// same time; further calls of a response wait for a free place.
	maxParallelSubagents = 6
	// subagentTimeout bounds one sub-agent, so that one that hangs fails
	// alone and the answer goes on. It ends earlier when the turn's own time
	// runs out (adkbridge.WorkTime).
	subagentTimeout = 15 * time.Minute
	// minSubagentTime is the least time worth starting a sub-agent with.
	minSubagentTime = 20 * time.Second
	// maxSubagentRows bounds the nested tool rows kept with one answer.
	maxSubagentRows = 400
	// subagentOutputCap fits a researcher's report (about 4000 words).
	subagentOutputCap = 32 << 10
	// subagentErrorReserve leaves room for the error next to a partial result.
	subagentErrorReserve = 512
	subagentSaveTimeout  = 5 * time.Second
)

// SubagentStepEvent is the CUSTOM event of one step of a sub-agent: its value
// is the TrajectoryEvent the stored answer will carry. A step with
// parent_call_id is nested under that call; one without settles the call
// itself, which the tool result does only once all calls of a response ended.
const SubagentStepEvent = "justrag.subagent_step.v1"

// Kinds of harness_plugin_events a sub-agent writes.
const (
	subagentStartKind = "agent.subagent_start"
	subagentStepKind  = "agent.subagent_step"
	subagentEndKind   = "agent.subagent_end"
)

// End states of a sub-agent run.
const (
	subagentOK        = "ok"
	subagentFailed    = "failed"
	subagentStopped   = "stopped"
	subagentTimedOut  = "timed_out"
	subagentStepLimit = "step_limit_reached"
)

// subagentTurn is what the sub-agents of one answer share. Its methods are
// safe for concurrent use.
type subagentTurn struct {
	store     *PGStore
	chatID    string
	emit      agui.Emit // safe for concurrent use; nil drops the events
	allowance *subagentAllowance
	slots     chan struct{}
	web       *agentWebTurn // the main agent's: the source book
	progress  *turnProgress // nil saves nothing for a retry
	// results and batchBytes bound the parallel results of one step (fitBatch).
	results    *savedResults
	batchBytes int
}

// newSubagentTurn keeps its counts in web's, which a pause checkpoints.
func newSubagentTurn(store *PGStore, chatID string, emit agui.Emit, web *agentWebTurn) *subagentTurn {
	return &subagentTurn{store: store, chatID: chatID, emit: emit, web: web, allowance: &subagentAllowance{mu: &web.mu, uses: web.uses}, slots: make(chan struct{}, maxParallelSubagents)}
}

// subagentRowsKey counts an answer's nested rows beside its tool calls.
const subagentRowsKey = "Agent.rows"

// row counts one nested row; false once the answer has all it may keep.
func (t *subagentTurn) row() bool {
	t.allowance.mu.Lock()
	defer t.allowance.mu.Unlock()
	if t.allowance.uses[subagentRowsKey] >= maxSubagentRows {
		return false
	}
	t.allowance.uses[subagentRowsKey]++
	return true
}

// subagentRun is one sub-agent at work for one tool call.
type subagentRun struct {
	turn   *subagentTurn
	tool   string // the calling tool: Agent or a delegate_ tool
	agent  string
	actor  string
	callID string
	// plugin and commit name a plugin sub-agent's revision.
	plugin, commit string
	steps          *callSteps // nil for a plugin sub-agent, which has its own limit
	// sources are the topic sources it found, nil for a plugin sub-agent.
	sources *subagentSources
	// resume names the interrupted call whose work it goes on with, "" for
	// one that had the same prompt, if there is one.
	resume string
	work   *subagentWork
	// mu guards what follows: calls of one response end in parallel.
	mu sync.Mutex
	// ended are the calls whose outcome is a step already.
	ended map[string]bool
	// log turns the child's events into rows exactly as a stored answer does.
	log answerStepBuilder
	// skills maps a running load_skill call to its skill.
	skills map[string]string
}

// execute waits for a free place, builds the sub-agent (build also checks
// again that it may still run), runs it on prompt in a session of its own and returns its final text as the tool result. Every failure is a
// result too: the calling agent goes on without it.
func (r *subagentRun) execute(ctx agent.Context, prompt string, build func(ctx context.Context) (agent.Agent, error)) (map[string]any, error) {
	select {
	case r.turn.slots <- struct{}{}:
		defer func() { <-r.turn.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	limit := adkbridge.WorkTime(ctx, subagentTimeout)
	if limit < minSubagentTime {
		return map[string]any{"error": "There is no time left for a sub-agent. Answer with what you have."}, nil
	}
	var err error
	if r.work, err = newSubagentWork(ctx, r.turn.progress, r.callID, r.actor, r.commit, prompt, r.resume); errors.Is(err, errNoSavedWork) {
		return map[string]any{"error": noSavedWorkText}, nil
	} else if err != nil {
		return nil, err
	}
	if w := r.work; w != nil {
		if r.sources != nil && w.sources != nil {
			r.sources.add(w.sources.all())
		}
		w.sources = r.sources
	}
	workCtx := context.WithValue(context.WithValue(ctx, subagentWorkKey{}, r.work), subagentRunKey{}, r)
	child, err := build(workCtx)
	if err != nil {
		r.work.release(ctx)
		var visible *mcp.VisibleError
		if errors.As(err, &visible) {
			return map[string]any{"error": visible.Msg}, nil
		}
		logctx.From(ctx).Error("agentchat: build sub-agent", "agent", r.agent, "error", err)
		return map[string]any{"error": "The sub-agent could not start."}, nil
	}
	if err := r.event(ctx, subagentStartKind, nil); err != nil {
		r.work.release(ctx)
		return nil, fmt.Errorf("start sub-agent: %w", err)
	}
	status := subagentFailed
	// Deferred, so that a panic in the run still ends it in the protocol.
	defer func() { r.end(ctx, status) }()
	runCtx, cancel := context.WithTimeout(workCtx, limit)
	defer cancel()
	text, err := r.run(runCtx, ctx.UserID(), child, prompt)
	switch {
	case ctx.Err() != nil || errors.Is(err, errSubagentTurnEnded):
		status = subagentStopped
		return map[string]any{"error": "The sub-agent was stopped."}, nil
	case errors.Is(err, errAgentStepLimit) || err == nil && r.steps.reached():
		status = subagentStepLimit
		return subagentFailure(status, "The sub-agent reached its step limit before it finished.", text), nil
	case runCtx.Err() != nil || errors.Is(err, adkbridge.ErrModelSilent):
		status = subagentTimedOut
		return subagentFailure(status, "The sub-agent took too long and was ended.", text), nil
	case err != nil:
		logctx.From(ctx).Warn("agentchat: sub-agent failed", "agent", r.agent, "error", err)
		return subagentFailure(status, "The sub-agent failed.", text), nil
	case text == "":
		return subagentFailure(status, "The sub-agent ended without a result.", ""), nil
	}
	status = subagentOK
	r.work.finished(ctx, text)
	return map[string]any{"result": text}, nil
}

// subagentFailure is a failed run's result. The text goes beside the error,
// not into it: readers without citations see a call's error.
func subagentFailure(status, msg, partial string) map[string]any {
	out := map[string]any{"error": msg, "status": status}
	if partial != "" {
		out["partial_result"] = boundedResponse(agentToolName, map[string]any{"result": partial}, subagentOutputCap-subagentErrorReserve)["result"]
	}
	return out
}

// run executes the child and returns the text of its last message. The
// session is in memory and dropped: nothing of the child reaches the chat's
// history but its result.
func (r *subagentRun) run(ctx context.Context, userID string, child agent.Agent, prompt string) (text string, err error) {
	sessions := batchSessions{Service: session.InMemoryService(), results: r.turn.results, budget: r.turn.batchBytes}
	rn, err := runner.New(runner.Config{AppName: agentChatApp, Agent: child, SessionService: sessions})
	if err != nil {
		return "", fmt.Errorf("sub-agent runner: %w", err)
	}
	created, err := sessions.Create(ctx, &session.CreateRequest{AppName: agentChatApp, UserID: userID})
	if err != nil {
		return "", fmt.Errorf("sub-agent session: %w", err)
	}
	input := genai.NewContentFromText(prompt, genai.RoleUser)
	if w := r.work; w.resumed() {
		text := subagentResumeText
		more := r.resume != "" && strings.TrimSpace(prompt) != "" && !slices.Contains(w.tasks, pgxutil.Text(prompt))
		if report := w.report(); report != "" {
			if !more {
				return report, nil
			}
			text = subagentMoreText
		}
		for _, p := range w.pages {
			r.turn.results.restorePages(p.result, p.pages)
		}
		for _, c := range w.contents {
			ev := session.NewEvent(ctx, "resumed")
			ev.Content, ev.Author = c, child.Name()
			if c.Role == genai.RoleUser && !hasResponse(c) {
				ev.Author = "user"
			}
			// Each result was saved as its call ended, before the batch was fitted.
			if err := sessions.AppendEvent(ctx, created.Session, ev); err != nil {
				return "", fmt.Errorf("restore sub-agent: %w", err)
			}
		}
		if more {
			text += "\n\n" + prompt
		}
		input = genai.NewContentFromText(text, genai.RoleUser)
	}
	r.work.task(ctx, prompt, input)
	for ev, err := range rn.Run(ctx, userID, created.Session.ID(), input, agent.RunConfig{StreamingMode: agent.StreamingModeSSE}) {
		if err != nil {
			if cut := (*cutOffError)(nil); text == "" && errors.As(err, &cut) {
				text = strings.TrimSpace(cut.text)
			}
			return text, err
		}
		if ev.ErrorCode != "" || ev.ErrorMessage != "" {
			return text, fmt.Errorf("sub-agent model error %q: %s", ev.ErrorCode, ev.ErrorMessage)
		}
		if ev.Partial || ev.Content == nil {
			continue
		}
		if t, final := messageResult(ev.Content); final {
			text = t
		}
		if ev.Content.Role == genai.RoleModel {
			r.work.message(ctx, ev.Content)
		}
		for _, p := range ev.Content.Parts {
			if p != nil && p.FunctionResponse != nil {
				// Most are saved already, as each call ended (toolCallBudget).
				r.callEnded(ctx, p.FunctionResponse.ID, p.FunctionResponse.Name, p.FunctionResponse.Response)
				continue
			}
			r.observe(ctx, p)
		}
	}
	return text, ctx.Err()
}

type subagentRunKey struct{}

func subagentRunFrom(ctx context.Context) *subagentRun {
	r, _ := ctx.Value(subagentRunKey{}).(*subagentRun)
	return r
}

func hasResponse(c *genai.Content) bool {
	return slices.ContainsFunc(c.Parts, func(p *genai.Part) bool { return p != nil && p.FunctionResponse != nil })
}

// messageResult is the visible text of a model message without tool calls.
func messageResult(c *genai.Content) (string, bool) {
	var b strings.Builder
	for _, p := range c.Parts {
		if p == nil || p.Thought {
			continue
		}
		if p.FunctionCall != nil || p.FunctionResponse != nil {
			return "", false
		}
		b.WriteString(p.Text)
	}
	return strings.TrimSpace(b.String()), true
}

// callEnded saves and shows a call's outcome as soon as it ended, which can be
// long before its siblings: a server that dies meanwhile leaves it finished.
func (r *subagentRun) callEnded(ctx context.Context, id, name string, result map[string]any) {
	r.work.result(ctx, id, result, r.turn.results.pagesOf(result)...)
	if ctx.Err() != nil && result["error"] != nil {
		return
	}
	r.mu.Lock()
	seen := r.ended[id]
	if r.ended == nil {
		r.ended = map[string]bool{}
	}
	r.ended[id] = true
	r.mu.Unlock()
	if !seen {
		r.observe(ctx, &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: id, Name: name, Response: result}})
	}
}

// observe records one part of the child's work as a nested step: its tool
// calls, their outcome and the skills it loaded. Its thinking and its task
// list stay its own.
func (r *subagentRun) observe(ctx context.Context, p *genai.Part) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var id string
	switch {
	case p == nil || p.Thought:
		return
	case p.FunctionCall != nil:
		id = p.FunctionCall.ID
		switch p.FunctionCall.Name {
		case todoWriteToolName:
			return
		case "load_skill":
			name, _ := p.FunctionCall.Args["name"].(string)
			if resource, _ := p.FunctionCall.Args["resource"].(string); resource == "" {
				if r.skills == nil {
					r.skills = map[string]string{}
				}
				r.skills[id] = name[strings.LastIndex(name, "/")+1:]
			}
			return
		}
		if !r.turn.row() {
			return
		}
	case p.FunctionResponse != nil:
		id = p.FunctionResponse.ID
	default:
		return
	}
	before := len(r.log.steps)
	if skill, ok := r.skills[id]; ok && p.FunctionResponse != nil {
		delete(r.skills, id)
		if _, failed := p.FunctionResponse.Response["error"]; !failed && r.turn.row() {
			raw, _ := json.Marshal(skill)
			r.log.add("skill", raw)
		}
	} else if raw, err := json.Marshal(p); err == nil {
		r.log.add("part", raw)
	}
	for _, step := range r.log.steps[before:] {
		step.ParentCallID, step.ToolCallID = r.callID, id
		// Stored first: a step on screen is one a reload shows as well.
		if err := r.event(ctx, subagentStepKind, map[string]any{"step": step}); err != nil {
			logctx.From(ctx).Warn("agentchat: store sub-agent step", "error", err)
			continue
		}
		r.send(ctx, step)
	}
}

// end records how the run ended, also for a stopped turn, and settles the
// call's row at once: its result is in the stream only after its siblings'.
func (r *subagentRun) end(ctx context.Context, status string) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subagentSaveTimeout)
	defer cancel()
	if err := r.event(saveCtx, subagentEndKind, map[string]any{"status": status}); err != nil {
		logctx.From(ctx).Warn("agentchat: store sub-agent end", "error", err)
		return
	}
	if decision := subagentDecision(status); decision != "" {
		r.send(ctx, TrajectoryEvent{Stage: "decision", Decision: decision, Reason: r.tool, ToolCallID: r.callID})
	}
}

// subagentDecision is the result step of a run's end status, "" for a
// stopped run: the turn's own state says so.
func subagentDecision(status string) string {
	switch status {
	case subagentOK:
		return "agent_tool_call_result"
	case subagentStopped, "":
		return ""
	}
	return "agent_tool_call_failed"
}

func (r *subagentRun) send(ctx context.Context, step TrajectoryEvent) {
	if r.turn.emit == nil || ctx.Err() != nil {
		return
	}
	if err := r.turn.emit(events.NewCustomEvent(SubagentStepEvent, events.WithValue(step))); err != nil && ctx.Err() == nil {
		logctx.From(ctx).Warn("agentchat: send sub-agent step", "error", err)
	}
}

func (r *subagentRun) event(ctx context.Context, kind string, more map[string]any) error {
	details := map[string]any{"agent": r.agent, "call_id": r.callID, "tool": r.tool}
	if r.plugin != "" {
		details["plugin_id"], details["commit"] = r.plugin, r.commit
	}
	for k, v := range more {
		details[k] = v
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = r.turn.store.pool.Exec(ctx, `INSERT INTO harness_plugin_events(chat_id,actor,kind,details) VALUES($1,$2,$3,$4)`,
		r.turn.chatID, r.actor, kind, pgxutil.JSONB(raw))
	return err
}

// addSubagent adds a stored sub-agent event to the answer's steps: a nested
// step as it was sent, and the end as the call's result step.
func (b *answerStepBuilder) addSubagent(kind string, payload json.RawMessage) {
	var d struct {
		CallID string           `json:"call_id"`
		Tool   string           `json:"tool"`
		Status string           `json:"status"`
		Step   *TrajectoryEvent `json:"step"`
	}
	if json.Unmarshal(payload, &d) != nil || d.CallID == "" {
		return // runs stored before nested steps existed
	}
	if kind == subagentStepKind {
		if d.Step != nil {
			b.steps = append(b.steps, *d.Step)
		}
		return
	}
	if decision := subagentDecision(d.Status); decision != "" && !b.settled[d.CallID] {
		if b.settled == nil {
			b.settled = map[string]bool{}
		}
		b.settled[d.CallID] = true
		b.ends = append(b.ends, TrajectoryEvent{Stage: "decision", Decision: decision, Reason: d.Tool, ToolCallID: d.CallID})
	}
}

// finish puts the early ends of sub-agent calls after their calls. The two
// come from different clocks (the app's and the database's), so an end can
// sort before its call.
func (b *answerStepBuilder) finish() []TrajectoryEvent {
	for _, end := range b.ends {
		if b.calls[end.ToolCallID] {
			b.steps = append(b.steps, end)
		}
	}
	b.ends = nil
	return b.steps
}

// projectSubagentStep is a nested step in the agent protocol: the tool, its
// arguments' preview and its outcome.
func projectSubagentStep(details map[string]any) map[string]any {
	step, _ := details["step"].(map[string]any)
	out := map[string]any{"agent": details["agent"], "call_id": details["call_id"]}
	text := func(keys ...string) string {
		i := slices.IndexFunc(keys, func(k string) bool { s, _ := step[k].(string); return s != "" })
		if i < 0 {
			return ""
		}
		return step[keys[i]].(string)
	}
	if step["stage"] == AgentSkillLoadStage {
		out["tool"], out["arguments"] = "load_skill", text("query")
		return out
	}
	out["tool"] = text("reason")
	switch step["decision"] {
	case "agent_tool_call_result":
		out["status"] = "ok"
	case "agent_tool_call_failed":
		out["status"] = "error"
	default:
		if preview := text("query", "args"); preview != "" {
			out["arguments"] = preview
		}
	}
	return out
}
