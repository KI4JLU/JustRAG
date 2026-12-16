package chatturn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/requestid"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/siteconfig"
)

// defaultMaxConcurrent is chat_turn_max_concurrent_per_user when unset.
const defaultMaxConcurrent = 5

const (
	admissionTimeout    = 5 * time.Second
	databaseTimeout     = 2 * time.Second
	redisTimeout        = 500 * time.Millisecond
	batchInterval       = 50 * time.Millisecond
	checkpointInterval  = time.Second
	sweepInterval       = 5 * time.Second
	forcedSettleTimeout = 5 * time.Second
	accessGrace         = 15 * time.Second
)

var (
	errStop     = errors.New("chat turn cancellation requested")
	errShutdown = errors.New("chat turn interrupted by shutdown")
	// errAccessUnchecked ends a turn whose access could not be checked for accessGrace.
	errAccessUnchecked = errors.New("chat turn access could not be checked")
)

type runnerStore interface {
	preflight(ctx context.Context, userID, chatID, requestID string, limit int) (Snapshot, error)
	admit(ctx context.Context, in Admission, maxConcurrent int, runtime time.Duration) (Snapshot, lease, error)
	startQueued(ctx context.Context, owner lease, userID string, limit int, runtime time.Duration) (startResult, error)
	checkpoint(ctx context.Context, owner lease, p progress) (bool, error)
	settle(ctx context.Context, owner lease, p progress, end ending) (Status, error)
	cancel(ctx context.Context, userID, chatID, turnID string) (cancelState, error)
	promote(ctx context.Context, owner lease, runtime time.Duration) (time.Time, error)
	finishPost(ctx context.Context, owner lease, p progress, write AnswerWriter) error
	sweep(ctx context.Context) ([]StateChange, error)
	notifyChanges(ctx context.Context, changes []StateChange)
}

type runnerRelay interface {
	append(ctx context.Context, turnID string, frames []frame) error
	refresh(ctx context.Context, turnID string) error
	listen(ctx context.Context, nudge func(string))
}

// Work generates frames using the turn's context. It may assume that the
// question and placeholder have committed and must return when ctx ends.
type Work func(ctx context.Context, turn Snapshot, sink *Sink) error

type localTurn struct {
	cancel context.CancelCauseFunc
	nudge  chan struct{}
	user   string
}

// Runner owns local work and its lease maintenance. Other replicas can read or
// cancel the same turn through PostgreSQL and Redis.
type Runner struct {
	base  context.Context
	store runnerStore
	relay runnerRelay
	cfg   siteconfig.Reader

	mu       sync.Mutex
	active   map[string]localTurn
	waiting  map[string]struct{}
	count    int
	forced   bool
	draining chan struct{}
	idle     chan struct{}
}

// NewRunner creates a server-owned runner. Call Maintain to run its sweeper
// and Redis subscription alongside the HTTP server.
func NewRunner(ctx context.Context, store runnerStore, relay runnerRelay, cfg siteconfig.Reader) *Runner {
	return &Runner{
		base: context.WithoutCancel(ctx), store: store, relay: relay, cfg: cfg,
		active: make(map[string]localTurn), waiting: make(map[string]struct{}), draining: make(chan struct{}), idle: make(chan struct{}),
	}
}

// HistoryChanged tells the owner's open history views that a chat changed
// outside a turn transition (an agent pause answered on the legacy path),
// so they re-read its committed state. Best-effort, like every state change.
func (r *Runner) HistoryChanged(ctx context.Context, userID, chatID string) {
	if r == nil || r.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), redisTimeout)
	defer cancel()
	r.store.notifyChanges(ctx, []StateChange{{UserID: userID, ChatID: chatID}})
}

// Enabled reports whether the global admission flag is set.
func (r *Runner) Enabled(ctx context.Context) (bool, error) {
	return r.gateEnabled(ctx, "chat_async_turns_enabled")
}

func (r *Runner) gateEnabled(ctx context.Context, key string) (bool, error) {
	if r.cfg == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	value, err := r.cfg.GetSiteConfigValue(ctx, key)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	return siteconfig.ParseBool(value, false), nil
}

// Preflight looks up a retry and optionally checks current capacity before
// paid routing. Start repeats both checks under the admission lock.
func (r *Runner) Preflight(ctx context.Context, userID, chatID, requestID string, checkSlots bool) (Snapshot, error) {
	select {
	case <-r.draining:
		return Snapshot{}, ErrDraining
	default:
	}
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	limit := 0 // 0 skips the capacity check; Start repeats it.
	if checkSlots {
		limit = r.maxConcurrent(ctx)
	}
	return r.store.preflight(ctx, userID, chatID, requestID, limit)
}

// maxConcurrent reads the per-user limit. An unreadable setting gives 0: no
// turn starts against a guessed limit, admission queues and a queued turn waits.
func (r *Runner) maxConcurrent(ctx context.Context) int {
	if r.cfg == nil {
		return defaultMaxConcurrent
	}
	value, err := r.cfg.GetSiteConfigValue(ctx, "chat_turn_max_concurrent_per_user")
	if err != nil {
		logctx.From(ctx).Warn("chatturn: read concurrency limit", "error", err)
		return 0
	}
	return siteconfig.ParseInt(value, defaultMaxConcurrent, 1, 10)
}

// Start atomically admits a turn and starts work only for a new admission.
// The returned bool reports whether a new turn was started.
func (r *Runner) Start(ctx context.Context, in Admission, work Work) (Snapshot, bool, error) {
	if err := validateAdmission(in, work); err != nil {
		return Snapshot{}, false, err
	}
	if !r.begin() {
		return Snapshot{}, false, ErrDraining
	}
	launched := false
	defer func() {
		if !launched {
			r.done("")
		}
	}()
	// Once admission starts, a disconnected client can still resume by
	// request ID. A bounded context avoids an ambiguous commit on disconnect.
	admitCtx, cancelAdmit := context.WithTimeout(context.WithoutCancel(ctx), admissionTimeout)
	defer cancelAdmit()
	gate := "chat_async_turns_enabled"
	if in.IndependentAgent {
		gate = "agent_chat_enabled"
	}
	enabled, err := r.gateEnabled(admitCtx, gate)
	if err != nil {
		return Snapshot{}, false, err
	}
	if !enabled {
		return Snapshot{}, false, ErrDisabled
	}
	maxConcurrent := r.maxConcurrent(admitCtx)
	runtime := r.runtime(admitCtx, in.Kind)
	turn, owner, err := r.store.admit(admitCtx, in, maxConcurrent, runtime)
	if err != nil || owner.id == "" {
		return turn, false, err
	}

	base := logctx.CopyFields(r.base, ctx)
	base = logctx.WithUser(base, in.UserID)
	base = requestid.NewContext(base, requestid.FromContext(ctx))
	base, span := otel.Tracer("justrag/chatturn").Start(base, "chatturn.run", trace.WithLinks(trace.LinkFromContext(ctx)))
	turnCtx, cancelTurn := context.WithCancelCause(base)
	local := localTurn{cancel: cancelTurn, nudge: make(chan struct{}, 1), user: in.UserID}
	r.mu.Lock()
	r.active[turn.ID] = local
	if turn.Queued {
		r.waiting[turn.ID] = struct{}{}
	}
	if r.forced {
		cancelTurn(errShutdown)
	}
	r.mu.Unlock()
	launched = true
	job := turn // the worker's own copy; wait updates it at the start
	safego.GoCtx(base, func() {
		defer r.done(job.ID)
		defer span.End()
		defer cancelTurn(nil)
		if job.Queued && !r.wait(base, turnCtx, local, owner, &job, in) {
			return
		}
		r.run(base, turnCtx, local, owner, job, in, work)
	})
	return turn, true, nil
}

func (r *Runner) runtime(ctx context.Context, kind Kind) time.Duration {
	if kind == Agent {
		return time.Duration(siteconfig.ReadInt(ctx, r.cfg, "chat_turn_max_runtime_agent_seconds", 3600, 60, 3600)) * time.Second
	}
	return time.Duration(siteconfig.ReadInt(ctx, r.cfg, "chat_turn_max_runtime_seconds", 300, 30, 1800)) * time.Second
}

func validateAdmission(in Admission, work Work) error {
	switch {
	case work == nil:
		return errors.New("chat turn work is required")
	case in.Kind != RAG && in.Kind != Agent:
		return fmt.Errorf("invalid chat turn kind %q", in.Kind)
	case !utf8.ValidString(in.ClientRequestID) || strings.ContainsRune(in.ClientRequestID, 0) ||
		strings.TrimSpace(in.ClientRequestID) == "" || utf8.RuneCountInString(in.ClientRequestID) > 128:
		return errors.New("invalid chat turn client request ID")
	case in.ChatID == "" && (in.CreateChat == nil || in.RegenerateQuestionID != ""):
		return errors.New("new chat requires a chat creator and a new question")
	case (in.RegenerateQuestionID == "") == (in.InsertQuestion == nil):
		return errors.New("chat turn requires exactly one question source")
	default:
		return nil
	}
}

func (r *Runner) begin() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.draining:
		return false
	default:
		r.count++
		return true
	}
}

func (r *Runner) done(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	finished, ok := r.active[id]
	delete(r.active, id)
	delete(r.waiting, id)
	r.count--
	if ok {
		// The freed slot may start a local queued turn of the same user right
		// away; turns owned by other replicas notice on their next poll.
		for waiting := range r.waiting {
			if turn := r.active[waiting]; turn.user == finished.user {
				select {
				case turn.nudge <- struct{}{}:
				default:
				}
			}
		}
	}
	select {
	case <-r.draining:
		if r.count == 0 {
			close(r.idle)
		}
	default:
	}
}

// BeginDrain stops admission and signals attached streams to reconnect.
func (r *Runner) BeginDrain() {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.draining:
		return
	default:
		close(r.draining)
		if r.count == 0 {
			close(r.idle)
		}
	}
}

// Shutdown drains until ctx ends, then cancels and settles remaining work.
// The second, bounded window is reserved for the final database writes.
func (r *Runner) Shutdown(ctx context.Context) error {
	r.BeginDrain()
	select {
	case <-r.idle:
		return nil
	case <-ctx.Done():
	}
	r.mu.Lock()
	r.forced = true
	for _, turn := range r.active {
		turn.cancel(errShutdown)
	}
	r.mu.Unlock()
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forcedSettleTimeout)
	defer cancel()
	select {
	case <-r.idle:
		return nil
	case <-settleCtx.Done():
		return fmt.Errorf("settle remaining chat turns: %w", settleCtx.Err())
	}
}

// Maintain listens for cancels and sweeps leases until the server drains.
func (r *Runner) Maintain(ctx context.Context) {
	listenerCtx, cancel := context.WithCancel(ctx)
	listenerDone := make(chan struct{})
	safego.GoCtx(listenerCtx, func() {
		defer close(listenerDone)
		r.relay.listen(listenerCtx, r.nudge)
	})
	defer func() {
		cancel()
		<-listenerDone
	}()
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-r.draining:
			return
		default:
		}
		r.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.draining:
			return
		case <-ticker.C:
		}
	}
}

func (r *Runner) sweep(ctx context.Context) {
	queryCtx, cancel := context.WithTimeout(ctx, databaseTimeout)
	changes, err := r.store.sweep(queryCtx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			logctx.From(ctx).Warn("chatturn: sweep expired leases", "error", err)
		}
		return
	}
	// Publications and relay refreshes share one post-commit budget.
	batchCtx, cancelBatch := context.WithTimeout(ctx, redisTimeout)
	defer cancelBatch()
	r.store.notifyChanges(batchCtx, changes)
	for _, change := range changes {
		if batchCtx.Err() != nil {
			break
		}
		// Every running refresh already gives an idle window of ten minutes.
		if err := r.relay.refresh(batchCtx, change.TurnID); err != nil {
			logctx.From(ctx).Warn("chatturn: expire swept relay", "turn_id", change.TurnID, "error", err)
			break
		}
	}
}

func (r *Runner) nudge(id string) {
	r.mu.Lock()
	turn, ok := r.active[id]
	r.mu.Unlock()
	if ok {
		select {
		case turn.nudge <- struct{}{}:
		default:
		}
	}
}

type output struct {
	cursor    int64
	content   strings.Builder
	projected *strings.Builder
	agent     *agui.ReplayState
}

func (o *output) take(sink *Sink, seal bool) []frame {
	pending := sink.take(seal)
	frames := make([]frame, 0, len(pending))
	for _, item := range pending {
		applyTextUpdate(&o.content, item.text)
		if item.projected != nil {
			if o.projected == nil {
				o.projected = new(strings.Builder)
			}
			applyTextUpdate(o.projected, *item.projected)
		}
		if o.agent != nil && item.agentEvent != nil {
			o.agent.Track(item.agentEvent)
		}
		o.cursor++
		item.seq = o.cursor
		frames = append(frames, item.frame)
	}
	return frames
}

func applyTextUpdate(buf *strings.Builder, update TextUpdate) {
	if update.Replace {
		buf.Reset()
	}
	buf.WriteString(update.Text)
}

func (o *output) snapshot() progress {
	p := progress{cursor: o.cursor, content: o.content.String(), agent: o.agent}
	if o.projected != nil {
		content := o.projected.String()
		p.projected = &content
	}
	return p
}

// A turn starts under its RAG budget and can switch deadlines once the
// classifier chooses the agent path. Downstream calls started after that
// decision see the new deadline, while the runner owns cancellation.
type workDeadline struct {
	context.Context
	at atomic.Pointer[time.Time]
}

func (ctx *workDeadline) Deadline() (time.Time, bool) { return *ctx.at.Load(), true }

// accessGuard rechecks the owner's access. A refusal ends the work at once;
// a failed check (Redis or PostgreSQL down) only after accessGrace.
type accessGuard struct {
	check   func(context.Context) error
	checked time.Time // last time access was known
	ok      bool      // the last check succeeded
}

// verify returns errStop on a refusal, errAccessUnchecked once the grace has
// passed, and nil otherwise.
func (g *accessGuard) verify(ctx context.Context, turnID string) error {
	if g == nil || ctx.Err() != nil {
		return nil
	}
	err := g.check(ctx)
	g.ok = err == nil
	switch {
	case g.ok:
		g.checked = time.Now()
		return nil
	case ctx.Err() != nil:
		return nil
	}
	logctx.From(ctx).Warn("chatturn: access check failed", "turn_id", turnID, "error", err)
	switch {
	case errors.Is(err, ErrAccessDenied):
		return errStop
	case time.Since(g.checked) >= accessGrace:
		return errAccessUnchecked
	default:
		return nil
	}
}

// endAccess cancels a turn after verify refused it. Only a refusal is
// recorded as a stop; an outage settles as interrupted.
func (r *Runner) endAccess(base context.Context, local localTurn, userID string, turn Snapshot, cause error) {
	local.cancel(cause)
	if errors.Is(cause, errStop) {
		r.recordAccessStop(base, userID, turn)
	}
}

func (r *Runner) run(base, turnCtx context.Context, local localTurn, owner lease, turn Snapshot, in Admission, work Work) {
	generation, cancel := context.WithCancelCause(turnCtx)
	ctx := &workDeadline{Context: generation}
	ctx.at.Store(&turn.DeadlineAt)
	deadline := time.NewTimer(time.Until(turn.DeadlineAt))
	defer deadline.Stop()
	out := &output{}
	if turn.AGUI != nil {
		state := *turn.AGUI
		out.agent = &state
	}
	leaseUntil := turn.runFrom().Add(leaseDuration)
	if !turn.leaseUntil.IsZero() {
		leaseUntil = turn.leaseUntil // a retried start renewed the lease
	}
	var guard *accessGuard
	if in.CheckAccess != nil {
		guard = &accessGuard{check: func(ctx context.Context) error { return in.CheckAccess(ctx, turn) }, checked: time.Now()}
	}
	// A queued turn may have waited long enough for its owner to lose access,
	// so its work waits for a check that succeeds.
	if guard != nil && (turn.AGUI != nil || !turn.dequeuedAt.IsZero()) {
		if !r.awaitAccess(base, ctx, local, owner, turn, in.UserID, guard, out, &leaseUntil) {
			cancel(nil)
			return
		}
	}
	sink := newSink(ctx)
	result := make(chan error, 1)
	executorDone := make(chan struct{})
	safego.GoCtx(ctx, func() {
		defer close(executorDone)
		result <- invokeWork(ctx, work, turn, sink)
	})
	defer func() {
		cancel(nil)
		sink.take(true)
		// Settlement can precede provider cleanup. Keep the runner active
		// until the executor returns so Shutdown can report a timeout.
		<-executorDone
	}()
	flush := time.NewTicker(batchInterval)
	defer flush.Stop()
	checkpoint := time.NewTicker(checkpointInterval)
	defer checkpoint.Stop()
	var permission <-chan time.Time
	if guard != nil {
		poll := time.NewTicker(streamPermissionPoll)
		defer poll.Stop()
		permission = poll.C
	}

	var end ending
	for end.status == "" {
		select {
		case err := <-result:
			end = classifyEnding(ctx, err)
		case <-ctx.Done():
			end = classifyEnding(ctx, context.Cause(ctx))
		case <-deadline.C:
			cancel(context.DeadlineExceeded)
			end = classifyEnding(ctx, context.Cause(ctx))
		case reply := <-sink.promote:
			at, err := r.promote(ctx, owner)
			if err == nil {
				ctx.at.Store(&at)
				deadline.Reset(time.Until(at))
				if !time.Now().Before(at) {
					cancel(context.DeadlineExceeded)
					err = ctx.Err()
				}
			}
			reply <- err
		case req := <-sink.commit:
			if out.agent != nil {
				r.completeAgent(base, ctx, owner, turn, in.UserID, guard, out, sink, leaseUntil, req, local)
			} else {
				r.commit(base, turnCtx, ctx, owner, out, sink, leaseUntil, req, result, permission, guard)
			}
			return
		case <-flush.C:
			r.flush(base, owner.id, out.take(sink, false), leaseUntil)
		case <-sink.wake:
			r.flush(base, owner.id, out.take(sink, false), leaseUntil)
		case <-checkpoint.C:
			if !r.renew(base, local, owner, out, &leaseUntil) {
				return
			}
		case <-permission:
			if cause := guard.verify(ctx, turn.ID); cause != nil {
				r.endAccess(base, local, in.UserID, turn, cause)
				end = classifyEnding(ctx, context.Cause(ctx))
			}
		case <-local.nudge:
			if !r.renew(base, local, owner, out, &leaseUntil) {
				return
			}
		}
	}

	cancel(nil)
	r.flush(base, owner.id, out.take(sink, true), leaseUntil)
	if _, err := r.finish(base, owner, out.snapshot(), end); err != nil {
		logSettlementError(base, owner.id, err)
	}
}

// awaitAccess holds back work until a check succeeds, renewing the lease
// meanwhile. accessGrace is shorter than any runtime limit, so it needs no
// deadline of its own. It settles the turn and reports false when the work must not run.
func (r *Runner) awaitAccess(base, ctx context.Context, local localTurn, owner lease, turn Snapshot,
	userID string, guard *accessGuard, out *output, leaseUntil *time.Time) bool {
	retry := time.NewTicker(checkpointInterval)
	defer retry.Stop()
	for ctx.Err() == nil {
		if cause := guard.verify(ctx, turn.ID); cause != nil {
			r.endAccess(base, local, userID, turn, cause)
			break
		}
		if guard.ok {
			return true
		}
		select {
		case <-ctx.Done():
		case <-local.nudge:
		case <-retry.C:
		}
		if ctx.Err() == nil && !r.renew(base, local, owner, out, leaseUntil) {
			return false
		}
	}
	_, err := r.finish(base, owner, out.snapshot(), classifyEnding(ctx, context.Cause(ctx)))
	logSettlementError(base, owner.id, err)
	return false
}

// wait holds a queued turn until its owner can start it, renewing the lease
// on every poll. It reports false when the turn settled or lost its lease.
func (r *Runner) wait(base, turnCtx context.Context, local localTurn, owner lease, turn *Snapshot, in Admission) bool {
	poll := time.NewTicker(checkpointInterval)
	defer poll.Stop()
	defer func() {
		r.mu.Lock()
		delete(r.waiting, owner.id)
		r.mu.Unlock()
	}()
	leaseUntil := turn.StartedAt.Add(leaseDuration)
	for {
		attempt := time.Now()
		res, err := r.startQueued(base, owner, in)
		switch {
		case errors.Is(err, errLeaseLost):
			return false
		case err != nil:
			logctx.From(base).Warn("chatturn: start queued turn", "turn_id", owner.id, "error", err)
			if !attempt.Before(leaseUntil) {
				return false
			}
		case res.cancelled:
			local.cancel(errStop)
		case res.started:
			turn.Queued, turn.dequeuedAt, turn.DeadlineAt, turn.leaseUntil = false, res.startedAt, res.deadline, res.leaseUntil
			r.refresh(base, owner.id)
			return true
		default:
			leaseUntil = attempt.Add(leaseDuration)
			r.refresh(base, owner.id)
		}
		select {
		case <-turnCtx.Done():
			_, err := r.finish(base, owner, progress{agent: turn.AGUI}, classifyEnding(turnCtx, context.Cause(turnCtx)))
			logSettlementError(base, owner.id, err)
			return false
		case <-poll.C:
		case <-local.nudge:
		}
	}
}

func (r *Runner) startQueued(base context.Context, owner lease, in Admission) (startResult, error) {
	// The settings get their own budget, so a slow config read cannot spend
	// the lease renewal's. An unreadable limit (0) only renews the lease.
	cfgCtx, cancelCfg := context.WithTimeout(base, databaseTimeout)
	limit, runtime := r.maxConcurrent(cfgCtx), r.runtime(cfgCtx, in.Kind)
	cancelCfg()
	ctx, cancel := context.WithTimeout(base, databaseTimeout)
	defer cancel()
	return r.store.startQueued(ctx, owner, in.UserID, limit, runtime)
}

func (r *Runner) recordAccessStop(ctx context.Context, userID string, turn Snapshot) {
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	if _, err := r.store.cancel(ctx, userID, turn.ChatID, turn.ID); err != nil {
		logctx.From(ctx).Warn("chatturn: record access cancellation", "turn_id", turn.ID, "error", err)
	}
}

// maxTopicRuntime caps a topic chat's multi-step turn. It shares the agent
// turn's setting, but has none of its checks for a stuck run.
const maxTopicRuntime = 20 * time.Minute

func (r *Runner) promote(ctx context.Context, owner lease) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	return r.store.promote(ctx, owner, min(r.runtime(ctx, Agent), maxTopicRuntime))
}

func (r *Runner) completeAgent(base, workCtx context.Context, owner lease, turn Snapshot, userID string,
	guard *accessGuard, out *output, sink *Sink, leaseUntil time.Time, req commitRequest, local localTurn) {
	r.flush(base, owner.id, out.take(sink, true), leaseUntil)
	if cause := guard.verify(workCtx, turn.ID); cause != nil {
		r.endAccess(base, local, userID, turn, cause)
	}
	end := classifyEnding(workCtx, workCtx.Err())
	if end.status == Finished {
		out.agent.Interrupts = req.interrupts
		out.agent.Files = req.files
		end.answer = req.answer
	}
	status, err := r.finish(base, owner, out.snapshot(), end)
	if err != nil {
		logSettlementError(base, owner.id, err)
		if !errors.Is(err, errLeaseLost) {
			_, settleErr := r.finish(base, owner, out.snapshot(), ending{status: Failed, reason: Error})
			logSettlementError(base, owner.id, settleErr)
		}
	} else if status != Finished {
		err = fmt.Errorf("agent turn settled as %s", status)
	}
	req.reply <- commitResult{err: err}
}

func (r *Runner) commit(base, turnCtx, workCtx context.Context, owner lease, out *output, sink *Sink, leaseUntil time.Time, req commitRequest, result <-chan error, permission <-chan time.Time, guard *accessGuard) {
	r.flush(base, owner.id, out.take(sink, false), leaseUntil)
	if err := workCtx.Err(); err != nil {
		_, settleErr := r.finish(base, owner, out.snapshot(), classifyEnding(workCtx, err))
		logSettlementError(base, owner.id, settleErr)
		req.reply <- commitResult{err: err}
		return
	}

	// Status and the answer commit before any post-response frame is emitted.
	// Keep a small window for publishing and persisting the last post batch.
	postUntil := time.Now().Add(req.postBudget + 2*databaseTimeout + 2*redisTimeout)
	status, err := r.finish(base, owner, out.snapshot(), ending{
		status: Finished, answer: req.answer, postUntil: &postUntil,
	})
	if err != nil {
		logSettlementError(base, owner.id, err)
		_, settleErr := r.finish(base, owner, out.snapshot(), ending{status: Failed, reason: Error})
		logSettlementError(base, owner.id, settleErr)
		req.reply <- commitResult{err: err}
		return
	}
	if status != Finished {
		req.reply <- commitResult{err: fmt.Errorf("chat turn settled as %s", status)}
		return
	}

	out.content.Reset()
	out.content.WriteString(req.content)
	r.runPost(base, turnCtx, owner, out, sink, postUntil, req, result, permission, guard)
}

func (r *Runner) runPost(base, turnCtx context.Context, owner lease, out *output, sink *Sink, until time.Time, req commitRequest, result <-chan error, permission <-chan time.Time, guard *accessGuard) {
	ctx, cancel := context.WithTimeout(turnCtx, req.postBudget)
	defer cancel()
	checkPostAccess := func() {
		if guard.verify(ctx, owner.id) != nil {
			cancel()
		}
	}
	checkPostAccess()
	sink.beginPost(ctx)
	req.reply <- commitResult{ctx: ctx}

	original := out.snapshot()
	var completed bool
	flush := time.NewTicker(batchInterval)
	defer flush.Stop()
	for ctx.Err() == nil {
		select {
		case err := <-result:
			if err == nil {
				checkPostAccess()
			}
			completed = err == nil && ctx.Err() == nil
			if err != nil {
				logctx.From(base).Warn("chatturn: post-response work failed", "turn_id", owner.id, "error", err)
			}
		case <-ctx.Done():
		case <-permission:
			checkPostAccess()
			if ctx.Err() == nil {
				continue
			}
		case <-flush.C:
			r.flush(ctx, owner.id, out.take(sink, false), until)
			continue
		case <-sink.wake:
			r.flush(ctx, owner.id, out.take(sink, false), until)
			continue
		}
		break
	}

	frames := out.take(sink, true)
	final := original
	var write AnswerWriter
	if completed {
		// Put the replay suffix in Redis before publishing its durable
		// cursor. A failed commit leaves the prior snapshot authoritative.
		r.flush(base, owner.id, frames, until)
		final = out.snapshot()
		write = sink.postAnswerWriter()
	}
	if err := r.finishPost(base, owner, final, write); err != nil {
		logSettlementError(base, owner.id, err)
		if errors.Is(err, errLeaseLost) {
			return
		}
		// Close at the last durable cursor. Readers that received the
		// rolled-back suffix will reload it as a gap on their state poll.
		if closeErr := r.finishPost(base, owner, original, nil); closeErr != nil {
			logSettlementError(base, owner.id, closeErr)
			return
		}
	}
	r.refresh(base, owner.id)
}

func (r *Runner) finishPost(base context.Context, owner lease, p progress, write AnswerWriter) error {
	ctx, cancel := context.WithTimeout(base, databaseTimeout)
	defer cancel()
	return r.store.finishPost(ctx, owner, p, write)
}

func invokeWork(ctx context.Context, work Work, turn Snapshot, sink *Sink) (err error) {
	defer safego.RecoverError(&err)
	if err := ctx.Err(); err != nil {
		return err
	}
	return work(ctx, turn, sink)
}

func classifyEnding(ctx context.Context, err error) ending {
	deadline, hasDeadline := ctx.Deadline()
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errStop), errors.Is(err, ErrAccessDenied):
		return ending{status: Stopped}
	case errors.Is(cause, errShutdown), errors.Is(cause, errAccessUnchecked):
		return ending{status: Failed, reason: Interrupted}
	case errors.Is(cause, context.DeadlineExceeded) || hasDeadline && !time.Now().Before(deadline) || errors.Is(err, ErrTimeout):
		return ending{status: Failed, reason: Timeout}
	case err != nil:
		logctx.From(ctx).Warn("chatturn: generation failed", "error", err)
		return ending{status: Failed, reason: Error}
	default:
		return ending{status: Finished}
	}
}

func (r *Runner) flush(base context.Context, id string, frames []frame, leaseUntil time.Time) {
	if len(frames) == 0 || !time.Now().Before(leaseUntil) {
		return
	}
	ctx, cancel := context.WithTimeout(base, min(redisTimeout, time.Until(leaseUntil)))
	defer cancel()
	if err := r.relay.append(ctx, id, frames); err != nil {
		// Sequence numbers still advance; readers detect missing frames and
		// reload the durable text instead of replaying an incomplete suffix.
		logctx.From(ctx).Warn("chatturn: publish frames", "turn_id", id, "error", err)
	}
}

func (r *Runner) renew(base context.Context, local localTurn, owner lease, out *output, leaseUntil *time.Time) bool {
	start := time.Now()
	ctx, cancel := context.WithTimeout(base, databaseTimeout)
	defer cancel()
	cancelled, err := r.store.checkpoint(ctx, owner, out.snapshot())
	if errors.Is(err, errLeaseLost) {
		return false
	}
	if err != nil {
		logctx.From(ctx).Warn("chatturn: checkpoint turn", "turn_id", owner.id, "error", err)
		return time.Now().Before(*leaseUntil)
	}
	*leaseUntil = start.Add(leaseDuration)
	if cancelled {
		local.cancel(errStop)
	}
	r.refresh(base, owner.id)
	return true
}

func (r *Runner) finish(base context.Context, owner lease, p progress, end ending) (Status, error) {
	ctx, cancel := context.WithTimeout(base, databaseTimeout)
	defer cancel()
	status, err := r.store.settle(ctx, owner, p, end)
	if err == nil {
		r.refresh(base, owner.id)
	}
	return status, err
}

func logSettlementError(ctx context.Context, id string, err error) {
	if err != nil && !errors.Is(err, errLeaseLost) {
		logctx.From(ctx).Error("chatturn: settle turn", "turn_id", id, "error", err)
	}
}

func (r *Runner) refresh(base context.Context, id string) {
	ctx, cancel := context.WithTimeout(base, redisTimeout)
	defer cancel()
	if err := r.relay.refresh(ctx, id); err != nil {
		logctx.From(ctx).Warn("chatturn: refresh relay", "turn_id", id, "error", err)
	}
}
