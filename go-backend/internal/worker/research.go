package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/fetcher"
	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/vector"
)

// ResearchSiteConfig is the site_config reader the research job needs: the
// web-search client reads its Google credentials there at run time.
type ResearchSiteConfig interface {
	GetSiteConfigValue(ctx context.Context, key string) (*string, error)
}

// ResearchRuns is the run store the research job needs (*research.RunStore).
type ResearchRuns interface {
	Get(ctx context.Context, id string) (*research.Run, error)
	Start(ctx context.Context, id string) (bool, error)
	MarkStoring(ctx context.Context, id string) (bool, error)
	SetProgress(ctx context.Context, id string, event []byte) error
	Complete(ctx context.Context, id, userFileID string, urls []string) error
	End(ctx context.Context, id, status, msg string) (bool, error)
}

// ResearchReportWriter stores a finished report as a library source
// (*files.ResearchSourceWriter).
type ResearchReportWriter interface {
	WriteReport(ctx context.Context, r files.ResearchReport) (files.SavedReport, error)
}

// ResearchAccess tells whether the runner may still add sources to the
// topic the run was started from (it was checked when the run started; a
// run takes minutes).
type ResearchAccess interface {
	CanAddSources(ctx context.Context, kbID, userID string) (bool, error)
}

// ResearchNotifier tells the runner how a run ended. A completed run whose
// topic copy is being indexed is reported once that is done
// (notifications.Producers.FileFinished); ResearchCompleted covers a report
// no ingest follows (library only, or a copy the topic holds already).
type ResearchNotifier interface {
	ResearchFailed(ctx context.Context, userID, kbID, goal string)
	ResearchCompleted(ctx context.Context, userID, kbID, goal string)
}

// ResearchAgent runs one research run (*research.Agent).
type ResearchAgent interface {
	Run(ctx context.Context) <-chan research.ProgressEvent
}

// ResearchDeps wires the research-run job.
type ResearchDeps struct {
	Resolver *ai.ConfigResolver
	Search   vector.Searcher
	Redis    *redis.Client
	Config   ResearchSiteConfig
	Fetcher  *fetcher.Fetcher
	Runs     ResearchRuns
	Writer   ResearchReportWriter
	Access   ResearchAccess
	Notifier ResearchNotifier // nil = no notification
	// NewAgent builds the agent of a run; nil = research.NewAgent (tests
	// replace it).
	NewAgent func(run *research.Run, web *research.WebClient) ResearchAgent
}

// NewResearchExecutionHandler returns the handler of a research-execution
// task: it runs the research agent for one run, publishes its progress on
// the run's channel (the Sources panel subscribes), keeps the latest event
// on the run row, and stores the finished report as a library source of
// the topic the run was started from (Atlas#314). The run does not depend
// on a browser: only the cancel button (the abort key) stops it.
func NewResearchExecutionHandler(d ResearchDeps) asynq.HandlerFunc {
	// Build the web-search client once per handler. nil-tolerant: if the
	// fetcher isn't configured (e.g. local dev without Chromium) the agent
	// falls back to KB search for web mode.
	var webClient *research.WebClient
	if d.Fetcher != nil && d.Config != nil {
		webClient = research.NewWebClient(d.Config, d.Fetcher)
	}
	newAgent := d.NewAgent
	if newAgent == nil {
		newAgent = func(run *research.Run, web *research.WebClient) ResearchAgent {
			return research.NewAgent(run.KBID, run.Goal, research.Options{
				MaxSteps: run.MaxSteps,
				Language: run.Language,
				Mode:     run.Mode,
				AbortKey: research.AbortKeyOf(run.ID),
			}, d.Resolver, d.Search, d.Redis, web)
		}
	}
	return func(ctx context.Context, task *asynq.Task) error {
		var p jobs.ResearchExecutionPayload
		if err := json.Unmarshal(task.Payload(), &p); err != nil {
			return fmt.Errorf("research payload: %w: %w", err, asynq.SkipRetry)
		}
		if p.RunID == "" {
			// Queued by a server from before Atlas#314 (researchId and
			// sessionId, no run row): nothing here can run or store it.
			return fmt.Errorf("research: task without runId (queued before the upgrade): %w", asynq.SkipRetry)
		}
		run, err := d.Runs.Get(ctx, p.RunID)
		if err != nil {
			return fmt.Errorf("research: load run: %w", err)
		}
		switch {
		case run == nil:
			slog.Info("research worker: nothing to run", "runId", p.RunID)
			return nil
		case run.Status == research.RunFailed && run.FinishedAt == nil:
			// Get reports a run still "running" long past any job's time as
			// failed; the row says so from now on too.
			d.end(ctx, run, research.RunFailed, "expired before it ran")
			return nil
		case run.Status != research.RunRunning:
			// Ended already (a retry after the end).
			return nil
		case run.KBID == "":
			d.failRun(ctx, ctx, run, "topic deleted")
			return nil
		case research.Storing(run):
			// An earlier attempt stopped while storing its report: it may be
			// stored already, and a second report would be a duplicate.
			d.failRun(ctx, ctx, run, "interrupted while storing the report")
			return nil
		}
		return d.execute(ctx, run, newAgent(run, webClient))
	}
}

// bookkeepingTimeout bounds each write the run does: a progress event (on
// the run's context), and ending it and the final publish (which outlive it).
const bookkeepingTimeout = 10 * time.Second

// storeTimeout bounds storing a finished report (library blob, rows, queue).
const storeTimeout = 2 * time.Minute

// detached returns a context that outlives ctx's cancellation (a cancelled
// run still records how it ended) but is bounded by d.
func detached(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), d)
}

// execute runs the agent for run and ends the run. It returns an error only
// when the worker shut down under the run: the job is then retried and the
// run, still running, starts again.
func (d ResearchDeps) execute(jobCtx context.Context, run *research.Run, agent ResearchAgent) (err error) {
	log := slog.With("runId", run.ID, "kbId", run.KBID)
	// The run's age counts from this attempt on (research.activeRunSQL).
	if started, err := d.Runs.Start(jobCtx, run.ID); err != nil {
		return fmt.Errorf("research: start run: %w", err)
	} else if !started {
		log.Info("research worker: ended before it started")
		return nil
	}
	log.Info("research worker: starting", "maxSteps", run.MaxSteps, "mode", run.Mode)

	// Cancelled only by the cancel button (the abort key), never by a
	// closed browser tab: the client only listens.
	ctx, cancel := context.WithCancel(jobCtx)
	defer cancel()
	safego.GoCtx(ctx, func() {
		watchAbortKey(ctx, cancel, d.Redis, research.AbortKeyOf(run.ID))
	})

	channel := research.ChannelOf(run.ID)
	var report, agentErr string
	var findings []research.Finding
	cancelled := false
	for event := range agent.Run(ctx) {
		d.publish(ctx, channel, event)
		d.keepProgress(ctx, run.ID, event)
		if event.Report != "" {
			report = event.Report
			// The report's event carries every finding; the "finding"
			// events before it repeat them one by one.
			findings = event.Findings
		}
		switch event.Type {
		case "error":
			agentErr = event.Message
		case "cancelled":
			cancelled = true
		}
	}
	// The run's own bookkeeping outlives a cancelled job context.
	bg, cancelBg := detached(ctx, storeTimeout)
	defer cancelBg()
	// __done__, last — not when the job is retried: the run goes on, and
	// a listener must not take the closed stream for its end.
	defer func() {
		if err == nil {
			d.publishJSON(ctx, channel, nil)
		}
	}()

	// The cancel button wins over anything the agent still produced (a
	// fallback report written while it was being cancelled).
	userAborted := d.aborted(bg, run.ID)
	switch {
	case userAborted:
		d.end(ctx, run, research.RunCancelled, "")
		log.Info("research worker: cancelled")
		return nil
	case errors.Is(jobCtx.Err(), context.DeadlineExceeded):
		d.failRun(ctx, bg, run, "timed out")
		log.Warn("research worker: timed out")
		return nil
	case jobCtx.Err() != nil:
		// The worker is shutting down: the run is not over, the retry runs it.
		log.Info("research worker: interrupted by shutdown; retried")
		return fmt.Errorf("research: interrupted: %w", jobCtx.Err())
	case cancelled:
		// The agent stopped without the cancel button or a job end.
		d.failRun(ctx, bg, run, "research stopped")
		return nil
	case report == "":
		msg := agentErr
		if msg == "" {
			msg = "research produced no report"
		}
		d.failRun(ctx, bg, run, msg)
		log.Warn("research worker: failed", "error", msg)
		return nil
	}

	// From here a retry must not run the agent again: it would store a
	// second report (the handler ends such a run as failed). The cancel
	// button competes for the same row: if it won, store nothing.
	marked, err := d.Runs.MarkStoring(bg, run.ID)
	if err != nil {
		d.failRun(ctx, bg, run, "storing the report failed")
		log.Error("research worker: mark storing", "error", err)
		return nil
	}
	if !marked {
		log.Info("research worker: cancelled before storing")
		return nil
	}
	saved, err := d.store(bg, run, report, findings)
	if err != nil {
		d.failRun(ctx, bg, run, "storing the report failed")
		d.publishJSON(ctx, channel, map[string]any{"type": "error", "message": "storing the report failed", "timestamp": time.Now().UnixMilli()})
		log.Error("research worker: store report", "error", err)
		return nil
	}
	if !saved.Indexing && d.Notifier != nil {
		kbID := ""
		if saved.CopyID != "" {
			kbID = run.KBID // searchable there already
		}
		d.Notifier.ResearchCompleted(bg, run.UserID, kbID, run.Goal)
	}
	frame := map[string]any{"type": "saved", "userFileId": saved.UserFileID, "timestamp": time.Now().UnixMilli()}
	if saved.CopyID != "" {
		frame["fileId"] = saved.CopyID
	}
	d.publishJSON(ctx, channel, frame)
	log.Info("research worker: done", "userFileId", saved.UserFileID, "copyId", saved.CopyID, "findings", len(findings))
	return nil
}

// store writes the report as a library file and, while the runner may still
// add sources there, a copy in the run's topic; then completes the run.
func (d ResearchDeps) store(ctx context.Context, run *research.Run, report string, findings []research.Finding) (files.SavedReport, error) {
	sources := research.CitedSources(findings)
	kbID := run.KBID
	if d.Access != nil {
		ok, err := d.Access.CanAddSources(ctx, run.KBID, run.UserID)
		if err != nil {
			return files.SavedReport{}, fmt.Errorf("check topic access: %w", err)
		}
		if !ok {
			kbID = "" // the report stays in the runner's library only
		}
	}
	saved, err := d.Writer.WriteReport(ctx, files.ResearchReport{
		OwnerID:            run.UserID,
		UploaderID:         run.UserID,
		KBID:               kbID,
		Goal:               run.Goal,
		Markdown:           research.ReportMarkdown(run.Goal, run.Language, report, sources),
		ReplacesUserFileID: run.ReplacesUserFileID,
	})
	if err != nil {
		return files.SavedReport{}, err
	}
	// The report is stored (and its copy may be queued for ingest): from
	// here the run counts as a success whatever its row says, so the runner
	// is never told "failed" about a report in their library.
	d.complete(ctx, run, saved.UserFileID, research.SourceURLs(sources))
	return saved, nil
}

// completeAttempts bounds the tries to record a stored report on its run.
const completeAttempts = 3

// complete records the stored report on run, retrying a failed write. When
// that still fails the run is ended failed without telling anyone: the
// report is in the library, it only misses the run's metadata (rerun,
// export details), and a run left "running" would hold one of the runner's
// MaxRunningPerUser slots until it goes stale.
func (d ResearchDeps) complete(ctx context.Context, run *research.Run, userFileID string, urls []string) {
	var err error
	for attempt := 1; attempt <= completeAttempts; attempt++ {
		if err = d.Runs.Complete(ctx, run.ID, userFileID, urls); err == nil || errors.Is(err, research.ErrNotRunning) {
			break
		}
		if attempt < completeAttempts {
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
	}
	if err == nil {
		return
	}
	slog.Error("research worker: report stored but the run not completed", "runId", run.ID, "userFileId", userFileID, "error", err)
	d.end(ctx, run, research.RunFailed, "recording the stored report failed")
}

// aborted reports whether the cancel button set run's abort key.
func (d ResearchDeps) aborted(ctx context.Context, runID string) bool {
	v, err := d.Redis.Get(ctx, research.AbortKeyOf(runID)).Result()
	return err == nil && v != ""
}

// end ends run and reports whether this call ended it: false when it had
// ended already (the cancel button won the row). A failed write counts as
// ended, so a real failure is still told.
func (d ResearchDeps) end(ctx context.Context, run *research.Run, status, msg string) bool {
	ctx, cancel := detached(ctx, bookkeepingTimeout)
	defer cancel()
	ended, err := d.Runs.End(ctx, run.ID, status, msg)
	if err != nil {
		slog.Warn("research worker: end run", "runId", run.ID, "status", status, "error", err)
		return true
	}
	return ended
}

// failRun ends run failed and tells the runner, unless it had ended already
// (a cancelled run is not reported as failed).
func (d ResearchDeps) failRun(ctx, notifyCtx context.Context, run *research.Run, msg string) {
	if d.end(ctx, run, research.RunFailed, msg) {
		d.notifyFailed(notifyCtx, run)
	}
}

func (d ResearchDeps) notifyFailed(ctx context.Context, run *research.Run) {
	if d.Notifier != nil {
		d.Notifier.ResearchFailed(ctx, run.UserID, run.KBID, run.Goal)
	}
}

func (d ResearchDeps) publish(ctx context.Context, channel string, event research.ProgressEvent) {
	raw, err := json.Marshal(event)
	if err != nil {
		slog.Warn("research worker: marshal event failed", "error", err)
		return
	}
	// A progress event lives with the run: once the run's context is gone
	// it is not worth waiting for (the client reconciles over /status).
	if ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, bookkeepingTimeout)
	defer cancel()
	if err := d.Redis.Publish(ctx, channel, string(raw)).Err(); err != nil && ctx.Err() == nil {
		slog.Warn("research worker: publish failed", "channel", channel, "error", err)
	}
}

// publishJSON publishes v on channel; nil publishes the end marker the
// relay stops on.
func (d ResearchDeps) publishJSON(ctx context.Context, channel string, v any) {
	msg := "__done__"
	if v != nil {
		raw, err := json.Marshal(v)
		if err != nil {
			return
		}
		msg = string(raw)
	}
	d.publishRaw(ctx, channel, msg)
}

func (d ResearchDeps) publishRaw(ctx context.Context, channel, msg string) {
	ctx, cancel := detached(ctx, bookkeepingTimeout)
	defer cancel()
	if err := d.Redis.Publish(ctx, channel, msg).Err(); err != nil {
		slog.Warn("research worker: publish failed", "channel", channel, "error", err)
	}
}

// keepProgress stores the event on the run row without its report and
// findings (the row only says where the run is).
func (d ResearchDeps) keepProgress(ctx context.Context, runID string, event research.ProgressEvent) {
	event.Report = ""
	event.Findings = nil
	raw, err := json.Marshal(event)
	if err != nil || ctx.Err() != nil {
		return // as publish: progress lives with the run's context
	}
	ctx, cancel := context.WithTimeout(ctx, bookkeepingTimeout)
	defer cancel()
	if err := d.Runs.SetProgress(ctx, runID, raw); err != nil && !errors.Is(err, context.Canceled) {
		slog.Warn("research worker: keep progress", "runId", runID, "error", err)
	}
}
