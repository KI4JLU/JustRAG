package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/store"
)

// How the owner left a chat on screen (migration 0158): the side panel beside
// it and the details card. The web app writes it as the user arranges the
// chat and reads it when the chat is opened again; nothing on the server acts
// on it. It is the owner's alone: another user's chat is a 404, as for pins.

const (
	// maxViewStateBytes caps the request body; a full state is ~200 bytes.
	maxViewStateBytes = 4 << 10
	// maxViewStateTabs caps the side panel's open tabs.
	maxViewStateTabs = 16
	// maxViewStateTabLen caps a tab id, in characters (runes).
	maxViewStateTabLen = 64
)

// ChatSidePanelState is the side panel as it was left: shown, maximised, its
// open tabs in strip order and the shown one.
type ChatSidePanelState struct {
	Open      bool     `json:"open"`
	Maximized bool     `json:"maximized"`
	Tabs      []string `json:"tabs"`
	Active    *string  `json:"active"`
}

// ChatViewState is a chat's arrangement on screen. Both parts are optional: a
// client writes the part it changed and keeps the other.
type ChatViewState struct {
	Panel       *ChatSidePanelState `json:"panel,omitempty"`
	DetailsOpen *bool               `json:"detailsOpen,omitempty"`
}

// ViewStateStore is the database side of the view-state routes.
type ViewStateStore interface {
	// Get returns the owner's view state of chatID, the zero value when it was
	// never written; store.ErrNotFound when the chat does not exist or is not
	// userID's.
	Get(ctx context.Context, chatID, userID string) (ChatViewState, error)
	// Merge writes the parts of state that are set over the stored ones and
	// returns the result; store.ErrNotFound as for Get.
	Merge(ctx context.Context, chatID, userID string, state ChatViewState) (ChatViewState, error)
}

// PGViewStateStore implements ViewStateStore on the main database.
type PGViewStateStore struct {
	pool *pgxpool.Pool
}

// NewViewStateStore returns the view-state store on pool.
func NewViewStateStore(pool *pgxpool.Pool) *PGViewStateStore {
	return &PGViewStateStore{pool: pool}
}

// Get reads chats.view_state of the owner's chat.
func (s *PGViewStateStore) Get(ctx context.Context, chatID, userID string) (ChatViewState, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT view_state FROM chats WHERE id = $1 AND user_id = $2`, chatID, userID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return ChatViewState{}, fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
	}
	if err != nil {
		return ChatViewState{}, fmt.Errorf("view state get: %w", err)
	}
	var state ChatViewState
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &state); err != nil {
			return ChatViewState{}, fmt.Errorf("view state decode: %w", err)
		}
	}
	return state, nil
}

// Merge sets the given parts in one statement (jsonb `||` replaces top-level
// keys). updated_at is left alone: arranging a chat is not activity, and must
// not reorder the history.
func (s *PGViewStateStore) Merge(ctx context.Context, chatID, userID string, state ChatViewState) (ChatViewState, error) {
	patch, err := json.Marshal(state)
	if err != nil {
		return ChatViewState{}, fmt.Errorf("view state encode: %w", err)
	}
	var raw []byte
	err = s.pool.QueryRow(ctx, `
		UPDATE chats SET view_state = COALESCE(view_state, '{}'::jsonb) || $3::jsonb
		WHERE id = $1 AND user_id = $2
		RETURNING view_state`, chatID, userID, patch).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return ChatViewState{}, fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
	}
	if err != nil {
		return ChatViewState{}, fmt.Errorf("view state merge: %w", err)
	}
	var merged ChatViewState
	if err := json.Unmarshal(raw, &merged); err != nil {
		return ChatViewState{}, fmt.Errorf("view state decode: %w", err)
	}
	return merged, nil
}

// ViewStateHandler serves GET and PUT /api/chats/{id}/view-state.
type ViewStateHandler struct {
	store ViewStateStore
}

// NewViewStateHandler returns the handler on s.
func NewViewStateHandler(s ViewStateStore) *ViewStateHandler {
	return &ViewStateHandler{store: s}
}

// Get handles GET /api/chats/{id}/view-state: 200 with the state (`{}` when
// never written), 404 for a chat that is not the caller's.
func (h *ViewStateHandler) Get(w http.ResponseWriter, r *http.Request) {
	user, chatID, ok := viewStateTarget(w, r)
	if !ok {
		return
	}
	state, err := h.store.Get(r.Context(), chatID, user.ID)
	if !viewStateDone(w, r, err, chatID) {
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, state)
}

// Put handles PUT /api/chats/{id}/view-state: the parts set in the body
// replace the stored ones; 200 with the merged state. 400 for an unknown
// field or a state out of bounds, 404 as for Get.
func (h *ViewStateHandler) Put(w http.ResponseWriter, r *http.Request) {
	user, chatID, ok := viewStateTarget(w, r)
	if !ok {
		return
	}
	var body ChatViewState
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxViewStateBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Panel != nil && body.Panel.Tabs == nil {
		// Stored as [], never null: readers iterate the tabs.
		body.Panel.Tabs = []string{}
	}
	if msg := validateViewState(body); msg != "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, msg)
		return
	}
	merged, err := h.store.Merge(r.Context(), chatID, user.ID, body)
	if !viewStateDone(w, r, err, chatID) {
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, merged)
}

// validateViewState returns why state is refused, or "".
func validateViewState(state ChatViewState) string {
	if state.Panel == nil {
		return ""
	}
	if len(state.Panel.Tabs) > maxViewStateTabs {
		return fmt.Sprintf("panel.tabs: at most %d", maxViewStateTabs)
	}
	for _, tab := range append(append([]string{}, state.Panel.Tabs...), deref(state.Panel.Active)...) {
		if tab == "" || utf8.RuneCountInString(tab) > maxViewStateTabLen {
			return fmt.Sprintf("panel: tab ids are 1 to %d characters", maxViewStateTabLen)
		}
	}
	return ""
}

func deref(s *string) []string {
	if s == nil {
		return nil
	}
	return []string{*s}
}

func viewStateTarget(w http.ResponseWriter, r *http.Request) (*auth.Claims, string, bool) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return nil, "", false
	}
	parsed, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return nil, "", false
	}
	return user, parsed.String(), true
}

func viewStateDone(w http.ResponseWriter, r *http.Request, err error, chatID string) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, store.ErrNotFound) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "chat not found")
		return false
	}
	logctx.From(r.Context()).Error("chat.view_state", "error", err, "chat_id", chatID)
	httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to save the chat's view")
	return false
}
