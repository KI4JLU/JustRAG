package chatturn

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/redisclient"
	"github.com/justrag/go-backend/internal/safego"
)

const (
	httpChat = "9be48b34-6eb8-4005-b7c1-c506be20b22d"
	httpTurn = "36e6acd2-2b47-462d-bea7-18787964d3e2"
)

type httpFake struct {
	scope         chatScope
	chatErr       error
	stateErr      error
	turn          Snapshot
	readRevisions []int64
	manualUnread  bool
}

func (f *httpFake) chat(_ context.Context, userID, chatID string) (chatScope, error) {
	if userID != "owner" || chatID != httpChat {
		return chatScope{}, ErrNotFound
	}
	return f.scope, f.chatErr
}

func (f *httpFake) list(context.Context, string, string) ([]Snapshot, error) {
	return []Snapshot{f.turn}, nil
}

func (f *httpFake) get(_ context.Context, userID, chatID, turnID string) (Snapshot, error) {
	if userID != "owner" || chatID != httpChat || turnID != httpTurn {
		return Snapshot{}, ErrNotFound
	}
	return f.turn, nil
}

func (f *httpFake) state(ctx context.Context, userID, chatID, turnID string) (Snapshot, error) {
	if f.stateErr != nil {
		return Snapshot{}, f.stateErr
	}
	return f.get(ctx, userID, chatID, turnID)
}

func (f *httpFake) cancel(ctx context.Context, userID, chatID, turnID string) (cancelState, error) {
	turn, err := f.get(ctx, userID, chatID, turnID)
	return cancelState{Status: turn.Status}, err
}

func (f *httpFake) setUnread(ctx context.Context, userID, chatID string, revision int64, unread bool, _ *int64) (int64, error) {
	if _, err := f.chat(ctx, userID, chatID); err != nil {
		return 0, err
	}
	f.manualUnread = unread
	if !unread {
		f.readRevisions = append(f.readRevisions, revision)
	}
	return 0, nil
}

func TestMarkReadValidationAndOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, user, body string
		code             int
		saved            []int64
	}{
		{"owner", "owner", `{"revision":7}`, http.StatusNoContent, []int64{7}},
		{"zero", "owner", `{"revision":0}`, http.StatusNoContent, []int64{0}},
		{"foreign", "someone else", `{"revision":7}`, http.StatusNotFound, nil},
		{"missing revision", "owner", `{}`, http.StatusBadRequest, nil},
		{"null", "owner", `{"revision":null}`, http.StatusBadRequest, nil},
		{"negative", "owner", `{"revision":-1}`, http.StatusBadRequest, nil},
		{"not an integer", "owner", `{"revision":1.5}`, http.StatusBadRequest, nil},
		{"multiple bodies", "owner", `{"revision":7}{}`, http.StatusBadRequest, nil},
		{"automatic", "owner", `{"revision":7,"manual_unread_revision":0}`, http.StatusNoContent, []int64{7}},
		{"negative manual revision", "owner", `{"revision":7,"manual_unread_revision":-1}`, http.StatusBadRequest, nil},
		{"null manual revision", "owner", `{"revision":7,"manual_unread_revision":null}`, http.StatusBadRequest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &httpFake{}
			h := NewHandler(store, nil, nil, nil, nil, nil)
			r := turnRequest(t, http.MethodPost, "/api/chats/"+httpChat+"/read", tc.user)
			r.Body = io.NopCloser(strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			h.MarkRead(w, r)
			require.Equal(t, tc.code, w.Code, w.Body.String())
			require.Equal(t, tc.saved, store.readRevisions)
		})
	}
}

func TestMarkUnreadOwnership(t *testing.T) {
	store := &httpFake{}
	h := NewHandler(store, nil, nil, nil, nil, nil)
	for _, tc := range []struct {
		user   string
		code   int
		unread bool
	}{
		{"someone else", http.StatusNotFound, false},
		{"owner", http.StatusNoContent, true},
		{"owner", http.StatusNoContent, true},
	} {
		w := httptest.NewRecorder()
		h.MarkUnread(w, turnRequest(t, http.MethodPost, "/api/chats/"+httpChat+"/unread", tc.user))
		require.Equal(t, tc.code, w.Code, w.Body.String())
		require.Equal(t, tc.unread, store.manualUnread)
		require.Empty(t, store.readRevisions)
	}
}

type kbFake struct {
	role string
}

func (*kbFake) GetKBByID(context.Context, string) (*kbaccess.KnowledgeBase, error) {
	return &kbaccess.KnowledgeBase{ID: "kb"}, nil
}

func (f *kbFake) GetKBRole(context.Context, string, string) (string, error) {
	return f.role, nil
}

func (*kbFake) IsSelfJoined(context.Context, string, string) (bool, error) {
	return false, nil
}

func turnRequest(t *testing.T, method, target, user string) *http.Request {
	t.Helper()
	ctx := auth.WithUser(t.Context(), &auth.Claims{ID: user, Role: "user"})
	req := httptest.NewRequestWithContext(ctx, method, target, nil)
	// The store fakes only accept canonical IDs.
	req.SetPathValue("id", "urn:uuid:"+httpChat)
	req.SetPathValue("turnId", strings.ToUpper(httpTurn))
	return req
}

func TestStreamResumeAndGap(t *testing.T) {
	// Oracle: the header wins over the query cursor and frames strictly
	// after it arrive in sequence. Missing or rolled-back history yields
	// a gap in place of a partial tail or a misleading terminal event.
	for _, tc := range []struct {
		name, header, after string
		frames              []frame
		want, absent        string
	}{
		{name: "header wins", header: "1", after: "0", frames: []frame{{seq: 1, data: `{"content":"one"}`}, {seq: 2, data: `{"content":"two"}`}},
			want:   "id: 2\ndata: {\"content\":\"two\"}\n\nevent: terminal\ndata: {\"status\":\"finished\",\"completionRevision\":1}\n\ndata: [DONE]\n\n",
			absent: "id: 1"},
		{name: "snapshot attach", after: "2", want: "data: [DONE]", absent: "event: gap"},
		{name: "evicted stream", header: "1", want: "event: gap", absent: "[DONE]"},
		{name: "trimmed prefix", header: "0", frames: []frame{{seq: 2, data: "2"}}, want: "event: gap", absent: "id: 2"},
		{name: "rolled-back cursor", header: "3", want: "event: gap", absent: "[DONE]"},
		{name: "missing terminal suffix", header: "1", frames: []frame{{seq: 3, data: "3"}}, want: "event: gap", absent: "id: 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, relay := testRelay(t)
			require.NoError(t, relay.append(t.Context(), httpTurn, tc.frames))
			store := &httpFake{turn: Snapshot{ID: httpTurn, Status: Finished, Cursor: 2, CompletionRevision: 1}}
			h := NewHandler(store, relay, NewRunner(t.Context(), nil, relay, nil), nil, nil, nil)
			r := turnRequest(t, http.MethodGet, "/?after="+tc.after, "owner")
			r.Header.Set("Last-Event-ID", tc.header)
			w := httptest.NewRecorder()
			h.Stream(w, r)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))
			require.Contains(t, w.Body.String(), tc.want)
			require.NotContains(t, w.Body.String(), tc.absent)
		})
	}
}

func TestTurnRoutesCheckOwnershipAndStoredPreview(t *testing.T) {
	// Oracle: owners with a saved viewer preview see viewer-safe output,
	// revoked KB viewers receive 403, and other users see 404.
	for _, tc := range []struct {
		name, user, role string
		status           int
	}{
		{name: "own preview", user: "owner", role: kbaccess.RoleOwner, status: http.StatusOK},
		{name: "view revoked", user: "owner", status: http.StatusForbidden},
		{name: "other user's chat", user: "other", role: kbaccess.RoleOwner, status: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, relay := testRelay(t)
			store := &httpFake{scope: chatScope{kbID: "kb", preview: kbaccess.RoleView},
				turn: Snapshot{ID: httpTurn, Status: Finished, Cursor: 1, Content: "answer [1]"}}
			h := NewHandler(store, relay, NewRunner(t.Context(), nil, relay, nil), &kbFake{role: tc.role}, nil,
				func(text string) string { return strings.TrimSuffix(text, " [1]") })
			require.NoError(t, relay.append(t.Context(), httpTurn, []frame{{seq: 1, data: `"public"`, withCitations: `"private"`}}))
			for _, endpoint := range []struct {
				method   string
				handler  http.HandlerFunc
				expected string
			}{
				{http.MethodGet, h.List, `"content":"answer"`},
				{http.MethodGet, h.Stream, `data: "public"`},
				{http.MethodPost, h.Cancel, `"status":"finished"`},
			} {
				w := httptest.NewRecorder()
				endpoint.handler(w, turnRequest(t, endpoint.method, "/", tc.user))
				require.Equal(t, tc.status, w.Code)
				if w.Code == http.StatusOK {
					require.Contains(t, w.Body.String(), endpoint.expected)
					require.NotContains(t, w.Body.String(), "private")
				}
			}
		})
	}
}

func TestCancelRelayNudgesOwner(t *testing.T) {
	// Oracle: a second Redis client can nudge a subscriber, without
	// relying on the database polling tick to deliver the hint.
	server, client, relay := testRelay(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	signaled, done := make(chan string, 1), make(chan struct{})
	safego.Go(func() {
		defer close(done)
		relay.listen(ctx, func(id string) { signaled <- id })
	})
	t.Cleanup(func() {
		cancel()
		getWithin(t, done)
	})
	require.Eventually(t, func() bool {
		n, err := client.PubSubNumSub(ctx, cancelChannel).Result()
		return err == nil && n[cancelChannel] == 1
	}, time.Second, 5*time.Millisecond)
	peer := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { require.NoError(t, peer.Close()) })
	require.NoError(t, NewRelay(peer).nudge(ctx, httpTurn))
	require.Equal(t, httpTurn, getWithin(t, signaled))
}

type revokedKB struct {
	kbFake
	checks int
}

func (f *revokedKB) GetKBRole(context.Context, string, string) (string, error) {
	f.checks++
	if f.checks == 1 {
		return kbaccess.RoleView, nil
	}
	return "", nil
}

func TestStreamClosesWhenKBViewIsRevoked(t *testing.T) {
	t.Parallel()
	// Oracle: a running stream stops itself after its periodic role check
	// sees the caller has lost KB view access.
	_, _, relay := testRelay(t)
	kb := &revokedKB{}
	store := &httpFake{scope: chatScope{kbID: "kb"}, turn: Snapshot{ID: httpTurn, Status: Running}}
	h := NewHandler(store, relay, NewRunner(t.Context(), nil, relay, nil), kb, nil, nil)
	req := turnRequest(t, http.MethodGet, "/", "owner")
	ctx, cancel := context.WithTimeout(req.Context(), streamPermissionPoll+3*time.Second)
	defer cancel()
	w := httptest.NewRecorder()
	h.Stream(w, req.WithContext(ctx))
	require.NoError(t, ctx.Err())
	require.Equal(t, 2, kb.checks)
	require.NotContains(t, w.Body.String(), "[DONE]")
}

func TestInitialAttachIdentifiesNewChatBeforeRelayGap(t *testing.T) {
	// Oracle: a fully missing first Redis batch still leaves the client
	// with the identifiers needed to reload the admitted turn's snapshot.
	_, _, relay := testRelay(t)
	admitted := Snapshot{ID: httpTurn, ChatID: httpChat, QuestionMessageID: "question", AnswerMessageID: "answer", Status: Running}
	state := admitted
	state.Cursor = 1
	store := &httpFake{turn: state}
	h := NewHandler(store, relay, NewRunner(t.Context(), nil, relay, nil), nil, nil, nil)
	w := httptest.NewRecorder()
	w.Header().Set("Access-Control-Allow-Origin", "https://example.test")
	h.Attach(t.Context(), w, admitted, &auth.Claims{ID: "owner"}, "")
	require.Equal(t, httpChat, w.Header().Get("X-Chat-Id"))
	require.Equal(t, httpTurn, w.Header().Get("X-Chat-Turn-Id"))
	require.Contains(t, strings.Join(w.Header().Values("Access-Control-Expose-Headers"), ","), "X-Chat-Id")
	wire := w.Body.String()
	require.Contains(t, wire, "event: admitted\n")
	require.Contains(t, wire, "\"chatId\":\""+httpChat+"\"")
	require.Contains(t, wire, "\"turnId\":\""+httpTurn+"\"")
	require.Contains(t, wire, "\"questionMessageId\":\"question\"")
	require.Contains(t, wire, "event: gap\n")
	require.Less(t, strings.Index(wire, "event: admitted"), strings.Index(wire, "event: gap"))
	require.NotContains(t, wire, "\nid:")
}

type staticSessionVersion int64

func (v staticSessionVersion) SessionVersion(context.Context, string) (int64, bool, error) {
	return int64(v), true, nil
}

func TestStreamRevalidatesSessionBeforeReplay(t *testing.T) {
	// Oracle: a stale generation cannot open SSE or replay any numbered frame.
	_, client, relay := testRelay(t)
	cache := &redisclient.Client{Client: client}
	blacklist := auth.NewBlacklist(cache.NewBlacklistAdapter(), false)
	blacklist.SetSessionVersions(auth.NewSessionVersions(staticSessionVersion(2)))
	sessions := auth.NewMiddleware("test-secret", blacklist)
	store := &httpFake{turn: Snapshot{ID: httpTurn, Status: Finished, Cursor: 1}}
	h := NewHandler(store, relay, NewRunner(t.Context(), nil, relay, nil), nil, sessions, nil)
	require.NoError(t, relay.append(t.Context(), httpTurn, []frame{{seq: 1, data: `"old privileges"`}}))
	req := turnRequest(t, http.MethodGet, "/", "owner")
	claims := auth.UserFromContext(req.Context())
	claims.ExpiresAt = time.Now().Add(time.Hour).Unix()
	claims.HasSessionVersion = true
	claims.SessionVersion = 1

	w := httptest.NewRecorder()
	h.Stream(w, req)
	require.NotEqual(t, http.StatusOK, w.Code)
	require.NotContains(t, w.Header().Get("Content-Type"), "text/event-stream")
	require.NotContains(t, w.Body.String(), "old privileges")
}

type slowReplayWriter struct {
	*httptest.ResponseRecorder
}

func (w slowReplayWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(p)
	if strings.HasPrefix(string(p), "id: 1\n") {
		time.Sleep(streamPermissionPoll)
	}
	return n, err
}

func TestStreamChecksPermissionsBetweenSlowFrames(t *testing.T) {
	t.Parallel()
	// Oracle: after a slow write crosses the poll deadline, the second frame
	// in the same Redis batch never reaches a reader whose KB access is gone.
	_, _, relay := testRelay(t)
	store := &httpFake{scope: chatScope{kbID: "kb"}, turn: Snapshot{ID: httpTurn, Status: Finished, Cursor: 2}}
	h := NewHandler(store, relay, NewRunner(t.Context(), nil, relay, nil), &revokedKB{}, nil, nil)
	require.NoError(t, relay.append(t.Context(), httpTurn, []frame{{seq: 1, data: `"one"`}, {seq: 2, data: `"two"`}}))

	w := slowReplayWriter{httptest.NewRecorder()}
	h.Stream(w, turnRequest(t, http.MethodGet, "/", "owner"))
	require.Contains(t, w.Body.String(), "id: 1\n")
	require.NotContains(t, w.Body.String(), "id: 2\n")
	require.NotContains(t, w.Body.String(), "[DONE]")
}

func TestAttachReportsAdmissionBeforeDrainOrStateFailure(t *testing.T) {
	// Oracle: an authorized POST can recover its committed IDs after drain
	// or a failed state read. A draining attachment ends after admitted.
	for _, draining := range []bool{false, true} {
		name := "state failure"
		if draining {
			name = "draining"
		}
		t.Run(name, func(t *testing.T) {
			store := &httpFake{turn: Snapshot{ID: httpTurn, Status: Finished}}
			if !draining {
				store.stateErr = errors.New("state unavailable")
			}
			runner := NewRunner(t.Context(), nil, nil, nil)
			if draining {
				require.NoError(t, runner.Shutdown(t.Context()))
			}
			h := NewHandler(store, nil, runner, nil, nil, nil)
			w := httptest.NewRecorder()
			admitted := Snapshot{ID: httpTurn, ChatID: httpChat, Status: Running}
			h.Attach(t.Context(), w, admitted, &auth.Claims{ID: "owner"}, "")
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, httpChat, w.Result().Header.Get("X-Chat-Id"))
			require.Equal(t, httpTurn, w.Result().Header.Get("X-Chat-Turn-Id"))
			require.Contains(t, w.Body.String(), "event: admitted\n")
			if draining {
				require.NotContains(t, w.Body.String(), "event: gap")
				require.NotContains(t, w.Body.String(), "[DONE]")
			}
		})
	}
}

type firstAttachmentStore struct{ httpFake }

func (s *firstAttachmentStore) list(ctx context.Context, userID, chatID string) ([]Snapshot, error) {
	s.scope.kbID = "kb"
	return s.httpFake.list(ctx, userID, chatID)
}
func (s *firstAttachmentStore) get(ctx context.Context, userID, chatID, turnID string) (Snapshot, error) {
	s.scope.kbID = "kb"
	return s.httpFake.get(ctx, userID, chatID, turnID)
}
func (s *firstAttachmentStore) state(ctx context.Context, userID, chatID, turnID string) (Snapshot, error) {
	s.scope.kbID = "kb"
	return s.httpFake.state(ctx, userID, chatID, turnID)
}

func TestTurnReadsAuthorizeFirstAttachment(t *testing.T) {
	// The first KB binding commits with the turn being read.
	for _, path := range []string{"/turns", "/turns?turnId=" + httpTurn, "/stream"} {
		t.Run(path, func(t *testing.T) {
			store := &firstAttachmentStore{httpFake{turn: Snapshot{ID: httpTurn, Status: Finished, Content: "private"}}}
			h := NewHandler(store, nil, NewRunner(t.Context(), nil, nil, nil), &kbFake{}, nil, nil)
			w := httptest.NewRecorder()
			r := turnRequest(t, http.MethodGet, path, "owner")
			if path == "/stream" {
				h.Stream(w, r)
			} else {
				h.List(w, r)
			}
			require.Equal(t, http.StatusForbidden, w.Code)
			require.NotContains(t, w.Body.String(), "private")
		})
	}
}

// Oracle: runFrom — a running turn's work starts at its dequeue, or at its
// admission when it never waited; a queued or ended turn has no work start.
func TestListGivesTheWorkStart(t *testing.T) {
	admitted := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	dequeued := admitted.Add(30 * time.Second)
	for _, tc := range []struct {
		name string
		turn Snapshot
		want string
	}{
		{"running", Snapshot{ID: httpTurn, Status: Running, StartedAt: admitted}, `"workStartedAt":"2026-12-15T09:00:00Z"`},
		{"dequeued", Snapshot{ID: httpTurn, Status: Running, StartedAt: admitted, dequeuedAt: dequeued}, `"workStartedAt":"2026-12-15T09:00:30Z"`},
		{"queued", Snapshot{ID: httpTurn, Status: Running, StartedAt: admitted, Queued: true}, ""},
		{"finished", Snapshot{ID: httpTurn, Status: Finished, StartedAt: admitted}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, relay := testRelay(t)
			store := &httpFake{scope: chatScope{kbID: "kb"}, turn: tc.turn}
			h := NewHandler(store, relay, NewRunner(t.Context(), nil, relay, nil), &kbFake{role: kbaccess.RoleOwner}, nil, func(text string) string { return text })
			w := httptest.NewRecorder()
			h.List(w, turnRequest(t, http.MethodGet, "/", "owner"))
			require.Equal(t, http.StatusOK, w.Code)
			if tc.want == "" {
				require.NotContains(t, w.Body.String(), "workStartedAt")
			} else {
				require.Contains(t, w.Body.String(), tc.want)
			}
		})
	}
}

type rolesKB struct {
	kbFake
	roles map[string]string
}

func (f *rolesKB) GetKBRole(_ context.Context, kbID, _ string) (string, error) {
	return f.roles[kbID], nil
}

func TestAgentChatCitationsFollowEveryTopic(t *testing.T) {
	t.Parallel()
	// Oracle: an agent chat without a topic shows citations only while the
	// reader may see them on every topic of its set; one topic left (no role
	// any more) hides them, as no topic at all shows them.
	for _, tc := range []struct {
		name   string
		topics []string
		roles  map[string]string
		want   bool
	}{
		{"no topics", nil, nil, true},
		{"all owned", []string{"a", "b"}, map[string]string{"a": kbaccess.RoleOwner, "b": kbaccess.RoleOwner}, true},
		{"one left", []string{"a", "b"}, map[string]string{"a": kbaccess.RoleOwner}, false},
	} {
		store := &httpFake{scope: chatScope{topics: tc.topics}}
		h := NewHandler(store, nil, nil, &rolesKB{roles: tc.roles}, nil, nil)
		got, err := h.visibility(t.Context(), streamScope{user: &auth.Claims{ID: "owner", Role: "user"}, chatID: httpChat})
		require.NoError(t, err, tc.name)
		require.Equal(t, tc.want, got, tc.name)
	}
}
