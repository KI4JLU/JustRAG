package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/sessionmem"
	"github.com/justrag/go-backend/internal/usage"
	"github.com/justrag/go-backend/internal/vector"
)

func (h *AgentChatHandler) sendAsyncAgentChat(w http.ResponseWriter, r *http.Request, access *kbaccess.KBAccessResult,
	reader SiteConfigReader, searcher vector.Searcher, in types.RunAgentInput, props agentChatProps) {
	ctx := r.Context()
	if r.Method != http.MethodPost {
		writeAgentChatError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	sc, err := h.scope(access)(r)
	if err != nil {
		writeAgentChatError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	user := auth.UserFromContext(ctx)
	resume := len(in.Resume) != 0
	if resume && in.ThreadID == "" {
		writeAgentChatError(w, http.StatusBadRequest, "resume_requires_thread")
		return
	}
	hooks := &agentChatHooks{store: h.d.Store}
	if props.agent != nil {
		sc.AgentID = props.agent.ID
	}
	if in.ThreadID != "" && sc.AgentID == "" {
		in.ThreadID, err = hooks.ResolveThread(ctx, sc, in.ThreadID, "")
		if err != nil {
			writeAsyncAgentError(ctx, w, err)
			return
		}
	}
	key, err := idempotencyKey(r.Header)
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, err.Error())
		return
	}
	existing, err := h.d.TurnRunner.Preflight(ctx, sc.UserID, in.ThreadID, key, true)
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	if existing.ID != "" {
		h.attachAgentTurn(ctx, w, sc, user, existing)
		return
	}
	if props.agent != nil && in.ThreadID != "" {
		if err := checkAgentSteps(ctx, h.d.Store.pool, in.ThreadID, props.agent.MaxSteps); err != nil {
			writeAsyncAgentError(ctx, w, err)
			return
		}
	}
	msg, err := h.prepareAgentMessage(ctx, sc, &in, props, hooks)
	if err != nil {
		if resume {
			// A matching request may have claimed the pause after preflight.
			existing, retryErr := h.d.TurnRunner.Preflight(ctx, sc.UserID, in.ThreadID, key, false)
			if retryErr == nil && existing.ID != "" {
				h.attachAgentTurn(ctx, w, sc, user, existing)
				return
			}
		}
		writeAsyncAgentError(ctx, w, err)
		return
	}
	if sc.AgentID == "" && !resume && in.ThreadID != "" {
		kb, found, err := h.d.Runs.ThreadKB(ctx, agentChatApp, sc.UserID, in.ThreadID)
		if err != nil {
			writeAsyncAgentError(ctx, w, err)
			return
		}
		if found && kb != sc.KBID {
			writeAgentChatError(w, http.StatusConflict, "thread_kb_mismatch")
			return
		}
	}

	runID, err := uuid.Parse(in.RunID)
	if err != nil {
		runID = uuid.New()
	}
	in.RunID = runID.String()
	grant, err := h.prepareCodeInput(ctx, in, msg, &props)
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	admit := h.agentAdmission(ctx, sc, in, msg, key, hooks, props, grant)
	admit.CheckAccess = func(ctx context.Context, turn chatturn.Snapshot) error {
		return h.d.TurnReader.CheckOwnerAccess(ctx, user, turn.ChatID)
	}
	turn, _, err := h.d.TurnRunner.Start(ctx, admit, func(ctx context.Context, turn chatturn.Snapshot, sink *chatturn.Sink) error {
		ctx = auth.WithUser(ctx, user)
		if access != nil {
			ctx = kbaccess.WithAccess(ctx, access)
		}
		ctx = logctx.Attach(ctx)
		return h.executeAsyncAgent(ctx, turn, sink, sc, in, msg, props, reader, searcher, hooks)
	})
	if err != nil {
		if errors.Is(err, adkbridge.ErrInterruptExpired) {
			if expireErr := h.d.Runs.ExpireThreadPause(ctx, agentChatApp, sc.UserID, in.ThreadID, sc.KBID); expireErr != nil {
				err = expireErr
			}
		}
		writeAsyncAgentError(ctx, w, err)
		return
	}
	h.attachAgentTurn(ctx, w, sc, user, turn)
}

func (h *AgentChatHandler) attachAgentTurn(ctx context.Context, w http.ResponseWriter, sc adkbridge.Scope, user *auth.Claims, turn chatturn.Snapshot) {
	if turn.AGUI == nil {
		writeAgentChatError(w, http.StatusNotFound, "thread_not_found")
		return
	}
	if _, err := (&agentChatHooks{store: h.d.Store}).ResolveThread(ctx, sc, turn.ChatID, ""); err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	h.d.TurnReader.Attach(ctx, w, turn, user, "")
}

func (h *AgentChatHandler) agentAdmission(ctx context.Context, sc adkbridge.Scope, in types.RunAgentInput, msg *genai.Content, key string, hooks *agentChatHooks, props agentChatProps, grant bool) chatturn.Admission {
	admit := chatturn.Admission{UserID: sc.UserID, ChatID: in.ThreadID, ClientRequestID: key, Kind: chatturn.Agent}
	admit.IndependentAgent = sc.AgentID != ""
	var parentID string
	if len(in.Resume) == 0 {
		question := contentTextOf(msg)
		if in.ThreadID == "" {
			admit.CreateChat = func(ctx context.Context, tx pgx.Tx) (string, error) {
				if sc.AgentID != "" {
					return createAgentChat(ctx, tx, sc, chatTitle(question))
				}
				row, err := h.d.Store.CreateChatWithRoleTx(ctx, tx, sc.KBID, sc.UserID, chatTitle(question), "", "")
				if err != nil {
					return "", err
				}
				return row.ID, nil
			}
		}
		admit.InsertQuestion = func(ctx context.Context, tx pgx.Tx, chatID string) (string, error) {
			open, err := h.d.Runs.HasOpenTx(ctx, tx, agentChatApp, sc.UserID, chatID)
			if err != nil {
				return "", err
			}
			if open {
				return "", adkbridge.ErrThreadHasOpenInterrupt
			}
			if sc.AgentID != "" {
				if err := addChatTopics(ctx, tx, chatID, props.addTopics, "user"); err != nil {
					return "", err
				}
			}
			if err := checkAttachmentOwners(ctx, tx, sc.UserID, props.attachmentIDs); err != nil {
				return "", err
			}
			if props.retryID != "" {
				retry, err := claimFailedRun(ctx, tx, chatID, props.retryID)
				if err != nil {
					return "", err
				}
				hooks.retry, parentID = retry, retry.parentRunID
				return retry.questionID, nil
			}
			return h.admitAgentQuestion(ctx, tx, chatID, question, hooks, props)
		}
		event := usage.Event{KbID: sc.KBID, UserID: sc.UserID, APIKeyID: auth.APIKeyIDFromContext(ctx), Surface: usage.SurfaceWeb}
		admit.RecordUsage = func(ctx context.Context, tx pgx.Tx) error { return usage.Insert(ctx, tx, event) }
	} else {
		ids := make([]string, 0, len(in.Resume))
		for _, resume := range in.Resume {
			ids = append(ids, resume.InterruptID)
		}
		admit.InsertQuestion = func(ctx context.Context, tx pgx.Tx, chatID string) (string, error) {
			parent, err := h.d.Runs.ClaimResumeTx(ctx, tx, agentChatApp, sc.UserID, chatID, sc.KBID, ids)
			if err != nil {
				return "", err
			}
			// An unavailable sandbox refuses an approved Python call up front.
			// A tool an admin blocked resolves through its disabled stub.
			if props.agent != nil && !props.codeEnabled && props.agent.ToolLevel("code_exec") != ToolBlock {
				for i, entry := range in.Resume {
					if msg.Parts[i].FunctionResponse.Response["confirmed"] == true && slices.ContainsFunc(parent.Interrupts, func(p adkbridge.OpenInterrupt) bool {
						return p.ID == entry.InterruptID && (p.Tool == "code_exec" || p.Tool == skillScriptTool)
					}) {
						return "", &agui.InputError{Status: 409, Code: "code_exec_unavailable"}
					}
				}
			}
			hooks.resumed = parent.Interrupts
			bindScriptAnswers(parent, in.Resume, msg)
			if err := bindQuestionAnswers(parent, in.Resume, msg); err != nil {
				return "", err
			}
			if grant {
				if err := grantCodeApproval(ctx, tx, sc, props.agent, parent, in.Resume); err != nil {
					return "", err
				}
			}
			parentID = parent.ID
			return agentResumeQuestion(ctx, tx, chatID, parent, ids)
		}
	}
	admit.StartAgent = func(ctx context.Context, tx pgx.Tx, turn chatturn.Snapshot) (agui.ReplayState, error) {
		if props.agent != nil {
			if err := checkAgentSteps(ctx, tx, turn.ChatID, props.agent.MaxSteps); err != nil {
				return agui.ReplayState{}, err
			}
		}
		run := adkbridge.Run{ID: in.RunID, AppName: agentChatApp, ThreadID: turn.ChatID, UserID: sc.UserID, KBID: sc.KBID}
		runID, err := h.d.Runs.StartForTurn(ctx, tx, run, turn.ID, parentID)
		state := agui.ReplayState{RunID: runID, ParentRunID: parentID}
		if err == nil && hooks.retry != nil {
			if err := hooks.retry.takeOver(ctx, tx, sc, turn, runID); err != nil {
				return state, err
			}
			if hooks.retry.continues {
				msg.Parts = []*genai.Part{genai.NewPartFromText(retryInstruction)}
			}
			// The decisions already made stay on their calls.
			old := hooks.retry.state
			state.ToolDecisions, state.QuestionReplies, state.AutoApprovedToolCallIDs = old.ToolDecisions, old.QuestionReplies, old.AutoApprovedToolCallIDs
		}
		if err == nil && hooks.retry == nil && !props.resumeAnswer && props.agent != nil {
			// A new question: nobody goes on with what an earlier run left.
			if err := dropSavedWork(ctx, tx, turn.ChatID, toolResultKind, subagentWorkKind); err != nil {
				return state, err
			}
		}
		if props.resumeAnswer {
			state.ToolDecisions = claimedToolDecisions(in.Resume, msg)
			state.QuestionReplies = questionReplies(msg)
			// The resumed run starts from the pause's checkpoint, also when it
			// fails before its first own one.
			if _, err := tx.Exec(ctx, `UPDATE chat_turns SET agent_code_resume=(SELECT t.agent_code_resume FROM chat_turns t
				JOIN agent_runs r ON r.chat_turn_id=t.id WHERE r.id=$2) WHERE id=$1`, turn.ID, parentID); err != nil {
				return state, fmt.Errorf("carry pause checkpoint: %w", err)
			}
		}
		return state, err
	}
	return admit
}

func (h *AgentChatHandler) prepareAgentMessage(ctx context.Context, sc adkbridge.Scope, in *types.RunAgentInput, props agentChatProps, hooks *agentChatHooks) (*genai.Content, error) {
	question := props.regenerateID
	if props.retryID != "" {
		if props.agent == nil {
			return nil, &agui.InputError{Status: http.StatusBadRequest, Code: "invalid_message_anchor"}
		}
		err := h.d.Store.pool.QueryRow(ctx, `SELECT parent_message_id::text FROM messages WHERE chat_id=$1 AND id=$2 AND role='ai' AND parent_message_id IS NOT NULL`,
			in.ThreadID, props.retryID).Scan(&question)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &agui.InputError{Status: http.StatusConflict, Code: "message_anchor_changed"}
		}
		if err != nil {
			return nil, fmt.Errorf("read failed agent answer: %w", err)
		}
	}
	if question == "" {
		return agui.PrepareInput(ctx, agentChatApp, h.d.Sessions, h.d.Runs, sc, in)
	}
	var text string
	var attached bool
	err := h.d.Store.pool.QueryRow(ctx, `SELECT content,parent_message_id,
		EXISTS (SELECT 1 FROM message_attachments WHERE message_id=m.id)
		FROM messages m WHERE chat_id=$1 AND id=$2 AND role='user'`, in.ThreadID, question).
		Scan(&text, &hooks.parentMsgID, &attached)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agui.InputError{Status: http.StatusNotFound, Code: "question_not_found"}
	}
	if err != nil {
		return nil, fmt.Errorf("read stored agent question: %w", err)
	}
	if attached && !h.codeAvailable(ctx, props.agent) {
		return nil, &agui.InputError{Status: http.StatusConflict, Code: "code_exec_unavailable"}
	}
	return genai.NewContentFromText(text, genai.RoleUser), nil
}

func (h *AgentChatHandler) admitAgentQuestion(ctx context.Context, tx pgx.Tx, chatID, question string, hooks *agentChatHooks, props agentChatProps) (string, error) {
	// Independent sessions have one event stream. Check an explicit anchor
	// under the admission lock so a stale tab cannot append to an older path.
	anchor := props.parentID
	if props.regenerateID != "" {
		anchor = props.regenerateID
	}
	var parent string
	err := tx.QueryRow(ctx, `SELECT m.id::text FROM messages m WHERE m.chat_id=$1 AND
		CASE WHEN $2 THEN NOT EXISTS (
			SELECT 1 FROM messages child WHERE child.chat_id=m.chat_id AND child.parent_message_id=m.id)
		ELSE m.role <> 'ai' OR m.content <> '' END
		ORDER BY m.created_at DESC, m.id DESC LIMIT 1`, chatID, anchor != "").Scan(&parent)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("find agent question parent: %w", err)
	}
	if anchor != "" && anchor != parent {
		return "", &agui.InputError{Status: http.StatusConflict, Code: "message_anchor_changed"}
	}
	if props.regenerateID != "" {
		return props.regenerateID, nil
	}
	if parent != "" {
		hooks.parentMsgID = &parent
	}
	params := agentQuestionParams(chatID, question, hooks.parentMsgID)
	params.AttachmentIDs = props.attachmentIDs
	row, err := h.d.Store.AddMessageTx(ctx, tx, params)
	if err != nil {
		return "", err
	}
	return row.ID, nil
}

var errPausedQuestionUnresolved = errors.New("paused agent question could not be identified unambiguously")

func agentResumeQuestion(ctx context.Context, tx pgx.Tx, chatID string, run adkbridge.Run, interruptIDs []string) (string, error) {
	linked, err := linkedAgentQuestion(ctx, tx, chatID, run.ID)
	if err != nil {
		return "", err
	}
	if linked != nil {
		return *linked, nil
	}

	// Older inline pauses have no explicit link. Only accept a unique match
	// to the stored input of the invocation that emitted the approval.
	const sql = `WITH invocations AS (
		SELECT DISTINCT e.body->>'invocationId' AS id
		FROM adk_events e
		WHERE e.app_name = $2 AND e.user_id = $3 AND e.session_id = $1
		  AND NULLIF(e.body->>'invocationId', '') IS NOT NULL
		  AND jsonb_path_query_array(e.body, '$.content.parts[*].functionCall.id') ?| $4::text[]
	), inputs AS (
		SELECT e.ts, text.content
		FROM adk_events e
		CROSS JOIN LATERAL (
			SELECT string_agg(p.text, '' ORDER BY p.position) AS content
			FROM jsonb_array_elements_text(jsonb_path_query_array(e.body, '$.content.parts[*].text'))
				WITH ORDINALITY p(text, position)
		) text
		WHERE e.app_name = $2 AND e.user_id = $3 AND e.session_id = $1
		  AND e.body->>'invocationId' = (SELECT min(id) FROM invocations HAVING count(*) = 1)
		  AND e.body->>'author' = 'user' AND text.content <> ''
	), question AS (
		SELECT m.id FROM messages m CROSS JOIN inputs i JOIN agent_runs r ON r.id = $5
		WHERE m.chat_id = $1::uuid AND m.role = 'user' AND m.content = i.content
		  AND m.created_at BETWEEN r.created_at AND i.ts
		LIMIT 2
	)
	SELECT min(id::text) FROM question HAVING count(*) = 1 AND (SELECT count(*) FROM inputs) = 1`
	var question string
	err = tx.QueryRow(ctx, sql, chatID, run.AppName, run.UserID, interruptIDs, run.ID).Scan(&question)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errPausedQuestionUnresolved
	}
	if err != nil {
		return "", fmt.Errorf("find legacy paused agent question: %w", err)
	}
	return question, nil
}

func (h *AgentChatHandler) executeAsyncAgent(ctx context.Context, turn chatturn.Snapshot, sink *chatturn.Sink, sc adkbridge.Scope,
	in types.RunAgentInput, msg *genai.Content, props agentChatProps, reader SiteConfigReader, searcher vector.Searcher, hooks *agentChatHooks) (failed error) {
	sc.ChatID, in.ThreadID, in.RunID = turn.ChatID, turn.ChatID, turn.AGUI.RunID
	hooks.threadID = turn.ChatID
	started := time.Now()
	if props.retry = hooks.retry; props.retry != nil {
		// It goes on where the answer model stood, without a new retrieval.
		props.resumeAnswer = props.retry.continues
	}
	if ChatSessionMemoryEnabled(ctx, reader) {
		ctx = sessionmem.WithWriteCounter(ctx, sessionmem.NewWriteCounter())
	}
	var retriever *AgentRetriever
	emit := agentEventSink(sink, func() bool { return retriever.CitationsHidden() }, hooks.resumed...)
	props.contextEmit = emit
	if hooks.started.IsZero() {
		hooks.started = time.Now()
	}
	// The retriever resolves citation rights for this user (a resumed
	// answer's restored sources are checked before the ADK scope exists).
	props.userID = sc.UserID
	retriever = h.newRetriever(ctx, sc.KBID, reader, searcher, props, hooks)
	if retriever != nil {
		var stop context.CancelCauseFunc
		ctx, stop = context.WithCancelCause(ctx)
		defer stop(nil)
		retriever.checkView = func(ctx context.Context, kbID string) error {
			visible, state, err := h.d.Store.agentKBAccess(ctx, sc.UserID, kbID)
			other := kbID != sc.KBID
			switch {
			case err != nil:
			case other && props.agent != nil && !visible:
				// One of the user's other topics (Atlas#357): out of reach, the
				// turn goes on without it.
				return errTopicNotFound
			case !visible || other && props.agent == nil:
				err = chatturn.ErrAccessDenied
			case state != topicAvailable && props.agent != nil:
				return state.err()
			case state != topicAvailable:
				// A topic chat has nothing else to answer from.
				err = chatturn.ErrAccessDenied
			}
			// A sub-agent out of time ends alone; a cancelled turn ends anyway.
			if err != nil && ctx.Err() == nil {
				// Tool dispatch normally turns an error into a model-visible result.
				// Cancel the entire invocation so it cannot make another model call.
				stop(err)
			}
			return err
		}
	}
	// The turn's source book: the retriever's numbering, or a bare one
	// without a topic, so web pages are cited either way.
	book := retriever
	if book == nil && props.agent != nil {
		book = &AgentRetriever{}
	}
	props.book, props.chatID, props.userID, props.webUses = book, turn.ChatID, sc.UserID, map[string]int{}
	in.ParentRunID = nil
	if turn.AGUI.ParentRunID != "" {
		in.ParentRunID = &turn.AGUI.ParentRunID
	}
	history := detachedAgentHistory{turn: turn}
	if ChatAnswerHistoryEnabled(ctx, reader) {
		history.maxMessages = ChatAnswerHistoryMessages(ctx, reader)
		history.maxChars = ChatAnswerHistoryMaxChars(ctx, reader)
	}
	interruptIDs := make([]string, 0, len(in.Resume))
	for _, entry := range in.Resume {
		interruptIDs = append(interruptIDs, entry.InterruptID)
	}
	ctx = adkbridge.WithSessionRun(ctx, in.RunID, turn.AGUI.ParentRunID, interruptIDs...)
	ctx = context.WithValue(ctx, agentHistoryKey{}, history)
	_, budget := agentTurnLimits(ctx, reader)
	if props.agent != nil {
		props.codeEnabled = h.codeAvailable(ctx, props.agent)
	}
	budget = subagentBudget(codeTurnBudget(budget, props.codeEnabled), props.agent)
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, budget, chatturn.ErrTimeout)
		defer cancel()
	}
	var codeTurn *codeexec.Turn
	if props.agent != nil {
		live, err := h.d.Store.livePlugins(ctx, sc.UserID)
		if err != nil {
			return err
		}
		var slash string
		if len(in.Resume) == 0 {
			text := contentTextOf(msg)
			if props.retry != nil {
				text = props.retry.question
			}
			words := strings.Fields(text)
			if len(words) > 0 && strings.HasPrefix(words[0], "/") {
				slash = strings.TrimPrefix(words[0], "/")
			}
		}
		if len(live) > 0 {
			props.plugins = &pluginTurn{store: h.d.Store, plugins: live, chat: turn.ChatID, user: sc.UserID, slash: slash}
		} else {
			// No plugin is live, so no skill is either: a /command is still answered.
			props.skillNote = unavailableSkillNote(slash)
		}
		sc.ChatApproval = h.chatApproval(sc, props.agent, sink)
		props.steps = &agentSteps{store: h.d.Store, turn: turn, limit: props.agent.MaxSteps}
		ctx, codeTurn, err = h.prepareCodeTurn(ctx, turn, &sc, &props, book)
		if err != nil {
			return err
		}
		props.progress = &turnProgress{store: h.d.Store, turnID: turn.ID, book: book, files: codeTurn, resumable: props.retry != nil || len(in.Resume) > 0}
		if props.retry != nil {
			props.progress.worked = props.retry.prior.WorkedMs
		}
		progress := props.progress
		progress.save(ctx, true)
		defer func() {
			if failed != nil {
				h.keepUnfinished(ctx, turn, sc.UserID, progress)
			}
		}()
	}
	// The scope: a retry's restored results are fitted and saved here.
	runner, err := h.runner(adkbridge.WithScope(ctx, sc), sc.KBID, reader, retriever, props, hooks, true)
	if err != nil {
		return fmt.Errorf("build detached agent: %w", err)
	}
	out, interrupts, err := agui.Run(ctx, runner, sc, in, msg, turn.AnswerMessageID, emit)
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if errors.Is(err, adkbridge.ErrModelSilent) {
		return fmt.Errorf("%w: %w", chatturn.ErrTimeout, err)
	}
	if err != nil {
		return err
	}
	pending := make([]adkbridge.OpenInterrupt, 0, len(interrupts))
	expires := time.Now().Add(h.d.Runs.TTL()).UTC().Format(time.RFC3339)
	for i, in := range interrupts {
		toolName, _ := in.Metadata["tool"].(string)
		entry := adkbridge.OpenInterrupt{Tool: toolName, ID: in.ID, Reason: in.Reason, ToolCallID: in.ToolCallID}
		bindScriptInterrupt(&entry, in.Metadata["request"])
		if err := bindQuestionInterrupt(&entry, in.Metadata); err != nil {
			return err
		}
		pending = append(pending, entry)
		interrupts[i].ExpiresAt = expires
		if sc.AgentID != "" && in.Reason == "tool_approval" {
			interrupts[i].Metadata["allowChat"] = h.offersChatApproval(ctx) && chatAllowanceOffered(props.agent, toolName, in.Metadata["request"])
		}
	}
	var sources []ChatSource
	if book != nil {
		sources = book.Sources()
	}
	// The workflow's sources node emits the list on a topic turn; a resumed
	// answer or a turn without a topic emits it here.
	if (props.resumeAnswer || retriever == nil || retriever.unattached()) && book != nil && len(interrupts) == 0 && (retriever != nil || len(sources) > 0) {
		if err := agentEventSink(sink, retriever.CitationsHidden)(events.NewCustomEvent(agui.SourcesEvent, events.WithValue(sources))); err != nil {
			return err
		}
	}
	var outputs []codeexec.OutputFile
	var checkpoint *codeResume
	if codeTurn != nil {
		outputs = codeTurn.Outputs()
	}
	if sc.AgentID != "" {
		if pausedInAnswer(interrupts) {
			checkpoint = &codeResume{Outputs: outputs, Sources: sources, WebUses: props.webUses}
			for _, p := range pending {
				checkpoint.Tools = append(checkpoint.Tools, p.Tool)
			}
			if book != nil {
				checkpoint.Prompt = book.SystemPrompt()
				for _, src := range sources {
					checkpoint.ChunkIDs = append(checkpoint.ChunkIDs, src.ChunkID)
				}
			}
			outputs = nil // one file list on the final answer
		}
	}
	return sink.CompleteAgent(ctx, func(ctx context.Context, tx pgx.Tx, answerID string) error {
		var reasoning *string
		if out.Reasoning != "" {
			reasoning = &out.Reasoning
		}
		if checkpoint != nil {
			var err error
			if checkpoint.Outputs, err = keptOutputs(ctx, tx, sc.UserID, checkpoint.Outputs); err != nil {
				return err
			}
			// Serialize publishing the checkpoint with orphan deletion's row lock.
			if err := checkAttachmentOwners(ctx, tx, sc.UserID, codeOutputIDs(checkpoint.Outputs)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE chat_turns SET agent_code_resume=$2 WHERE id=$1`, turn.ID, checkpoint); err != nil {
				return err
			}
		}
		kept, err := keptOutputs(ctx, tx, sc.UserID, outputs)
		if err != nil {
			return err
		}
		steps, err := answerSteps(ctx, tx, turn.ChatID, &answerID)
		if err != nil {
			return err
		}
		content := out.Text
		if len(interrupts) == 0 {
			content, steps = answerOrLastNote(content, steps)
		}
		worked := workedStep(started)
		prior, err := pausedWorkedMs(ctx, tx, answerID)
		if err != nil {
			return err
		}
		worked.DurationMs += prior
		if props.retry != nil {
			worked.DurationMs += props.retry.prior.WorkedMs
		}
		if sc.AgentID != "" {
			kinds := []string{toolResultKind}
			if len(interrupts) == 0 {
				// A paused answer can still resume an interrupted sub-agent.
				kinds = append(kinds, subagentWorkKind)
			}
			if err := dropSavedWork(ctx, tx, turn.ChatID, kinds...); err != nil {
				return err
			}
		}
		if checkpoint == nil && sc.AgentID != "" {
			// Only a paused or an unfinished answer is gone on with.
			if _, err := tx.Exec(ctx, `UPDATE chat_turns SET agent_code_resume=NULL WHERE id=$1`, turn.ID); err != nil {
				return err
			}
		}
		// The same model and duration the synchronous agent path stores, so a
		// technical report of a detached answer is grouped and timed alike.
		if err := h.d.Store.SettleTurnAnswer(ctx, tx, answerID, AddMessageParams{
			ChatID: turn.ChatID, Content: content, Sources: sources, Reasoning: reasoning, AttachmentIDs: codeOutputIDs(kept),
			Trajectory:  append(steps, worked),
			Diagnostics: &answerDiagnostics{Model: hooks.model, DurationMS: time.Since(hooks.started).Milliseconds()},
		}, nil, nil); err != nil {
			return err
		}
		return h.d.Runs.CompleteForTurn(ctx, tx, in.RunID, pending)
	}, interrupts, outputs)
}

// agentEventSink emits a turn's events, filtered for readers without
// citations and without file content; resumed are the interrupts the turn
// answers, whose calls it finishes without starting them again. Once hidden
// reports true (the turn searched a topic that hides its citations from the
// user, Atlas#357), every reader gets the filtered events. It is safe
// for concurrent use: sub-agents emit their steps in parallel, and the
// filters keep state between events.
func agentEventSink(sink *chatturn.Sink, hidden func() bool, resumed ...adkbridge.OpenInterrupt) agui.Emit {
	filter, trim := newAgentChatCitationFilter(), newWorkspaceFilter(resumed...)
	for _, p := range resumed {
		filter(events.NewToolCallStartEvent(p.ToolCallID, p.Tool))
	}
	var mu sync.Mutex
	var interim bool // the text so far moved into the steps (agui.InterimTextEvent)
	return func(ev events.Event) error {
		mu.Lock()
		defer mu.Unlock()
		ev = trim(ev)
		restricted := filter(ev)
		hide := hidden != nil && hidden()
		for _, prefix := range restricted[:max(0, len(restricted)-1)] {
			f := chatturn.Frame{Data: prefix, WithoutCitationsOnly: !hide}
			if e, ok := prefix.(*events.TextMessageContentEvent); ok {
				f.ProjectedText = &chatturn.TextUpdate{Text: e.Delta}
			}
			if err := sink.Emit(f, chatturn.TextUpdate{}); err != nil {
				return err
			}
		}
		f := chatturn.Frame{WithCitations: ev, AgentEvent: ev}
		if len(restricted) > 0 {
			f.Data = restricted[len(restricted)-1]
			if e, ok := f.Data.(*events.TextMessageContentEvent); ok {
				f.ProjectedText = &chatturn.TextUpdate{Text: e.Delta}
			}
		}
		if hide {
			// Every reader gets the filtered event; one the filter holds back
			// goes to nobody, while its text still reaches the saved answer.
			f.WithCitations = nil
			if f.Data == nil {
				f.WithCitations, f.WithoutCitationsOnly = ev, true
			}
		}
		var text chatturn.TextUpdate
		if e, ok := ev.(*events.TextMessageContentEvent); ok {
			text.Text = e.Delta
			if f.ProjectedText == nil {
				f.ProjectedText = &chatturn.TextUpdate{}
			}
		}
		// The saved text is replaced only once more text comes: a turn that ends
		// before that keeps its last message.
		if text.Text != "" && interim {
			interim = false
			text.Replace, f.ProjectedText.Replace = true, true
		}
		if e, ok := ev.(*events.CustomEvent); ok && e.Name == agui.InterimTextEvent {
			interim = true
		}
		return sink.Emit(f, text)
	}
}

func writeAsyncAgentError(ctx context.Context, w http.ResponseWriter, err error) {
	var inputErr *agui.InputError
	switch {
	case errors.As(err, &inputErr):
		writeAgentChatError(w, inputErr.Status, inputErr.Code)
	case errors.Is(err, agui.ErrThreadNotFound), errors.Is(err, chatturn.ErrNotFound):
		writeAgentChatError(w, http.StatusNotFound, "thread_not_found")
	case errors.Is(err, errAgentStepLimit):
		writeAgentChatError(w, http.StatusConflict, "step_limit_reached")
	case errors.Is(err, errAgentKBMismatch):
		writeAgentChatError(w, http.StatusConflict, "thread_kb_mismatch")
	case errors.Is(err, agui.ErrNoInput):
		writeAgentChatError(w, http.StatusBadRequest, "no_input")
	case errors.Is(err, adkbridge.ErrNoOpenInterrupt):
		writeAgentChatError(w, http.StatusNotFound, "no_open_interrupt")
	case errors.Is(err, adkbridge.ErrInterruptExpired):
		writeAgentChatError(w, http.StatusConflict, "interrupt_expired")
	case errors.Is(err, errPausedQuestionUnresolved):
		writeAgentChatError(w, http.StatusConflict, "paused_question_unresolved")
	case errors.Is(err, adkbridge.ErrInterruptMismatch):
		writeAgentChatError(w, http.StatusConflict, "interrupt_mismatch")
	case errors.Is(err, adkbridge.ErrThreadHasOpenInterrupt):
		writeAgentChatError(w, http.StatusConflict, "thread_has_open_interrupt")
	default:
		writeAsyncAdmissionError(ctx, w, err)
	}
}
