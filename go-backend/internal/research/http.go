// Package research implements web research: the research agent and its
// HTTP endpoints. A run is a research-run job; its report ends as a
// library source of the topic it was started from (Atlas#314).
package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/sserelay"
	"github.com/justrag/go-backend/internal/userfiles"
	"github.com/justrag/go-backend/internal/websearch"
)

// maxGoalRunes caps a research goal.
const maxGoalRunes = 2000

// MaxRunningPerUser caps the runs one user has working at once, in every
// topic: a run no longer ends with its browser tab, so the per-minute rate
// limit alone would let runs pile up in the queue.
const MaxRunningPerUser = 3

// Runs is the run store the handler needs (*RunStore).
type Runs interface {
	Create(ctx context.Context, n NewRun) (*Run, error)
	Get(ctx context.Context, id string) (*Run, error)
	ListRunning(ctx context.Context, userID, kbID string) ([]Run, error)
	End(ctx context.Context, id, status, msg string) (bool, error)
	Cancel(ctx context.Context, id string) (bool, error)
}

// Library reads the caller's library files (*userfiles.PGStore).
type Library interface {
	Get(ctx context.Context, ownerID, id string) (*userfiles.UserFile, error)
}

// BlobReader reads a library file's bytes (storage.Storage).
type BlobReader interface {
	ReadFileStream(ctx context.Context, storagePath string) (io.ReadCloser, error)
}

// Enqueuer queues the run (*asynq.Client).
type Enqueuer interface {
	Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// Handler holds the dependencies of the research endpoints.
type Handler struct {
	runs    Runs
	relay   *sserelay.Relay
	enq     Enqueuer
	redis   *redis.Client
	config  websearch.ConfigReader
	library Library
	storage BlobReader
	// quota reports a full library of the runner (*userfiles.QuotaError);
	// nil = unchecked. See SetQuotaCheck.
	quota func(ctx context.Context, ownerID string) error
}

// SetQuotaCheck makes StartWebResearch refuse a runner whose library is full
// (413 quota_exceeded): the report becomes a library file, and a run takes
// minutes of model work the full library would otherwise throw away at its
// end. check returns a *userfiles.QuotaError for a full library.
func (h *Handler) SetQuotaCheck(check func(ctx context.Context, ownerID string) error) {
	h.quota = check
}

// NewHandler creates a Handler.
func NewHandler(runs Runs, relay *sserelay.Relay, enq Enqueuer, rdb *redis.Client,
	config websearch.ConfigReader, library Library, stor BlobReader) *Handler {
	return &Handler{runs: runs, relay: relay, enq: enq, redis: rdb, config: config, library: library, storage: stor}
}

// ChannelOf is the Redis channel a run's progress is published on.
func ChannelOf(runID string) string { return "research:" + runID }

// AbortKeyOf is the Redis key the cancel button sets; the worker and the
// agent (Options.AbortKey) watch it.
func AbortKeyOf(runID string) string { return "research:abort:" + runID }

// clampMaxSteps bounds maxSteps to [1, 20], defaulting to 10 if <= 0.
func clampMaxSteps(n int) int {
	if n <= 0 {
		return 10
	}
	if n > 20 {
		return 20
	}
	return n
}

// ---------------------------------------------------------------------------
// POST /api/kb/{id}/web-research
// ---------------------------------------------------------------------------

type startWebResearchRequest struct {
	Topic    string `json:"topic"`
	MaxSteps int    `json:"maxSteps"`
	Language string `json:"language"`
	// ReplacesFileID: run again — the report becomes a new version of this
	// earlier report (a research library file of the caller).
	ReplacesFileID string `json:"replacesFileId"`
}

// StartWebResearch handles POST /api/kb/{id}/web-research: it validates,
// records a run and queues it, then answers 202 with the run. The run goes
// on without the browser; GET /api/research/{runId}/events streams its
// progress and POST /api/research/{runId}/abort stops it. Gated like adding
// a source (the report becomes one) and by web_search_enabled.
func (h *Handler) StartWebResearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	enabled, err := websearch.Enabled(ctx, h.config)
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to read site config")
		return
	}
	if !enabled {
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "web search is not enabled")
		return
	}

	var body startWebResearchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	body.Topic = strings.TrimSpace(body.Topic)
	if body.Topic == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "topic is required")
		return
	}
	if utf8.RuneCountInString(body.Topic) > maxGoalRunes {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("topic must not exceed %d characters", maxGoalRunes))
		return
	}
	body.MaxSteps = clampMaxSteps(body.MaxSteps)
	if body.Language == "" {
		body.Language = "en"
	}
	if len(body.Language) > 16 {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid language")
		return
	}

	kbID := r.PathValue("id")
	if access := kbaccess.AccessFromContext(ctx); access != nil && access.KB != nil {
		kbID = access.KB.ID
	}

	replaces := ""
	if body.ReplacesFileID != "" {
		id, err := uuid.Parse(body.ReplacesFileID)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "file not found")
			return
		}
		uf, err := h.library.Get(ctx, user.ID, id.String())
		if errors.Is(err, userfiles.ErrNotFound) || (err == nil && (!uf.IsLibrary() || uf.Origin != userfiles.OriginResearch)) {
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "file not found")
			return
		}
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("research: load earlier report: %w", err))
			return
		}
		replaces = uf.ID
	}

	if h.quota != nil {
		if err := h.quota(ctx, user.ID); err != nil {
			var qe *userfiles.QuotaError
			if errors.As(err, &qe) {
				userfiles.WriteQuotaExceeded(ctx, w, qe)
				return
			}
			httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("research: check library quota: %w", err))
			return
		}
	}

	run, err := h.runs.Create(ctx, NewRun{
		UserID: user.ID, KBID: kbID, Goal: body.Topic, Mode: "web",
		Language: body.Language, MaxSteps: body.MaxSteps, ReplacesUserFileID: replaces,
		MaxRunning: MaxRunningPerUser,
	})
	if errors.Is(err, ErrBusy) {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusTooManyRequests, "research_busy",
			fmt.Sprintf("at most %d research runs at a time", MaxRunningPerUser))
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	payload, err := json.Marshal(jobs.ResearchExecutionPayload{RunID: run.ID})
	if err == nil {
		_, err = h.enq.Enqueue(asynq.NewTask(jobs.TypeResearchExecution, payload),
			asynq.TaskID("research:"+run.ID),
			asynq.Queue(jobs.QueueQuick),
			asynq.MaxRetry(1),
			asynq.Timeout(jobs.TimeoutFor(jobs.TypeResearchExecution)))
	}
	if err != nil {
		// Detached so a client gone meanwhile cannot leave the run counting
		// toward the cap; bounded so a full pool cannot hold the handler.
		endCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		_, endErr := h.runs.End(endCtx, run.ID, RunFailed, "could not be queued")
		cancel()
		if endErr != nil {
			logctx.From(ctx).Warn("research: end unqueued run", "runId", run.ID, "error", endErr)
		}
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("research: enqueue: %w", err))
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusAccepted, run)
}

// ---------------------------------------------------------------------------
// GET /api/kb/{id}/research-runs
// ---------------------------------------------------------------------------

// ListRunning handles GET /api/kb/{id}/research-runs: the caller's runs
// still working in the topic, so the Sources panel shows them again after a
// reload.
func (h *Handler) ListRunning(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	kbID := r.PathValue("id")
	if access := kbaccess.AccessFromContext(ctx); access != nil && access.KB != nil {
		kbID = access.KB.ID
	}
	runs, err := h.runs.ListRunning(ctx, user.ID, kbID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if runs == nil {
		runs = []Run{}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{"runs": runs})
}

// ownRun loads the run in the path for its runner (a superadmin may read
// any). It writes the 404 itself and returns nil then.
func (h *Handler) ownRun(w http.ResponseWriter, r *http.Request) (*auth.Claims, *Run) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return nil, nil
	}
	run, err := h.runs.Get(ctx, r.PathValue("runId"))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return nil, nil
	}
	if run == nil || (run.UserID != user.ID && user.Role != "superadmin") {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "research run not found")
		return nil, nil
	}
	return user, run
}

// ---------------------------------------------------------------------------
// GET /api/research/{runId}/status
// ---------------------------------------------------------------------------

// GetStatus handles GET /api/research/{runId}/status: the run.
func (h *Handler) GetStatus(w http.ResponseWriter, r *http.Request) {
	if _, run := h.ownRun(w, r); run != nil {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, run)
	}
}

// ---------------------------------------------------------------------------
// GET /api/research/{runId}/events
// ---------------------------------------------------------------------------

// Events handles GET /api/research/{runId}/events: an SSE stream that opens
// with {"type":"snapshot","run":…} and then relays the worker's progress
// events until the run ends. Closing it does not stop the run.
func (h *Handler) Events(w http.ResponseWriter, r *http.Request) {
	_, run := h.ownRun(w, r)
	if run == nil {
		return
	}
	ctx := r.Context()
	_ = h.relay.Run(ctx, w, sserelay.Options{
		Channel:     ChannelOf(run.ID),
		SkipEnqueue: true, // queued by StartWebResearch
		// No AbortKey: a closed stream must not stop the run.
		// A run may wait in the queue or work silently for a long time;
		// only a run past any job's time is over (Get reports it failed).
		InactivityTimeout: runStaleAfter,
		AfterSubscribe: func(w http.ResponseWriter) bool {
			// Read after subscribing, so an end published meanwhile is
			// either in the snapshot or still to come on the channel.
			fresh, err := h.runs.Get(ctx, run.ID)
			if err != nil || fresh == nil {
				// The run may have ended before the subscription, and only
				// this read would show it: close, so the client asks
				// /status now instead of waiting for an end already sent.
				return false
			}
			frame, _ := json.Marshal(map[string]any{"type": "snapshot", "run": fresh})
			if _, err := w.Write([]byte("data: " + string(frame) + "\n\n")); err != nil {
				return false
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return fresh.Status == RunRunning
		},
	})
}

// ---------------------------------------------------------------------------
// POST /api/research/{runId}/abort
// ---------------------------------------------------------------------------

// Abort handles POST /api/research/{runId}/abort, the cancel button: the
// run ends cancelled at once, and the worker stops at its next check and
// stores nothing. Once the report is being stored it is too late (409
// research_storing): Cancel and the worker's MarkStoring compete for the
// row, and only one of them wins.
func (h *Handler) Abort(w http.ResponseWriter, r *http.Request) {
	_, run := h.ownRun(w, r)
	if run == nil {
		return
	}
	ctx := r.Context()
	if run.Status != RunRunning {
		httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{"success": true, "status": run.Status})
		return
	}
	cancelled, err := h.runs.Cancel(ctx, run.ID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if !cancelled {
		fresh, err := h.runs.Get(ctx, run.ID)
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, err)
			return
		}
		if fresh == nil {
			// Deleted meanwhile (with its report or topic owner).
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "research run not found")
			return
		}
		if fresh.Status == RunRunning {
			httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "research_storing", "the report is being stored")
			return
		}
		httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{"success": true, "status": fresh.Status})
		return
	}
	// The row says cancelled already; the key only stops the agent sooner.
	if err := h.redis.Set(ctx, AbortKeyOf(run.ID), "1", 24*time.Hour).Err(); err != nil {
		logctx.From(ctx).Warn("research: set abort key", "runId", run.ID, "error", err)
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{"success": true, "status": RunCancelled})
}

// ---------------------------------------------------------------------------
// GET /api/library/files/{id}/docx
// ---------------------------------------------------------------------------

// maxReportBytes caps the report read for a DOCX export.
const maxReportBytes = 4 << 20

// ExportLibraryReport handles GET /api/library/files/{id}/docx: a research
// report of the caller's library as a Word document.
func (h *Handler) ExportLibraryReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "file not found")
		return
	}
	uf, err := h.library.Get(ctx, user.ID, id.String())
	if errors.Is(err, userfiles.ErrNotFound) || (err == nil && (!uf.IsLibrary() || uf.Origin != userfiles.OriginResearch)) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "file not found")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("research docx: get: %w", err))
		return
	}
	rc, err := h.storage.ReadFileStream(ctx, uf.StoragePath)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("research docx: read: %w", err))
		return
	}
	defer rc.Close() //nolint:errcheck
	// One byte past the cap tells a report that does not fit from one that
	// just fills it: a cut-off export would look complete.
	content, err := io.ReadAll(io.LimitReader(rc, maxReportBytes+1))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("research docx: read: %w", err))
		return
	}
	if len(content) > maxReportBytes {
		httputil.WriteErrorCtx(ctx, w, http.StatusRequestEntityTooLarge, "report too large to export as Word")
		return
	}
	title := strings.TrimSuffix(uf.Name, ".md")
	docx := GenerateDocx(title, string(content))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	// FormatMediaType encodes a non-ASCII name (RFC 2231) and quotes the rest.
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": title + ".docx"})
	if disposition == "" {
		disposition = `attachment; filename="research_report.docx"`
	}
	w.Header().Set("Content-Disposition", disposition)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(docx)
}
