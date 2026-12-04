//go:build integration

package files_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/syncwindow"
	"github.com/justrag/go-backend/internal/userfiles"
)

// memStorage keeps blobs in memory.
type memStorage struct {
	storage.Storage
	mu    sync.Mutex
	blobs map[string][]byte
}

func (s *memStorage) StoreFile(_ context.Context, p string, b []byte, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blobs[p] = append([]byte(nil), b...)
	return nil
}

func (s *memStorage) StoreFileFromReader(ctx context.Context, p string, r io.Reader, ct string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return s.StoreFile(ctx, p, b, ct)
}

func (s *memStorage) ReadFileStream(_ context.Context, p string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[p]
	if !ok {
		return nil, errors.New("not found")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

type noQuota struct{}

func (noQuota) GlobalQuotaBytes(context.Context) int64 { return 0 }

type countingEnqueuer struct{ tasks []string }

func (e *countingEnqueuer) Enqueue(t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.tasks = append(e.tasks, t.Type())
	return &asynq.TaskInfo{}, nil
}

// Oracle: migration 0125's contract — a sync re-fetches each page from its
// address: a changed page becomes a new library file of its owner that
// replaces the old copy (lineage recorded, the old copy pending removal), an
// unchanged one stays, a source whose every page fails is in error, a paused
// one is not synced; the sweeper sees scheduled sources only.
func TestWebSourceSync(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	var kbID, owner string
	if err := pool.QueryRow(ctx, `INSERT INTO knowledge_bases (name, description, visibility) VALUES ('web-sync', 'fixture', 'public') RETURNING id::text`).Scan(&kbID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, kbID) }) //nolint:errcheck
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('web-sync-'||gen_random_uuid(), 'x', 'user') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM files WHERE kb_id = $1::uuid`, kbID)               //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM user_files WHERE owner_user_id = $1::uuid`, owner) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, owner)                 //nolint:errcheck
	})
	stor := &memStorage{blobs: map[string][]byte{}}
	store := files.NewStore(pool)

	// source adds a web source with one page whose stored text is body.
	source := func(kind, addr, body string) (sourceID, copyID, userFileID string) {
		t.Helper()
		var err error
		if sourceID, err = store.CreateWebCrawl(ctx, kbID, addr, owner, kind); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(body))
		path := "web-sync/" + sourceID
		stor.blobs[path] = []byte(body)
		if err := pool.QueryRow(ctx, `
			INSERT INTO user_files (owner_user_id, name, mime, size, sha256, storage_path, origin)
			VALUES ($1::uuid, 'A_1.md', 'text/markdown', $2, $3, $4, 'url') RETURNING id::text`,
			owner, len(body), hex.EncodeToString(sum[:]), path).Scan(&userFileID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO files (kb_id, name, type, status, origin, storage_path, uploaded_by, user_file_id, web_crawl_id)
			VALUES ($1::uuid, 'A_1.md', 'text/markdown', 'completed', 'url', $2, $3::uuid, $4::uuid, $5::uuid) RETURNING id::text`,
			kbID, path, owner, userFileID, sourceID).Scan(&copyID); err != nil {
			t.Fatal(err)
		}
		return sourceID, copyID, userFileID
	}
	lib := userfiles.NewStore(pool)
	enq := &countingEnqueuer{}
	syncer := files.NewWebSourceSyncer(pool, store, userfiles.NewIngester(lib, stor, noQuota{}), lib, nil, stor, nil, enq, nil)
	fetched := map[string]string{}
	status := map[string]int{}
	syncer.SetPageFetcher(func(_ context.Context, addr string) (*files.WebPage, error) {
		body, ok := fetched[addr]
		if !ok {
			return nil, errors.New("unreachable")
		}
		return &files.WebPage{Title: "A", Body: []byte(body), MimeType: "text/markdown", Status: status[addr]}, nil
	})
	state := func(id string) (status string, synced bool) {
		t.Helper()
		var last *time.Time
		if err := pool.QueryRow(ctx, `SELECT status, last_synced_at FROM web_crawls WHERE id = $1::uuid`, id).Scan(&status, &last); err != nil {
			t.Fatal(err)
		}
		return status, last != nil
	}

	// A changed page: a new library file replaces the old copy.
	const pageURL = "https://example.org/a"
	changed, oldCopy, oldFile := source(files.WebSourcePage, pageURL, "# A\nSource: "+pageURL+"\n\nold")
	fetched[pageURL] = "new"
	if err := syncer.Sync(ctx, changed); err != nil {
		t.Fatal(err)
	}
	var newCopy, newFile, replaces, origin string
	if err := pool.QueryRow(ctx, `
		SELECT f.id::text, uf.id::text, COALESCE(uf.replaces_id::text, ''), uf.origin
		  FROM files f JOIN user_files uf ON uf.id = f.user_file_id
		 WHERE f.web_crawl_id = $1::uuid AND f.pending_replace_of = $2::uuid`, changed, oldCopy).Scan(&newCopy, &newFile, &replaces, &origin); err != nil {
		t.Fatalf("no pending new copy: %v", err)
	}
	if newFile == oldFile || replaces != oldFile || origin != "url" {
		t.Fatalf("new file %s replaces %q (old %s), origin %s", newFile, replaces, oldFile, origin)
	}
	var newPath string
	if err := pool.QueryRow(ctx, `SELECT storage_path FROM user_files WHERE id = $1::uuid`, newFile).Scan(&newPath); err != nil {
		t.Fatal(err)
	}
	stored := stor.blobs[newPath]
	if !bytes.HasPrefix(stored, []byte("# A\nSource: "+pageURL+"\n\n")) {
		t.Fatalf("stored page = %q, want its address kept", stored)
	}
	if len(enq.tasks) != 1 {
		t.Fatalf("ingests queued = %v, want 1", enq.tasks)
	}
	if st, synced := state(changed); st != "active" || !synced {
		t.Fatalf("after sync: %s, synced %v", st, synced)
	}

	// An unchanged page stays.
	const same = "https://example.org/same"
	unchanged, _, _ := source(files.WebSourcePage, same, "# A\nSource: "+same+"\n\nsame")
	fetched[same] = "same"
	if err := syncer.Sync(ctx, unchanged); err != nil {
		t.Fatal(err)
	}
	var n int
	pool.QueryRow(ctx, `SELECT count(*) FROM files WHERE web_crawl_id = $1::uuid`, unchanged).Scan(&n) //nolint:errcheck
	if n != 1 || len(enq.tasks) != 1 {
		t.Fatalf("unchanged page: %d copies, %d ingests", n, len(enq.tasks))
	}

	// An error page (404) never replaces the stored one.
	const missing = "https://example.org/missing"
	gone404, _, _ := source(files.WebSourcePage, missing, "# A\nSource: "+missing+"\n\nkept")
	fetched[missing], status[missing] = "Not found", 404
	if err := syncer.Sync(ctx, gone404); err != nil {
		t.Fatal(err)
	}
	if st, _ := state(gone404); st != "error" || len(enq.tasks) != 1 {
		t.Fatalf("404 page: status %s, %d ingests", st, len(enq.tasks))
	}

	// A snapshot a chat uses stays when a sync replaces it.
	const chatURL = "https://example.org/chat"
	inChat, chatCopy, chatFile := source(files.WebSourcePage, chatURL, "# A\nSource: "+chatURL+"\n\nold")
	var chatID string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (user_id, kb_id, title) VALUES ($1::uuid, $2::uuid, 't') RETURNING id::text`, owner, kbID).Scan(&chatID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO chat_file_refs (chat_id, user_file_id) VALUES ($1::uuid, $2::uuid)`, chatID, chatFile); err != nil {
		t.Fatal(err)
	}
	fetched[chatURL] = "new"
	if err := syncer.Sync(ctx, inChat); err != nil {
		t.Fatal(err)
	}
	var deleteOld bool
	if err := pool.QueryRow(ctx, `SELECT replace_delete_old FROM files WHERE pending_replace_of = $1::uuid`, chatCopy).Scan(&deleteOld); err != nil || deleteOld {
		t.Fatalf("replace of a snapshot in a chat: deleteOld %v, %v", deleteOld, err)
	}

	// Removing a source returns every copy it held.
	copies, err := store.DeleteWebSource(ctx, changed)
	if err != nil || len(copies) != 2 {
		t.Fatalf("delete source: %v, %v (want the old and the pending copy)", copies, err)
	}
	if src, _ := store.GetWebSource(ctx, changed); src != nil {
		t.Fatalf("source still there: %+v", src)
	}

	// Every page failing: error, still on its schedule.
	broken, _, _ := source(files.WebSourcePage, "https://example.org/gone", "# A\nSource: https://example.org/gone\n\nx")
	daily := "daily"
	if _, err := store.UpdateWebSource(ctx, broken, &daily, nil); err != nil {
		t.Fatal(err)
	}
	if err := syncer.Sync(ctx, broken); err != nil {
		t.Fatal(err)
	}
	if st, _ := state(broken); st != "error" {
		t.Fatalf("all pages failed: status %s, want error", st)
	}

	// Paused: not synced.
	paused := "paused"
	if _, err := store.UpdateWebSource(ctx, unchanged, nil, &paused); err != nil {
		t.Fatal(err)
	}
	fetched[same] = "changed"
	if err := syncer.Sync(ctx, unchanged); err != nil {
		t.Fatal(err)
	}
	if st, _ := state(unchanged); st != "paused" || len(enq.tasks) != 2 {
		t.Fatalf("paused source synced: %s, %d ingests", st, len(enq.tasks))
	}

	// Syncing: a pause is refused (the sync's end would undo it), a new
	// schedule is not.
	if _, err := pool.Exec(ctx, `UPDATE web_crawls SET status = 'syncing', sync_started_at = now() WHERE id = $1::uuid`, broken); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateWebSource(ctx, broken, nil, &paused); !errors.Is(err, files.ErrWebSourceSyncing) {
		t.Fatalf("pause while syncing: err = %v, want ErrWebSourceSyncing", err)
	}
	weekly := "weekly"
	if src, err := store.UpdateWebSource(ctx, broken, &weekly, nil); err != nil || src == nil || src.Status != "syncing" {
		t.Fatalf("schedule while syncing: %+v, %v", src, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE web_crawls SET status = 'error', sync_started_at = NULL WHERE id = $1::uuid`, broken); err != nil {
		t.Fatal(err)
	}

	// The sweeper: the scheduled source is stamped, then due.
	sched := files.NewWebSourceSchedule(pool)
	un, err := sched.ListUnscheduled(ctx)
	if err != nil || !containsDue(un, broken) || containsDue(un, changed) {
		t.Fatalf("unscheduled = %v, %v", un, err)
	}
	slot := time.Now().Add(time.Hour)
	if err := sched.MarkScheduled(ctx, broken, slot); err != nil {
		t.Fatal(err)
	}
	due, err := sched.ListDue(ctx, slot.Add(time.Minute))
	if err != nil || !containsDue(due, broken) {
		t.Fatalf("due = %v, %v", due, err)
	}

	// The topic's list: page counts, the paused state.
	list, err := store.ListWebSources(ctx, kbID)
	if err != nil || len(list) != 4 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	for _, s := range list {
		if s.Kind != files.WebSourcePage || s.PageCount != 1 {
			t.Fatalf("source %+v", s)
		}
	}
}

func containsDue(list []syncwindow.DueSource, id string) bool {
	for _, d := range list {
		if d.ID == id {
			return true
		}
	}
	return false
}
