//go:build integration

package notifications_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	miniserver "github.com/alicebob/miniredis/v2/server"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/config"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/redisclient"
	"github.com/justrag/go-backend/internal/safego"
)

type enableAsyncTurns struct{}

func (enableAsyncTurns) GetSiteConfigValue(_ context.Context, key string) (*string, error) {
	if key == "chat_async_turns_enabled" {
		enabled := "true"
		return &enabled, nil
	}
	return nil, nil
}

func TestChatTurnStreamAndReadAcknowledgements(t *testing.T) {
	// Real admissions, settlements and sweeps use the existing stream. A
	// receipt clears the dot cross-device and leaves the notification feed empty.
	pool := testPool(t)
	userID := makeUser(t, pool, "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var chatID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO chats (user_id) VALUES ($1) RETURNING id::text`, userID).Scan(&chatID))
	redisServer := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	otherRDB := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { require.NoError(t, otherRDB.Close()) })
	hub := notifications.NewHub(rdb)
	hubDone := make(chan struct{})
	safego.GoCtx(ctx, func() {
		defer close(hubDone)
		hub.Run(ctx)
	})
	t.Cleanup(func() { cancel(); <-hubDone })
	require.Eventually(t, func() bool {
		subs, err := rdb.PubSubNumSub(ctx, notifications.Channel).Result()
		return err == nil && subs[notifications.Channel] == 1
	}, time.Second, 5*time.Millisecond)

	pub := notifications.NewPublisher(rdb)
	notify := notifications.NewHandler(notifications.NewStore(pool), pub, hub, notifications.EmailOptions{})
	store := chatturn.NewStore(pool, chat.NewStore(pool), pub)
	relay := chatturn.NewRelay(rdb)
	turns := chatturn.NewHandler(store, relay, nil, nil, nil, nil)
	runner := chatturn.NewRunner(ctx, store, relay, enableAsyncTurns{})
	otherPub := notifications.NewPublisher(otherRDB)
	otherStore := chatturn.NewStore(pool, chat.NewStore(pool), otherPub)
	otherRunner := chatturn.NewRunner(ctx, otherStore, chatturn.NewRelay(otherRDB), enableAsyncTurns{})
	t.Cleanup(func() {
		drain, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		require.NoError(t, runner.Shutdown(drain))
		require.NoError(t, otherRunner.Shutdown(drain))
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		notify.Stream(w, r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: userID})))
	}))
	t.Cleanup(server.Close)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, res.Body.Close()) })
	require.Equal(t, http.StatusOK, res.StatusCode)
	scanner := bufio.NewScanner(res.Body)
	require.JSONEq(t, `{"count":0,"announcements":0}`, nextSSE(t, scanner, "unread"))

	start := func(runner *chatturn.Runner, key string, work chatturn.Work) chatturn.Snapshot {
		t.Helper()
		turn, began, err := runner.Start(ctx, chatturn.Admission{
			UserID: userID, ChatID: chatID, ClientRequestID: key, Kind: chatturn.Agent,
			InsertQuestion: func(ctx context.Context, tx pgx.Tx, chatID string) (string, error) {
				var id string
				err := tx.QueryRow(ctx, `INSERT INTO messages (chat_id, role, content)
					VALUES ($1, 'user', 'question') RETURNING id::text`, chatID).Scan(&id)
				return id, err
			},
		}, work)
		require.NoError(t, err)
		require.True(t, began)
		return turn
	}
	assertEvent := func(turn chatturn.Snapshot, status chatturn.Status, reason *chatturn.Reason, revision, seq int64, unread bool) {
		t.Helper()
		var event chatturn.HistoryEvent
		require.NoError(t, json.Unmarshal([]byte(nextSSE(t, scanner, "chat.turn")), &event))
		require.Equal(t, chatID, event.ChatID)
		require.Nil(t, event.KBID)
		require.Equal(t, &chatturn.HistoryTurn{ID: turn.ID, Status: status, Reason: reason, Revision: revision}, event.Turn)
		require.Equal(t, unread, event.Unread)
		require.Equal(t, seq, event.Seq)
	}
	writeState := func(id, action, body string) {
		t.Helper()
		r := httptest.NewRequestWithContext(auth.WithUser(ctx, &auth.Claims{ID: userID}),
			http.MethodPost, "/api/chats/"+id+"/"+action, strings.NewReader(body))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		if action == "unread" {
			turns.MarkUnread(w, r)
		} else {
			turns.MarkRead(w, r)
		}
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	}
	read := func(body string) { writeState(chatID, "read", body) }

	release := make(chan struct{})
	finished := start(runner, "finished", func(ctx context.Context, _ chatturn.Snapshot, sink *chatturn.Sink) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
		}
		_, err := sink.Commit(ctx, "done", nil, 0)
		return err
	})
	assertEvent(finished, chatturn.Running, nil, 0, 1, false)
	close(release)
	assertEvent(finished, chatturn.Finished, nil, 1, 2, true)
	read(`{"revision":1}`)
	assertEvent(finished, chatturn.Finished, nil, 1, 3, false)

	expired := start(otherRunner, "sweep", func(ctx context.Context, _ chatturn.Snapshot, _ *chatturn.Sink) error {
		<-ctx.Done()
		return ctx.Err()
	})
	assertEvent(expired, chatturn.Running, nil, 1, 4, false)
	// Oracle: a settlement notified late by the first replica carries the
	// same current state and sequence as the newer admission from the other.
	pub.StatesChanged(ctx, []chatturn.StateChange{{
		UserID: userID, ChatID: chatID, TurnID: finished.ID, Status: chatturn.Finished, CompletionRevision: 1,
	}})
	assertEvent(expired, chatturn.Running, nil, 1, 4, false)
	_, err = pool.Exec(ctx, "UPDATE chat_turns SET lease_until = now() WHERE id = $1", expired.ID)
	require.NoError(t, err)
	maintenanceDone := make(chan struct{})
	maintCtx, stopMaint := context.WithCancel(ctx)
	safego.GoCtx(maintCtx, func() {
		defer close(maintenanceDone)
		runner.Maintain(maintCtx)
	})
	t.Cleanup(func() { stopMaint(); <-maintenanceDone })
	interrupted := chatturn.Interrupted
	assertEvent(expired, chatturn.Failed, &interrupted, 2, 5, true)
	read(`{"revision":1}`)
	assertEvent(expired, chatturn.Failed, &interrupted, 2, 5, true)
	read(`{"revision":999}`)
	assertEvent(expired, chatturn.Failed, &interrupted, 2, 6, false)
	read(`{"revision":1}`)
	assertEvent(expired, chatturn.Failed, &interrupted, 2, 6, false)
	writeState(chatID, "unread", "")
	assertEvent(expired, chatturn.Failed, &interrupted, 2, 7, true)
	writeState(chatID, "unread", "")
	assertEvent(expired, chatturn.Failed, &interrupted, 2, 7, true)
	read(`{"revision":0}`)
	assertEvent(expired, chatturn.Failed, &interrupted, 2, 8, false)

	var saved int64
	require.NoError(t, pool.QueryRow(ctx, `SELECT read_revision FROM chat_read_state
		WHERE chat_id = $1 AND user_id = $2`, chatID, userID).Scan(&saved))
	require.EqualValues(t, 2, saved)
	// A KB-less legacy library chat has no turns. Toggling its flag advances
	// the same stream sequence, leaves activity intact and cascades on delete.
	library, err := chat.NewStore(pool).CreateLibraryChat(ctx, userID, "Legacy")
	require.NoError(t, err)
	assertLegacy := func(seq int64, unread bool) {
		t.Helper()
		var event chatturn.HistoryEvent
		require.NoError(t, json.Unmarshal([]byte(nextSSE(t, scanner, "chat.turn")), &event))
		require.Equal(t, chatturn.HistoryEvent{ChatID: library.ID, HistoryState: chatturn.HistoryState{
			Seq: seq, Unread: unread, ManualUnread: unread, ManualUnreadRevision: seq,
		}}, event)
	}
	writeState(library.ID, "unread", "")
	assertLegacy(1, true)
	writeState(library.ID, "read", `{"revision":0}`)
	assertLegacy(2, false)
	writeState(library.ID, "unread", "")
	assertLegacy(3, true)
	var updatedAt time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT updated_at FROM chats WHERE id = $1`, library.ID).Scan(&updatedAt))
	require.True(t, library.UpdatedAt.Equal(updatedAt))
	require.NoError(t, chat.NewStore(pool).DeleteChat(ctx, library.ID))
	var readStates int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM chat_read_state WHERE chat_id = $1`, library.ID).Scan(&readStates))
	require.Zero(t, readStates)

	require.Zero(t, rowCount(t, pool, userID))
}

func TestChatTurnSweepBoundsBlockedRedis(t *testing.T) {
	// Oracle: all expired rows commit before a single Redis batch. A server
	// that never answers PUBLISH must not hold that batch open or stop the
	// maintenance loop from shutting down.
	pool := testPool(t)
	userID := makeUser(t, pool, "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	const expired = 8
	_, err := pool.Exec(ctx, `WITH threads AS (
		INSERT INTO chats (user_id) SELECT $1 FROM generate_series(1, $2) RETURNING id
	), questions AS (
		INSERT INTO messages (chat_id, role, content) SELECT id, 'user', 'question' FROM threads RETURNING id, chat_id
	), answers AS (
		INSERT INTO messages (chat_id, role, content, parent_message_id, turn_status)
		SELECT chat_id, 'ai', '', id, 'running' FROM questions RETURNING id, chat_id, parent_message_id
	)
	INSERT INTO chat_turns (user_id, chat_id, question_message_id, answer_message_id, client_request_id,
		kind, owner_token, started_at, deadline_at, lease_until)
	SELECT $1, chat_id, parent_message_id, id, id::text, 'rag', gen_random_uuid(),
		now() - interval '1 minute', now() + interval '1 minute', now() - interval '1 second'
	FROM answers`, userID, expired)
	require.NoError(t, err)

	mr := miniredis.RunT(t)
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	publishing := make(chan struct{})
	var once sync.Once
	mr.Server().SetPreHook(func(_ *miniserver.Peer, cmd string, _ ...string) bool {
		if strings.EqualFold(cmd, "publish") {
			once.Do(func() { close(publishing) })
			<-unblock
		}
		return false
	})
	port, err := strconv.Atoi(mr.Port())
	require.NoError(t, err)
	rdb := redisclient.New(config.RedisConfig{Host: mr.Host(), Port: port})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	observe := publishBatchObserver{completed: make(chan []redis.Cmder, 1)}
	rdb.AddHook(observe)
	turns := chatturn.NewStore(pool, chat.NewStore(pool), notifications.NewPublisher(rdb.Client))
	runner := chatturn.NewRunner(ctx, turns, chatturn.NewRelay(rdb.Client), enableAsyncTurns{})
	stopped := make(chan struct{})
	safego.GoCtx(ctx, func() {
		defer close(stopped)
		runner.Maintain(ctx)
	})
	select {
	case <-publishing:
	case <-time.After(3 * time.Second):
		t.Fatal("sweep did not reach Redis")
	}
	select {
	case commands := <-observe.completed:
		require.Len(t, commands, expired)
		require.Error(t, commands[0].Err())
	case <-time.After(800 * time.Millisecond):
		t.Fatal("sweep exceeded its 500 ms post-commit budget")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("maintenance did not stop after the blocked batch")
	}
	var settled int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM chat_turns
		WHERE user_id = $1 AND status = 'failed' AND reason = 'interrupted'`, userID).Scan(&settled))
	require.Equal(t, expired, settled)
}

type publishBatchObserver struct{ completed chan []redis.Cmder }

func (publishBatchObserver) DialHook(next redis.DialHook) redis.DialHook { return next }
func (publishBatchObserver) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return next
}
func (o publishBatchObserver) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		err := next(ctx, cmds)
		if len(cmds) > 0 && cmds[0].Name() == "publish" {
			o.completed <- cmds
		}
		return err
	}
}

func nextSSE(t *testing.T, scanner *bufio.Scanner, name string) string {
	t.Helper()
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			require.Equal(t, "event: "+name, line)
			require.True(t, scanner.Scan())
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			require.True(t, ok)
			return data
		}
	}
	t.Fatalf("stream ended before event %s: %v", name, scanner.Err())
	return ""
}
