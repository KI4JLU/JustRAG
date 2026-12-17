package kbfeedback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/safego"
)

// Length limits, in characters.
const (
	maxRatingComment = 2000
	maxResolveNote   = 1000
	// MaxResolveItems is how many items one resolve call may close.
	MaxResolveItems = 200
)

// Notifier is the part of notifications.Producers the package uses. A nil
// Notifier sends nothing.
type Notifier interface {
	NotifyVisible(ctx context.Context, kbID, minRole string, ev notifications.Event, userIDs ...string) []string
	NotifyTopicAdmins(ctx context.Context, kbID string, ev notifications.Event, skip ...string) []string
	KBTitle(ctx context.Context, kbID string) string
}

// Handler serves the rating and owner feedback routes.
type Handler struct {
	store  Store
	cfg    SiteConfigReader
	notify Notifier
}

// NewHandler creates a Handler. cfg and notify may be nil.
func NewHandler(store Store, cfg SiteConfigReader, notify Notifier) *Handler {
	return &Handler{store: store, cfg: cfg, notify: notify}
}

func parseUUID(s string) (string, error) {
	u, err := uuid.Parse(s)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// kbID returns the KB the route chain resolved, or "" (then the handler
// answers 404; the chain normally guarantees one).
func kbID(r *http.Request) string {
	if a := kbaccess.AccessFromContext(r.Context()); a != nil && a.KB != nil {
		return a.KB.ID
	}
	return ""
}

// GetRating handles GET /api/kb/{id}/rating (kbViewChain): the caller's own
// rating and whether to ask for one.
func (h *Handler) GetRating(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id := kbID(r)
	if user == nil || id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	out, err := h.store.GetRating(ctx, id, user.ID, ReadThresholds(ctx, h.cfg).RatingMaxAgeDays)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, out)
}

type ratingRequest struct {
	Stars   int     `json:"stars"`
	Comment *string `json:"comment"`
}

// RatingRequiresUseCode answers a rating from someone without a chat in
// the topic (403).
const RatingRequiresUseCode = "rating_requires_use"

// ratingRefusal names why a rating was refused, from the caller's state.
func ratingRefusal(mine *MyRating) (code, msg string) {
	if mine.JoinRequired {
		return kbaccess.JoinRequiredCode, "join the topic to rate it"
	}
	if mine.NotPublishedReadOnly {
		return kbaccess.NotPublishedReadOnlyCode, "this topic is not published at the moment; rating it is paused"
	}
	return RatingRequiresUseCode, "only people who used the topic can rate it"
}

// PutRating handles PUT /api/kb/{id}/rating (kbViewChain): rate the topic
// 1..5 with an optional comment. One rating per person, replaced in place;
// only someone with an own chat in the topic may rate it, on a published
// public topic only a member (kbaccess.RequiresJoin), and never a self-joined
// reader of a staged one (kbaccess.StagedReadOnly).
func (h *Handler) PutRating(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id := kbID(r)
	if user == nil || id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	var body ratingRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Stars < 1 || body.Stars > 5 {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "stars must be between 1 and 5")
		return
	}
	if body.Comment != nil && utf8.RuneCountInString(*body.Comment) > maxRatingComment {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			fmt.Sprintf("comment too long (max %d chars)", maxRatingComment))
		return
	}
	// Only someone who used the topic rates it (mayRateSQL): checked in the
	// write itself; a refusal is explained from the caller's state.
	stored, err := h.store.RateIfAllowed(ctx, id, user.ID, body.Stars, body.Comment)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if !stored {
		mine, err := h.store.GetRating(ctx, id, user.ID, ReadThresholds(ctx, h.cfg).RatingMaxAgeDays)
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, err)
			return
		}
		code, msg := ratingRefusal(mine)
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusForbidden, code, msg)
		return
	}
	hasComment := body.Comment != nil && strings.TrimSpace(*body.Comment) != ""
	if body.Stars <= 3 && hasComment {
		h.feedbackArrived(ctx, id, user.ID)
	}
	out, err := h.store.GetRating(ctx, id, user.ID, ReadThresholds(ctx, h.cfg).RatingMaxAgeDays)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, out)
}

// DeleteRating handles DELETE /api/kb/{id}/rating (kbViewChain).
func (h *Handler) DeleteRating(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id := kbID(r)
	if user == nil || id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	if err := h.store.DeleteRating(ctx, id, user.ID); err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Summary handles GET /api/kb/{id}/feedback/summary (kbAdminChain).
func (h *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := kbID(r)
	if id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	out, err := h.store.Summary(ctx, id, ReadThresholds(ctx, h.cfg))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, out)
}

// ListItems handles GET /api/kb/{id}/feedback/items?state=&cursor=&limit=
// (kbAdminChain): one page, newest first, and the cursor of the next page
// (nextCursor, absent on the last one).
func (h *Handler) ListItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := kbID(r)
	if id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	q := ListQuery{State: r.URL.Query().Get("state"), MaxOpenDays: ReadThresholds(ctx, h.cfg).MaxOpenDays}
	if q.State == "" {
		q.State = StateOpen
	}
	if !ValidState(q.State) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "state must be open, resolved, positive or all")
		return
	}
	if v := r.URL.Query().Get("cursor"); v != "" {
		c, err := DecodeItemCursor(v)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid cursor")
			return
		}
		q.After = c
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil || n < 1 || n > 200 {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "limit must be between 1 and 200")
			return
		}
		q.Limit = n
	}
	items, next, err := h.store.ListItems(ctx, id, q)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	resp := map[string]any{"items": items}
	if next != nil {
		resp["nextCursor"] = next.Encode()
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, resp)
}

// Detail handles GET /api/kb/{id}/feedback/items/{itemId} (kbAdminChain).
func (h *Handler) Detail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := kbID(r)
	if id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	d, err := h.store.Detail(ctx, id, r.PathValue("itemId"))
	if errors.Is(err, ErrNotFound) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "feedback not found")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	d.Overdue = d.Open && d.CreatedAt.Before(time.Now().Add(-time.Duration(ReadThresholds(ctx, h.cfg).MaxOpenDays)*24*time.Hour))
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, d)
}

type resolveRequest struct {
	ItemIDs []string `json:"itemIds"`
	Action  string   `json:"action"`
	Note    string   `json:"note"`
	Notify  bool     `json:"notify"`
}

// Resolve handles POST /api/kb/{id}/feedback/resolve (kbAdminChain): close
// items with what was changed, optionally telling the people who gave them.
func (h *Handler) Resolve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id := kbID(r)
	if user == nil || id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	var body resolveRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(body.ItemIDs) == 0 || len(body.ItemIDs) > MaxResolveItems {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			fmt.Sprintf("itemIds must hold 1 to %d items", MaxResolveItems))
		return
	}
	if !ValidAction(body.Action) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "unknown action")
		return
	}
	if utf8.RuneCountInString(body.Note) > maxResolveNote {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			fmt.Sprintf("note too long (max %d chars)", maxResolveNote))
		return
	}
	res, err := h.store.Resolve(ctx, id, user.ID, ResolveInput(body))
	if errors.Is(err, ErrNotFound) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "feedback not found")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if body.Notify && h.notify != nil && len(res.Givers) > 0 {
		data := map[string]any{"kbTitle": h.notify.KBTitle(ctx, id), "action": body.Action}
		if note := strings.TrimSpace(body.Note); note != "" {
			data["note"] = note
		}
		h.notify.NotifyVisible(ctx, id, kbaccess.RoleView, notifications.Event{
			Type: notifications.TypeFeedbackResolved, KBID: id, Data: data,
		}, without(res.Givers, user.ID)...)
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]int{"resolved": res.Resolved})
}

// RemindRaters handles POST /api/kb/{id}/rating/remind (kbAdminChain): ask
// the members who used the topic and have no current rating of it (none, or
// one past Thresholds.RatingMaxAgeDays). Once a week.
func (h *Handler) RemindRaters(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := kbID(r)
	if id == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	// The recipients are loaded before the weekly slot is taken: a failure
	// here leaves the owner free to retry instead of locked out for a week.
	users, err := h.store.UnratedUsers(ctx, id, ReadThresholds(ctx, h.cfg).RatingMaxAgeDays)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	next, err := h.store.MarkReminded(ctx, id)
	if errors.Is(err, ErrTooSoon) {
		httputil.WriteJSONCtx(ctx, w, http.StatusConflict, map[string]any{
			"error": "members were asked recently", "code": "rating_reminded_recently", "nextAt": next,
		})
		return
	}
	if errors.Is(err, ErrNotFound) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	sent := 0
	if h.notify != nil && len(users) > 0 {
		sent = len(h.notify.NotifyVisible(ctx, id, kbaccess.RoleView, notifications.Event{
			Type: notifications.TypeRatingRequested, KBID: id,
			Data: map[string]any{"kbTitle": h.notify.KBTitle(ctx, id)},
		}, users...))
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{"notified": sent, "nextAt": next})
}

// OnAnswerFeedback is the chat package's feedback hook: a new negative
// answer feedback that counts tells the topic's owner and KB admins
// (coalesced per topic). It runs detached from the request.
func (h *Handler) OnAnswerFeedback(ctx context.Context, kbID, userID, rating string, preview bool) {
	if rating != "negative" || preview || kbID == "" {
		return
	}
	h.feedbackArrived(ctx, kbID, userID)
}

// feedbackArrived notifies the topic's owner and KB admins about a new
// feedback item by userID, when userID's feedback counts. Detached: the
// request that caused it has already answered.
func (h *Handler) feedbackArrived(ctx context.Context, kbID, userID string) {
	if h.notify == nil {
		return
	}
	bg := context.WithoutCancel(ctx)
	safego.GoCtx(bg, func() {
		bg, cancel := context.WithTimeout(bg, 30*time.Second)
		defer cancel()
		counted, err := h.store.FeedbackCounts(bg, kbID, userID)
		if err != nil {
			logctx.From(bg).Warn("kbfeedback.counts_failed", "kb_id", kbID, "error", err)
			return
		}
		if !counted {
			return
		}
		h.notify.NotifyTopicAdmins(bg, kbID, notifications.Event{
			Type: notifications.TypeFeedbackReceived, KBID: kbID,
			CoalesceKey: "feedback:" + kbID,
			Data:        map[string]any{"kbTitle": h.notify.KBTitle(bg, kbID)},
		}, userID)
	})
}

// without returns ids minus skip.
func without(ids []string, skip string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != skip {
			out = append(out, id)
		}
	}
	return out
}
