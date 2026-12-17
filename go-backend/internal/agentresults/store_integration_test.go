//go:build integration

package agentresults

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type memFiles struct {
	mu    sync.Mutex
	files map[string]string
	// onStore runs before a file is written.
	onStore func()
	fail    error
}

func (m *memFiles) StoreFile(_ context.Context, p string, content []byte, _ string) error {
	if m.onStore != nil {
		m.onStore()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.files[p] = string(content)
	return nil
}

func (m *memFiles) ReadFile(_ context.Context, p string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.files[p]; ok {
		return []byte(c), nil
	}
	return nil, fs.ErrNotExist
}

func (m *memFiles) DeleteFile(_ context.Context, p string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	if _, ok := m.files[p]; !ok {
		return fs.ErrNotExist
	}
	delete(m.files, p)
	return nil
}

func (m *memFiles) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.files)
}

func setup(t *testing.T) (*Store, *memFiles, string) {
	t.Helper()
	if os.Getenv("DB_HOST") == "" || os.Getenv("DB_NAME") == "" {
		t.Skip("needs DB_* pointing to an isolated database")
	}
	dsn := url.URL{Scheme: "postgres", Host: net.JoinHostPort(os.Getenv("DB_HOST"), os.Getenv("DB_PORT")), Path: "/" + os.Getenv("DB_NAME"),
		User: url.UserPassword(os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD"))}
	// The table of these tests is their own: a sweep takes every row it finds.
	schema := "results_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg, err := pgxpool.ParseConfig(dsn.String())
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	_, err = pool.Exec(t.Context(), `CREATE SCHEMA `+schema+`;
		CREATE TABLE `+schema+`.harness_saved_results (LIKE public.harness_saved_results INCLUDING ALL);
		ALTER TABLE `+schema+`.harness_saved_results ADD FOREIGN KEY (chat_id) REFERENCES public.chats ON DELETE SET NULL`)
	require.NoError(t, err)
	var user string
	require.NoError(t, pool.QueryRow(t.Context(), `INSERT INTO users(username,password_hash) VALUES($1,'x') RETURNING id::text`, "results-"+uuid.NewString()).Scan(&user))
	t.Cleanup(func() {
		// The drop locks chats for the foreign key. Taking that lock first keeps
		// it from deadlocking with another package that deletes chats.
		_, err := pool.Exec(context.Background(), `BEGIN; LOCK TABLE public.chats IN ACCESS EXCLUSIVE MODE; DROP SCHEMA `+schema+` CASCADE; COMMIT`)
		require.NoError(t, err)
		_, err = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, user)
		require.NoError(t, err)
	})
	files := &memFiles{files: map[string]string{}}
	return New(pool, files), files, user
}

func newChat(t *testing.T, s *Store, user string) string {
	t.Helper()
	var id string
	require.NoError(t, s.pool.QueryRow(t.Context(), `INSERT INTO chats(user_id,type) VALUES($1,'agent') RETURNING id::text`, user).Scan(&id))
	return id
}

func names(t *testing.T, s *Store, chat, user string) []string {
	t.Helper()
	list, err := s.List(t.Context(), chat, user)
	require.NoError(t, err)
	out := []string{}
	for _, r := range list {
		out = append(out, r.Name)
	}
	return out
}

// Oracle: a result is read back by its name in its own chat only, and by its
// owner only.
func TestResultsStayInTheirChat(t *testing.T) {
	s, _, user := setup(t)
	ctx := t.Context()
	a, b := newChat(t, s, user), newChat(t, s, user)
	saved, err := s.Save(ctx, a, user, []Item{{Label: "example.org", Actor: "atlas", Tool: "web_fetch", URL: "https://example.org", Text: "full"}, {Tool: "x", Text: "other"}})
	require.NoError(t, err)
	texts, err := s.Texts(ctx, a, user, saved)
	require.NoError(t, err)
	require.Equal(t, map[string]string{saved[0]: "full", saved[1]: "other"}, texts)
	for _, who := range [][2]string{{b, user}, {a, uuid.NewString()}} {
		texts, err := s.Texts(ctx, who[0], who[1], saved)
		require.NoError(t, err)
		require.Empty(t, texts)
		require.Empty(t, names(t, s, who[0], who[1]))
		_, err = s.Save(ctx, a, uuid.NewString(), []Item{{Text: "x"}})
		require.ErrorIs(t, err, pgx.ErrNoRows)
	}
}

// Oracle: over a limit the oldest go, in the chat first by the chat's limit and
// over all chats by the user's; what is left always fits, and a purge deletes
// exactly the files of the others.
func TestLimitsDropTheOldest(t *testing.T) {
	s, files, user := setup(t)
	ctx := t.Context()
	big := strings.Repeat("x\n", MaxResult/2)
	var first []string
	chat := newChat(t, s, user)
	for range 7 {
		saved, err := s.Save(ctx, chat, user, []Item{{Tool: "t", Text: big}})
		require.NoError(t, err)
		first = append(first, saved...)
	}
	require.ElementsMatch(t, first[2:], names(t, s, chat, user))
	_, err := s.Sweep(ctx)
	require.NoError(t, err)
	require.Equal(t, 5, files.count())

	for range MaxUserBytes / MaxChatBytes {
		next := newChat(t, s, user)
		for range 5 {
			_, err := s.Save(ctx, next, user, []Item{{Tool: "t", Text: big}})
			require.NoError(t, err)
		}
	}
	require.Empty(t, names(t, s, chat, user), "the oldest chat's went")
	_, err = s.Sweep(ctx)
	require.NoError(t, err)
	require.Equal(t, MaxUserBytes/MaxResult, files.count())
}

// Oracle: a deleted chat's files go with the next purge, a branch keeps the
// files it shares, and a file that cannot be deleted keeps its row.
func TestPurgeAfterChatDeletion(t *testing.T) {
	s, files, user := setup(t)
	ctx := t.Context()
	chat, branch := newChat(t, s, user), newChat(t, s, user)
	saved, err := s.Save(ctx, chat, user, []Item{{Tool: "t", Text: "shared"}})
	require.NoError(t, err)
	require.NoError(t, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return CopyTx(ctx, tx, user, chat, branch) }))
	_, err = s.Save(ctx, chat, user, []Item{{Tool: "t", Text: "own"}})
	require.NoError(t, err)
	_, err = s.pool.Exec(ctx, `DELETE FROM chats WHERE id=$1`, chat)
	require.NoError(t, err)
	_, err = s.Purge(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, files.count())
	texts, err := s.Texts(ctx, branch, user, saved)
	require.NoError(t, err)
	require.Equal(t, "shared", texts[saved[0]])

	_, err = s.pool.Exec(ctx, `DELETE FROM chats WHERE id=$1`, branch)
	require.NoError(t, err)
	files.fail = errors.New("storage is down")
	_, err = s.Purge(ctx)
	require.ErrorIs(t, err, files.fail)
	files.fail = nil
	_, err = s.Purge(ctx)
	require.NoError(t, err)
	require.Zero(t, files.count())
}

// Oracle: results go after the retention without activity, not before, and an
// activity in the chat keeps old ones.
func TestSweepExpiresQuietChats(t *testing.T) {
	s, files, user := setup(t)
	ctx := t.Context()
	quiet, active := newChat(t, s, user), newChat(t, s, user)
	for _, c := range []string{quiet, active} {
		_, err := s.Save(ctx, c, user, []Item{{Tool: "t", Text: "x"}})
		require.NoError(t, err)
	}
	_, err := s.pool.Exec(ctx, `UPDATE harness_saved_results SET created_at=now()-interval '31 days' WHERE chat_id=ANY($1::uuid[])`, []string{quiet, active})
	require.NoError(t, err)
	_, err = s.pool.Exec(ctx, `UPDATE chats SET updated_at=now()-interval '29 days' WHERE id=$1`, quiet)
	require.NoError(t, err)
	_, err = s.Sweep(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, files.count())
	_, err = s.pool.Exec(ctx, `UPDATE chats SET updated_at=now()-interval '31 days' WHERE id=$1`, quiet)
	require.NoError(t, err)
	// A turn that starts right now holds the chat's row.
	tx, err := s.pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // done below
	_, err = tx.Exec(ctx, `SELECT 1 FROM chats WHERE id=$1 FOR UPDATE`, quiet)
	require.NoError(t, err)
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err = s.Sweep(bounded)
	require.NoError(t, err)
	require.Equal(t, 2, files.count())
	require.NoError(t, tx.Rollback(ctx))
	_, err = s.Sweep(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, files.count())
	require.Len(t, names(t, s, active, user), 1)
}

// Oracle: a file written for a chat that went meanwhile is not shown, its row
// stays through a purge during the write, and both go after the grace time.
func TestChatDeletedDuringAWrite(t *testing.T) {
	s, files, user := setup(t)
	ctx := t.Context()
	chat := newChat(t, s, user)
	files.onStore = func() {
		_, err := s.pool.Exec(ctx, `DELETE FROM chats WHERE id=$1`, chat)
		require.NoError(t, err)
		_, err = s.Purge(ctx)
		require.NoError(t, err)
	}
	saved, err := s.Save(ctx, chat, user, []Item{{Tool: "t", Text: "x"}})
	require.NoError(t, err)
	require.Equal(t, []string{""}, saved)
	require.Equal(t, 1, files.count())
	for key := range files.files {
		_, err = s.pool.Exec(ctx, `UPDATE harness_saved_results SET created_at=now()-interval '2 hours' WHERE storage_key=$1`, key)
		require.NoError(t, err)
	}
	_, err = s.Sweep(ctx)
	require.NoError(t, err)
	require.Zero(t, files.count())
}

// Oracle: while the storage is down nothing is shown and nothing that can be
// read is given up for it.
func TestFailedWritesEvictNothing(t *testing.T) {
	s, files, user := setup(t)
	ctx := t.Context()
	chat := newChat(t, s, user)
	big := strings.Repeat("x\n", MaxResult/2)
	for range 5 {
		_, err := s.Save(ctx, chat, user, []Item{{Tool: "t", Text: big}})
		require.NoError(t, err)
	}
	before := names(t, s, chat, user)
	files.fail = errors.New("storage is down")
	saved, err := s.Save(ctx, chat, user, []Item{{Tool: "t", Text: big}})
	require.NoError(t, err)
	require.Equal(t, []string{""}, saved)
	require.Equal(t, before, names(t, s, chat, user))
}

// Oracle: at both limits, one more result costs exactly one old one, of its own
// chat: what the chat's limit takes is not counted again.
func TestLimitsTakeNoMoreThanNeeded(t *testing.T) {
	s, _, user := setup(t)
	ctx := t.Context()
	big := strings.Repeat("x\n", MaxResult/2)
	var chats []string
	for range MaxUserBytes / MaxChatBytes {
		chats = append(chats, newChat(t, s, user))
		for range MaxChatBytes / MaxResult {
			_, err := s.Save(ctx, chats[len(chats)-1], user, []Item{{Tool: "t", Text: big}})
			require.NoError(t, err)
		}
	}
	last := chats[len(chats)-1]
	_, err := s.Save(ctx, last, user, []Item{{Tool: "t", Text: big}})
	require.NoError(t, err)
	for _, c := range chats {
		require.Len(t, names(t, s, c, user), MaxChatBytes/MaxResult)
	}
	// A branch counts as well, so the user's oldest make room for it.
	branch := newChat(t, s, user)
	require.NoError(t, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return CopyTx(ctx, tx, user, last, branch) }))
	require.Len(t, names(t, s, branch, user), MaxChatBytes/MaxResult)
	require.Empty(t, names(t, s, chats[0], user))
}

// Oracle: an eviction waits for a branch that is being made, so the purge sees
// the branch and keeps the shared file.
func TestBranchKeepsFilesFromEviction(t *testing.T) {
	s, files, user := setup(t)
	ctx := t.Context()
	chat, branch := newChat(t, s, user), newChat(t, s, user)
	saved, err := s.Save(ctx, chat, user, []Item{{Tool: "t", Text: "shared"}})
	require.NoError(t, err)
	tx, err := s.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.Background()) }()
	require.NoError(t, CopyTx(ctx, tx, user, chat, branch))
	done := make(chan error, 1)
	go func() {
		_, err := s.pool.Exec(ctx, `UPDATE harness_saved_results SET chat_id=NULL WHERE chat_id=$1`, chat)
		if err == nil {
			_, err = s.Purge(ctx)
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the source went first: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	require.NoError(t, tx.Commit(ctx))
	require.NoError(t, <-done)
	require.Equal(t, 1, files.count())
	texts, err := s.Texts(ctx, branch, user, saved)
	require.NoError(t, err)
	require.Equal(t, "shared", texts[saved[0]])
}

// Oracle: a result whose upload took so long that newer ones filled the chat
// is gone, and Save names no file for it.
func TestSlowUploadIsNotNamedAfterEviction(t *testing.T) {
	s, files, user := setup(t)
	ctx := t.Context()
	chat := newChat(t, s, user)
	big := strings.Repeat("x\n", MaxResult/2)
	files.onStore = func() {
		files.onStore = nil
		for range MaxChatBytes / MaxResult {
			saved, err := s.Save(ctx, chat, user, []Item{{Tool: "t", Text: big}})
			require.NoError(t, err)
			require.NotEmpty(t, saved[0])
		}
	}
	saved, err := s.Save(ctx, chat, user, []Item{{Tool: "slow", Text: big}})
	require.NoError(t, err)
	require.Equal(t, []string{""}, saved)
	require.Len(t, names(t, s, chat, user), MaxChatBytes/MaxResult)
}

// Oracle: a storage that panics costs the result, not the process, and once the
// time is up no waiting upload starts.
func TestUploadsStopSafely(t *testing.T) {
	s, files, user := setup(t)
	chat := newChat(t, s, user)
	files.onStore = func() { panic("boom") }
	got, err := s.Save(t.Context(), chat, user, []Item{{Tool: "t", Text: "x"}})
	require.NoError(t, err)
	require.Equal(t, []string{""}, got)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var started atomic.Int32
	files.onStore = func() { started.Add(1); cancel() }
	_, _ = s.Save(ctx, chat, user, slices.Repeat([]Item{{Tool: "t", Text: "x"}}, 5*uploads))
	require.LessOrEqual(t, started.Load(), int32(uploads))
}
