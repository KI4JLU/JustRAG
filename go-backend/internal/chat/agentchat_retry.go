package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/adk/v2/platform"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// Retrying a failed answer continues its run in the same chat: the new run
// takes over the failed one's events, files and source numbers, and the failed
// answer is removed. Only the text it had begun is lost.

const (
	retryInstruction = "[Your work on this answer broke off before it was finished. Everything above is already done: use those results and do not repeat finished tool calls. " +
		"A call whose result says that it was interrupted did not finish; before you repeat one that changes something, check whether it took effect. " +
		"The user saw none of the text you had begun. Continue from here and then write the complete answer to the question.]"
	interruptedCallText = "This call was interrupted before it finished. It is not known whether it took effect."
	// retryEventKind is the agent protocol's record of a retry.
	retryEventKind = "agent.retry"
)

// agentRetry is a failed run that a new turn takes over.
type agentRetry struct {
	answerID, turnID, runID string
	// parentRunID is the paused run the failed one resumed, "" without one.
	parentRunID string
	questionID  string
	question    string
	reason      string
	workedMs    int64
	prior       *codeResume
	state       agui.ReplayState
	// continues: the run had done something worth keeping. Without it the
	// question is simply asked again.
	continues bool
	// newRunID is the run that took the failed one's events over.
	newRunID string
}

// claimFailedRun checks, under the admission lock, that answerID is the failed
// last answer of the chat. A stale tab gets message_anchor_changed.
func claimFailedRun(ctx context.Context, tx pgx.Tx, chatID, answerID string) (*agentRetry, error) {
	r := &agentRetry{answerID: answerID}
	err := tx.QueryRow(ctx, `SELECT t.id::text, run.id::text, COALESCE(run.parent_run_id::text,''), q.id::text, q.content, COALESCE(t.reason,''),
			(EXTRACT(EPOCH FROM t.finished_at - COALESCE(t.dequeued_at, t.started_at)) * 1000)::bigint, t.agent_code_resume, COALESCE(t.agent_state,'{}'::jsonb)
		FROM messages a JOIN chat_turns t ON t.answer_message_id=a.id JOIN agent_runs run ON run.chat_turn_id=t.id
		JOIN messages q ON q.id=t.question_message_id
		WHERE a.chat_id=$1 AND a.id=$2 AND a.turn_status='failed' AND t.status='failed'
		  AND a.id=(SELECT id FROM messages WHERE chat_id=$1 ORDER BY created_at DESC, id DESC LIMIT 1)`, chatID, answerID).
		Scan(&r.turnID, &r.runID, &r.parentRunID, &r.questionID, &r.question, &r.reason, &r.workedMs, &r.prior, &r.state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agui.InputError{Status: http.StatusConflict, Code: "message_anchor_changed"}
	}
	if err != nil {
		return nil, fmt.Errorf("claim failed agent run: %w", err)
	}
	if r.prior == nil {
		r.prior = &codeResume{}
	}
	r.prior.WorkedMs += r.workedMs
	// A new attempt has its whole allowances again.
	r.prior.WebUses = nil
	r.prior.Tools = nil
	return r, nil
}

// takeOver gives the failed run's events to runID, closes its open calls and
// removes the failed answer. It runs in the new turn's admission.
func (r *agentRetry) takeOver(ctx context.Context, tx pgx.Tx, sc adkbridge.Scope, turn chatturn.Snapshot, runID string) error {
	chatID := turn.ChatID
	runs := []string{r.runID}
	rows, err := tx.Query(ctx, `WITH RECURSIVE up(id) AS (SELECT $1::uuid UNION
		SELECT r.parent_run_id FROM agent_runs r JOIN up ON r.id=up.id WHERE r.parent_run_id IS NOT NULL) SELECT id::text FROM up`, r.runID)
	if err != nil {
		return fmt.Errorf("read failed run's pauses: %w", err)
	}
	if ids, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return fmt.Errorf("read failed run's pauses: %w", err)
	} else if len(ids) > 0 {
		runs = ids
	}
	events, err := runEvents(ctx, tx, sc.UserID, chatID, runs)
	if err != nil {
		return err
	}
	saved, pages, err := savedToolResults(ctx, tx, chatID)
	if err != nil {
		return err
	}
	// An answer to a question is admitted before the agent reads it.
	for id, answers := range r.state.QuestionReplies {
		saved[id] = map[string]any{"result": questionSkippedText}
		if len(answers) > 0 {
			saved[id] = map[string]any{"answers": answers}
		}
	}
	resumable, err := resumableSubagents(ctx, tx, chatID)
	if err != nil {
		return err
	}
	closing, interrupted, done := closeOpenCalls(events, saved, resumable)
	if err := keepSubagentWork(ctx, tx, chatID, interrupted); err != nil {
		return err
	}
	r.continues = done || r.parentRunID != ""
	if !r.continues {
		// Nothing was done: the question is asked again, so its first copy goes.
		// A compaction card covers earlier turns and stays.
		if _, err := tx.Exec(ctx, `DELETE FROM adk_events WHERE app_name=$1 AND user_id=$2 AND session_id=$3 AND `+eventRunSQL+`=$4
			AND body #> '{actions,compaction}' IS NULL`, agentChatApp, sc.UserID, chatID, r.runID); err != nil {
			return fmt.Errorf("drop failed run: %w", err)
		}
		r.prior = &codeResume{WorkedMs: r.prior.WorkedMs}
	} else {
		if err := appendClosing(ctx, tx, sc.UserID, chatID, r.runID, events, closing, pages); err != nil {
			return err
		}
		r.newRunID = runID
		if _, err := tx.Exec(ctx, `UPDATE adk_events SET body=jsonb_set(body, ARRAY['customMetadata','`+adkbridge.SessionRunMetadata+`'], to_jsonb($5::text))
			WHERE app_name=$1 AND user_id=$2 AND session_id=$3 AND `+eventRunSQL+`=$4`, agentChatApp, sc.UserID, chatID, r.runID, runID); err != nil {
			return fmt.Errorf("take over failed run: %w", err)
		}
	}
	if err := saveProgress(ctx, tx, turn.ID, r.prior); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO harness_plugin_events(chat_id,actor,kind,details) VALUES($1,$2,$3,$4)`,
		chatID, sc.AgentID, retryEventKind, map[string]any{"status": "failed", "reason": r.reason, "continued": r.continues}); err != nil {
		return fmt.Errorf("record agent retry: %w", err)
	}
	// The files stay linked, so that no sweep takes them meanwhile.
	if _, err := tx.Exec(ctx, `UPDATE message_attachments SET message_id=$2 WHERE message_id=$1`, r.answerID, turn.AnswerMessageID); err != nil {
		return fmt.Errorf("move failed answer's files: %w", err)
	}
	removed, err := chatturn.RemoveFailedTx(ctx, tx, chatID, r.answerID)
	if err != nil {
		return err
	}
	if !removed {
		return &agui.InputError{Status: http.StatusConflict, Code: "message_anchor_changed"}
	}
	return dropSavedWork(ctx, tx, chatID, toolResultKind)
}

const eventRunSQL = `body->'customMetadata'->>'` + adkbridge.SessionRunMetadata + `'`

func runEvents(ctx context.Context, tx pgx.Tx, userID, chatID string, runs []string) ([]*session.Event, error) {
	rows, err := tx.Query(ctx, `SELECT body FROM adk_events WHERE app_name=$1 AND user_id=$2 AND session_id=$3
		AND `+eventRunSQL+`=ANY($4::text[]) AND body->'content' IS NOT NULL ORDER BY ts, id`, agentChatApp, userID, chatID, runs)
	if err != nil {
		return nil, fmt.Errorf("read failed run: %w", err)
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*session.Event, error) {
		var ev session.Event
		return &ev, row.Scan(&ev)
	})
	if err != nil {
		return nil, fmt.Errorf("read failed run: %w", err)
	}
	return events, nil
}

// toolResultKind keeps the result of each finished call of the running answer.
// The run's own events have the results of one response only once all its
// calls ended, so a search or a sub-agent that is done would be lost with a
// sibling that is not. The rows go when the answer is written.
const toolResultKind = chatturn.ToolResultKind

func (p *turnProgress) result(ctx context.Context, callID string, result map[string]any, pages ...savedPage) {
	if p == nil || callID == "" || result == nil {
		return
	}
	// First the numbers the result cites; without them it is worth nothing.
	if !p.save(ctx, true) {
		return
	}
	raw, err := json.Marshal(map[string]any{"call_id": callID, "result": result, "pages": pages})
	if err == nil {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subagentSaveTimeout)
		defer cancel()
		_, err = p.store.pool.Exec(saveCtx, `INSERT INTO harness_plugin_events(chat_id,actor,kind,details)
			SELECT chat_id,'',$2,$3 FROM chat_turns WHERE id=$1 AND status='running' FOR SHARE`, p.turnID, toolResultKind, pgxutil.JSONB(raw))
	}
	if err != nil {
		logctx.From(ctx).Warn("agentchat: save tool result", "error", err)
	}
}

func dropSavedWork(ctx context.Context, tx pgx.Tx, chatID string, kinds ...string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM harness_plugin_events WHERE chat_id=$1 AND kind=ANY($2)`, chatID, kinds); err != nil {
		return fmt.Errorf("drop saved work: %w", err)
	}
	return nil
}

// resultPagesKey holds the pages of an event's web results, by call id, until
// the results are fitted (fitRestored).
const resultPagesKey = "justrag.resultPages"

// resultPages are the pages of one saved web result.
type resultPages struct {
	result map[string]any
	pages  []savedPage
}

// savedToolResults are those results by call id, and the pages of the web ones.
func savedToolResults(ctx context.Context, tx pgx.Tx, chatID string) (map[string]map[string]any, map[string][]savedPage, error) {
	rows, err := tx.Query(ctx, `SELECT details->>'call_id', details->'result', details->'pages' FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2 ORDER BY ts`, chatID, toolResultKind)
	if err != nil {
		return nil, nil, fmt.Errorf("read saved tool results: %w", err)
	}
	out := map[string]map[string]any{}
	var id string
	var result map[string]any
	var pages []savedPage
	web := map[string][]savedPage{}
	if _, err := pgx.ForEachRow(rows, []any{&id, &result, &pages}, func() error {
		out[id] = result
		if len(pages) > 0 {
			web[id] = pages
		}
		result, pages = nil, nil
		return nil
	}); err != nil {
		return nil, nil, fmt.Errorf("read saved tool results: %w", err)
	}
	return out, web, nil
}

// closeOpenCalls returns one event of results per event that made calls which
// have none: a model refuses a history with an open call. interrupted are the
// calls among them whose sub-agent (resumable) can go on; done reports whether
// the run had finished any call or any step of those.
func closeOpenCalls(events []*session.Event, saved map[string]map[string]any, resumable map[string]bool) (closing []*session.Event, interrupted map[string]bool, done bool) {
	interrupted = map[string]bool{}
	// A result settles the call before it: a later one may have its id again.
	open := map[string]*genai.FunctionCall{}
	// answered are the ids with a result. A saved result of such an id can be
	// the first call's, so a later call with it counts as interrupted.
	answered := map[string]bool{}
	for _, ev := range events {
		for _, p := range ev.Content.Parts {
			switch {
			case p == nil:
			case p.FunctionCall != nil && p.FunctionCall.ID != "" && !frameworkCall(p.FunctionCall.Name) && open[p.FunctionCall.ID] == nil:
				open[p.FunctionCall.ID] = p.FunctionCall
			case p.FunctionResponse != nil && !frameworkCall(p.FunctionResponse.Name) && !awaitsApproval(p.FunctionResponse):
				delete(open, p.FunctionResponse.ID)
				answered[p.FunctionResponse.ID] = true
				done = true
			}
		}
	}
	for _, ev := range events {
		out := session.Event{InvocationID: ev.InvocationID, Author: ev.Author, Branch: ev.Branch}
		content := &genai.Content{Role: genai.RoleUser}
		for _, p := range ev.Content.Parts {
			if p == nil || p.FunctionCall == nil || open[p.FunctionCall.ID] != p.FunctionCall {
				continue
			}
			call := p.FunctionCall
			result := map[string]any{"error": interruptedCallText}
			if r, ok := saved[call.ID]; ok && !answered[call.ID] {
				result, done = r, true
			} else if resumable[call.ID] {
				result, done = resumeHint(call.Name, call.ID), true
				interrupted[call.ID] = true
			}
			content.Parts = append(content.Parts, &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: call.ID, Name: call.Name, Response: result}})
		}
		if len(content.Parts) > 0 {
			out.Content = content
			closing = append(closing, &out)
		}
	}
	return closing, interrupted, done
}

// frameworkCall reports ADK's own calls, which are no part of the model's history.
func frameworkCall(name string) bool {
	return name == toolconfirmation.FunctionCallName || name == workflow.WorkflowInputFunctionCallName
}

// awaitsApproval reports the placeholder result of a call that asked for an
// approval and has not run.
func awaitsApproval(r *genai.FunctionResponse) bool {
	return r.Response["error"] == fmt.Sprintf("tool %q: %s", r.Name, tool.ErrConfirmationRequired)
}

func appendClosing(ctx context.Context, tx pgx.Tx, userID, chatID, runID string, events, closing []*session.Event, pages map[string][]savedPage) error {
	at := platform.Now(ctx).Truncate(time.Microsecond)
	if n := len(events); n > 0 && !at.After(events[n-1].Timestamp) {
		at = events[n-1].Timestamp
	}
	for _, ev := range closing {
		at = at.Add(time.Microsecond)
		ev.ID, ev.Timestamp = uuid.NewString(), at
		ev.CustomMetadata = map[string]any{adkbridge.SessionRunMetadata: runID}
		web := map[string][]savedPage{}
		for _, p := range ev.Content.Parts {
			if found := pages[p.FunctionResponse.ID]; len(found) > 0 {
				web[p.FunctionResponse.ID] = found
			}
		}
		if len(web) > 0 {
			ev.CustomMetadata[resultPagesKey] = web
		}
		body, err := json.Marshal(ev)
		if err != nil {
			return fmt.Errorf("encode interrupted calls: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO adk_events (app_name,user_id,session_id,id,ts,body) VALUES ($1,$2,$3,$4,$5,$6)`,
			agentChatApp, userID, chatID, ev.ID, at, pgxutil.JSONB(body)); err != nil {
			return fmt.Errorf("close interrupted calls: %w", err)
		}
	}
	if len(closing) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE adk_sessions SET update_time=GREATEST(update_time,$4) WHERE app_name=$1 AND user_id=$2 AND id=$3`,
		agentChatApp, userID, chatID, at); err != nil {
		return fmt.Errorf("close interrupted calls: %w", err)
	}
	return nil
}

// progressInterval is the least time between two saves of a run's progress.
const progressInterval = 5 * time.Second

// turnProgress saves what a run collected outside its events, its sources and
// files, while it works, so that a retry after a crash has them.
type turnProgress struct {
	store  *PGStore
	turnID string
	book   *AgentRetriever
	files  *codeexec.Turn // may be nil
	worked int64
	// resumable: the run goes on with an earlier one, which can have left
	// interrupted sub-agents.
	resumable bool

	mu               sync.Mutex
	at               time.Time
	sources, outputs int
	prompt           bool
}

// save writes the progress when something was added and the last save is long
// enough ago; now skips that wait. A failure costs a later retry some numbers
// or files, not this answer. It reports whether everything is saved.
func (p *turnProgress) save(ctx context.Context, now bool) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.state()
	prompt := state.Prompt != ""
	if len(state.Sources) == p.sources && len(state.Outputs) == p.outputs && prompt == p.prompt {
		return true
	}
	// The floor's prompt and a file are worth a save at once.
	if !now && time.Since(p.at) < progressInterval && len(state.Outputs) == p.outputs && prompt == p.prompt {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subagentSaveTimeout)
	defer cancel()
	if err := saveProgress(ctx, p.store.pool, p.turnID, state); err != nil {
		logctx.From(ctx).Warn("agentchat: save run progress", "error", err)
		return false
	}
	p.at, p.sources, p.outputs, p.prompt = time.Now(), len(state.Sources), len(state.Outputs), prompt
	return true
}

func (p *turnProgress) state() *codeResume {
	out := &codeResume{WorkedMs: p.worked}
	if p.files != nil {
		out.Outputs = p.files.Outputs()
	}
	if p.book != nil {
		out.Prompt, out.Sources = p.book.SystemPrompt(), p.book.Sources()
		for _, src := range out.Sources {
			out.ChunkIDs = append(out.ChunkIDs, src.ChunkID)
		}
	}
	return out
}

func saveProgress(ctx context.Context, db pgxutil.Querier, turnID string, state *codeResume) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode run progress: %w", err)
	}
	// A run that was given up must not change what its retry read.
	tag, err := db.Exec(ctx, `UPDATE chat_turns SET agent_code_resume=$2 WHERE id=$1 AND status='running'`, turnID, pgxutil.JSONB(raw))
	if err != nil {
		return fmt.Errorf("save run progress: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errors.New("save run progress: the turn has ended")
	}
	return nil
}

// keepUnfinished links what a run that ended without an answer had collected
// to its answer: the sources its text cites and the files it handed over.
func (h *AgentChatHandler) keepUnfinished(ctx context.Context, turn chatturn.Snapshot, userID string, p *turnProgress) {
	p.save(ctx, true)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subagentSaveTimeout)
	defer cancel()
	state := p.state()
	if len(state.Sources)+len(state.Outputs) == 0 {
		return
	}
	err := pgxutil.WithTx(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		kept, err := keptOutputs(ctx, tx, userID, state.Outputs)
		if err != nil {
			return err
		}
		var sources []byte
		if len(state.Sources) > 0 {
			if sources, err = json.Marshal(state.Sources); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE messages SET sources=COALESCE(sources,$2) WHERE id=$1 AND turn_status<>'finished'`, turn.AnswerMessageID, pgxutil.JSONB(sources))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return insertMessageAttachments(ctx, tx, turn.AnswerMessageID, "ai", codeOutputIDs(kept))
	})
	if err != nil {
		logctx.From(ctx).Warn("agentchat: keep unfinished answer's files", "error", err)
	}
}
