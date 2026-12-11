package notifications

import (
	"bytes"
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
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
)

// Handler serves the caller's own notifications and preferences. The
// authenticate middleware is the whole gate: every query is scoped to the
// caller's user id, so another user's id is a 404 like an unknown one.
type Handler struct {
	store *PGStore
	pub   *Publisher
	hub   *Hub
	email EmailOptions
	// validateAnnouncement checks an edited announcement (SetAnnouncementValidator).
	validateAnnouncement AnnouncementValidator
	// streamLifetime ends a stream so a revoked token cannot keep one open;
	// the client reconnects with a fresh token. A token that expires sooner
	// ends it at its expiry.
	streamLifetime time.Duration
}

// EmailOptions configures notification e-mail on the handler side: the
// confirmation mail of the double opt-in, and whether "E-Mail" is offered.
// A nil Mailer means e-mail is off.
type EmailOptions struct {
	Mailer    Mailer
	PublicURL string
	AppName   string
}

// available reports whether notification e-mail can be sent: a mailer and
// a public URL for the links.
func (o EmailOptions) available() bool { return o.Mailer != nil && o.PublicURL != "" }

// NewHandler creates a Handler. hub may be nil (no live updates: the stream
// sends the initial state and pings until its lifetime ends).
func NewHandler(store *PGStore, pub *Publisher, hub *Hub, email EmailOptions) *Handler {
	return &Handler{store: store, pub: pub, hub: hub, email: email, streamLifetime: 30 * time.Minute}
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
		switch {
		case errors.Is(err, ErrNotFound):
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Notification not found")
		case errors.Is(err, ErrSuperseded):
			httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "notification_superseded",
				"a newer unread notification for the same topic already carries these updates")
		default:
			httputil.WriteInternalErrorCtx(ctx, w, err)
		}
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
	// An empty body or {} means "everything". A body must be exactly one
	// object with known fields, and a category, when given, must be a known
	// one: a typo ("categories"), null or "" must not widen the write to
	// every category.
	var body struct {
		Category *Category `json:"category"`
	}
	var raw json.RawMessage
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if len(raw) > 0 {
		if raw[0] != '{' {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
			return
		}
		strict := json.NewDecoder(bytes.NewReader(raw))
		strict.DisallowUnknownFields()
		if err := strict.Decode(&body); err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
			return
		}
		// {"category": null} decodes like {}: tell them apart.
		var keys map[string]json.RawMessage
		if json.Unmarshal(raw, &keys) == nil {
			if _, present := keys["category"]; present && body.Category == nil {
				httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "unknown category")
				return
			}
		}
	}
	var category Category
	if body.Category != nil {
		category = *body.Category
		if !category.Valid() {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "unknown category")
			return
		}
	}
	if _, err := h.store.ReadAll(ctx, userID, category); err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	// Published even when nothing changed, like every other action: the
	// client waits for this echo, and a missing one would swallow the next
	// real change from another tab or device.
	h.pub.Changed(ctx, userID)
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
	// EmailAvailable: the server can send mail.
	EmailAvailable bool `json:"emailAvailable"`
	// Email is the account's address, where notification mail goes (only
	// when EmailAvailable; absent when the account has none). It is changed
	// in the profile (POST /api/user/email), not here.
	Email       string       `json:"email,omitempty"`
	Preferences []Preference `json:"preferences"`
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
	resp := preferencesResponse{Preferences: prefs}
	if h.email.available() {
		st, err := h.store.EmailState(ctx, userID)
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, err)
			return
		}
		resp.EmailAvailable, resp.Email = true, st.Email
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, resp)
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
	// Without e-mail on the server the UI offers no e-mail option; refuse it
	// here too, so no client stores a setting the user can neither see nor
	// undo.
	if !h.email.available() {
		for _, p := range body.Preferences {
			if p.Delivery == DeliveryEmail {
				httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "e-mail delivery is not available")
				return
			}
		}
	}
	if err := h.store.SetPreferences(ctx, userID, body.Preferences); err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	h.writePreferences(w, r, userID)
}

// validatePreferences refuses unknown types or deliveries, a type that has
// no setting (InAppOnly) and a type listed twice (the upsert would fail on it).
func validatePreferences(prefs []Preference) error {
	seen := make(map[Type]bool, len(prefs))
	for _, p := range prefs {
		if !p.Type.Valid() {
			return fmt.Errorf("unknown type %q", p.Type)
		}
		if p.Type.InAppOnly() {
			return fmt.Errorf("type %q has no delivery setting", p.Type)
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
// sends the unread state at once, then a `notification` event for each new
// or updated entry, an `unread` event after feed changes, and `chat.turn`
// after changes to chat history. It ends when
// the client leaves, the stream's lifetime or the caller's token expires,
// the server shuts down (Hub.Drain), or the stream fell too far behind;
// the client then reconnects and refetches.
func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	deadline := time.Now().Add(h.streamLifetime)
	if c := auth.UserFromContext(r.Context()); c != nil && c.ExpiresAt > 0 {
		if exp := time.Unix(c.ExpiresAt, 0); exp.Before(deadline) {
			deadline = exp
		}
	}
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()

	// Subscribe before reading the first state, so a change between the two
	// is not lost (at worst it is sent twice).
	var (
		msgs     <-chan message
		dirty    <-chan struct{}
		draining <-chan struct{}
		evicted  <-chan struct{}
	)
	if h.hub != nil {
		sub := h.hub.Subscribe(userID)
		defer h.hub.Unsubscribe(sub)
		msgs, dirty, draining, evicted = sub.msgs, sub.dirty, h.hub.Draining(), sub.Evicted()
		// A drain must also interrupt a query or write in progress, not only
		// the wait between events, or shutdown waits for it.
		go func() {
			select {
			case <-draining:
				cancel()
			case <-ctx.Done():
			}
		}()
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-draining:
			return
		case <-evicted:
			// Too many streams: a newer one took this one's place. The event
			// tells the client to wait long before it tries again, so two
			// clients over the cap do not keep evicting each other.
			_ = writeEvent(sw, "evicted", struct{}{})
			return
		case <-dirty:
			// Messages were dropped: end, so the client's reconnect
			// refetches the list as well as the badge.
			return
		case m := <-msgs:
			if m.Chat != nil {
				if !h.sendChatTurn(ctx, sw, userID, m.Chat) {
					return
				}
				continue
			}
			if m.Refresh && writeEvent(sw, "refresh", struct{}{}) != nil {
				return
			}
			item, err := h.itemFor(ctx, userID, m)
			if err != nil {
				// The list would miss the entry: end, the client refetches.
				return
			}
			if item != nil {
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

func (h *Handler) sendChatTurn(ctx context.Context, sw *httputil.SSEStream, userID string, change *chatChange) bool {
	event, err := chatturn.ReadHistoryEvent(ctx, h.store.pool, userID, change.ChatID)
	switch {
	case errors.Is(err, chatturn.ErrNotFound):
		return true
	case err != nil:
		if ctx.Err() == nil {
			logctx.From(ctx).Warn("notifications.stream_chat_turn_failed", "error", err)
		}
		return false
	default:
		return writeEvent(sw, "chat.turn", event) == nil
	}
}

// itemFor loads the entry a message names, scoped to this user (an id of
// another user or deployment finds nothing): nil without error when there
// is none, an error when the lookup failed.
func (h *Handler) itemFor(ctx context.Context, userID string, m message) (*Notification, error) {
	var (
		n   Notification
		err error
	)
	switch {
	case m.ID != "":
		n, err = h.store.Get(ctx, userID, m.ID)
	case m.BroadcastID != "":
		n, err = h.store.GetByBroadcast(ctx, userID, m.BroadcastID)
	default:
		return nil, nil
	}
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		if ctx.Err() == nil {
			logctx.From(ctx).Warn("notifications.stream_load_failed", "error", err)
		}
		return nil, err
	}
	return &n, nil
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
