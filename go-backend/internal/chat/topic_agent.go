package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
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

// TopicAgentDeps are what a topic in agent mode (chat_topic_agent_enabled,
// chat_topic_agent_questions_enabled) needs to answer with tools: the tool
// registry and the model factory.
type TopicAgentDeps struct {
	Registry *mcp.Registry
	Models   *adkbridge.ModelFactory
	// These replace topicAgentFirstByteLimit, topicAgentIdleLimit and the time
	// limit of a synchronous turn in tests.
	firstByteLimit, idleLimit, totalLimit time.Duration
	// noTextLimit replaces topicAgentNoTextLimit in tests.
	noTextLimit time.Duration
	// modelFor replaces Models in tests.
	modelFor func(ctx context.Context, kbID, reasoning string) (*adkbridge.Model, error)
}

// silenceLimits are the limits on the wait for a model's first byte and on its
// silence after that.
func (d TopicAgentDeps) silenceLimits() (first, idle time.Duration) {
	return cmp.Or(d.firstByteLimit, topicAgentFirstByteLimit), cmp.Or(d.idleLimit, topicAgentIdleLimit)
}

// WithTopicAgent wires the topic agent's dependencies.
func WithTopicAgent(d TopicAgentDeps) HandlerOption {
	return func(h *Handler) { h.topicAgent = d }
}

// topicAgentParams is one answer of the topic agent.
type topicAgentParams struct {
	KbID, ChatID, UserID, Reasoning string
	// Instruction is the compiled topic prompt with the date line and the
	// inlined rules or, with Questions, the search results; runTopicAgent
	// appends the agent block and Manifest.
	Instruction string
	// Questions: the turn has no attached document and was searched before;
	// the block is prompts.TopicAgentQuestionsBlock, else TopicAgentBlock.
	Questions bool
	// FirstQuery is the query that search used; the model is told not to repeat
	// it. Read with Questions only.
	FirstQuery string
	// Manifest lists the files the sandbox mounts (codeTurnFor); empty
	// without a code turn.
	Manifest string
	History  []ai.ChatHistoryEntry
	Question string
	Scope    adkbridge.Scope
	// CodeTurn is the turn's sandbox; nil = no code_exec.
	CodeTurn *codeexec.Turn
	// Layouts are the line-true texts of the attached PDFs (codeTurnFor), for
	// the number check.
	Layouts []string
	// EarlierOutputs are the outputs of earlier answers on the turn's branch
	// (earlierCodeOutputs), for the number check.
	EarlierOutputs []string
	// EarlierSources are the source texts of those answers
	// (earlierSourceTexts), for the number check of a question turn; nil with
	// a document.
	EarlierSources []string
	// EarlierQuestions are the user's messages before this one
	// (earlierQuestionTexts) and RolePrompt is the topic prompt of the chat's
	// role, for the same check: an amount they name needs no calculation.
	EarlierQuestions []string
	RolePrompt       string
	// Files, when set, are the only files of the topic the agent may read.
	Files *topicFileScope
	// SourceBase is the number of sources the turn already has (inlined
	// rules, attachments, search results); chunks kb_search or chunk_read
	// return are numbered after them.
	SourceBase int
	// FirstSources are those sources on a question turn: a chunk found again
	// keeps its number (topicAgentRun.knownSource). nil with a document.
	FirstSources []ChatSource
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
	// CodeOutputs is what was computed, in order: the full stdout of each
	// code_exec run that ended without an error and each result of the
	// calculator (the stored trajectory keeps only a capped copy). CodeRuns
	// counts the former.
	CodeOutputs []string
	CodeRuns    int
	// DocumentUnread: code_exec was offered with a document mounted, and no
	// program ran to its end. False does not prove that one read the document:
	// nothing watches what a program opens. FirstCallRefused: the endpoint turned down the
	// call that should have opened the document.
	DocumentUnread, FirstCallRefused bool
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
	// topicAgentMaxToolCalls caps the tool calls of a turn: one response can
	// ask for any number.
	topicAgentMaxToolCalls = 24
	// topicAgentQuestionMaxSteps and topicAgentQuestionMaxToolCalls take their
	// place on a question turn: it starts from a full search, and turns that
	// kept searching took minutes.
	topicAgentQuestionMaxSteps     = 6
	topicAgentQuestionMaxToolCalls = 8
	// topicAgentFirstByteLimit ends a model call that gets no first byte: the
	// request may be queued, and a long prompt takes its time.
	topicAgentFirstByteLimit = 300 * time.Second
	// topicAgentIdleLimit ends a model call in which the provider sends
	// nothing for that long after that. Thinking streams, so it is no limit on that.
	topicAgentIdleLimit = 120 * time.Second
	// topicAgentNoTextLimit ends a model call of a question turn that shows no
	// answer text for that long, whatever else it sends: one reply sent
	// something invisible until the turn's time was up.
	topicAgentNoTextLimit = 180 * time.Second
	// topicAgentMaxToolArgBytes ends a model call of a question turn whose tool
	// arguments grow past it.
	topicAgentMaxToolArgBytes = 64 << 10
	// topicAgentCodeFirstCalls caps the calls limited to code_exec (see
	// topicAgentRun.codeFirst), so a turn cannot get stuck in them.
	topicAgentCodeFirstCalls = 2
	// topicAgentOutputCap caps a tool step's Output (and code_exec's Args)
	// in the trajectory, in bytes.
	topicAgentOutputCap = 16 << 10
	// topicAgentResultCap caps one tool result in the model's context, in
	// bytes of JSON. topicAgentResultFrame of it is kept for the keys and
	// the notes, topicAgentChunkFrame is what the keys of a chunk take.
	topicAgentResultCap   = 16 << 10
	topicAgentResultFrame = 512
	topicAgentChunkFrame  = 64
	// topicAgentPreambleLimit is how many runes of a question turn's response
	// (counted from its first non-space rune) are held back before they
	// stream. A model writes notes ("I check the sources first") before a tool
	// call in the same response; held text that a call follows is dropped, so
	// the notes never reach the answer. 400 runes are several sentences: a
	// real answer passes them in a moment and streams from there on, or ends
	// without a call. A higher value catches longer notes but delays the first
	// visible word of every answer by that much; a lower one lets notes of a
	// few sentences through.
	topicAgentPreambleLimit = 400
	topicAgentApp           = "topic_agent"
	topicAgentName          = "topic_agent"
	// topicAgentStepsSpentText is the result of a tool call past the budget of
	// steps or calls (the tool does not run).
	topicAgentStepsSpentText = "Step budget spent: answer now with what you have."
)

// topicAgentTools is the agent's tool allowlist; code_exec only with a
// code turn.
var topicAgentTools = []string{"kb_search", "chunk_read", "document_outline", "calculator", "code_exec"}

// errTopicAgentNoAnswer: the agent failed without having written any text.
var errTopicAgentNoAnswer = errors.New("chat: topic agent produced no answer")

// errTopicAgentNotStarted: the agent could not be built (model, tools,
// session, runner), so OnStart was not called and nothing was emitted; the
// caller may still answer another way. It always comes with
// errTopicAgentNoAnswer.
var errTopicAgentNotStarted = errors.New("chat: topic agent not started")

// errTopicAgentEmpty: the agent ran on a question turn, but the model gave no
// answer, because a call failed or it stayed empty when asked once more; at
// most a preamble was written. The turn may still be answered as a normal one.
var errTopicAgentEmpty = errors.New("chat: topic agent got no answer from the model")

var errTopicAgentStepLimit = errors.New("chat: topic agent step limit reached")

// runTopicAgent answers one turn with the topic agent on ADK. Answer text
// streams through content; each tool call becomes two trajectory events, the
// call and its result. It returns errTopicAgentNoAnswer when it fails
// without having written any text, and also errTopicAgentNotStarted
// when it fails before the run starts (OnStart not called).
// errTopicAgentEmpty says that a normal answer may follow.
func (h *Handler) runTopicAgent(ctx context.Context, p topicAgentParams, content func(string), step trajectoryEmit) (topicAgentResult, error) {
	var res topicAgentResult
	m, err := h.topicAgentModel(ctx, p.KbID, p.Reasoning)
	if err != nil {
		return res, fmt.Errorf("%w: %w: %w", errTopicAgentNotStarted, errTopicAgentNoAnswer, err)
	}
	m = m.StreamIdleLimit(h.topicAgent.silenceLimits())
	tools, err := h.topicAgentToolset(ctx, p.KbID, p.CodeTurn != nil, p.Files)
	if err != nil {
		return res, fmt.Errorf("%w: %w: %w", errTopicAgentNotStarted, errTopicAgentNoAnswer, err)
	}
	run := &topicAgentRun{step: step, sourceBase: p.SourceBase, onSources: p.OnSources, questions: p.Questions, firstSources: p.FirstSources, offered: map[string]bool{}}
	for _, t := range tools {
		run.offered[t.Name()] = true
	}
	run.codeFirst = run.offered["code_exec"] && p.CodeTurn != nil && len(p.CodeTurn.Mounts()) > 0
	instruction := topicAgentInstruction(p)
	var genConfig *genai.GenerateContentConfig
	if p.Questions {
		// As the normal answer; finalRetry sends the same config again.
		genConfig = &genai.GenerateContentConfig{Temperature: genai.Ptr(float32(ChatAnswerTemperature(ctx, h.siteConfigReader)))}
		m = m.WatchStreams(adkbridge.StreamWatch{
			NoTextLimit:     cmp.Or(h.topicAgent.noTextLimit, topicAgentNoTextLimit),
			MaxToolArgBytes: topicAgentMaxToolArgBytes,
			OnEnd:           func(s adkbridge.StreamStats) { logEmptyResponse(ctx, p, s) },
		})
	}
	a, err := llmagent.New(llmagent.Config{
		Name:        topicAgentName,
		Description: "Answers a topic question step by step with tools.",
		Model:       m,
		// A provider, not Instruction: the topic prompt and the attachment
		// names may hold braces, which Instruction would treat as state
		// placeholders.
		InstructionProvider:   func(agent.ReadonlyContext) (string, error) { return instruction, nil },
		GenerateContentConfig: genConfig,
		Tools:                 tools,
		BeforeModelCallbacks:  []llmagent.BeforeModelCallback{run.beforeModel},
		BeforeToolCallbacks:   []llmagent.BeforeToolCallback{run.beforeTool},
		AfterToolCallbacks:    []llmagent.AfterToolCallback{run.afterTool},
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

	runCtx := adkbridge.WithResultHook(adkbridge.WithScope(ctx, p.Scope), run.keepStdout)
	runCtx = ai.WithToolChoiceRejected(runCtx, run.firstCallRefused)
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
	// deferred is a short reply without a citation, held back instead of
	// shown: it may be a note, not an answer (see below).
	deferred := ""
	retryWrote := false // the final retry wrote text
	// A model may answer, call a tool to check, and then write the same answer
	// again. shown is what the current response showed; lastShown is the text
	// the last response that showed any wrote. The next response is held while
	// it repeats lastShown (echo); only what follows the repeat is shown. One
	// that departs from it is held until it is topicAgentPreambleLimit runes
	// long: if its start does not resemble lastShown (similarStart) it streams
	// from there; else it is held to its end and dropped when it adds nothing
	// to the shown answer (addsNothing), shown whole otherwise.
	var guard repeatGuard
	repeated := false      // the current response repeated the shown text
	retryRepeated := false // the final retry repeated the shown answer
	// closeShown ends what the current response showed. Also called for a cut
	// response, which has no final event.
	closeShown := func() { guard.next(respReal, repeated, p.Questions) }
	write := func(text string) {
		if p.Questions && !respReal {
			// Nothing shows before the first word of a reply, so one that is
			// only whitespace stays empty for the caller, too.
			if text = strings.TrimLeftFunc(text, unicode.IsSpace); text == "" {
				return
			}
		}
		if separate {
			content("\n\n")
			separate = false
		}
		respText = true
		if strings.TrimSpace(text) != "" {
			wrote, respReal = true, true
			retryWrote = retryWrote || retrying
		}
		guard.shown.WriteString(text)
		content(text)
	}
	// A question turn holds the start of each response back (see
	// topicAgentPreambleLimit). A document turn writes at once.
	var held strings.Builder
	heldRunes := 0
	released := false // the current response passed the limit and streams
	// takeHeld empties the hold and returns its text and its length in runes.
	takeHeld := func() (string, int) {
		text, n := held.String(), heldRunes
		held.Reset()
		heldRunes, released = 0, false
		return text, n
	}
	endHold := func(keep bool) {
		text, n := takeHeld()
		if keep && text != "" {
			write(text)
		} else if text != "" {
			logctx.From(ctx).Info("chat.topic_agent.note_dropped", "chat_id", p.ChatID, "kb_id", p.KbID, "runes", n)
		}
	}
	emit := func(text string) {
		if guard.on {
			out, pass, rep := guard.feed(text)
			repeated = repeated || rep
			if !pass {
				return
			}
			text = out
		}
		// The final retry writes at once: its calls are ignored, so its text
		// is the answer.
		if !p.Questions || released || retrying {
			write(text)
			return
		}
		if heldRunes == 0 {
			// The limit counts from the first word, not from blank lines.
			if text = strings.TrimLeftFunc(text, unicode.IsSpace); text == "" {
				return
			}
		}
		held.WriteString(text)
		if heldRunes += utf8.RuneCountInString(text); heldRunes > topicAgentPreambleLimit {
			text = held.String()
			held.Reset()
			released = true
			write(text)
		}
	}
	// settleEcho decides on what a response held as a possible repeat, at its
	// end or when it was cut in a tool call: a repeat, or a rewrite that adds
	// nothing, shows nothing new; anything else is shown.
	settleEcho := func() {
		got, outcome := guard.settle()
		switch outcome {
		case echoRewrite:
			logctx.From(ctx).Info("chat.topic_agent.rewrite_dropped", "chat_id", p.ChatID, "kb_id", p.KbID,
				"runes", utf8.RuneCountInString(got))
			repeated = true
		case echoRepeat:
			repeated = true
		case echoShow:
			emit(got)
		}
	}
	show := func(c *genai.Content, partial bool) {
		text := answerText(c)
		if partial {
			if text != "" {
				streamed = true
				emit(text)
			}
			return
		}
		// The final response repeats what its partials streamed; only a
		// response without partials is shown from it.
		if !streamed && text != "" {
			emit(text)
		}
		if guard.on {
			settleEcho()
		}
		called := hasFunctionCall(c)
		if p.Questions && !retrying {
			// Held text that a call follows is a preamble: dropped, it counts
			// as never written.
			// After a repeat, its citations were in the repeated part.
			if t := held.String(); !called && !repeated && strings.TrimSpace(t) != "" && len(ExtractCitationSpans(t)) == 0 &&
				(len(p.FirstSources) > 0 || len(run.result().Sources) > 0) {
				// A last reply that cites nothing although the turn has
				// sources may be a note ("I have to check first"). It is
				// not shown yet; the plain retry gets the first word.
				deferred, _ = takeHeld()
			} else {
				endHold(!called)
			}
		}
		// Text written next to tool calls (a preamble) is set off from the
		// next response's text by a blank line, emitted only before more
		// text, so never at the start or the end of the answer.
		if respText && called {
			separate = true
		}
		answered = (respReal || repeated) && (retrying || !called)
		retryRepeated = retryRepeated || (retrying && repeated)
		closeShown()
		streamed, respText, respReal, repeated = false, false, false, false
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
	// Held text of a response that did not end was never shown and is dropped:
	// a preamble before a call that never came whole, or the start of a reply
	// cut in its answer. The latter is asked again like a cut in a call, as no
	// half answer is on the screen. A reply cut after it streamed fails.
	if p.Questions && repeated && !respReal && !guard.on && held.Len() == 0 && errors.Is(runErr, adkbridge.ErrAnswerCut) {
		// The response repeated the whole shown answer and was cut after
		// it, before anything new: the shown answer is the turn's answer.
		answered, runErr = true, nil
	}
	heldCut := errors.Is(runErr, adkbridge.ErrAnswerCut) && (held.Len() > 0 || guard.held())
	endHold(runErr == nil)
	// Only on a question turn. A reply cut in its answer once that was shown is
	// not asked for again: a second answer would follow half of the first.
	cut := errors.Is(runErr, adkbridge.ErrStreamCut) && !errors.Is(runErr, adkbridge.ErrAnswerCut) || heldCut
	if cut {
		// The cut reply had no final response to close what it wrote.
		separate = separate || respReal
		closeShown()
		answered, streamed, respText, respReal, repeated = false, false, false, false, false
	}
	// The run ended without an answer (an empty last response, one that still
	// called a tool past the budget, or one that was cut): ask once more,
	// without tools. The model is called directly, so this can neither run a
	// tool nor loop. A held uncited reply is asked again only while the turn is
	// alive and the run went well.
	retried := false
	if !answered && (runErr == nil || cut || errors.Is(runErr, errTopicAgentStepLimit)) &&
		(deferred == "" || (ctx.Err() == nil && runErr == nil)) {
		req := run.finalRetry(ctx)
		if req != nil && p.Questions {
			req = run.plainRetry(ctx, p, instruction, genConfig)
		}
		if req != nil {
			logctx.From(ctx).Warn("chat.topic_agent.no_answer_retry", "chat_id", p.ChatID, "kb_id", p.KbID,
				"steps", run.result().Steps, "step_limit", errors.Is(runErr, errTopicAgentStepLimit), "cut", cut, "preamble", wrote)
			retrying, retried = true, true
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
			if errors.Is(retryErr, adkbridge.ErrStreamCut) && !errors.Is(retryErr, adkbridge.ErrAnswerCut) {
				// Without text it counts as empty. With text it was cut in a
				// tool call, which does not count here. What it held as a
				// possible repeat is decided as at the end of a response.
				if guard.on {
					settleEcho()
				}
				answered, retryErr = respReal || repeated, nil
				retryRepeated = retryRepeated || repeated
			} else if repeated && !respReal && !guard.on && errors.Is(retryErr, adkbridge.ErrAnswerCut) {
				// Cut after it repeated the whole shown answer.
				answered, retryErr = true, nil
				retryRepeated = true
			}
			if retryErr != nil || answered {
				runErr = retryErr
			}
		}
	}
	if deferred != "" {
		// The retry's answer replaces the held reply. Without one (no text, or
		// a failure before any text was shown) the held reply is the answer,
		// as it would have been without the retry, also when the turn's time
		// ran out meanwhile. A cancelled turn shows nothing more.
		outcome := "failed"
		switch {
		case (retryWrote || retryRepeated) && answered:
			outcome = "answered"
		case !retryWrote && !errors.Is(ctx.Err(), context.Canceled):
			outcome = "kept"
			write(deferred)
			answered = true
			if retried {
				runErr = nil
			}
		}
		if runErr != nil {
			outcome = "failed" // the turn ends with an error all the same
		}
		logctx.From(ctx).Info("chat.topic_agent.uncited_reply_retry", "chat_id", p.ChatID, "kb_id", p.KbID,
			"runes", utf8.RuneCountInString(deferred), "outcome", outcome)
	}
	res = run.result()
	if runErr == nil && !answered {
		runErr = errors.New("empty answer")
	}
	if runErr != nil {
		// respReal: the failed response already showed text, so a second
		// answer would follow half of the first.
		if p.Questions && !answered && !respReal && ctx.Err() == nil {
			runErr = fmt.Errorf("%w: %w", errTopicAgentEmpty, runErr)
		}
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
// KB, limited to files if set. A missing tool is skipped (debug log), not
// fatal.
func (h *Handler) topicAgentToolset(ctx context.Context, kbID string, withCode bool, files *topicFileScope) ([]tool.Tool, error) {
	reg := h.topicAgent.Registry
	if reg == nil {
		return nil, errors.New("chat: topic agent has no tool registry")
	}
	tools := make([]tool.Tool, 0, len(topicAgentTools))
	for _, n := range topicAgentTools {
		if n == "code_exec" && !withCode {
			continue
		}
		t, ok := reg.Get(kbID, n)
		if !ok {
			logctx.From(ctx).Debug("topic_agent.tool_skipped", "tool", n, "kb_id", kbID)
			continue
		}
		policy := adkbridge.PolicyFor(n)
		if n == "code_exec" {
			// The agent chat asks before a run. This turn cannot pause for an
			// answer: the admin switch of the agent mode is the consent.
			policy.Approval = adkbridge.ApprovalNever
		}
		tools = append(tools, adkbridge.NewTool(
			adkbridge.ToolSpec{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, Policy: policy, Timeout: t.Timeout, NoReserve: true},
			files.limit(reg.Dispatch)))
	}
	return tools, nil
}

// topicAgentInstruction is the caller's instruction, then the agent block (on
// a question turn after the query that was searched), then the sandbox
// manifest.
func topicAgentInstruction(p topicAgentParams) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(p.Instruction, "\n"))
	b.WriteString("\n\n")
	if p.Questions {
		b.WriteString(firstSearchLine(p.FirstQuery))
		b.WriteString(prompts.TopicAgentQuestionsBlock)
	} else {
		b.WriteString(prompts.TopicAgentBlock)
	}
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
	offered    map[string]bool // names of the agent's tools
	// questions (topicAgentParams.Questions) adds each retrieved chunk's file
	// id to what the model reads, gives a repeated hit the number of the source
	// that holds its text (knownSource) and picks the final block. With a
	// document all three stay as they were.
	questions bool
	// firstSources are topicAgentParams.FirstSources.
	firstSources []ChatSource
	// codeFirst limits the first model calls to code_exec, until a program
	// ran, for topicAgentCodeFirstCalls at most: with a document to check,
	// models have announced the check and stopped, or computed something
	// else. Off without a document, where a question may need no tool.
	codeFirst bool

	// emitMu orders what the callbacks emit (ADK may run the tools of one
	// response concurrently). It is taken before mu, never while mu is held.
	emitMu sync.Mutex

	mu          sync.Mutex
	modelCalls  int
	lastReq     *model.LLMRequest // the last model call, for finalRetry
	toolCalls   int
	toolCounts  map[string]int
	codeOutputs []string
	computed    []string // each computation with its result, for plainRetry; only with questions
	codeRuns    int      // code_exec runs that ended without an error
	refused     bool     // see firstCallRefused
	sources     []ChatSource
	sourceNum   map[string]int             // chunkKey → source number; only with a document
	stdout      map[string][]codeRunOutput // function call id → see keepStdout
}

// codeRunOutput is what a program printed, and whether it ran to its end
// without an error.
type codeRunOutput struct {
	text string
	ok   bool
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
		CodeRuns:    r.codeRuns,

		DocumentUnread:   r.codeFirst && r.codeRuns == 0,
		FirstCallRefused: r.refused,

		Steps:      r.modelCalls,
		ToolCalls:  r.toolCalls,
		ToolCounts: counts,
		Sources:    append([]ChatSource(nil), r.sources...),
	}
}

// numberChunks gives every chunk a source number (a chunk seen before keeps
// its number, see knownSource) and returns the chunks as the model sees them,
// with that number. When the call added a source, onSources gets all of them;
// emitMu spans both steps, so a shorter list never follows a longer one.
func (r *topicAgentRun) numberChunks(chunks []mcp.ResultChunk) []map[string]any {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	shown, all := r.addSources(chunks)
	if all != nil && r.onSources != nil {
		r.onSources(all)
	}
	return shown
}

// addSources is numberChunks without the emission; all is nil when no source
// was added.
func (r *topicAgentRun) addSources(chunks []mcp.ResultChunk) (shown []map[string]any, all []ChatSource) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sourceNum == nil && !r.questions {
		r.sourceNum = map[string]int{}
	}
	before := len(r.sources)
	out := make([]map[string]any, 0, len(chunks))
	for _, c := range chunks {
		n, ok := r.knownSource(c)
		if !ok {
			n = r.sourceBase + len(r.sources) + 1
			if !r.questions {
				r.sourceNum[chunkKey(c)] = n
			}
			r.sources = append(r.sources, ChatSource{
				Index: n, FileName: c.FileName, FileID: c.FileID, Content: c.Content, Score: c.Score, ChunkID: c.ID,
				Pages: c.Pages, NodeKind: c.NodeKind, TreeLevel: c.TreeLevel,
			})
		}
		chunk := map[string]any{"source": n, "id": c.ID, "file_name": c.FileName, "content": c.Content}
		if r.questions && c.FileID != "" {
			chunk["file_id"] = c.FileID
		}
		out = append(out, chunk)
	}
	if len(r.sources) > before {
		all = append([]ChatSource(nil), r.sources...)
	}
	return out, all
}

func chunkKey(c mcp.ResultChunk) string {
	if c.ID == "" {
		return c.FileID + "\x00" + c.Content
	}
	return c.ID
}

// knownSource is the number of the source that already holds chunk c. With a
// document that is the source of the same chunk. On a question turn it must
// also contain c's text, whitespace aside (a source holds what is cited from
// it: the first search may have shortened a chunk), and the first search's
// sources count, too. r.mu is held.
func (r *topicAgentRun) knownSource(c mcp.ResultChunk) (int, bool) {
	if !r.questions {
		n, ok := r.sourceNum[chunkKey(c)]
		return n, ok
	}
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	text := flat(c.Content)
	for _, sources := range [][]ChatSource{r.firstSources, r.sources} {
		for _, s := range sources {
			same := s.ChunkID == c.ID
			if c.ID == "" {
				same = same && s.FileID == c.FileID && s.FileName == c.FileName
			}
			if same && strings.Contains(flat(s.Content), text) {
				return s.Index, true
			}
		}
	}
	return 0, false
}

// limits are the model calls that may use tools and the tool calls of the turn.
func (r *topicAgentRun) limits() (steps, calls int) {
	if r.questions {
		return topicAgentQuestionMaxSteps, topicAgentQuestionMaxToolCalls
	}
	return topicAgentMaxSteps, topicAgentMaxToolCalls
}

// reserveCall takes a tool call out of the budget; false when the steps or
// the calls are spent. One lock for both: ADK may run the tools of one
// response concurrently.
func (r *topicAgentRun) reserveCall() bool {
	maxSteps, maxCalls := r.limits()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.modelCalls > maxSteps || r.toolCalls >= maxCalls {
		return false
	}
	r.toolCalls++
	return true
}

// firstCallRefused records that the endpoint turned down a request that had
// to call a tool; only the calls of codeFirst do.
func (r *topicAgentRun) firstCallRefused() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refused = true
}

// finalBlock tells the model that its tools are gone.
func (r *topicAgentRun) finalBlock() string {
	if r.questions {
		return prompts.TopicAgentQuestionsFinalBlock
	}
	return prompts.TopicAgentFinalBlock
}

// withoutTools is cfg for a call that has to answer: no tools, and the system
// instruction says so with finalBlock. cfg itself is not changed. The
// instruction exists in this request only, never in the conversation.
func withoutTools(cfg *genai.GenerateContentConfig, finalBlock string) *genai.GenerateContentConfig {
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
	sys.Parts = append(sys.Parts, genai.NewPartFromText("\n"+finalBlock))
	out.SystemInstruction = sys
	return &out
}

// onlyCodeExec is cfg for a call that has to run code: code_exec is its only
// tool. cfg and its tool list are not changed, so no other call inherits it.
// ADK resolves the call from its own tool map, not from the declarations here.
func onlyCodeExec(cfg *genai.GenerateContentConfig) *genai.GenerateContentConfig {
	var out genai.GenerateContentConfig
	if cfg != nil {
		out = *cfg
	}
	out.Tools = nil
	if cfg != nil {
		for _, t := range cfg.Tools {
			if t == nil {
				continue
			}
			for _, d := range t.FunctionDeclarations {
				if d != nil && d.Name == "code_exec" {
					out.Tools = []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{d}}}
				}
			}
		}
	}
	out.ToolConfig = &genai.ToolConfig{FunctionCallingConfig: &genai.FunctionCallingConfig{Mode: genai.FunctionCallingConfigModeAny}}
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
	req.Config = withoutTools(req.Config, r.finalBlock())
	return &req
}

// beforeModel counts the call and, with codeFirst, limits the first ones to
// code_exec. Once the steps or the tool calls of limits are spent, the call
// goes without tools and with finalBlock; only one call past the steps is made,
// the next ends the run.
func (r *topicAgentRun) beforeModel(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	maxSteps, maxCalls := r.limits()
	r.mu.Lock()
	r.modelCalls++
	n := r.modelCalls
	callsSpent := r.toolCalls >= maxCalls
	codeFirst := r.codeFirst && r.codeRuns == 0 && n <= topicAgentCodeFirstCalls
	if n <= maxSteps+1 {
		last := *req // before the config is replaced below
		r.lastReq = &last
	}
	r.mu.Unlock()
	switch {
	case n > maxSteps+1:
		r.mu.Lock()
		r.modelCalls-- // not made
		r.mu.Unlock()
		return nil, errTopicAgentStepLimit
	case n > maxSteps || callsSpent:
		req.Config = withoutTools(req.Config, r.finalBlock())
	case codeFirst:
		req.Config = onlyCodeExec(req.Config)
	}
	return nil, nil
}

// beforeTool counts and shows a call, or refuses it once the budget is spent.
func (r *topicAgentRun) beforeTool(_ agent.Context, t tool.Tool, args map[string]any) (map[string]any, error) {
	if !r.reserveCall() {
		return map[string]any{"error": topicAgentStepsSpentText}, nil
	}
	name := t.Name()
	if !r.offered[name] {
		// ADK answers a call to an unknown tool itself, without afterTool: its
		// step would never get a result.
		return nil, nil
	}
	details := map[string]any{"tool": name}
	if code, ok := args["code"].(string); ok && name == "code_exec" {
		details["args"] = capTopicAgentOutput(code)
	} else {
		// The bridge overwrites these ids; the model's are not used.
		shown := maps.Clone(args)
		delete(shown, "kb_id")
		delete(shown, "chat_id")
		if len(shown) > 0 {
			raw, _ := json.Marshal(shown)
			details["args"] = previewArgs(string(raw))
			details["query"] = toolQueryArg(string(raw))
		}
	}
	r.emitStep("agent_tool_call", name, details)
	return nil, nil
}

// topicAgentCiteNote tells the model how to cite the numbered chunks.
const topicAgentCiteNote = "Cite a chunk by its source number in square brackets, e.g. [3]."

// topicAgentCutNote tells the model that a result was longer.
const topicAgentCutNote = "Output cut to fit. Ask for less: a narrower query or fewer results."

// afterTool records the result of a call and returns the result the model
// reads (modelResult). Of code_exec, only what the program printed is evidence
// for the number check and stored with the step (the report around it also
// holds limits, file names and stderr), and only if it ran to its end without
// an error: what it printed before may be a part of the sum. Of the calculator
// it is the result. Output and arguments are logged at debug level only.
func (r *topicAgentRun) afterTool(ctx agent.Context, t tool.Tool, args, result map[string]any, err error) (map[string]any, error) {
	if e, _ := result["error"].(string); e == topicAgentStepsSpentText {
		return nil, nil
	}
	name := t.Name()
	_, hasErr := result["error"]
	failed := err != nil || hasErr
	printed := r.takeStdout(ctx.FunctionCallID())
	computed, computes := printed.text, !failed && name == "code_exec" && printed.ok
	if name == "calculator" {
		// Its result alone; the expression is the model's own text.
		computed, _ = result["result"].(string)
		computes = !failed
	}
	logctx.From(ctx).Debug("topic_agent.tool", "tool", name, "failed", failed, "args", args, "output", result["result"])
	observability.RecordTopicAgentToolCall(name)
	r.mu.Lock()
	if r.toolCounts == nil {
		r.toolCounts = map[string]int{}
	}
	r.toolCounts[name]++
	if computes {
		r.codeOutputs = append(r.codeOutputs, computed)
		if name == "code_exec" {
			r.codeRuns++
		}
		if r.questions {
			r.computed = append(r.computed, computedText(name, args, computed))
		}
	}
	r.mu.Unlock()

	details := map[string]any{"tool": name, "failed": failed}
	var shown map[string]any
	if err == nil && result != nil {
		var found int
		target := ""
		if name == "chunk_read" {
			target, _ = args["chunk_id"].(string)
		}
		shown, found = r.modelResult(result, target)
		details["findings"] = found
	}
	if computes {
		details["output"] = capTopicAgentOutput(computed)
	}
	r.emitStep("agent_tool_call_result", name, details)
	return shown, nil
}

// emitStep sends one event of a tool call. The web app folds the result into
// the row of the call; both are "decision" events, as the answer tools send.
func (r *topicAgentRun) emitStep(decision, name string, details map[string]any) {
	if r.step == nil {
		return
	}
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.step("decision", decision, name, details)
}

// keepStdout is the run's adkbridge.ResultHook: it holds what a code_exec
// program printed until afterTool of the same call takes it.
func (r *topicAgentRun) keepStdout(callID string, res mcp.ToolResult) {
	text, isCode := res.Meta[mcp.MetaStdout].(string)
	if !isCode {
		return
	}
	ok, _ := res.Meta[mcp.MetaRunOK].(bool)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stdout == nil {
		r.stdout = map[string][]codeRunOutput{}
	}
	// A list: a provider may give two calls the same id.
	r.stdout[callID] = append(r.stdout[callID], codeRunOutput{text, ok})
}

func (r *topicAgentRun) takeStdout(callID string) codeRunOutput {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := r.stdout[callID]
	if len(kept) == 0 {
		return codeRunOutput{}
	}
	r.stdout[callID] = kept[1:]
	return kept[0]
}

// modelResult is result as the model reads it: at most topicAgentResultCap
// bytes, and retrieved chunks numbered as sources of the answer, so a citation
// of one resolves like a citation of the inlined rules. Only chunks the model
// gets become sources. found is their number. target is the id of the chunk the
// call asked for, if it asked for one.
func (r *topicAgentRun) modelResult(result map[string]any, target string) (shown map[string]any, found int) {
	left := topicAgentResultCap - topicAgentResultFrame
	shown = make(map[string]any, len(result)+2)
	cut := false
	put := func(key, text string) {
		fit := mcp.FitHead(text, left)
		cut = cut || len(fit) < len(text)
		left -= mcp.JSONSize(fit)
		shown[key] = fit
	}
	for _, k := range []string{"error", "result"} {
		if text, ok := result[k].(string); ok {
			put(k, text)
		}
	}
	if chunks, ok := result["chunks"].([]mcp.ResultChunk); ok && len(chunks) > 0 {
		// Best first, or around the requested chunk in document order.
		at := 0
		if id, err := uuid.Parse(target); err == nil {
			at = max(0, slices.IndexFunc(chunks, func(c mcp.ResultChunk) bool { return c.ID == id.String() }))
		}
		kept, used, less := fitChunks(chunks, at, left, r.questions)
		left -= used
		cut = cut || less
		found = len(kept)
		shown["chunks"] = r.numberChunks(kept)
		shown["cite"] = topicAgentCiteNote
	}
	for _, k := range slices.Sorted(maps.Keys(result)) {
		if _, done := shown[k]; done || k == "chunks" {
			continue
		}
		raw, err := json.Marshal(result[k])
		if err != nil {
			continue
		}
		if len(raw) <= left {
			left -= len(raw)
			shown[k] = result[k]
			continue
		}
		put(k, string(raw))
	}
	if cut {
		shown["cut"] = topicAgentCutNote
	}
	return shown, found
}

// fitChunks returns chunks[at] with as many of its neighbours, the closest
// first and without a gap, as fit room, the bytes they take and whether
// anything is missing. chunks[at] is always kept, with its text cut if it is
// too large alone. fileIDs: the model also gets each chunk's file id.
func fitChunks(chunks []mcp.ResultChunk, at, room int, fileIDs bool) (kept []mcp.ResultChunk, used int, cut bool) {
	label := func(c mcp.ResultChunk) int {
		size := mcp.JSONSize(c.ID) + mcp.JSONSize(c.FileName) + topicAgentChunkFrame
		if fileIDs && c.FileID != "" {
			size += mcp.JSONSize(c.FileID) + len(`"file_id":,`)
		}
		return size
	}
	fits := func(i int) bool {
		if i < 0 || i >= len(chunks) {
			return false
		}
		size := label(chunks[i]) + mcp.JSONSize(chunks[i].Content)
		if used+size > room {
			return false
		}
		used += size
		return true
	}
	if !fits(at) {
		c := chunks[at]
		c.Content = mcp.FitHead(c.Content, room-label(c))
		return []mcp.ResultChunk{c}, label(c) + mcp.JSONSize(c.Content), true
	}
	lo, hi := at, at+1 // chunks[lo:hi] is kept
	for before, after := true, true; before || after; {
		if before = before && fits(lo-1); before {
			lo--
		}
		if after = after && fits(hi); after {
			hi++
		}
	}
	return chunks[lo:hi], used, hi-lo < len(chunks)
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

// repeatGuard holds back a question turn's response that may repeat or
// rewrite the text the last response showed (see runTopicAgent).
type repeatGuard struct {
	last  string          // what the last response that showed text showed
	shown strings.Builder // what the current response showed
	buf   strings.Builder // what it holds as a possible repeat
	on    bool            // the current response is checked
	whole bool            // it departed from last
	keep  bool            // its start resembles last: held to its end
}

// feed takes text of the current response. It returns the text to pass on
// (pass false: held) and whether the response repeated all of last.
func (g *repeatGuard) feed(text string) (out string, pass, repeated bool) {
	g.buf.WriteString(text)
	got := strings.TrimLeftFunc(g.buf.String(), unicode.IsSpace)
	if !g.whole && strings.HasPrefix(g.last, got) {
		return "", false, false // still the repeat
	}
	if rest, ok := strings.CutPrefix(got, g.last); ok && !g.whole {
		g.on = false
		g.buf.Reset()
		return rest, rest != "", true
	}
	g.whole = true
	if g.keep || utf8.RuneCountInString(got) <= topicAgentPreambleLimit {
		return "", false, false
	}
	if g.keep = similarStart(got, g.last); g.keep {
		return "", false, false // a likely rewrite: held to its end
	}
	// Another text: it streams from here on.
	g.on, g.whole = false, false
	g.buf.Reset()
	return got, true, false
}

type echoOutcome int

const (
	echoNothing echoOutcome = iota // nothing was held
	echoRepeat                     // the response ended inside the repeat
	echoRewrite                    // it rewrote last and adds nothing
	echoShow                       // it is new: show it
)

// settle decides on what the response held, at its end or when it was cut in
// a tool call.
func (g *repeatGuard) settle() (string, echoOutcome) {
	got := strings.TrimSpace(g.buf.String())
	whole := g.whole
	g.on, g.whole, g.keep = false, false, false
	g.buf.Reset()
	switch {
	case got == "":
		return "", echoNothing
	case !whole:
		return got, echoRepeat
	case addsNothing(got, g.last):
		return got, echoRewrite
	}
	return got, echoShow
}

// held reports text held as a possible repeat.
func (g *repeatGuard) held() bool { return strings.TrimSpace(g.buf.String()) != "" }

// next ends the current response: what it showed becomes last (after last
// when it repeated it), and the next response of a question turn is checked.
func (g *repeatGuard) next(showedText, repeated, questions bool) {
	if t := strings.TrimSpace(g.shown.String()); showedText && t != "" {
		if repeated {
			t = g.last + "\n\n" + t
		}
		g.last = t
	}
	g.shown.Reset()
	g.buf.Reset()
	g.whole, g.keep = false, false
	g.on = questions && g.last != ""
}

// textWords splits a text into case-folded words of letters and digits.
func textWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// similarStartShare is the share of words the start of a response must have
// in common with as long a start of the shown answer to be held as a likely
// rewrite. Measured on real turns: rewrites start with 0.7–1.0, other texts
// mostly below 0.6.
const similarStartShare = 0.6

// similarStart reports whether got starts like shown: the Dice coefficient of
// the word counts of got and of the start of shown with as many runes.
func similarStart(got, shown string) bool {
	if r := []rune(shown); len(r) > utf8.RuneCountInString(got) {
		shown = string(r[:utf8.RuneCountInString(got)])
	}
	count := func(ws []string) map[string]int {
		m := map[string]int{}
		for _, w := range ws {
			m[w]++
		}
		return m
	}
	a, b := count(textWords(got)), count(textWords(shown))
	total, common := 0, 0
	for w, n := range a {
		total += n
		common += min(n, b[w])
	}
	for _, n := range b {
		total += n
	}
	return total > 0 && float64(2*common) >= similarStartShare*float64(total)
}

// addsNewShare is the share of new words up to which a rewrite adds nothing.
// Measured on real turns: rewrites of a shown answer have 0–0.14.
const addsNewShare = 0.15

// addsNothingMaxNewRunes is the longest new word a rewrite may bring and still
// add nothing: short words such as „im", „zu", „am". A longer one
// („unzulässig", „Dekanat") may carry a correction, so the rewrite is shown.
// On real turns this still dropped 13 of 17 rewrites of a shown answer.
const addsNothingMaxNewRunes = 3

// negations turn a statement around; a rewrite that puts one next to another
// word than the shown text did may correct it.
var negations = map[string]bool{
	"nicht": true, "kein": true, "keine": true, "keinen": true, "keinem": true, "keiner": true, "keines": true,
	"nie": true, "niemals": true, "nein": true, "ohne": true,
	"not": true, "no": true, "never": true, "none": true, "without": true,
}

// addsNothing reports whether got adds nothing to shown: it has no word with a
// digit (a figure, a date, a citation) and no word longer than
// addsNothingMaxNewRunes that shown lacks, no negation next to another word
// than in shown, and at most addsNewShare of its words are not in shown. A
// rewrite that corrects or adds a figure or a content word, or negates a
// statement, is therefore shown. One that only swaps words shown already has
// (before / after) is not told apart.
func addsNothing(got, shown string) bool {
	known := map[string]bool{}
	shownWords := textWords(shown)
	pairs := map[[2]string]bool{}
	for i, w := range shownWords {
		known[w] = true
		if i > 0 {
			pairs[[2]string{shownWords[i-1], w}] = true
		}
	}
	words := textWords(got)
	for i := 1; i < len(words); i++ {
		if pair := [2]string{words[i-1], words[i]}; !pairs[pair] && (negations[pair[0]] || negations[pair[1]]) {
			return false
		}
	}
	novel := 0
	for _, w := range words {
		if known[w] {
			continue
		}
		if strings.ContainsFunc(w, unicode.IsDigit) || utf8.RuneCountInString(w) > addsNothingMaxNewRunes {
			return false
		}
		novel++
	}
	return len(words) > 0 && float64(novel) <= addsNewShare*float64(len(words))
}
