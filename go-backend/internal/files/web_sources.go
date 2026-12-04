package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/syncwindow"
)

// WebSource is a web source of a topic (web_crawls, migrations 0123, 0125):
// a crawl's pages or one fetched page, synced like an RSS feed.
type WebSource struct {
	ID   string `json:"id"`
	KbID string `json:"kbId"`
	// Kind is WebSourceCrawl or WebSourcePage.
	Kind string `json:"kind"`
	// URL is the crawl's start address, or the page's own.
	URL          string     `json:"url"`
	SyncSchedule string     `json:"syncSchedule"`
	Status       string     `json:"status"`
	LastSyncedAt *time.Time `json:"lastSyncedAt"`
	NextSyncAt   *time.Time `json:"nextSyncAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	// PageCount counts its pages in the topic (a copy still taking an older
	// one's place counts once).
	PageCount int `json:"pageCount"`
}

// WebSourceStore reads and changes a topic's web sources.
type WebSourceStore interface {
	ListWebSources(ctx context.Context, kbID string) ([]WebSource, error)
	GetWebSource(ctx context.Context, id string) (*WebSource, error)
	UpdateWebSource(ctx context.Context, id string, schedule, status *string) (*WebSource, error)
	// DeleteWebSource deletes the source and returns its page copies (to
	// remove next). A sync's copy added meanwhile fails its foreign key.
	DeleteWebSource(ctx context.Context, id string) ([]string, error)
}

const webSourceColumns = `
	wc.id::text, wc.kb_id::text, wc.kind, wc.start_url, wc.sync_schedule, wc.status,
	wc.last_synced_at, wc.next_sync_at, wc.created_at,
	(SELECT count(*) FROM files f WHERE f.web_crawl_id = wc.id AND f.pending_replace_of IS NULL)::int`

func scanWebSource(row pgx.Row) (*WebSource, error) {
	var s WebSource
	if err := row.Scan(&s.ID, &s.KbID, &s.Kind, &s.URL, &s.SyncSchedule, &s.Status,
		&s.LastSyncedAt, &s.NextSyncAt, &s.CreatedAt, &s.PageCount); err != nil {
		return nil, err
	}
	return &s, nil
}

// ListWebSources returns kbID's web sources that hold a page, newest first.
func (s *PGStore) ListWebSources(ctx context.Context, kbID string) ([]WebSource, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+webSourceColumns+`
		  FROM web_crawls wc
		 WHERE wc.kb_id = $1::uuid
		   AND EXISTS (SELECT 1 FROM files f WHERE f.web_crawl_id = wc.id)
		 ORDER BY wc.created_at DESC`, kbID)
	if err != nil {
		return nil, fmt.Errorf("ListWebSources: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (WebSource, error) {
		s, err := scanWebSource(row)
		if err != nil {
			return WebSource{}, err
		}
		return *s, nil
	})
	if err != nil {
		return nil, fmt.Errorf("ListWebSources: %w", err)
	}
	return out, nil
}

// GetWebSource returns one web source, or nil when there is none.
func (s *PGStore) GetWebSource(ctx context.Context, id string) (*WebSource, error) {
	src, err := scanWebSource(s.pool.QueryRow(ctx, `SELECT `+webSourceColumns+` FROM web_crawls wc WHERE wc.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("GetWebSource: %w", err)
	}
	return src, nil
}

// ErrWebSourceSyncing: a pause or resume was asked while the source syncs.
var ErrWebSourceSyncing = errors.New("web source is syncing")

// UpdateWebSource sets its schedule and/or pauses or resumes it. A new
// schedule or a resume clears the stamped slot, so the sweeper stamps a
// fresh one in the night window instead of firing a stale one now. A status
// change while the source syncs is ErrWebSourceSyncing and changes nothing:
// the sync's end would overwrite it.
func (s *PGStore) UpdateWebSource(ctx context.Context, id string, schedule, status *string) (*WebSource, error) {
	src, err := scanWebSource(s.pool.QueryRow(ctx, `
		WITH u AS (
			UPDATE web_crawls SET
			       sync_schedule = COALESCE($2, sync_schedule),
			       status = COALESCE($3, status),
			       next_sync_at = CASE WHEN $2::text IS NOT NULL OR $3::text = 'active' THEN NULL ELSE next_sync_at END
			 WHERE id = $1::uuid AND ($3::text IS NULL OR status <> 'syncing')
			RETURNING *)
		SELECT `+webSourceColumns+` FROM u wc`, id, schedule, status))
	if errors.Is(err, pgx.ErrNoRows) {
		if status == nil {
			return nil, nil
		}
		var cur *string
		if err := s.pool.QueryRow(ctx, `SELECT (SELECT status FROM web_crawls WHERE id = $1::uuid)`, id).Scan(&cur); err != nil {
			return nil, fmt.Errorf("UpdateWebSource: %w", err)
		}
		switch {
		case cur == nil:
			return nil, nil
		case *cur == "syncing":
			return nil, ErrWebSourceSyncing
		default: // the sync ended between the two reads
			return s.UpdateWebSource(ctx, id, schedule, status)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("UpdateWebSource: %w", err)
	}
	return src, nil
}

// DeleteWebSource deletes web source id and returns the ids of its page
// copies, in one transaction: the copies are locked first, and a sync that
// adds a replacement copy meanwhile waits on the row and then fails the
// foreign key, so no copy survives the source unnoticed.
func (s *PGStore) DeleteWebSource(ctx context.Context, id string) ([]string, error) {
	var ids []string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM web_crawls WHERE id = $1::uuid FOR UPDATE`, id); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id::text FROM files WHERE web_crawl_id = $1::uuid FOR UPDATE`, id)
		if err != nil {
			return err
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM web_crawls WHERE id = $1::uuid`, id)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("DeleteWebSource: %w", err)
	}
	return ids, nil
}

// SetWebSources wires the web source routes.
func (h *Handler) SetWebSources(s WebSourceStore) { h.webSources = s }

// webSourceOf loads {sourceId} and checks it belongs to the route's topic.
func (h *Handler) webSourceOf(w http.ResponseWriter, r *http.Request) (*WebSource, bool) {
	ctx := r.Context()
	if h.webSources == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Web source not found")
		return nil, false
	}
	kbID := r.PathValue("id")
	if access := kbaccess.AccessFromContext(ctx); access != nil && access.KB != nil {
		kbID = access.KB.ID
	}
	id, ok := canonUUID(r.PathValue("sourceId"))
	if !ok {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Web source not found")
		return nil, false
	}
	src, err := h.webSources.GetWebSource(ctx, id)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return nil, false
	}
	if src == nil || src.KbID != kbID {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Web source not found")
		return nil, false
	}
	return src, true
}

// ListWebSourcesHandler handles GET /api/kb/{id}/web-sources: the topic's
// crawls and fetched pages, each with its pages' count and sync state.
func (h *Handler) ListWebSourcesHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if h.webSources == nil {
		httputil.WriteJSONCtx(ctx, w, http.StatusOK, []WebSource{})
		return
	}
	kbID := r.PathValue("id")
	if access := kbaccess.AccessFromContext(ctx); access != nil && access.KB != nil {
		kbID = access.KB.ID
	}
	list, err := h.webSources.ListWebSources(ctx, kbID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if list == nil {
		list = []WebSource{}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, list)
}

type updateWebSourceRequest struct {
	SyncSchedule *string `json:"syncSchedule"`
	Status       *string `json:"status"`
}

// UpdateWebSourceHandler handles PATCH /api/kb/{id}/web-sources/{sourceId}
// {"syncSchedule"?: manual|daily|weekly, "status"?: active|paused}; a status
// change while the source syncs is 409 source_syncing.
func (h *Handler) UpdateWebSourceHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	src, ok := h.webSourceOf(w, r)
	if !ok {
		return
	}
	var body updateWebSourceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.SyncSchedule != nil && !syncwindow.Valid(*body.SyncSchedule) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "syncSchedule must be manual, daily or weekly")
		return
	}
	if body.Status != nil && *body.Status != "active" && *body.Status != "paused" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, `status must be "active" or "paused"`)
		return
	}
	updated, err := h.webSources.UpdateWebSource(ctx, src.ID, body.SyncSchedule, body.Status)
	if errors.Is(err, ErrWebSourceSyncing) {
		// The running sync ends in active or error and would undo a pause.
		httputil.WriteJSONCtx(ctx, w, http.StatusConflict, map[string]string{"error": "source_syncing", "code": "source_syncing"})
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if updated == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Web source not found")
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, updated)
}

// SyncWebSourceHandler handles POST /api/kb/{id}/web-sources/{sourceId}/sync:
// re-fetches its pages now (the web-source-sync job). A paused source is
// not synced (409 source_paused); one already syncing is not queued twice.
func (h *Handler) SyncWebSourceHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	src, ok := h.webSourceOf(w, r)
	if !ok {
		return
	}
	if src.Status == "paused" {
		httputil.WriteJSONCtx(ctx, w, http.StatusConflict, map[string]string{"error": "source_paused", "code": "source_paused"})
		return
	}
	if h.asynqClient != nil {
		if err := EnqueueWebSourceSync(h.asynqClient, src.ID); err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to enqueue sync job")
			return
		}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusAccepted, map[string]string{"message": "Sync triggered"})
}

// DeleteWebSourceHandler handles DELETE /api/kb/{id}/web-sources/{sourceId}:
// removes its pages from the topic (the library files stay in the owner's
// library) and the source itself.
func (h *Handler) DeleteWebSourceHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	src, ok := h.webSourceOf(w, r)
	if !ok {
		return
	}
	if h.fileDeleter == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "file deletion unavailable")
		return
	}
	copies, err := h.webSources.DeleteWebSource(ctx, src.ID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if len(copies) > 0 {
		if err := h.fileDeleter.DeleteFiles(ctx, copies); err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// WebSourceEnqueuer is the part of *asynq.Client a sync trigger needs.
type WebSourceEnqueuer interface {
	Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// EnqueueWebSourceSync queues a sync of web source id. One sync per source
// is queued or running at a time (the task id), so a click on a running
// sync is a no-op.
func EnqueueWebSourceSync(enq WebSourceEnqueuer, id string) error {
	payload, err := json.Marshal(jobs.WebSourceSyncPayload{SourceID: id})
	if err != nil {
		return err
	}
	_, err = enq.Enqueue(asynq.NewTask(jobs.TypeWebSourceSync, payload),
		asynq.Queue(jobs.QueueHeavy),
		asynq.MaxRetry(1),
		asynq.Timeout(jobs.TimeoutFor(jobs.TypeWebSourceSync)),
		asynq.TaskID("web-source-sync:"+id),
		asynq.Retention(0),
	)
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

// WebSourceSchedule is the sync sweeper's view of web sources
// (syncsched.SourceStore, kind "web").
type WebSourceSchedule struct{ pool *pgxpool.Pool }

// NewWebSourceSchedule builds it over the main pool.
func NewWebSourceSchedule(pool *pgxpool.Pool) *WebSourceSchedule {
	return &WebSourceSchedule{pool: pool}
}

// Kind names the sweeper's source kind.
func (s *WebSourceSchedule) Kind() string { return "web" }

func (s *WebSourceSchedule) list(ctx context.Context, sql string, args ...any) ([]syncwindow.DueSource, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (syncwindow.DueSource, error) {
		var d syncwindow.DueSource
		err := row.Scan(&d.ID, &d.Schedule)
		return d, err
	})
}

// ListDue returns scheduled sources whose slot has come. An errored source
// stays on its schedule (one failure must not stop it for good), as does
// one whose sync died mid-run (its claim is stale; the next run takes it).
func (s *WebSourceSchedule) ListDue(ctx context.Context, now time.Time) ([]syncwindow.DueSource, error) {
	out, err := s.list(ctx, `
		SELECT id::text, sync_schedule FROM web_crawls
		 WHERE sync_schedule <> 'manual'
		   AND (status IN ('active', 'error') OR (status = 'syncing' AND sync_started_at < $1::timestamptz - interval '`+webSyncStaleAfter+`'))
		   AND next_sync_at IS NOT NULL AND next_sync_at <= $1`, now)
	if err != nil {
		return nil, fmt.Errorf("ListDue(web): %w", err)
	}
	return out, nil
}

// ListUnscheduled returns scheduled sources without a stamped slot.
func (s *WebSourceSchedule) ListUnscheduled(ctx context.Context) ([]syncwindow.DueSource, error) {
	out, err := s.list(ctx, `
		SELECT id::text, sync_schedule FROM web_crawls
		 WHERE sync_schedule <> 'manual'
		   AND (status IN ('active', 'error') OR (status = 'syncing' AND sync_started_at < now() - interval '`+webSyncStaleAfter+`'))
		   AND next_sync_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("ListUnscheduled(web): %w", err)
	}
	return out, nil
}

// MarkScheduled stamps the next slot.
func (s *WebSourceSchedule) MarkScheduled(ctx context.Context, id string, next time.Time) error {
	if _, err := s.pool.Exec(ctx, `UPDATE web_crawls SET next_sync_at = $2 WHERE id = $1::uuid`, id, next); err != nil {
		return fmt.Errorf("MarkScheduled(web, %s): %w", id, err)
	}
	return nil
}
