//go:build integration

package chatturn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/safego"
)

func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("chat turn integration tests require DB_* pointing to an isolated database")
	}
	dsn := url.URL{Scheme: "postgres", Host: net.JoinHostPort(host, port), Path: "/" + name,
		User: url.UserPassword(os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD"))}
	pool, err := pgxpool.New(t.Context(), dsn.String())
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pool.Ping(t.Context()))
	return pool
}

type testMessages struct{}

func (testMessages) InsertTurnPlaceholder(ctx context.Context, tx pgx.Tx, chatID, questionID string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO messages (chat_id, role, content, parent_message_id, turn_status)
		VALUES ($1, 'ai', '', $2, 'running') RETURNING id::text`, chatID, questionID).Scan(&id)
	return id, err
}

func seedUser(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `INSERT INTO users (username, password_hash)
		VALUES ($1, 'test only') RETURNING id::text`, "chatturn-"+uuid.NewString()).Scan(&id)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
		require.NoError(t, err)
	})
	return id
}

func seedChat(t *testing.T, pool *pgxpool.Pool, userID string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `INSERT INTO chats (user_id) VALUES ($1) RETURNING id::text`, userID).Scan(&id)
	require.NoError(t, err)
	return id
}

func storedAdmission(userID, chatID, requestID string) Admission {
	return Admission{UserID: userID, ChatID: chatID, ClientRequestID: requestID, Kind: RAG,
		InsertQuestion: func(ctx context.Context, tx pgx.Tx, id string) (string, error) {
			var messageID string
			err := tx.QueryRow(ctx, `INSERT INTO messages (chat_id, role, content)
				VALUES ($1, 'user', 'question') RETURNING id::text`, id).Scan(&messageID)
			return messageID, err
		},
	}
}

func TestPGAdmissionConcurrency(t *testing.T) {
	// Oracle: racing connections produce one pair of messages per new
	// turn, keep one turn per chat, queue turns over the user's limit, and
	// return the same ID for a replayed token.
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	for _, tc := range []struct {
		name      string
		sameChat  bool
		sameToken bool
		limit     int
		created   int
		queued    int
	}{
		{name: "one turn per chat", sameChat: true, limit: 3, created: 1},
		{name: "two turns per user, the rest queued", limit: 2, created: 8, queued: 6},
		{name: "dedupe before either limit", sameChat: true, sameToken: true, limit: 1, created: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := seedUser(t, pool)
			const callers = 8
			type result struct {
				turn  Snapshot
				owner lease
				err   error
			}
			start := make(chan struct{})
			results := make(chan result, callers)
			in := make([]Admission, 0, callers)
			chatID := seedChat(t, pool, user)
			for i := range callers {
				if i > 0 && !tc.sameChat {
					chatID = seedChat(t, pool, user)
				}
				token := fmt.Sprintf("request-%d", i)
				if tc.sameToken {
					token = "request"
				}
				in = append(in, storedAdmission(user, chatID, token))
			}
			for _, req := range in {
				safego.Go(func() {
					<-start
					turn, owner, err := store.admit(t.Context(), req, tc.limit, time.Minute)
					results <- result{turn, owner, err}
				})
			}
			close(start)
			created := make(map[string]bool)
			var busy, deduped []string
			limited, queued := 0, 0
			for range callers {
				res := getWithin(t, results)
				var chatBusy *BusyError
				var userLimit *LimitError
				switch {
				case errors.As(res.err, &chatBusy):
					busy = append(busy, chatBusy.TurnID)
				case errors.As(res.err, &userLimit):
					limited++
				default:
					require.NoError(t, res.err)
					if res.owner.id != "" {
						created[res.turn.ID] = true
						if res.turn.Queued {
							queued++
						}
						require.Equal(t, time.Minute, res.turn.DeadlineAt.Sub(res.turn.StartedAt))
					} else {
						deduped = append(deduped, res.turn.ID)
					}
				}
			}
			require.Len(t, created, tc.created)
			for _, id := range append(busy, deduped...) {
				require.True(t, created[id])
			}
			switch {
			case tc.sameToken:
				require.Len(t, deduped, callers-1)
			case tc.sameChat:
				require.Len(t, busy, callers-1)
			}
			require.Zero(t, limited)
			require.Equal(t, tc.queued, queued)
			var messages int
			err := pool.QueryRow(t.Context(), `SELECT count(*) FROM messages m JOIN chats c ON c.id = m.chat_id
				WHERE c.user_id = $1`, user).Scan(&messages)
			require.NoError(t, err)
			require.Equal(t, 2*tc.created, messages)
		})
	}
}

func TestPGAdmissionRollbackAndRegenerate(t *testing.T) {
	// Oracle: an insert failure rolls back the new chat and question. A
	// retry can then create a chat, and a regenerate reuses its question.
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	ctx := t.Context()
	user := seedUser(t, pool)
	in := storedAdmission(user, "", "first")
	in.CreateChat = func(ctx context.Context, tx pgx.Tx) (string, error) {
		var id string
		err := tx.QueryRow(ctx, `INSERT INTO chats (user_id) VALUES ($1) RETURNING id::text`, user).Scan(&id)
		return id, err
	}
	insert := in.InsertQuestion
	failure := errors.New("attachment write failed")
	in.InsertQuestion = func(ctx context.Context, tx pgx.Tx, id string) (string, error) {
		questionID, err := insert(ctx, tx, id)
		if err != nil {
			return "", err
		}
		return questionID, failure
	}
	_, _, err := store.admit(ctx, in, 2, time.Minute)
	require.ErrorIs(t, err, failure)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM chats WHERE user_id = $1`, user).Scan(&count))
	require.Zero(t, count)

	in.InsertQuestion = insert
	first, owner, err := store.admit(ctx, in, 2, time.Minute)
	require.NoError(t, err)
	_, settleErr := store.settle(ctx, owner, progress{}, ending{status: Finished})
	require.NoError(t, settleErr)
	regen, secondOwner, err := store.admit(ctx, Admission{
		UserID: user, ChatID: first.ChatID, ClientRequestID: "regen", Kind: RAG,
		RegenerateQuestionID: first.QuestionMessageID,
	}, 2, time.Minute)
	require.NoError(t, err)
	require.Equal(t, first.QuestionMessageID, regen.QuestionMessageID)
	require.NotEqual(t, first.AnswerMessageID, regen.AnswerMessageID)
	_, settleErr = store.settle(ctx, secondOwner, progress{cursor: 1, content: "second"}, ending{status: Finished})
	require.NoError(t, settleErr)
	turns, err := store.list(ctx, user, first.ChatID)
	require.NoError(t, err)
	require.Len(t, turns, 2)
	require.EqualValues(t, 2, turns[0].CompletionRevision)
	require.EqualValues(t, 1, turns[1].CompletionRevision)
	require.Equal(t, "second", turns[0].Content)
}

func TestPGCheckpointFenceAndSweep(t *testing.T) {
	// Oracle: a checkpoint atomically exposes its text and cursor. Another
	// owner or an expired lease cannot overwrite either, and sweeping
	// preserves the pair while completing the turn once.
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	ctx := t.Context()
	user := seedUser(t, pool)
	for _, cancelled := range []bool{false, true} {
		chatID := seedChat(t, pool, user)
		turn, owner, err := store.admit(ctx, storedAdmission(user, chatID, fmt.Sprint(cancelled)), 2, time.Minute)
		require.NoError(t, err)
		p := progress{cursor: 3, content: "partial"}
		_, err = store.checkpoint(ctx, owner, p)
		require.NoError(t, err)
		current, err := store.get(ctx, user, chatID, turn.ID)
		require.NoError(t, err)
		require.Equal(t, p, progress{cursor: current.Cursor, content: current.Content})

		bad := progress{cursor: 4, content: "stale"}
		_, err = store.checkpoint(ctx, lease{id: owner.id, token: uuid.NewString()}, bad)
		require.ErrorIs(t, err, errLeaseLost)
		if cancelled {
			_, err = store.cancel(ctx, user, chatID, turn.ID)
			require.NoError(t, err)
		}
		saveWork(t, pool, chatID)
		_, err = pool.Exec(ctx, `UPDATE chat_turns SET lease_until = now() - interval '1 second' WHERE id = $1`, turn.ID)
		require.NoError(t, err)
		_, err = store.checkpoint(ctx, owner, bad)
		require.ErrorIs(t, err, errLeaseLost)
		_, settleErr := store.settle(ctx, owner, bad, ending{status: Finished})
		require.ErrorIs(t, settleErr, errLeaseLost)

		want := StateChange{UserID: user, ChatID: chatID, TurnID: turn.ID, Status: Failed, CompletionRevision: 1}
		if cancelled {
			want.Status = Stopped
		}
		swept, err := store.sweep(ctx)
		require.NoError(t, err)
		require.Contains(t, swept, want)
		swept, err = store.sweep(ctx)
		require.NoError(t, err)
		require.NotContains(t, swept, want)
		got, err := store.get(ctx, user, chatID, turn.ID)
		require.NoError(t, err)
		require.Equal(t, p, progress{cursor: got.Cursor, content: got.Content})
		require.Equal(t, want.Status, got.Status)
		if cancelled {
			require.Empty(t, got.Reason)
		} else {
			require.Equal(t, Interrupted, got.Reason)
		}
		require.EqualValues(t, 1, got.CompletionRevision)
		// Only a failed answer is retried.
		require.Equal(t, !cancelled, workSaved(t, pool, chatID))
	}
}

func saveWork(t *testing.T, pool *pgxpool.Pool, chatID string) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `INSERT INTO harness_plugin_events(chat_id, actor, kind, details) SELECT $1, 'a', k, '{}' FROM unnest($2::text[]) k`, chatID, append([]string{"kept"}, savedWorkKinds...))
	require.NoError(t, err)
}

// workSaved reports whether the saved work is there; other rows always stay.
func workSaved(t *testing.T, pool *pgxpool.Pool, chatID string) bool {
	t.Helper()
	var kinds []string
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT array_agg(kind ORDER BY kind) FROM harness_plugin_events WHERE chat_id = $1`, chatID).Scan(&kinds))
	if slices.Equal(kinds, []string{"kept"}) {
		return false
	}
	require.ElementsMatch(t, append([]string{"kept"}, savedWorkKinds...), kinds)
	return true
}

func TestPGCancelVersusCommit(t *testing.T) {
	// Oracle: whichever UPDATE obtains the row first defines the result.
	// An accepted cancellation wins over finalization and freezes its
	// timestamp; cancellation after completion changes neither timestamp
	// nor terminal state.
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	ctx := t.Context()
	user := seedUser(t, pool)
	for _, ordering := range []string{"cancel first", "finish first", "race"} {
		t.Run(ordering, func(t *testing.T) {
			chatID := seedChat(t, pool, user)
			turn, owner, err := store.admit(ctx, storedAdmission(user, chatID, ordering), 2, time.Minute)
			require.NoError(t, err)
			saveWork(t, pool, chatID)
			var cancelErr, settleErr error
			var requested cancelState
			request := func() { requested, cancelErr = store.cancel(ctx, user, chatID, turn.ID) }
			settle := func() {
				_, settleErr = store.settle(ctx, owner, progress{cursor: 1, content: "partial"}, ending{
					status: Finished,
					answer: func(ctx context.Context, tx pgx.Tx, id string) error {
						_, err := tx.Exec(ctx, `UPDATE messages SET content = 'answer', reasoning = 'complete' WHERE id = $1`, id)
						return err
					},
				})
			}
			switch ordering {
			case "cancel first":
				request()
				settle()
			case "finish first":
				settle()
				request()
			default:
				var work sync.WaitGroup
				start := make(chan struct{})
				for _, fn := range []func(){request, settle} {
					work.Add(1)
					safego.Go(func() {
						defer work.Done()
						<-start
						fn()
					})
				}
				close(start)
				work.Wait()
			}
			require.NoError(t, cancelErr)
			require.NoError(t, settleErr)
			got, err := store.get(ctx, user, chatID, turn.ID)
			require.NoError(t, err)
			require.Equal(t, got.Status != Stopped, workSaved(t, pool, chatID))
			switch requested.Status {
			case Running:
				require.NotNil(t, requested.CancelRequestedAt)
				require.Equal(t, Stopped, got.Status)
			case Finished:
				require.Nil(t, requested.CancelRequestedAt)
				require.Equal(t, Finished, got.Status)
			default:
				t.Fatalf("unexpected cancel response: %+v", requested)
			}
			again, err := store.cancel(ctx, user, chatID, turn.ID)
			require.NoError(t, err)
			require.Equal(t, got.Status, again.Status)
			require.Equal(t, requested.CancelRequestedAt, again.CancelRequestedAt)
			var reasoning *string
			require.NoError(t, pool.QueryRow(ctx, `SELECT reasoning FROM messages WHERE id = $1`, got.AnswerMessageID).Scan(&reasoning))
			if got.Status == Finished {
				require.Equal(t, "answer", got.Content)
				require.Equal(t, "complete", *reasoning)
			} else {
				require.Equal(t, "partial", got.Content)
				require.Nil(t, reasoning)
			}
			require.EqualValues(t, 1, got.Cursor)
		})
	}
}

func TestPGDelayedReadPreservesNewerManualUnread(t *testing.T) {
	ctx := t.Context()
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	userID := seedUser(t, pool)
	chatID := seedChat(t, pool, userID)
	handler := NewHandler(store, nil, nil, nil, nil, nil)

	finish := func(requestID string) {
		t.Helper()
		_, owner, err := store.admit(ctx, storedAdmission(userID, chatID, requestID), 2, time.Minute)
		require.NoError(t, err)
		_, err = store.settle(ctx, owner, progress{}, ending{status: Finished})
		require.NoError(t, err)
	}
	write := func(action, body string) *httptest.ResponseRecorder {
		t.Helper()
		path := "/api/chats/" + chatID + "/" + action
		r := httptest.NewRequestWithContext(auth.WithUser(ctx, &auth.Claims{ID: userID}), http.MethodPost, path, strings.NewReader(body))
		r.SetPathValue("id", chatID)
		w := httptest.NewRecorder()
		if action == "read" {
			handler.MarkRead(w, r)
		} else {
			handler.MarkUnread(w, r)
		}
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
		return w
	}
	check := func(seq, manualRevision int64, unread bool) {
		t.Helper()
		state, err := ReadHistoryEvent(ctx, pool, userID, chatID)
		require.NoError(t, err)
		require.Equal(t, seq, state.Seq)
		require.Equal(t, manualRevision, state.ManualUnreadRevision)
		require.Equal(t, unread, state.Unread)
		require.Equal(t, unread, state.ManualUnread)
	}

	finish("c1")
	const receipt = `{"revision":1,"manual_unread_revision":0}`
	write("read", receipt)
	check(3, 0, false)
	require.Equal(t, "1", write("unread", "").Header().Get("X-Chat-Manual-Unread-Revision"))
	check(4, 1, true)
	require.Equal(t, "1", write("read", receipt).Header().Get("X-Chat-Manual-Unread-Revision"))
	check(4, 1, true)

	finish("c2")
	write("read", `{"revision":2,"manual_unread_revision":0}`)
	check(7, 1, true) // The stale receipt still advanced the completion read revision.
	write("read", `{"revision":0}`)
	check(8, 2, false) // Explicit menu actions always clear the flag.
	write("unread", "")
	require.Equal(t, "4", write("read", `{"revision":0,"manual_unread_revision":3}`).Header().Get("X-Chat-Manual-Unread-Revision"))
	check(10, 4, false)
}

func TestPGStateChangeHookFiresAfterCommit(t *testing.T) {
	// Oracle: a separate connection already sees the matching turn and
	// message status inside every callback. Retries and rollbacks emit
	// nothing. Owner settlement and sweep both notify.
	pool := integrationPool(t)
	var changes []StateChange
	store := NewStore(pool, testMessages{}, StateChangeFunc(func(ctx context.Context, change StateChange) {
		var turnStatus, messageStatus Status
		var revision int64
		err := pool.QueryRow(ctx, `SELECT t.status, m.turn_status, t.completion_revision
			FROM chat_turns t JOIN messages m ON m.id = t.answer_message_id
			WHERE t.id = $1 AND t.chat_id = $2 AND t.user_id = $3`,
			change.TurnID, change.ChatID, change.UserID).Scan(&turnStatus, &messageStatus, &revision)
		require.NoError(t, err)
		require.Equal(t, change.Status, turnStatus)
		require.Equal(t, change.Status, messageStatus)
		require.Equal(t, change.CompletionRevision, revision)
		changes = append(changes, change)
	}))

	ctx := t.Context()
	userID := seedUser(t, pool)
	first := storedAdmission(userID, seedChat(t, pool, userID), "finished")
	one, owner, err := store.admit(ctx, first, 3, time.Minute)
	require.NoError(t, err)
	_, _, err = store.admit(ctx, first, 3, time.Minute)
	require.NoError(t, err)
	rollback := errors.New("injected settlement rollback")
	_, err = store.settle(ctx, owner, progress{}, ending{status: Finished, answer: func(context.Context, pgx.Tx, string) error {
		return rollback
	}})
	require.ErrorIs(t, err, rollback)
	_, err = store.settle(ctx, owner, progress{}, ending{status: Finished})
	require.NoError(t, err)

	two, _, err := store.admit(ctx, storedAdmission(userID, seedChat(t, pool, userID), "expired"), 3, time.Minute)
	require.NoError(t, err)
	three, _, err := store.admit(ctx, storedAdmission(userID, seedChat(t, pool, userID), "cancelled-expired"), 3, time.Minute)
	require.NoError(t, err)
	_, err = store.cancel(ctx, userID, three.ChatID, three.ID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "UPDATE chat_turns SET lease_until = now() WHERE id IN ($1, $2)", two.ID, three.ID)
	require.NoError(t, err)
	batch, err := store.sweep(ctx)
	require.NoError(t, err)
	store.notifyChanges(ctx, batch)
	require.Len(t, changes, 6)
	require.Equal(t, []StateChange{
		{userID, one.ChatID, one.ID, Running, 0},
		{userID, one.ChatID, one.ID, Finished, 1},
		{userID, two.ChatID, two.ID, Running, 0},
		{userID, three.ChatID, three.ID, Running, 0},
	}, changes[:4])
	require.ElementsMatch(t, []StateChange{
		{userID, two.ChatID, two.ID, Failed, 1},
		{userID, three.ChatID, three.ID, Stopped, 1},
	}, changes[4:])
}

func TestPGPostWriteRollbackClosesOriginalCursor(t *testing.T) {
	// Oracle: a transactional metadata error leaves the original answer
	// and cursor durable, clears the post window, and sends a gap to a
	// reader that already saw the rolled-back post-response frame.
	ctx := t.Context()
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	_, _, relay := testRelay(t)
	runner := NewRunner(ctx, store, relay, settings{"chat_async_turns_enabled": "true"})
	userID := seedUser(t, pool)
	in := storedAdmission(userID, seedChat(t, pool, userID), "post-rollback")
	writing := make(chan struct{})
	allowRollback := make(chan struct{})
	turn, _, err := runner.Start(ctx, in, func(ctx context.Context, turn Snapshot, sink *Sink) error {
		if err := sink.Emit(Frame{Data: "original"}, TextUpdate{Text: "original"}); err != nil {
			return err
		}
		_, err := sink.Commit(ctx, "original", func(ctx context.Context, tx pgx.Tx, id string) error {
			return saveContent(ctx, tx, id, "original")
		}, time.Minute)
		if err != nil {
			return err
		}
		sink.SetPostAnswerWriter(func(ctx context.Context, tx pgx.Tx, id string) error {
			if _, err := tx.Exec(ctx, "UPDATE messages SET reasoning = 'uncommitted' WHERE id = $1", id); err != nil {
				return err
			}
			close(writing)
			select {
			case <-allowRollback:
				return errors.New("injected post write failure")
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		return sink.Emit(Frame{Data: "refined"}, TextUpdate{Text: "refined", Replace: true})
	})
	require.NoError(t, err)
	getWithin(t, writing)
	h := NewHandler(store, relay, NewRunner(ctx, nil, nil, nil), nil, nil, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", turn.ChatID)
		r.SetPathValue("turnId", turn.ID)
		h.Stream(w, r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: userID})))
	}))
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	req.Header.Set("Last-Event-ID", "2")
	srv.Client().Timeout = 5 * time.Second
	resp, err := srv.Client().Do(req)
	close(allowRollback)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

	shutdown, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, runner.Shutdown(shutdown))
	snapshot, err := store.get(ctx, userID, turn.ChatID, turn.ID)
	require.NoError(t, err)
	require.False(t, snapshot.PostResponsePending)
	require.EqualValues(t, 1, snapshot.Cursor)
	require.EqualValues(t, 1, snapshot.CompletionRevision)
	require.Equal(t, "original", snapshot.Content)
	var reasoning *string
	require.NoError(t, pool.QueryRow(ctx, "SELECT reasoning FROM messages WHERE id = $1", turn.AnswerMessageID).Scan(&reasoning))
	require.Nil(t, reasoning)
	frames, err := relay.read(ctx, turn.ID, snapshot.Cursor, -1)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.EqualValues(t, 2, frames[0].seq)

	wire, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(wire), "event: gap")
	require.NotContains(t, string(wire), "[DONE]")
}

func TestPGQueuedTurnsStartInOrder(t *testing.T) {
	// Oracle: with one slot, queued turns start only after the running one
	// settles and then in admission order; a full queue refuses the send
	// before any write; a cancelled queued turn reports it instead of starting.
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	ctx := t.Context()
	user := seedUser(t, pool)
	admit := func(token string) (Snapshot, lease) {
		t.Helper()
		turn, owner, err := store.admit(ctx, storedAdmission(user, seedChat(t, pool, user), token), 1, time.Minute)
		require.NoError(t, err)
		return turn, owner
	}
	running, runningOwner := admit("running")
	require.False(t, running.Queued)
	first, firstOwner := admit("first")
	second, secondOwner := admit("second")
	require.True(t, first.Queued)
	require.True(t, second.Queued)

	res, err := store.startQueued(ctx, firstOwner, user, 1, time.Hour)
	require.NoError(t, err)
	require.False(t, res.started)

	_, err = store.settle(ctx, runningOwner, progress{}, ending{status: Finished})
	require.NoError(t, err)
	res, err = store.startQueued(ctx, secondOwner, user, 1, time.Hour)
	require.NoError(t, err)
	require.False(t, res.started, "the older queued turn goes first")
	res, err = store.startQueued(ctx, firstOwner, user, 1, time.Hour)
	require.NoError(t, err)
	require.True(t, res.started)
	require.Equal(t, time.Hour, res.deadline.Sub(res.startedAt))
	got, err := store.get(ctx, user, first.ChatID, first.ID)
	require.NoError(t, err)
	require.False(t, got.Queued)
	require.WithinDuration(t, res.deadline, got.DeadlineAt, time.Millisecond)
	// started_at stays the admission time: the agent's prompt-history cutoff.
	require.True(t, got.StartedAt.Equal(first.StartedAt))
	require.True(t, res.startedAt.After(first.StartedAt))
	// The agent deadline counts from the start, not from admission.
	agentDeadline, err := store.promote(ctx, firstOwner, 2*time.Hour)
	require.NoError(t, err)
	require.WithinDuration(t, res.startedAt.Add(2*time.Hour), agentDeadline, time.Millisecond)
	require.WithinDuration(t, res.startedAt.Add(leaseDuration), res.leaseUntil, time.Second)
	// A retried start renews the lease and hands the worker the new expiry.
	retried, err := store.startQueued(ctx, firstOwner, user, 1, time.Hour)
	require.NoError(t, err)
	require.True(t, retried.started)
	require.True(t, retried.startedAt.Equal(res.startedAt), "a retry does not move the start")
	require.False(t, retried.leaseUntil.Before(res.leaseUntil))
	var stored time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT lease_until FROM chat_turns WHERE id = $1`, first.ID).Scan(&stored))
	require.WithinDuration(t, stored, retried.leaseUntil, time.Millisecond)
	// A retried start after a committed one, then cancelled: the cancel wins.
	_, err = store.cancel(ctx, user, first.ChatID, first.ID)
	require.NoError(t, err)
	res, err = store.startQueued(ctx, firstOwner, user, 1, time.Hour)
	require.NoError(t, err)
	require.True(t, res.cancelled)
	require.False(t, res.started)

	_, err = store.cancel(ctx, user, second.ChatID, second.ID)
	require.NoError(t, err)
	res, err = store.startQueued(ctx, secondOwner, user, 1, time.Hour)
	require.NoError(t, err)
	require.True(t, res.cancelled)
	require.False(t, res.started)

	for i := range MaxQueuedPerUser - 1 {
		admit(fmt.Sprintf("fill-%d", i))
	}
	before := countRows(t, pool, `SELECT count(*) FROM chats WHERE user_id = $1`, user)
	_, _, err = store.admit(ctx, storedAdmission(user, "", "over"), 1, time.Minute)
	var full *LimitError
	require.ErrorAs(t, err, &full)
	require.Equal(t, before, countRows(t, pool, `SELECT count(*) FROM chats WHERE user_id = $1`, user))
}

func countRows(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(t.Context(), sql, args...).Scan(&n))
	return n
}

// Oracle: a client drops a history state whose seq is not above the last one,
// or whose turn revision is below it. A retry removes the failed turn, and its
// states must still come after that turn's.
func TestPGRetryKeepsHistoryMovingForward(t *testing.T) {
	ctx := t.Context()
	pool := integrationPool(t)
	store := NewStore(pool, testMessages{}, nil)
	userID := seedUser(t, pool)
	chatID := seedChat(t, pool, userID)
	last := HistoryState{Seq: -1}
	next := func(step string, status Status) {
		t.Helper()
		event, err := ReadHistoryEvent(ctx, pool, userID, chatID)
		require.NoError(t, err)
		require.Equal(t, status, event.Turn.Status, step)
		require.Greater(t, event.Seq, last.Seq, step)
		if last.Turn != nil {
			require.GreaterOrEqual(t, event.Turn.Revision, last.Turn.Revision, step)
		}
		last = event.HistoryState
	}
	failed, owner, err := store.admit(ctx, storedAdmission(userID, chatID, "first"), 2, time.Minute)
	require.NoError(t, err)
	next("asked", Running)
	_, err = store.settle(ctx, owner, progress{}, ending{status: Failed, reason: Interrupted})
	require.NoError(t, err)
	next("failed", Failed)

	retry := storedAdmission(userID, chatID, "retry")
	insert := retry.InsertQuestion
	retry.InsertQuestion = func(ctx context.Context, tx pgx.Tx, id string) (string, error) {
		removed, err := RemoveFailedTx(ctx, tx, chatID, failed.AnswerMessageID)
		require.NoError(t, err)
		require.True(t, removed)
		return insert(ctx, tx, id)
	}
	_, owner, err = store.admit(ctx, retry, 2, time.Minute)
	require.NoError(t, err)
	next("retried", Running)
	_, err = store.settle(ctx, owner, progress{}, ending{status: Finished})
	require.NoError(t, err)
	next("answered", Finished)
}
