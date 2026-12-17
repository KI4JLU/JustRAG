//go:build integration

package files_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/userfiles"
)

type textLibrary struct {
	*userfiles.Ingester
	*userfiles.PGStore
}

// Wait after each real preflight miss so neither request can observe a library
// row before both have decided to insert.
type concurrentTextLibrary struct {
	textLibrary
	missed  chan struct{}
	release chan struct{}
}

func (l *concurrentTextLibrary) ListedByHash(ctx context.Context, owner, hash, preferred string) (*userfiles.UserFile, error) {
	file, err := l.PGStore.ListedByHash(ctx, owner, hash, preferred)
	if errors.Is(err, userfiles.ErrNotFound) {
		l.missed <- struct{}{}
		select {
		case <-l.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return file, err
}

func postLibraryText(ctx context.Context, h *files.Handler, owner, kb string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/kb/"+kb+"/text", strings.NewReader(`{"title":"Notes","content":"same text"}`))
	r.SetPathValue("id", kb)
	w := httptest.NewRecorder()
	h.AddTextSource(w, withUser(r, &auth.Claims{ID: owner}))
	return w
}

func TestConcurrentFirstTextSubmissions(t *testing.T) {
	pool := openMainPool(t)
	owner, _, topics := seedLibraryKBs(t, pool, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stor, err := storage.New(storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	st := userfiles.NewStore(pool)
	lib := &concurrentTextLibrary{
		textLibrary: textLibrary{userfiles.NewIngester(st, stor, nil), st},
		missed:      make(chan struct{}, 2), release: make(chan struct{}),
	}
	type outcome struct {
		response *httptest.ResponseRecorder
		jobs     int
		topic    string
	}
	out := make(chan outcome, 2)
	t.Cleanup(func() {
		_, err := pool.Exec(context.Background(), "DELETE FROM files WHERE kb_id = ANY($1::uuid[])", topics)
		if err != nil {
			t.Error(err)
		}
		_, err = pool.Exec(context.Background(), "DELETE FROM user_files WHERE owner_user_id=$1", owner)
		if err != nil {
			t.Error(err)
		}
	})
	for _, topic := range topics {
		go func() {
			queue := &optEnqueuer{}
			h := files.NewHandlerWithEnqueuer(files.NewStore(pool), stor, noopChunks(), queue)
			h.SetLibrary(lib)
			response := postLibraryText(ctx, h, owner, topic)
			out <- outcome{response, len(queue.tasks), topic}
		}()
	}
	for range topics {
		select {
		case <-lib.missed:
		case <-ctx.Done():
			t.Fatal("both first submissions must miss preflight", ctx.Err())
		}
	}
	close(lib.release)
	var created files.FileRecord
	var conflict struct {
		Code string
		File *userfiles.UserFile
	}
	for range topics {
		result := <-out
		w := result.response
		switch w.Code {
		case http.StatusCreated:
			if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || result.jobs != 1 || created.KbID != result.topic {
				t.Fatalf("created: %s, jobs %d, err %v", w.Body, result.jobs, err)
			}
		case http.StatusConflict:
			if err := json.Unmarshal(w.Body.Bytes(), &conflict); err != nil || result.jobs != 0 {
				t.Fatalf("refused: %s, jobs %d, err %v", w.Body, result.jobs, err)
			}
		default:
			t.Fatalf("unexpected %d %s", w.Code, w.Body)
		}
	}
	if conflict.Code != "duplicate_content" || conflict.File == nil || conflict.File.ID != created.UserFileID || conflict.File.Name != "Notes.txt" || conflict.File.CreatedAt.IsZero() || conflict.File.KBs == nil {
		t.Fatalf("wrong conflict %+v; created %+v", conflict, created)
	}
	for _, link := range conflict.File.KBs {
		if link.FileID != created.ID || link.KBID != created.KbID {
			t.Fatalf("unexpected link %+v", link)
		}
	}
	var rows, copies int
	err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM user_files WHERE owner_user_id=$1 AND origin='text'),
		(SELECT count(*) FROM files WHERE kb_id=ANY($2::uuid[]))`, owner, topics).Scan(&rows, &copies)
	if err != nil || rows != 1 || copies != 1 {
		t.Fatalf("library rows %d, topic copies %d, err %v", rows, copies, err)
	}
	blobs, err := stor.List(ctx, "users/"+owner+"/")
	if err != nil || len(blobs) != 1 || blobs[0].Key != "users/"+owner+"/"+created.UserFileID {
		t.Fatalf("blobs %+v, err %v", blobs, err)
	}
}

func TestHiddenTextAlreadyInTopicAtQuota(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	owner, id, topics := seedLibraryKBs(t, pool, 1)
	store := files.NewStore(pool)
	copyID := seedCopy(t, store, topics[0], owner, id)
	sum := sha256.Sum256([]byte("same text"))
	hash := hex.EncodeToString(sum[:])
	if _, err := pool.Exec(ctx, "UPDATE files SET origin='url' WHERE id=$1", copyID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE user_files SET origin='url', sha256=$2 WHERE id=$1", id, hash); err != nil {
		t.Fatal(err)
	}
	st := userfiles.NewStore(pool)
	queue := &optEnqueuer{}
	stor := &mockStorage{}
	h := files.NewHandlerWithEnqueuer(store, stor, noopChunks(), queue)
	h.SetLibrary(textLibrary{userfiles.NewIngester(st, stor, nil), st})
	for _, quota := range []int{3, 0} {
		if _, err := pool.Exec(ctx, "UPDATE users SET file_quota_bytes=$2 WHERE id=$1", owner, quota); err != nil {
			t.Fatal(err)
		}
		if _, err := st.ListedByHash(ctx, owner, hash, id); !errors.Is(err, userfiles.ErrNotFound) {
			t.Fatalf("fixture should be hidden: %v", err)
		}
		w := postLibraryText(ctx, h, owner, topics[0])
		var body struct{ Code, FileID string }
		err := json.Unmarshal(w.Body.Bytes(), &body)
		if err != nil || w.Code != 409 || body.Code != "already_in_kb" || body.FileID != copyID || len(queue.tasks) != 0 {
			t.Fatalf("quota %d: %d %s", quota, w.Code, w.Body)
		}
		f, err := st.Get(ctx, owner, id)
		if err != nil || f.Origin != "url" || len(f.KBs) != 1 {
			t.Fatalf("file changed: %+v, %v", f, err)
		}
		if _, err := st.ListedByHash(ctx, owner, hash, id); !errors.Is(err, userfiles.ErrNotFound) {
			t.Fatalf("refusal exposed hidden file: %v", err)
		}
	}
}
