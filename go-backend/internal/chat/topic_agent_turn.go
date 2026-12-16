package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
)

// ---------------------------------------------------------------------------
// Topic agent mode in the topic chat (chat_topic_agent_enabled).
//
// executeKBChat hands a streaming turn of such a topic to answerWithTopicAgent
// when the conversation has an attached document; without one the turn is the
// standard path's, as with the mode off. The agent's turn has
// no condense, classifier, graph routing, policy or deep chat; the topic's
// rules are inlined when they fit (topicRulesContext), else the agent searches
// with kb_search. executeStreamingAnswer runs the agent in place of the answer
// model, so the opening frames, persistence and post-response tasks are the
// standard path's. An agent that cannot be built leaves nothing written and
// the turn is answered on the standard path; once it started (start step
// emitted) a failure ends the turn with an error frame.
// ---------------------------------------------------------------------------

type topicAgentTurnKey struct{}

// isTopicAgentTurn reports whether ctx belongs to a topic-agent answer; the
// post-response judges that read only the KB context skip such a turn.
func isTopicAgentTurn(ctx context.Context) bool {
	on, _ := ctx.Value(topicAgentTurnKey{}).(bool)
	return on
}

// topicAgentTurn is what the turn log reads back from executeStreamingAnswer.
type topicAgentTurn struct {
	result topicAgentResult
	// check is the number check's outcome: pass, flagged, cut_off or
	// no_amounts.
	check string
	files int
}

// answerWithTopicAgent answers the turn with the topic agent. handled is
// false only when the agent could not be built: nothing was written and the
// caller answers on the standard path, reusing the question row through
// anchor.resolved.
func (h *Handler) answerWithTopicAgent(ctx context.Context, w http.ResponseWriter, stream *chatStream, in kbChatInput, anchor *turnAnchor, lang, dateLine string, history []ai.ChatHistoryEntry) (handled bool, err error) {
	started := time.Now()
	body, chatID, kbID, userID := in.body, in.chatID, in.kbID, in.userID
	log := logctx.From(ctx)

	ctx, kbSystemPrompt := h.assembleSystemPrompt(ctx, chatID, kbID, userID, lang, body.Message)
	// Local to the agent attempt: a fallback answers with the caller's ctx.
	ctx = context.WithValue(ctx, topicAgentTurnKey{}, true)
	if stream.async != nil {
		if err := stream.async.sink.PromoteToAgent(ctx); err != nil {
			observability.RecordTopicAgentTurn("error")
			return true, fmt.Errorf("set multi-step turn deadline: %w", err)
		}
	}

	cc, inlineTokens, ok := h.topicRulesContext(ctx, kbID, ChatTopicAgentInlineKBTokens(ctx, h.siteConfigReader))
	if ok {
		cc.SystemPrompt = topicAgentSystemPrompt(kbSystemPrompt, lang, dateLine, cc.Context)
		// All rules or none: ensureSources would trim them for a large
		// attachment, and the agent would take the rest for all of them.
		if !turnDocumentsFrom(ctx).leavesRoomForContext(cc, history, body.Message) {
			log.Info("chat.topic_rules: not inlined", "kb_id", kbID, "rules_tokens", inlineTokens, "files", len(cc.Sources),
				"reason", "the rules do not fit next to the attached documents")
			ok = false
		}
	}
	if !ok {
		cc, inlineTokens = &ChatContext{}, 0
		cc.SystemPrompt = topicAgentSystemPrompt(kbSystemPrompt, lang, dateLine, "")
	}

	var codeTurn *codeexec.Turn
	manifest := ""
	var layouts []string
	if ChatCodeExecAvailable(ctx, h.siteConfigReader, h.codeExec) {
		turn, m, l, terr := h.codeTurnFor(ctx, userID, turnDocumentsFrom(ctx))
		if terr != nil {
			log.Warn("chat.topic_agent.code_turn", "error", terr)
		} else {
			codeTurn, manifest, layouts = turn, m, l
			codeTurn.LimitText(topicAgentResultCap - topicAgentResultFrame)
		}
	}

	userMsg, err := h.resolveTurnUserMessage(ctx, AddMessageParams{
		ChatID:        chatID,
		Role:          "user",
		Content:       body.Message,
		AttachmentIDs: newAttachmentIDs(ctx),
	}, *anchor)
	if err != nil {
		log.Error("chat.send: save user message (topic agent)", "error", err, "chat_id", chatID, "kb_id", kbID)
		observability.RecordTopicAgentTurn("error")
		return true, stream.pipelineError(ctx, w, "failed to save user message", err)
	}

	reasoning := h.turnReasoningLevel(ctx, body, kbID, chatID)
	out := &topicAgentTurn{}
	err = h.executeStreamingAnswer(ctx, stream, chatResponseParams{
		span:           trace.SpanFromContext(ctx),
		chatID:         chatID,
		kbID:           kbID,
		lang:           lang,
		userMessage:    body.Message,
		reasoningLevel: reasoning,
		webSearch:      body.WebSearch,
		userMsgID:      userMsg.ID,
		chatCtx:        cc,
		chatStartTime:  time.Now(),
		history:        history,
		agentMode:      "topic_agent",
		topicAgent: &topicAgentParams{
			KbID: kbID, ChatID: chatID, UserID: userID, Reasoning: reasoning,
			Manifest: manifest,
			Scope:    h.topicAgentScope(ctx, kbID, chatID, userID),
			CodeTurn: codeTurn,
			Layouts:  layouts,
		},
		topicInline:   len(cc.Sources),
		topicAgentOut: out,
	})

	outcome := "answered"
	fallback := errors.Is(err, errTopicAgentNotStarted)
	switch {
	case fallback:
		// Known costs of a fallback: the standard path recalls long-term
		// memory again (assembleSystemPrompt), and the question row stored
		// above keeps no EnhancedQuery (body.Enhance is ignored in agent mode).
		outcome = "fallback"
		log.Warn("chat.topic_agent.fallback", "error", err, "chat_id", chatID, "kb_id", kbID)
		anchor.resolved = userMsg
	case err != nil:
		outcome = "error"
	}
	observability.RecordTopicAgentTurn(outcome)
	log.Info("chat.topic_agent.turn",
		"outcome", outcome,
		"steps", out.result.Steps,
		"tool_calls", out.result.ToolCalls,
		"tool_counts", out.result.ToolCounts,
		"code_runs", out.result.CodeRuns,
		"retrieved_sources", len(out.result.Sources),
		"files_written", out.files,
		"inline_tokens", inlineTokens,
		"inline_sources", len(cc.Sources),
		"fallback", fallback,
		"check", out.check,
		"duration_ms", time.Since(started).Milliseconds(),
	)
	if fallback {
		return false, nil
	}
	return true, err
}

// selectionNarrowsTopic reports whether a turn's file selection leaves out
// one of the topic's ready files. The web client sends every selected file
// on every turn, so a selection of all files is no restriction. Without a
// usable file list only an empty selection counts as none.
func (h *Handler) selectionNarrowsTopic(ctx context.Context, kbID string, selected []string) bool {
	if len(selected) == 0 {
		return false
	}
	if h.topicFiles == nil {
		logctx.From(ctx).Warn("chat.topic_agent.selection: no topic file lister; selection treated as narrowing", "kb_id", kbID)
		return true
	}
	files, err := h.topicFiles.ListReadyFiles(ctx, kbID)
	if err != nil {
		logctx.From(ctx).Warn("chat.topic_agent.selection: list files failed; selection treated as narrowing", "kb_id", kbID, "error", err)
		return true
	}
	chosen := make(map[string]bool, len(selected))
	for _, id := range selected {
		chosen[id] = true
	}
	for _, f := range files {
		if !chosen[f.ID] {
			return true
		}
	}
	return false
}

// topicAgentSystemPrompt is the agent's instruction before the agent block:
// the topic prompt of the chat's role, the RAG rules with the date line and,
// when the rules were inlined, their CONTEXT block — laid out as the standard
// path lays it out, so shapeAnswer moves the attachments in the same way.
func topicAgentSystemPrompt(kbSystemPrompt, lang, dateLine, context string) string {
	var sb strings.Builder
	if kbSystemPrompt != "" {
		sb.WriteString(kbSystemPrompt)
		sb.WriteString("\n\n")
	}
	sb.WriteString(prompts.ChatSystemPromptWithDate(lang, dateLine))
	if context != "" {
		sb.WriteString("\n\nCONTEXT:\n")
		sb.WriteString(context)
	}
	return sb.String()
}

// topicAgentScope is the agent's tool scope from the access the chat route
// resolved for this KB (role and source capabilities, chat preview applied).
// A turn the KB router moved to another KB resolves that KB's access for
// the user; without any, the scope has no role and the KB tools refuse.
func (h *Handler) topicAgentScope(ctx context.Context, kbID, chatID, userID string) adkbridge.Scope {
	sc := adkbridge.Scope{UserID: userID, KBID: kbID, ChatID: chatID}
	access := kbaccess.AccessFromContext(ctx)
	if access == nil || access.KB == nil || access.KB.ID != kbID {
		access = nil
		// Preview "" is right: the KB router never runs in a preview, and a
		// preview could only lower the role anyway.
		if user := auth.UserFromContext(ctx); user != nil && h.kbAccess != nil {
			resolved, err := kbaccess.ResolveChatAccess(ctx, h.kbAccess, kbID, userID, user.Role, "")
			if err != nil {
				logctx.From(ctx).Warn("chat.topic_agent.scope", "kb_id", kbID, "error", err)
			}
			access = resolved
		}
	}
	if access == nil || access.KB == nil {
		return sc
	}
	sc.Role = access.Role
	sc.IsGlobal = access.KB.IsGlobal
	sc.Capabilities = access.Capabilities()
	return sc
}

// streamTopicAgentAnswer runs the agent on the shaped answer inputs. The turn
// opens (openTurn) as soon as the agent is built, with a start step, and
// every tool step and sources frame streams as it happens (R15): a model
// that thinks for minutes must not leave the user looking at nothing. Only a
// failure to build the agent (errTopicAgentNotStarted) has emitted nothing.
func (h *Handler) streamTopicAgentAnswer(ctx, genCtx context.Context, stream *chatStream, p chatResponseParams, systemPrompt string, openTurn func(), streamEmit func(ai.StreamEvent)) (topicAgentResult, error) {
	ap := *p.topicAgent
	ap.Instruction, ap.History, ap.Question = shapeAnswer(ctx, p.chatCtx, systemPrompt, p.history, p.userMessage)
	ap.SourceBase = len(p.chatCtx.Sources)

	emit := func(pl map[string]any) { stream.emit(ctx, pl) }
	ap.OnStart = func() {
		openTurn()
		// The web app shows this event as "Fachagent" / "Specialist".
		emitTrajectory(emit, TrajectoryEvent{Stage: "decision", Decision: "agent_dispatch", Reason: topicAgentStartReason(p.lang)}, nil)
	}
	// A tool result that adds chunks sends the full source list at once,
	// before the model writes the text citing them: the web client applies
	// a sources frame with the next content frame, so one after the last
	// token would never show (R13).
	ap.OnSources = func(retrieved []ChatSource) {
		withRetrieved := *p.chatCtx
		withRetrieved.Sources = append(slices.Clone(p.chatCtx.Sources), retrieved...)
		wire := p
		wire.chatCtx = &withRetrieved
		emit(map[string]any{"sources": wire.wireSources()})
	}
	content := func(s string) { streamEmit(ai.StreamEvent{Content: s}) }
	res, err := h.runTopicAgent(genCtx, ap, content, answerToolSteps(emit))
	if p.topicAgentOut != nil {
		p.topicAgentOut.result = res
	}
	return res, err
}

// topicAgentStartReason is the start step's text in the turn's language.
func topicAgentStartReason(lang string) string {
	if strings.HasPrefix(strings.ToLower(lang), "en") {
		return "Agent is checking the documents"
	}
	return "Agent prüft die Dokumente"
}

// topicAgentFilesReason names the step that lists the files the code wrote.
// The web app has no title for it and shows "Werkzeug genutzt" with Args, the
// file names.
const topicAgentFilesReason = "code_exec_files"

// finishTopicAgentAnswer runs the number check and lists the files the code
// wrote, after the answer streamed. It returns the answer to store and the
// ids of those files, which must be linked to the stored message (the orphan
// sweep deletes unlinked ones after a day). The note streams as the last content
// frame and is part of the returned answer text, so the stored message and
// the client agree (an appended content frame, as the guard's non-async
// notice; the async snapshot appends it the same way).
func (h *Handler) finishTopicAgentAnswer(ctx context.Context, stream *chatStream, p chatResponseParams, answer string, res topicAgentResult) (string, []string) {
	sources := make([]string, 0, len(p.chatCtx.Sources))
	for _, s := range p.chatCtx.Sources {
		sources = append(sources, s.Content)
	}
	// The line-true texts first: the cut-off note quotes the first match.
	docs := slices.Clone(p.topicAgent.Layouts)
	if td := turnDocumentsFrom(ctx); td != nil {
		// Every document of the conversation: the sandbox mounts those the
		// context budget left out, too.
		for _, d := range td.all {
			docs = append(docs, d.Text)
		}
	}
	note, check := h.topicAgentNumberNote(ctx, p.chatID, p.lang, answer, res.CodeOutputs, sources, docs)
	if note != "" {
		answer += note
		stream.emit(ctx, map[string]string{"content": note})
	}

	var fileIDs []string
	if turn := p.topicAgent.CodeTurn; turn != nil {
		if outs := turn.Outputs(); len(outs) > 0 {
			names := make([]string, len(outs))
			for i, o := range outs {
				names[i] = o.Name
				// One id can have two names: content is stored once.
				if !slices.Contains(fileIDs, o.ID) {
					fileIDs = append(fileIDs, o.ID)
				}
			}
			emitTrajectory(func(pl map[string]any) { stream.emit(ctx, pl) }, TrajectoryEvent{
				Stage:    "decision",
				Decision: "agent_tool_call",
				Reason:   topicAgentFilesReason,
				Args:     stripNUL(strings.Join(names, ", ")),
			}, nil)
		}
	}
	if p.topicAgentOut != nil {
		p.topicAgentOut.check = check
		p.topicAgentOut.files = len(fileIDs)
	}
	return answer, fileIDs
}
