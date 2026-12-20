package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/agent/workflowagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/workflow"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/logctx"
)

// Session state keys the retrieve node writes (non-temp, so they survive a
// pause): the dead-end nodes recompute the offered actions from them
// server-side, never from the client.
const (
	AgentChatStateQuestion = "agentchat.question"
	AgentChatStateReason   = "agentchat.reason"
)

// agentNoEvidenceText is kb_search's result when retrieval abstains: the
// model must not see rendered chunks whose [n] markers Sources() lacks.
const agentNoEvidenceText = "Keine relevanten Treffer in den Quellen des Themas."

// filesOnlyInstruction follows the agent's instruction when its topic had
// nothing for the question but the conversation has files.
const filesOnlyInstruction = "\nThe attached knowledge base has nothing relevant to this question. Look in the attached files before you answer. If they do not answer it either, say that you found nothing in the knowledge base or in the files. Cite only [n] numbers that a tool result of this answer gives you."

// filesGoneInstruction takes its place when the answer goes on after the files
// can no longer be opened: not looking is not finding nothing.
const filesGoneInstruction = "\nThe attached knowledge base has nothing relevant to this question, and the attached files cannot be opened any more. Use what was read from them before, and say that they are not available now."

// agentTopicWithdrawnText is kb_search's result for a topic that was taken
// offline (errTopicWithdrawn).
const agentTopicWithdrawnText = "This topic is being revised at the moment and cannot be searched. Tell the user so if their question is about it, and answer without it."

// topicWithdrawnInstruction is the same for the whole turn, and covers what the
// history still holds of the topic.
const topicWithdrawnInstruction = "\nThe attached knowledge base was taken offline and is being revised at the moment. It cannot be searched, and results saved from it cannot be opened. Do not search or recommend it. Answer questions that do not need it as usual. If a question is about it, say that it is being revised, and mark anything you repeat from earlier answers or search results as possibly outdated."

// agentTopicNotJoinedText is kb_search's result for a public topic the user
// has not joined (errTopicNotJoined).
const agentTopicNotJoinedText = "The user has not joined this topic, so it cannot be searched or cited. If their question is about it, recommend it and ask them to join it with the join button above the input, and answer without it."

// topicNotJoinedInstruction is the same for the whole turn.
const topicNotJoinedInstruction = "\nThe attached knowledge base is a public topic the user has not joined. You cannot search it, and you must not cite it or present anything from it as a source. If it fits the question, recommend it and ask the user to join it with the join button above the input, so that you can search it. Answer questions that do not need it as usual."

// agentTopicDroppedText replaces a kb_search result the model sees again once
// the topic cannot be searched (redactDroppedResults).
const agentTopicDroppedText = "Removed: a topic this search covered cannot be searched now, so its results are no evidence any more. Search the other topics again if you need them."

// agentTopicGoneText replaces one topic's part of a kb_search result of
// several once that topic cannot be searched (redactDroppedResults).
const agentTopicGoneText = "Removed: this topic cannot be searched now, so these results are no evidence any more."

// agentNoTopicText is kb_search's result without topic ids in a chat without
// a topic.
const agentNoTopicText = "No topic is attached to this chat. Find the user's topics with topic_search and pass the ids of up to 3 of them as topicIds."

// agentBadTopicIDText and agentTooManyTopicsText refuse kb_search's topic ids.
const (
	agentBadTopicIDText    = "topicIds must be topic ids from topic_search."
	agentTooManyTopicsText = "Search at most 3 topics per call."
	// agentChatTopicsFullText: the chat's topic set is full; a new topic
	// cannot be searched in it.
	agentChatTopicsFullText = "This chat already uses the most topics it can; search the topics it uses, or suggest a new chat for this topic."
)

// agentTopicNotFoundText stands for a topic id the user has no topic for.
const agentTopicNotFoundText = "No such topic is available to the user. Use topic_search to find their topics."

// topicRefusal is kb_search's result and the turn's instruction for a search
// refused with errTopicWithdrawn or errTopicNotJoined.
func topicRefusal(err error) (text, instruction string) {
	if errors.Is(err, errTopicNotJoined) {
		return agentTopicNotJoinedText, topicNotJoinedInstruction
	}
	return agentTopicWithdrawnText, topicWithdrawnInstruction
}

// topicUnavailableInstruction: instruction says the topic cannot be searched.
func topicUnavailableInstruction(instruction string) bool {
	return instruction == topicWithdrawnInstruction || instruction == topicNotJoinedInstruction
}

// topicUpdatedInstruction warns of what the history still holds from before the
// topic was released again.
const topicUpdatedInstruction = "\nThe attached knowledge base was updated after some of the earlier answers in this chat. Those answers, and search results and saved files from that time, may be outdated. Base your answer on the sources you get for the current question, and search again instead of relying on earlier results. If the current sources contradict an earlier answer, say so."

// agentToolBudgetExhaustedText is the result of an answer-time tool call
// past the turn's cap.
const agentToolBudgetExhaustedText = "Werkzeug-Budget für diese Antwort erschöpft: beantworte die Frage jetzt mit dem vorhandenen Kontext."

// FileCounter reports how many files a KB holds.
type FileCounter func(ctx context.Context, kbID string) (int, error)

// AgentFlowDeps are the per-turn dependencies of NewAgentFlow.
type AgentFlowDeps struct {
	ResumeAnswer    bool
	FileInstruction string
	// TopicInstruction follows it: topicWithdrawnInstruction,
	// topicNotJoinedInstruction, topicUpdatedInstruction or "".
	TopicInstruction string
	// GoneTopics are topics of the chat (its set, or cited by its answers)
	// that cannot be searched now; TopicInstruction says so. Their evidence is
	// dropped.
	GoneTopics []string
	// HasFiles: the answer agent can open files the user attached. A topic
	// without a hit is then no dead end.
	HasFiles    bool
	Instruction string // agent definition; permits a direct answer without a retriever
	Model       model.LLM
	Retriever   *AgentRetriever
	// Tools are the allowlisted answer-time tools for this route.
	Tools []tool.Tool
	// FileCounter, when set, routes a KB with no files to no_files before
	// retrieval. nil skips the check.
	FileCounter FileCounter
	// Allowed are the tool names a dead end may offer (DeadEndActions,
	// filtered by adkbridge.VisibleActions). Empty offers nothing.
	Allowed []string
	// ActDispatch executes a chosen action (see ActDispatchers); entries
	// for tools outside Allowed are dropped.
	ActDispatch map[string]adkbridge.DispatchFunc
	// Available reports whether a dead-end tool can run for this user right
	// now (web search enabled and configured, Confluence enabled and
	// connected). suggest and act both apply it, so a button is never
	// offered that would fail. nil treats every dispatchable tool as
	// available.
	Available ActionAvailability
	// MaxToolCalls caps the answer agent's tool calls per turn
	// (chat_answer_tools_max_rounds); 0 = no cap.
	MaxToolCalls int
	// Todos is the turn's TodoWrite allowance (todoWriteTool); nil when the
	// flow offers no TodoWrite.
	Todos *todoAllowance
	// Agents is the turn's Agent allowance (agentToolFor); nil without the tool.
	Agents *subagentAllowance
	// Progress saves the turn's sources and files after a tool call; may be nil.
	Progress *turnProgress
	// Results keeps the full text of shortened tool results; may be nil.
	Results *savedResults
	// IncludeAnswerHistory lets the detached answer read the committed transcript.
	IncludeAnswerHistory bool
	// Language is the request's forwardedProps.language; it selects the
	// dead-end texts and action labels (German unless "en"). ActDispatch
	// must be built for the same language (ActDispatchers).
	Language string
}

// ActionAvailability is AgentFlowDeps.Available.
type ActionAvailability func(ctx context.Context, sc adkbridge.Scope, tool string) bool

// NewAgentFlow returns the per-turn workflow agent:
//
//	Start → retrieve ─found→ answer → sources
//	                 └no_evidence|no_files→ suggest ⏸ → act ─web_answer→ web_answer
//	                                                  └no_actions→ dead_end
//
// With HasFiles the answer comes next either way: the attached files can hold
// what the topic does not.
//
// suggest pauses with the offered actions; the resume payload is act's
// input. act ends the turn itself unless the user chose a web search.
func NewAgentFlow(deps AgentFlowDeps) (agent.Agent, error) {
	if deps.Model == nil || (deps.Retriever == nil && deps.Instruction == "") {
		return nil, errors.New("chat: agent flow needs a model and answer instructions")
	}
	retriever := deps.Retriever
	refused := func(err error) string {
		_, instruction := topicRefusal(err)
		if deps.TopicInstruction == instruction {
			return deps.Instruction
		}
		// The topic's state changed since the turn was set up.
		return deps.Instruction + instruction
	}
	if retriever != nil {
		retriever.refused = refused
		if deps.ResumeAnswer && topicUnavailableInstruction(deps.TopicInstruction) {
			// The topic was withdrawn or left since the answer paused: what its
			// retrieval found is no current evidence any more.
			retriever.dropTopicEvidence(retriever.Bound, true, deps.Instruction)
		}
		for _, id := range deps.GoneTopics {
			retriever.dropTopicEvidence(id, false, "")
		}
	}
	budget := &toolCallBudget{max: deps.MaxToolCalls, todos: deps.Todos, agents: deps.Agents, noAnswer: agentTextsFor(deps.Language).noAnswer, progress: deps.Progress, results: deps.Results}
	var history llmagent.IncludeContents
	if deps.IncludeAnswerHistory {
		history = llmagent.IncludeContentsDefault
	}
	callbacks := []llmagent.BeforeModelCallback{budget.beforeModel}
	if retriever != nil {
		callbacks = append(callbacks, retriever.redactDroppedResults)
	}
	afterTools := []llmagent.AfterToolCallback{budget.afterTopicTool}
	if deps.Instruction != "" {
		afterTools = []llmagent.AfterToolCallback{retriever.recordSearchSources, budget.afterTool}
		callbacks = append(callbacks, retriever.measureContextPrefix)
	}
	answerAgent, err := llmagent.New(llmagent.Config{
		Name:        "answer",
		Description: "Answers the question using the conversation and any retrieved evidence.",
		Model:       deps.Model,
		InstructionProvider: func(agent.ReadonlyContext) (string, error) {
			if retriever == nil {
				return deps.Instruction + deps.FileInstruction, nil
			}
			if retriever.unattached() {
				// No attached topic: no floor retrieval and its prompt.
				return deps.Instruction + deps.FileInstruction + deps.TopicInstruction, nil
			}
			return retriever.SystemPrompt() + deps.FileInstruction + deps.TopicInstruction, nil
		},
		IncludeContents:      history,
		Tools:                deps.Tools,
		BeforeModelCallbacks: callbacks,
		AfterModelCallbacks:  []llmagent.AfterModelCallback{budget.afterModel},
		BeforeToolCallbacks:  []llmagent.BeforeToolCallback{budget.beforeTool},
		AfterToolCallbacks:   afterTools,
	})
	if err != nil {
		return nil, fmt.Errorf("chat: answer agent: %w", err)
	}
	if retriever == nil || retriever.unattached() || deps.ResumeAnswer {
		return answerAgent, nil
	}
	answer, err := workflow.NewAgentNode(answerAgent, workflow.NodeConfig{})
	if err != nil {
		return nil, fmt.Errorf("chat: answer node: %w", err)
	}
	filesOnly := ""
	if deps.HasFiles {
		filesOnly = deps.Instruction + filesOnlyInstruction
	}
	retrieve := agentRetrieveNode(retriever, deps.FileCounter, filesOnly, refused)
	sources := agentSourcesNode(retriever)

	edges := workflow.Concat(
		workflow.Chain(workflow.Start, retrieve),
		[]workflow.Edge{{From: retrieve, To: answer, Route: workflow.StringRoute(adkbridge.RouteFound)}},
		workflow.Chain(answer, sources),
	)
	deadEnd, err := deadEndEdges(retrieve, deps)
	if err != nil {
		return nil, err
	}
	edges = append(edges, deadEnd...)
	return workflowagent.New(workflowagent.Config{
		Name:        "agentchat",
		Description: "Agentic chat turn: retrieval floor, then answer.",
		Edges:       edges,
	})
}

// webAnswerAgent is the author of answers written from web results alone.
const webAnswerAgent = "web_answer"

// deadEndEdges wires the no_evidence and no_files routes to suggest → act.
// suggest → act is the Default route: a resume hands the payload over
// with no event, and only unconditional or Default edges fire then.
func deadEndEdges(retrieve workflow.Node, deps AgentFlowDeps) ([]workflow.Edge, error) {
	webAgent, err := llmagent.New(llmagent.Config{
		Name:        webAnswerAgent,
		Description: "Answers the question from the web search results the user asked for.",
		Model:       deps.Model,
		Instruction: webAnswerInstruction,
		// Only the current turn (the question and the fenced results act
		// hands over): the session's earlier KB chunks and answers must not
		// sit next to attacker-controlled web text, which could exfiltrate
		// them through links or images in the answer. Explicit, so it does
		// not depend on the node placement's default.
		IncludeContents: llmagent.IncludeContentsNone,
	})
	if err != nil {
		return nil, fmt.Errorf("chat: web answer agent: %w", err)
	}
	webAnswer, err := workflow.NewAgentNode(webAgent, workflow.NodeConfig{})
	if err != nil {
		return nil, fmt.Errorf("chat: web answer node: %w", err)
	}
	// One allowlist-filtered map for both nodes, so suggest offers exactly
	// what act can run.
	dispatch := allowlistedDispatch(deps.ActDispatch, deps.Allowed)
	offer := actionOffer{allowed: deps.Allowed, dispatch: dispatch, available: deps.Available, texts: agentTextsFor(deps.Language)}
	suggest := agentSuggestNode(offer)
	act := agentActNode(offer)
	// Repeats suggest's text as the turn's final output.
	deadEnd := workflow.NewFunctionNode("dead_end",
		func(_ agent.Context, text string) (string, error) { return text, nil }, workflow.NodeConfig{})
	return []workflow.Edge{
		{From: retrieve, To: suggest, Route: workflow.MultiRoute[string]{adkbridge.RouteNoEvidence, adkbridge.RouteNoFiles}},
		{From: suggest, To: deadEnd, Route: workflow.StringRoute(routeNoActions)},
		{From: suggest, To: act, Route: workflow.Default},
		{From: act, To: webAnswer, Route: workflow.StringRoute(routeWebAnswer)},
	}, nil
}

// agentRetrieveNode runs the production retrieval floor for the question
// (the node input) and routes found / no_evidence / no_files. Its output is
// the question, which the answer node receives as user content. With filesOnly,
// a search without a hit is answered under that instruction. A topic the agent
// may not search (topicUnavailable) is no dead end: the question is answered
// under the instruction refused returns for the refusal.
func agentRetrieveNode(r *AgentRetriever, files FileCounter, filesOnly string, refused func(error) string) workflow.Node {
	return workflow.NewEmittingFunctionNode("retrieve",
		func(ctx agent.Context, q string, emit func(*session.Event) error) (string, error) {
			route, query, err := agentRetrieveRoute(ctx, r, files, q)
			if topicUnavailable(err) {
				r.dropTopicEvidence(r.Bound, true, refused(err))
				route, err = adkbridge.RouteFound, nil
			}
			if err != nil {
				return "", err
			}
			if filesOnly != "" && route != adkbridge.RouteFound {
				r.answerWith(filesOnly)
				route = adkbridge.RouteFound
			}
			ev := session.NewEvent(ctx, ctx.InvocationID())
			ev.Routes = []string{route}
			// The dead end offers the condensed query to web search, which has no history.
			ev.Actions.StateDelta = map[string]any{AgentChatStateQuestion: query, AgentChatStateReason: route}
			if sc, ok := adkbridge.ScopeFrom(ctx); ok && sc.AgentID != "" {
				ev.Actions.StateDelta[contextSourceInvocation] = ev.InvocationID
				var refs []map[string]any
				for _, src := range r.Sources() {
					refs = append(refs, contextSourceRef(src))
				}
				if len(refs) > 0 {
					ev.CustomMetadata = map[string]any{contextRefsKey: refs}
				}
			}
			if err := emit(ev); err != nil {
				return "", err
			}
			return q, nil
		}, workflow.NodeConfig{})
}

// agentRetrieveRoute routes the turn and returns the query the floor
// retrieval searched (the question itself when it routed before
// retrieval).
func agentRetrieveRoute(ctx context.Context, r *AgentRetriever, files FileCounter, q string) (route, query string, err error) {
	sc, ok := adkbridge.ScopeFrom(ctx)
	if !ok {
		return "", q, adkbridge.ErrNoScope
	}
	if sc.KBID == "" {
		if len(sc.LibraryFileIDs) > 0 {
			return "", q, adkbridge.ErrLibraryScopeUnsupported
		}
		return adkbridge.RouteNoFiles, q, nil
	}
	// The node dispatches kb_search itself, outside the bridge's tool
	// policy, so it enforces kb_search's role floor (fails closed on an
	// empty or unknown role) — as adkbridge.RetrieveNode does.
	if need := adkbridge.PolicyFor("kb_search").RequiresRole; !adkbridge.RoleAtLeast(sc.Role, need) {
		return "", q, fmt.Errorf("%w: kb_search requires role %s", adkbridge.ErrForbiddenTool, need)
	}
	if files != nil {
		n, err := files(ctx, sc.KBID)
		switch {
		case err != nil:
			// Fail soft: an empty KB then routes no_evidence via retrieval.
			logctx.From(ctx).Warn("agentchat: file count failed", "kb_id", sc.KBID, "error", err)
		case n == 0:
			return adkbridge.RouteNoFiles, q, r.mayView(ctx, sc.KBID)
		}
	}
	query = r.floorQuery(ctx, q)
	args, err := json.Marshal(map[string]any{"query": query})
	if err != nil {
		return "", query, err
	}
	res, err := r.search(ctx, sc.KBID, "kb_search", args)
	if err != nil {
		return "", query, err
	}
	if len(res.Chunks) == 0 {
		return adkbridge.RouteNoEvidence, query, nil
	}
	return adkbridge.RouteFound, query, nil
}

// agentSourcesNode emits the turn's final numbered sources ([]ChatSource
// JSON) as the justrag.sources.v1 CUSTOM event. It has no output: the
// answer already reached the client as model text, and a string output
// would be shown a second time as the run's final word.
func agentSourcesNode(r *AgentRetriever) workflow.Node {
	return workflow.NewEmittingFunctionNode("sources",
		func(ctx agent.Context, _ string, emit func(*session.Event) error) (any, error) {
			ev := session.NewEvent(ctx, ctx.InvocationID())
			ev.CustomMetadata = agui.CustomMetadata(agui.SourcesEvent, r.Sources())
			return nil, emit(ev)
		}, workflow.NodeConfig{})
}

// toolCallBudget caps the answer agent's tool calls in one turn (the
// legacy answer-tools loop's chat_answer_tools_max_rounds). One per flow,
// i.e. per request. max 0 = no cap.
type toolCallBudget struct {
	max  int
	mu   sync.Mutex
	used int
	// files counts the file tools' calls, which have a cap of their own
	// (maxFileToolCalls): they are cheap, and a skill's work takes many.
	files int
	// todos is the turn's TodoWrite allowance: the tool counts its calls.
	todos *todoAllowance
	// agents is the turn's Agent allowance, counted by that tool.
	agents *subagentAllowance
	// child marks a sub-agent's budget.
	child    bool
	progress *turnProgress
	// results keeps the full text of results this caps.
	results *savedResults
	// noAnswer is shown when the agent had to stop and wrote nothing.
	noAnswer string
	// refusedByCap: a call of this round was past its cap.
	refusedByCap bool
	repeats      toolRepeatGuard
	ending       wrapUp
}

// maxAgentToolCalls caps an independent agent's tool calls in one run. The
// topic chat's chat_answer_tools_max_rounds (1 to 10) is far too low for work
// in many steps; the web tools keep their own lower caps, the agent's max_steps
// and the turn's time limit bound the rest.
const maxAgentToolCalls = 50

// maxFileToolCalls caps one agent's calls of Read, Glob, Grep, Write, Edit,
// Bash and SendUserFile in one run, whatever the cap of its other calls: long
// research must still be able to hand over its report.
const maxFileToolCalls = 100

func fileTool(name string) bool {
	return skillFileTool(name) || workspaceTool(name) || name == sendFileToolName
}

func (b *toolCallBudget) filesLeft() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.files < maxFileToolCalls
}

func (b *toolCallBudget) exhausted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.max > 0 && b.used >= b.max
}

// beforeTool counts a call, or refuses it past the cap with a model-visible
// result (the tool does not run). TodoWrite and Agent are not counted here:
// each has its own allowance, which the tool counts.
func (b *toolCallBudget) beforeTool(ctx agent.Context, t tool.Tool, args map[string]any) (map[string]any, error) {
	if t != nil {
		if !b.ending.dispatch(ctx, t.Name()) {
			return map[string]any{"error": wrapUpToolText}, nil
		}
		if b.repeats.refuse(t.Name(), args) {
			return map[string]any{"error": repeatRefusedText}, nil
		}
	}
	if t != nil && (t.Name() == todoWriteToolName || t.Name() == agentToolName) {
		return nil, nil
	}
	if t != nil && t.Name() == agui.UserQuestionTool && ctx.ToolConfirmation() != nil {
		return nil, nil // the user's answer to a question counted when it was asked
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if t != nil && fileTool(t.Name()) {
		if b.files >= maxFileToolCalls {
			b.refusedByCap = true
			return map[string]any{"error": agentToolBudgetExhaustedText}, nil
		}
		b.files++
		return nil, nil
	}
	if b.max > 0 && b.used >= b.max {
		b.refusedByCap = true
		return map[string]any{"error": agentToolBudgetExhaustedText}, nil
	}
	b.used++
	return nil, nil
}

// beforeModel stops declaring tools once the budget is spent, so the model
// answers instead of asking for more (as the legacy loop forces a no-tool
// finish). Only the declarations go: the tool map stays, so a call the
// model emits anyway is still resolved — and refused by beforeTool.
// TodoWrite stays while its own allowance lasts, so the model can tick
// off its last task, and goes once that is spent; so do Agent and the file
// tools.
func (b *toolCallBudget) beforeModel(ctx agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	if req.Config != nil {
		b.wrapUp(ctx, req.Config)
		req.Config.Tools = b.todos.declarations(req.Config.Tools, b.exhausted(), b.agents.left(), b.filesLeft())
		if len(req.Config.Tools) == 0 {
			req.Config.Tools = nil
			req.Config.ToolConfig = nil
		}
	}
	return nil, nil
}
