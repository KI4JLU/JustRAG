package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
)

// Handler serves the caller's own notifications and preferences. The
// authenticate middleware is the whole gate: every query is scoped to the
// caller's user id, so another user's id is a 404 like an unknown one.
type Handler struct {
	store        *PGStore
	pub          *Publisher
	hub          *Hub
	emailEnabled bool
	// streamLifetime ends a stream so a revoked or expired token cannot keep
	// one open; the client reconnects with a fresh token.
	streamLifetime time.Duration
}

// NewHandler creates a Handler. hub may be nil (no live updates: the stream
// sends the initial state and pings until its lifetime ends).
func NewHandler(store *PGStore, pub *Publisher, hub *Hub, emailEnabled bool) *Handler {
	return &Handler{store: store, pub: pub, hub: hub, emailEnabled: emailEnabled, streamLifetime: 30 * time.Minute}
}

const (
	listDefaultLimit = 30
	listMaxLimit     = 100
)

type listResponse struct {
	Items      []Notification `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
	Counts     Counts         `json:"counts"`
}

func callerID(w http.ResponseWriter, r *http.Request) (string, bool) {
	user := auth.UserFromContext(r.Context())
	if user == nil || user.ID == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "Authentication required")
		return "", false
	}
	return user.ID, true
}

// pathID parses the {id} path value; a malformed id is a 404 like an
// unknown one.
func pathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	u, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "Notification not found")
		return "", false
	}
	return u.String(), true
}

// List handles GET /api/notifications.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	qv := r.URL.Query()
	q := ListQuery{Limit: listDefaultLimit}
	switch qv.Get("filter") {
	case "", "all":
	case "unread":
		q.UnreadOnly = true
	default:
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "filter must be all or unread")
		return
	}
	if c := qv.Get("category"); c != "" {
		q.Category = Category(c)
		if !q.Category.Valid() {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "unknown category")
			return
		}
	}
	if l := qv.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "limit must be a number")
			return
		}
		q.Limit = min(max(n, 1), listMaxLimit)
	}
	if b := qv.Get("before"); b != "" {
		c, err := DecodeCursor(b)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "malformed cursor")
			return
		}
		q.Before = c
	}
	items, next, err := h.store.List(ctx, userID, q)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	counts, err := h.store.Counts(ctx, userID, q.UnreadOnly)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, listResponse{Items: items, NextCursor: next, Counts: counts})
}

// UnreadCount handles GET /api/notifications/unread-count.
func (h *Handler) UnreadCount(w http.ResponseWriter, r *http.Request) {
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	h.writeUnread(w, r, userID)
}

func (h *Handler) writeUnread(w http.ResponseWriter, r *http.Request, userID string) {
	u, err := h.store.Unread(r.Context(), userID)
	if err != nil {
		httputil.WriteInternalErrorCtx(r.Context(), w, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, u)
}

// MarkRead handles POST /api/notifications/{id}/read.
func (h *Handler) MarkRead(w http.ResponseWriter, r *http.Request) { h.setRead(w, r, true) }

// MarkUnread handles POST /api/notifications/{id}/unread.
func (h *Handler) MarkUnread(w http.ResponseWriter, r *http.Request) { h.setRead(w, r, false) }

func (h *Handler) setRead(w http.ResponseWriter, r *http.Request, read bool) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.store.SetRead(ctx, userID, id, read); err != nil {
		if errors.Is(err, ErrNotFound) {
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Notification not found")
			return
		}
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	h.pub.Changed(ctx, userID)
	h.writeUnread(w, r, userID)
}

// ReadAll handles POST /api/notifications/read-all with an optional body
// {"category": "…"}.
func (h *Handler) ReadAll(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	var body struct {
		Category Category `json:"category"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if body.Category != "" && !body.Category.Valid() {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "unknown category")
		return
	}
	n, err := h.store.ReadAll(ctx, userID, body.Category)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if n > 0 {
		h.pub.Changed(ctx, userID)
	}
	h.writeUnread(w, r, userID)
}

// Delete handles DELETE /api/notifications/{id}.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.store.Delete(ctx, userID, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Notification not found")
			return
		}
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	h.pub.Changed(ctx, userID)
	w.WriteHeader(http.StatusNoContent)
}

type preferencesResponse struct {
	EmailAvailable bool         `json:"emailAvailable"`
	Preferences    []Preference `json:"preferences"`
}

// GetPreferences handles GET /api/notifications/preferences.
func (h *Handler) GetPreferences(w http.ResponseWriter, r *http.Request) {
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	h.writePreferences(w, r, userID)
}

func (h *Handler) writePreferences(w http.ResponseWriter, r *http.Request, userID string) {
	ctx := r.Context()
	prefs, err := h.store.Preferences(ctx, userID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	available := false
	if h.emailEnabled {
		if available, err = h.store.HasEmail(ctx, userID); err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, err)
			return
		}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, preferencesResponse{EmailAvailable: available, Preferences: prefs})
}

// PutPreferences handles PUT /api/notifications/preferences with
// {"preferences": [{"type": "…", "delivery": "…"}]} — any subset of types.
func (h *Handler) PutPreferences(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	var body struct {
		Preferences []Preference `json:"preferences"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if err := validatePreferences(body.Preferences); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.store.SetPreferences(ctx, userID, body.Preferences); err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	h.writePreferences(w, r, userID)
}

// validatePreferences refuses unknown types or deliveries and a type listed
// twice (the upsert would fail on it).
func validatePreferences(prefs []Preference) error {
	seen := make(map[Type]bool, len(prefs))
	for _, p := range prefs {
		if !p.Type.Valid() {
			return fmt.Errorf("unknown type %q", p.Type)
		}
		if !p.Delivery.Valid() {
			return fmt.Errorf("unknown delivery %q", p.Delivery)
		}
		if seen[p.Type] {
			return fmt.Errorf("type %q listed twice", p.Type)
		}
		seen[p.Type] = true
	}
	return nil
}

// Stream handles GET /api/notifications/stream (Server-Sent Events). It
// sends the unread state at once, then an `notification` event for each new
// or updated entry and an `unread` event after every change, until the
// client leaves or the stream's lifetime ends.
func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	// Subscribe before reading the first state, so a change between the two
	// is not lost (at worst it is sent twice).
	var sub *Subscription
	if h.hub != nil {
		sub = h.hub.Subscribe(userID)
		defer h.hub.Unsubscribe(sub)
	}
	sw := httputil.StartSSE(ctx, w)
	defer sw.Stop()

	log := logctx.From(ctx)
	sendUnread := func() bool {
		u, err := h.store.Unread(ctx, userID)
		if err != nil {
			if ctx.Err() == nil {
				log.Warn("notifications.stream_unread_failed", "error", err)
			}
			return false
		}
		return writeEvent(sw, "unread", u) == nil
	}
	if !sendUnread() {
		return
	}
	lifetime := time.NewTimer(h.streamLifetime)
	defer lifetime.Stop()

	var msgs <-chan message
	var dirty <-chan struct{}
	if sub != nil {
		msgs, dirty = sub.msgs, sub.dirty
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-lifetime.C:
			return
		case <-dirty:
			if !sendUnread() {
				return
			}
		case m := <-msgs:
			if item := h.itemFor(ctx, userID, m); item != nil {
				if writeEvent(sw, "notification", item) != nil {
					return
				}
			}
			if !sendUnread() {
				return
			}
		}
	}
}

// itemFor returns the entry a message carries for this user, loading the
// user's row of a broadcast; nil when there is none.
func (h *Handler) itemFor(ctx context.Context, userID string, m message) *Notification {
	if m.Item != nil {
		return m.Item
	}
	if m.BroadcastID == "" {
		return nil
	}
	n, err := h.store.GetByBroadcast(ctx, userID, m.BroadcastID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
			logctx.From(ctx).Warn("notifications.stream_broadcast_load_failed", "error", err)
		}
		return nil
	}
	return &n
}

// writeEvent writes one SSE frame and flushes it.
func writeEvent(sw *httputil.SSEStream, event string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", event, err)
	}
	if _, err := fmt.Fprintf(sw, "event: %s\ndata: %s\n\n", event, b); err != nil {
		return err
	}
	sw.Flush()
	return nil
}
