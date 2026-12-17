package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/jackc/pgx/v5"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// A sub-agent saves its messages and each finished call while it works, so
// that a retry of the answer can let it go on where the failed run broke off.
// The main agent only ever sees its report.

const (
	// subagentWorkKind is one saved row: the sub-agent's task, one of its
	// messages or the result of one of its calls. The rows of an answer go
	// when it is written.
	subagentWorkKind = chatturn.SubagentWorkKind
	// subagentInterruptedText tells the main agent how to go on with it.
	subagentInterruptedText = "This sub-agent was interrupted before it finished. Its finished steps are saved. To let it go on from there, call %s"
	subagentResumeText      = "[Your work broke off before it was finished. Everything above is already done: use those results and do not repeat finished tool calls. " +
		"A call whose result says that it was interrupted did not finish; before you repeat one that changes something, check whether it took effect. Continue and finish the task.]"
	// subagentMoreText goes before new instructions for work that was complete.
	subagentMoreText = "[Your report above is complete. There are more instructions for it. Use the results above and answer with the whole updated report.]"
	noSavedWorkText  = "There is no saved work for this resume value. Call Agent again without resume and with the complete task in prompt."
)

var errNoSavedWork = errors.New("agentchat: no saved sub-agent work")

// subagentWork is the saved work of one sub-agent call. A nil one saves
// nothing.
type subagentWork struct {
	progress *turnProgress
	callID   string
	actor    string
	// revision is the plugin commit it runs on, "" for a general sub-agent:
	// another revision has other instructions and tools.
	revision string
	// web and sources are the sub-agent's own, set when it is built: the
	// addresses it may read and the topic sources it found are part of its work.
	web     *agentWebTurn
	sources *subagentSources

	// What an interrupted run left: its messages, with a result for every call.
	contents []*genai.Content
	pages    []resultPages
	// tasks are the prompts it was given; urls the addresses it had found.
	tasks, urls []string
	// done: the last message is its complete report.
	done bool

	mu sync.Mutex
	// open are the calls of the last saved message without a saved result, true
	// while one is being saved.
	open map[string]bool
}

type subagentWorkKey struct{}

func subagentWorkFrom(ctx context.Context) *subagentWork {
	w, _ := ctx.Value(subagentWorkKey{}).(*subagentWork)
	return w
}

// subagentWorkRow is the details of a saved row.
type subagentWorkRow struct {
	CallID   string `json:"call_id"`
	Revision string `json:"revision,omitempty"`
	// Task is the prompt, on a sub-agent's first row only; Added is one it got
	// when it went on.
	Task    string         `json:"task,omitempty"`
	Added   string         `json:"added,omitempty"`
	Content *genai.Content `json:"content,omitempty"`
	// ResultOf names the call Result belongs to. Refs and URLs are all that
	// the sub-agent had found by then.
	ResultOf string           `json:"result_of,omitempty"`
	Result   map[string]any   `json:"result,omitempty"`
	Refs     []map[string]any `json:"refs,omitempty"`
	URLs     []string         `json:"urls,omitempty"`
	Pages    []savedPage      `json:"pages,omitempty"`
	Done     bool             `json:"done,omitempty"`
}

// newSubagentWork returns the work of a call that starts. It takes over what
// an interrupted sub-agent of the same kind left: the one named by resume, or
// without it one that had the same task.
func newSubagentWork(ctx context.Context, progress *turnProgress, callID, actor, revision, task, resume string) (*subagentWork, error) {
	if progress == nil || !progress.resumable {
		if resume != "" {
			return nil, errNoSavedWork
		}
		if progress == nil {
			return nil, nil
		}
		return &subagentWork{progress: progress, callID: callID, actor: actor, revision: revision}, nil
	}
	w := &subagentWork{progress: progress, callID: callID, actor: actor, revision: revision}
	err := pgxutil.WithTx(ctx, progress.store.pool, func(tx pgx.Tx) error {
		// One claim at a time: two calls with the same task take one each.
		// A turn that was given up takes nothing from the one that goes on.
		lock, err := tx.Exec(ctx, `SELECT 1 FROM chat_turns WHERE id=$1 AND status='running' FOR UPDATE`, progress.turnID)
		if err != nil || lock.RowsAffected() == 0 {
			return err
		}
		// Only the claimed rows: others can have the new call's id already.
		rows, err := tx.Query(ctx, `WITH claimed AS (UPDATE harness_plugin_events SET details=jsonb_set(details-'interrupted','{call_id}',to_jsonb($2::text))||jsonb_build_object('taken_from',details->'call_id')
			WHERE kind=$3 AND actor=$4 AND COALESCE(details->>'revision','')=$7 AND details ? 'interrupted' AND chat_id=(SELECT chat_id FROM chat_turns WHERE id=$1)
			  AND details->>'call_id'=COALESCE(NULLIF($5,''),(SELECT e.details->>'call_id' FROM harness_plugin_events e
				WHERE e.chat_id=(SELECT chat_id FROM chat_turns WHERE id=$1) AND e.kind=$3 AND e.actor=$4 AND COALESCE(e.details->>'revision','')=$7 AND e.details ? 'interrupted' AND e.details->>'task'=$6
				ORDER BY e.ts DESC LIMIT 1))
			RETURNING ts, id, details) SELECT details FROM claimed ORDER BY ts, id`, progress.turnID, callID, subagentWorkKind, actor, resume, pgxutil.Text(task), revision)
		if err != nil {
			return err
		}
		saved, err := pgx.CollectRows(rows, pgx.RowTo[subagentWorkRow])
		if err != nil {
			return err
		}
		w.restore(saved)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read saved sub-agent work: %w", err)
	}
	if resume != "" && len(w.contents) == 0 {
		return nil, errNoSavedWork
	}
	return w, nil
}

// release gives back the work a sub-agent took over but did not go on with, so
// that the next call can resume it by the id the model knows.
func (w *subagentWork) release(ctx context.Context) {
	if !w.resumed() {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subagentSaveTimeout)
	defer cancel()
	if _, err := w.progress.store.pool.Exec(saveCtx, `UPDATE harness_plugin_events
		SET details=jsonb_set(details-'taken_from','{call_id}',details->'taken_from')||'{"interrupted":true}'
		WHERE chat_id=(SELECT chat_id FROM chat_turns WHERE id=$1 AND status='running') AND kind=$2 AND actor=$3 AND details->>'call_id'=$4 AND details ? 'taken_from'`,
		w.progress.turnID, subagentWorkKind, w.actor, w.callID); err != nil {
		logctx.From(ctx).Warn("agentchat: give back sub-agent work", "error", err)
	}
}

// restore rebuilds the conversation from its rows. A call without a saved
// result gets one that says so: a model refuses a history with an open call.
func (w *subagentWork) restore(rows []subagentWorkRow) {
	var calls []*genai.FunctionCall
	results := map[string]map[string]any{}
	closeCalls := func() {
		if len(calls) == 0 {
			return
		}
		out := &genai.Content{Role: genai.RoleUser}
		for _, c := range calls {
			result, ok := results[c.ID]
			if !ok {
				result = map[string]any{"error": interruptedCallText}
			}
			out.Parts = append(out.Parts, &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: c.ID, Name: c.Name, Response: result}})
		}
		w.contents = append(w.contents, out)
		calls, results = nil, map[string]map[string]any{}
	}
	w.sources = &subagentSources{}
	for _, row := range rows {
		if row.Done && row.Content != nil {
			closeCalls() // the message before it can be missing
			if n := len(w.contents); n > 0 && w.contents[n-1].Role == genai.RoleModel {
				w.contents = w.contents[:n-1] // the same message, saved before it was known to be the last
			}
			w.contents, w.done = append(w.contents, row.Content), true
			continue
		}
		w.done = false
		if prompt := row.Task + row.Added; prompt != "" {
			w.tasks = append(w.tasks, prompt)
		}
		if row.ResultOf != "" {
			results[row.ResultOf] = row.Result
			w.pages = append(w.pages, resultPages{row.Result, row.Pages})
			w.sources.add(row.Refs)
			w.urls = append(w.urls, row.URLs...)
			continue
		}
		if row.Content == nil {
			continue
		}
		closeCalls()
		w.contents = append(w.contents, row.Content)
		for _, p := range row.Content.Parts {
			if p != nil && p.FunctionCall != nil {
				calls = append(calls, p.FunctionCall)
			}
		}
	}
	closeCalls()
}

// resumed reports whether the sub-agent goes on with saved work.
func (w *subagentWork) resumed() bool { return w != nil && len(w.contents) > 0 }

// report is the final text of saved work that was complete: only its result
// had not reached the main agent.
func (w *subagentWork) report() string {
	if !w.resumed() || !w.done {
		return ""
	}
	text, _ := messageResult(w.contents[len(w.contents)-1])
	return text
}

// task saves the message the sub-agent starts or goes on with.
func (w *subagentWork) task(ctx context.Context, prompt string, c *genai.Content) {
	if w == nil {
		return
	}
	row := subagentWorkRow{Content: c}
	if w.resumed() {
		row.Added = pgxutil.Text(prompt)
	} else {
		row.Task = pgxutil.Text(prompt)
	}
	w.save(ctx, row)
}

// finished saves the complete report.
func (w *subagentWork) finished(ctx context.Context, report string) {
	if w != nil {
		w.save(ctx, subagentWorkRow{Done: true, Content: genai.NewContentFromText(report, genai.RoleModel)})
	}
}

// message saves one complete model message, without its thinking, before its
// calls run.
func (w *subagentWork) message(ctx context.Context, c *genai.Content) {
	if w == nil {
		return
	}
	kept := &genai.Content{Role: genai.RoleModel, Parts: slices.DeleteFunc(slices.Clone(c.Parts), func(p *genai.Part) bool {
		return p == nil || p.Thought || p.FunctionCall == nil && p.Text == ""
	})}
	open := map[string]bool{}
	for _, p := range kept.Parts {
		if p.FunctionCall != nil {
			open[p.FunctionCall.ID] = false
		}
	}
	w.mu.Lock()
	w.open = open
	w.mu.Unlock()
	if len(kept.Parts) > 0 {
		w.save(ctx, subagentWorkRow{Content: kept})
	}
}

// result saves a finished call's result once; one that could not be saved is
// saved when it is reported again. A call that failed because the run was
// stopped did not finish.
func (w *subagentWork) result(ctx context.Context, callID string, result map[string]any, pages ...savedPage) {
	if w == nil || result == nil || ctx.Err() != nil && result["error"] != nil {
		return
	}
	w.mu.Lock()
	open := w.open
	saving, ok := open[callID]
	if ok && !saving {
		open[callID] = true
	}
	w.mu.Unlock()
	if !ok || saving {
		return
	}
	saved := false
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if saved {
			delete(open, callID)
		} else {
			open[callID] = false
		}
	}()
	row := subagentWorkRow{ResultOf: callID, Result: result, Pages: pages}
	if w.sources != nil {
		row.Refs = w.sources.all()
	}
	if w.web != nil {
		row.URLs = w.web.knownURLs()
	}
	// First the numbers the result cites; without them it is worth nothing. The
	// refs were read before: a parallel call can add one the save misses.
	if !w.progress.save(ctx, true) {
		return
	}
	saved = w.save(ctx, row)
}

// save writes one row while the turn runs: once it was given up, what is left
// of it must not add to the run that takes over. A failure costs a later
// retry this step, not the sub-agent; save reports whether there was none.
func (w *subagentWork) save(ctx context.Context, row subagentWorkRow) bool {
	row.CallID, row.Revision = w.callID, w.revision
	raw, err := json.Marshal(row)
	if err == nil {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), subagentSaveTimeout)
		defer cancel()
		_, err = w.progress.store.pool.Exec(saveCtx, `INSERT INTO harness_plugin_events(chat_id,actor,kind,details)
			SELECT chat_id,$2,$3,$4 FROM chat_turns WHERE id=$1 AND status='running' FOR SHARE`, w.progress.turnID, w.actor, subagentWorkKind, pgxutil.JSONB(raw))
	}
	if err != nil {
		logctx.From(ctx).Warn("agentchat: save sub-agent work", "error", err)
	}
	return err == nil
}

// reserveSavedCallIDs keeps m from giving a new call the id of a sub-agent
// whose saved work waits: the id names that work.
func reserveSavedCallIDs(ctx context.Context, p *turnProgress, m *adkbridge.Model) error {
	if p == nil || !p.resumable {
		return nil
	}
	rows, err := p.store.pool.Query(ctx, `SELECT DISTINCT details->>'call_id' FROM harness_plugin_events
		WHERE chat_id=(SELECT chat_id FROM chat_turns WHERE id=$1) AND kind=$2`, p.turnID, subagentWorkKind)
	if err != nil {
		return fmt.Errorf("read saved sub-agent calls: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("read saved sub-agent calls: %w", err)
	}
	m.ReserveCallIDs(ids...)
	return nil
}

// resumableSubagents are the calls whose sub-agent had finished a step.
func resumableSubagents(ctx context.Context, tx pgx.Tx, chatID string) (map[string]bool, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT details->>'call_id' FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2
		AND (details ? 'result_of' OR details #>> '{content,role}'='model')`, chatID, subagentWorkKind)
	if err != nil {
		return nil, fmt.Errorf("read saved sub-agents: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read saved sub-agents: %w", err)
	}
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// keepSubagentWork leaves the saved work of the interrupted calls for the new
// run to resume. What an earlier retry left and nobody resumed stays too.
func keepSubagentWork(ctx context.Context, tx pgx.Tx, chatID string, interrupted map[string]bool) error {
	ids := slices.Collect(maps.Keys(interrupted))
	if ids == nil {
		ids = []string{}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2 AND NOT details ? 'interrupted' AND details->>'call_id'<>ALL($3::text[])`,
		chatID, subagentWorkKind, ids); err != nil {
		return fmt.Errorf("drop finished sub-agents' work: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE harness_plugin_events SET details=details||'{"interrupted":true}' WHERE chat_id=$1 AND kind=$2 AND details->>'call_id'=ANY($3::text[])`,
		chatID, subagentWorkKind, ids); err != nil {
		return fmt.Errorf("keep interrupted sub-agents' work: %w", err)
	}
	return nil
}

// resumeHint is the result of an interrupted call whose sub-agent can go on.
func resumeHint(tool, callID string) map[string]any {
	how := "it again with the same request."
	if tool == agentToolName {
		how = fmt.Sprintf("Agent again with the same subagent_type and resume %q.", callID)
	}
	return map[string]any{"error": fmt.Sprintf(subagentInterruptedText, how)}
}
