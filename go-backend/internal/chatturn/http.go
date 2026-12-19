package chatturn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
)

const (
	streamPoll           = 250 * time.Millisecond
	streamPermissionPoll = 3 * time.Second
	streamStatePoll      = time.Second
)

var (
	errForbidden                 = errors.New("knowledge base access required")
	errCitationVisibilityChanged = errors.New("chat turn citation visibility changed")
)

type httpStore interface {
	setUnread(ctx context.Context, userID, chatID string, revision int64, unread bool, observedManualRevision *int64) (int64, error)
	chat(ctx context.Context, userID, chatID string) (chatScope, error)
	list(ctx context.Context, userID, chatID string) ([]Snapshot, error)
	get(ctx context.Context, userID, chatID, turnID string) (Snapshot, error)
	state(ctx context.Context, userID, chatID, turnID string) (Snapshot, error)
	cancel(ctx context.Context, userID, chatID, turnID string) (cancelState, error)
}

type httpRelay interface {
	read(ctx context.Context, turnID string, after int64, block time.Duration) ([]frame, error)
	nudge(ctx context.Context, turnID string) error
}

// Handler serves the caller's snapshots, replay stream, and cancellation.
type Handler struct {
	store      httpStore
	relay      httpRelay
	runner     *Runner
	kb         kbaccess.KBStore
	sessions   *auth.Middleware
	redactText func(string) string
}

// NewHandler shares the runner's storage and uses the KB permission ladder
// for every access check. redactText removes attribution from snapshot text.
func NewHandler(store httpStore, relay httpRelay, runner *Runner, kb kbaccess.KBStore, sessions *auth.Middleware, redactText func(string) string) *Handler {
	return &Handler{store: store, relay: relay, runner: runner, kb: kb, sessions: sessions, redactText: redactText}
}

// WriteAdmissionError writes a busy or concurrency limit response. It returns
// false for errors whose response depends on the admission caller.
func WriteAdmissionError(ctx context.Context, w http.ResponseWriter, err error) bool {
	var busy *BusyError
	var limit *LimitError
	switch {
	case errors.As(err, &busy):
		httputil.WriteJSONCtx(ctx, w, http.StatusConflict, struct {
			Error         string `json:"error"`
			Code          string `json:"code"`
			RunningTurnID string `json:"runningTurnId"`
		}{busy.Error(), "chat_turn_busy", busy.TurnID})
	case errors.As(err, &limit):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusTooManyRequests, "chat_turn_limit", limit.Error())
	default:
		return false
	}
	return true
}

type streamScope struct {
	user           *auth.Claims
	chatID, turnID string
	preview        string
}

func parseScope(w http.ResponseWriter, r *http.Request, turn bool) (streamScope, bool) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return streamScope{}, false
	}
	chatID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "chat not found")
		return streamScope{}, false
	}
	scope := streamScope{user: user, chatID: chatID.String()}
	if turn {
		turnID, err := uuid.Parse(r.PathValue("turnId"))
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "chat turn not found")
			return streamScope{}, false
		}
		scope.turnID = turnID.String()
	}
	return scope, true
}

func (h *Handler) visibility(ctx context.Context, scope streamScope) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	chat, err := h.store.chat(ctx, scope.user.ID, scope.chatID)
	if err != nil {
		return false, err
	}
	if chat.kbID == "" {
		// An agent chat's sources come from the topics of its set: their
		// citations show only while the reader may see them on every one,
		// as now, not as when the turn ran.
		for _, kbID := range chat.topics {
			access, err := kbaccess.ResolveChatAccess(ctx, h.kb, kbID, scope.user.ID, scope.user.Role, "")
			if err != nil {
				return false, fmt.Errorf("resolve agent chat topic access: %w", err)
			}
			if access == nil || !kbaccess.AtLeast(access.Role, kbaccess.RoleView) || !access.Capabilities().SeeCitations {
				return false, nil
			}
		}
		return true, nil
	}
	access, err := kbaccess.ResolveChatAccess(ctx, h.kb, chat.kbID, scope.user.ID, scope.user.Role, chat.preview)
	if err != nil {
		return false, fmt.Errorf("resolve chat turn knowledge base access: %w", err)
	}
	if access == nil {
		return false, ErrNotFound
	}
	access = access.WithPreview(scope.preview)
	if !kbaccess.AtLeast(access.Role, kbaccess.RoleView) {
		return false, errForbidden
	}
	return access.Capabilities().SeeCitations, nil
}

func writeTurnError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "chat or turn not found")
	case errors.Is(err, errForbidden):
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, err.Error())
	default:
		logctx.From(ctx).Error("chatturn: request failed", "error", err)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "chat turn request failed")
	}
}

// CheckOwnerAccess revalidates the turn owner's session and access to the
// chat during generation, including the chat's stored preview role.
func (h *Handler) CheckOwnerAccess(ctx context.Context, user *auth.Claims, chatID string) error {
	_, err := h.streamVisibility(ctx, streamScope{user: user, chatID: chatID})
	if errors.Is(err, auth.ErrSessionDenied) || errors.Is(err, ErrNotFound) || errors.Is(err, errForbidden) {
		return fmt.Errorf("%w: %w", ErrAccessDenied, err)
	}
	return err
}

// CheckChatView authorizes the chat before an early capacity response.
func (h *Handler) CheckChatView(ctx context.Context, w http.ResponseWriter, user *auth.Claims, chatID string) bool {
	_, ok := h.CheckChatCitations(ctx, w, user, chatID)
	return ok
}

// CheckChatCitations authorizes an owned chat and reports its current citation visibility.
func (h *Handler) CheckChatCitations(ctx context.Context, w http.ResponseWriter, user *auth.Claims, chatID string) (citations, ok bool) {
	citations, err := h.visibility(ctx, streamScope{user: user, chatID: chatID})
	if err != nil {
		writeTurnError(ctx, w, err)
		return false, false
	}
	return citations, true
}

// List returns the chat's turn snapshots, optionally scoped to one turn by turnId.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	scope, ok := parseScope(w, r, false)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	// Load the owner-scoped snapshots before checking the binding. A turn
	// committed with a first KB attachment then always sees its KB checked.
	var turns []Snapshot
	var readErr error
	if id := r.URL.Query().Get("turnId"); id != "" {
		parsed, err := uuid.Parse(id)
		if err != nil {
			readErr = ErrNotFound
		} else {
			var snapshot Snapshot
			snapshot, readErr = h.store.get(ctx, scope.user.ID, scope.chatID, parsed.String())
			turns = []Snapshot{snapshot}
		}
	} else {
		turns, readErr = h.store.list(ctx, scope.user.ID, scope.chatID)
	}
	citations, err := h.visibility(ctx, scope)
	if err != nil {
		writeTurnError(ctx, w, err)
		return
	}
	if readErr != nil {
		writeTurnError(ctx, w, readErr)
		return
	}
	if !citations {
		for i := range turns {
			if turns[i].projectedContent != nil {
				turns[i].Content = *turns[i].projectedContent
			} else {
				turns[i].Content = h.redactText(turns[i].Content)
			}
		}
	}
	for i := range turns {
		if turns[i].Status == Running && !turns[i].Queued {
			from := turns[i].runFrom()
			turns[i].WorkStartedAt = &from
		}
		if a := turns[i].AGUI; a != nil {
			state := *a
			if !citations {
				state = state.WithoutArguments()
			}
			turns[i].StateSnapshot = state.Snapshot(string(turns[i].Status), string(turns[i].Reason), turns[i].ApprovalPending)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, turns)
}

// Cancel persists intent before nudging local and remote owners.
func (h *Handler) Cancel(w http.ResponseWriter, r *http.Request) {
	scope, ok := parseScope(w, r, true)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	if _, err := h.visibility(ctx, scope); err != nil {
		writeTurnError(ctx, w, err)
		return
	}
	state, err := h.store.cancel(ctx, scope.user.ID, scope.chatID, scope.turnID)
	if err != nil {
		writeTurnError(ctx, w, err)
		return
	}
	if state.Status == Running {
		h.runner.nudge(scope.turnID)
		pubCtx, cancelPub := context.WithTimeout(ctx, redisTimeout)
		defer cancelPub()
		if err := h.relay.nudge(pubCtx, scope.turnID); err != nil {
			logctx.From(ctx).Warn("chatturn: nudge after cancel", "error", err, "turn_id", scope.turnID)
		}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, state)
}

// Stream attaches to the turn after Last-Event-ID, or after the optional
// snapshot cursor when opening a fresh connection.
func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	scope, ok := parseScope(w, r, true)
	if !ok {
		return
	}
	cursor, err := requestedCursor(r)
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid chat turn cursor")
		return
	}
	h.attach(r.Context(), w, scope, cursor, nil)
}

// Attach opens the POST's first attachment through the same permission
// checks and replay loop as the GET stream.
func (h *Handler) Attach(ctx context.Context, w http.ResponseWriter, turn Snapshot, user *auth.Claims, preview string) {
	h.attach(ctx, w, streamScope{user: user, chatID: turn.ChatID, turnID: turn.ID, preview: preview}, 0, &turn)
}

func (h *Handler) attach(ctx context.Context, w http.ResponseWriter, scope streamScope, cursor int64, initial *Snapshot) {
	// A GET must establish that this turn exists before resolving the chat's
	// KB: a first attachment and its turn can commit together. For a POST,
	// admission already committed the turn before entering Attach.
	var state Snapshot
	var stateErr error
	if initial == nil {
		state, stateErr = h.state(ctx, scope)
	}
	nextPermission := time.Now().Add(streamPermissionPoll)
	citations, err := h.streamVisibility(ctx, scope)
	if err != nil {
		writeTurnError(ctx, w, err)
		return
	}

	var stream *httputil.SSEStream
	if initial != nil {
		w.Header().Set("X-Chat-Id", initial.ChatID)
		w.Header().Set("X-Chat-Turn-Id", initial.ID)
		if initial.Queued {
			w.Header().Set("X-Chat-Turn-Queued", "true")
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "" {
			w.Header().Add("Access-Control-Expose-Headers", "X-Chat-Id, X-Chat-Turn-Id, X-Chat-Turn-Queued")
		}
		stream = httputil.StartSSEWithInterval(ctx, w, 0)
		defer stream.Stop()
		if initial.AGUI != nil {
			if err := writeSSE(stream, ": open\n\n"); err != nil {
				return
			}
		} else if err := sendAdmission(stream, *initial); err != nil {
			return
		}
	}
	select {
	case <-h.runner.draining:
		if initial == nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusServiceUnavailable, ErrDraining.Error())
		}
		return
	default:
	}
	if initial != nil {
		state, stateErr = h.state(ctx, scope)
	}
	if stateErr != nil {
		if initial == nil {
			writeTurnError(ctx, w, stateErr)
		} else if ctx.Err() == nil {
			select {
			case <-h.runner.draining:
			default:
				logctx.From(ctx).Warn("chatturn: read state after admission", "turn_id", scope.turnID, "error", stateErr)
				_ = sendGap(stream)
			}
		}
		return
	}
	if stream == nil {
		stream = httputil.StartSSEWithInterval(ctx, w, 0)
		defer stream.Stop()
		stream.Flush()
	}
	err = h.tail(ctx, stream, scope, state, cursor, citations, nextPermission, initial != nil && initial.Queued)
	if errors.Is(err, errCitationVisibilityChanged) {
		err = sendGap(stream)
	}
	if err != nil && ctx.Err() == nil {
		logctx.From(ctx).Debug("chatturn: stream ended", "turn_id", scope.turnID, "error", err)
	}
}

func requestedCursor(r *http.Request) (int64, error) {
	value := r.Header.Get("Last-Event-ID")
	if value == "" {
		value = r.URL.Query().Get("after")
	}
	if value == "" {
		return 0, nil
	}
	cursor, err := strconv.ParseUint(value, 10, 63)
	if err != nil {
		return 0, fmt.Errorf("parse chat turn cursor: %w", err)
	}
	return int64(cursor), nil
}

func (h *Handler) state(ctx context.Context, scope streamScope) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	return h.store.state(ctx, scope.user.ID, scope.chatID, scope.turnID)
}

// admittedQueued reports that the admitted event already announced the queue.
func (h *Handler) tail(ctx context.Context, w *httputil.SSEStream, scope streamScope, state Snapshot, cursor int64, citations bool, nextPermission time.Time, admittedQueued bool) error {
	poll := time.NewTicker(streamPoll)
	defer poll.Stop()
	nextState := time.Now().Add(streamStatePoll)
	nextPing := time.Now().Add(httputil.SSEHeartbeatInterval)
	checkPermission := func(now time.Time) error {
		if now.Before(nextPermission) {
			return nil
		}
		current, err := h.streamVisibility(ctx, scope)
		if err != nil {
			return err
		}
		if current != citations {
			return errCitationVisibilityChanged
		}
		nextPermission = now.Add(streamPermissionPoll)
		return nil
	}
	// AG-UI clients reject any event before RUN_STARTED, so only the chat
	// wire announces the queue; agent clients read the snapshot or header.
	announced := (state.Queued || admittedQueued) && state.AGUI == nil
	if announced && state.Queued {
		if err := sendQueued(w, true); err != nil {
			return err
		}
	}
	announceStart := func() error {
		if !announced {
			return nil
		}
		announced = false
		return sendQueued(w, false)
	}
	// The turn may have started between admission and this first read.
	if !state.Queued && state.Status == Running {
		if err := announceStart(); err != nil {
			return err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.runner.draining:
			return nil
		default:
		}

		now := time.Now()
		if err := checkPermission(now); err != nil {
			return err
		}
		if (state.Status == Running || state.PostResponsePending) && !now.Before(nextState) {
			var err error
			state, err = h.state(ctx, scope)
			if err != nil {
				return err
			}
			// A queued turn that settles without starting gets no start event.
			if !state.Queued && state.Status == Running {
				if err := announceStart(); err != nil {
					return err
				}
			}
			nextState = now.Add(streamStatePoll)
		}
		terminal := state.Status != Running && !state.PostResponsePending
		if terminal && state.AGUI != nil && cursor >= state.Cursor {
			// The turn may have added a topic since the last permission check
			// (an agent's search): its approval arguments go out only as
			// the reader may see them now.
			if citations {
				visible, err := h.visibility(ctx, scope)
				citations = err == nil && visible
			}
			return sendAgentTerminal(w, state, cursor, citations)
		}
		if terminal {
			switch {
			case cursor == state.Cursor:
				return sendTerminal(w, state)
			case cursor > state.Cursor:
				// A sweep can discard frames that were live but never made
				// it to the last durable checkpoint.
				return sendGap(w)
			}
		}

		if cursor >= agentTerminalCursor {
			return sendGap(w)
		}
		frames, err := h.read(ctx, scope.turnID, cursor)
		if err != nil || len(frames) == 0 && cursor < state.Cursor {
			return sendGap(w)
		}
		for _, f := range frames {
			if terminal && f.seq > state.Cursor {
				if cursor < state.Cursor {
					return sendGap(w)
				}
				break
			}
			if f.gap || f.seq != cursor+1 {
				return sendGap(w)
			}
			if err := checkPermission(time.Now()); err != nil {
				return err
			}
			// Work frames prove the start even before the next state poll.
			if err := announceStart(); err != nil {
				return err
			}
			if err := sendFrame(w, f, citations); err != nil {
				return err
			}
			cursor = f.seq
		}
		if len(frames) > 0 {
			nextPing = now.Add(httputil.SSEHeartbeatInterval)
			continue
		}
		if !now.Before(nextPing) {
			if err := writeSSE(w, ": ping\n\n"); err != nil {
				return err
			}
			nextPing = now.Add(httputil.SSEHeartbeatInterval)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.runner.draining:
			return nil
		case <-poll.C:
		}
	}
}

func (h *Handler) streamVisibility(ctx context.Context, scope streamScope) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	if h.sessions != nil {
		if err := h.sessions.RevalidateSession(ctx, scope.user); err != nil {
			return false, fmt.Errorf("recheck chat turn session: %w", err)
		}
	}
	return h.visibility(ctx, scope)
}

func (h *Handler) read(ctx context.Context, turnID string, after int64) ([]frame, error) {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	// Nonblocking XREAD leaves the shared Redis pool available while an
	// attach waits for a silent model or a slow browser.
	return h.relay.read(ctx, turnID, after, -1)
}

func sendFrame(w *httputil.SSEStream, f frame, citations bool) error {
	data := f.data
	if citations && f.withCitations != "" {
		data = f.withCitations
	}
	if data == "" || data == omitCitedPayload {
		return nil
	}
	return writeSSE(w, "id: "+strconv.FormatInt(f.seq, 10)+"\ndata: "+data+"\n\n")
}

func sendAdmission(w *httputil.SSEStream, turn Snapshot) error {
	data, err := json.Marshal(struct {
		ChatID            string `json:"chatId"`
		TurnID            string `json:"turnId"`
		QuestionMessageID string `json:"questionMessageId"`
		AnswerMessageID   string `json:"answerMessageId"`
		Status            Status `json:"status"`
		Queued            bool   `json:"queued,omitempty"`
	}{turn.ChatID, turn.ID, turn.QuestionMessageID, turn.AnswerMessageID, turn.Status, turn.Queued})
	if err != nil {
		return fmt.Errorf("encode chat turn admission: %w", err)
	}
	return writeSSE(w, ": open\n\nevent: admitted\ndata: "+string(data)+"\n\n")
}

// sendQueued reports a queued chat turn and, before its first work frame,
// its start. Only the chat wire sends it; see tail.
func sendQueued(w *httputil.SSEStream, queued bool) error {
	return writeSSE(w, "event: queued\ndata: {\"queued\":"+strconv.FormatBool(queued)+"}\n\n")
}

func sendGap(w *httputil.SSEStream) error {
	return writeSSE(w, "event: gap\ndata: {\"reloadSnapshot\":true}\n\n")
}

// Terminal events are synthesized from the committed snapshot. Reserve a
// separate range so they cannot reuse IDs from a lost, uncheckpointed batch.
const agentTerminalCursor = int64(1 << 52)

func sendAgentTerminal(w *httputil.SSEStream, state Snapshot, cursor int64, citations bool) error {
	if cursor > state.Cursor && cursor < agentTerminalCursor || state.FinishedAt == nil {
		return sendGap(w)
	}
	replay := *state.AGUI
	if !citations {
		replay = replay.WithoutArguments()
	}
	events := replay.Terminal(state.ChatID, state.AnswerMessageID, string(state.Status), string(state.Reason), *state.FinishedAt)
	if cursor >= agentTerminalCursor+int64(len(events)) {
		return sendGap(w)
	}
	for i, event := range events {
		seq := agentTerminalCursor + int64(i)
		if seq <= cursor {
			continue
		}
		data, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("encode AG-UI terminal event: %w", err)
		}
		if err := sendFrame(w, frame{seq: seq, data: string(data)}, false); err != nil {
			return err
		}
	}
	return nil
}

func sendTerminal(w *httputil.SSEStream, state Snapshot) error {
	data, err := json.Marshal(struct {
		Status             Status `json:"status"`
		Reason             Reason `json:"reason,omitempty"`
		CompletionRevision int64  `json:"completionRevision"`
	}{state.Status, state.Reason, state.CompletionRevision})
	if err != nil {
		return fmt.Errorf("encode chat turn terminal state: %w", err)
	}
	return writeSSE(w, "event: terminal\ndata: "+string(data)+"\n\ndata: [DONE]\n\n")
}

func writeSSE(w *httputil.SSEStream, payload string) error {
	if _, err := w.Write([]byte(payload)); err != nil {
		return fmt.Errorf("write chat turn SSE: %w", err)
	}
	w.Flush()
	return nil
}
