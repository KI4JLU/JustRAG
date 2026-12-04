//go:build integration

package files_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/storage"
)

// pageStorage serves page heads by path.
type pageStorage struct {
	storage.Storage
	pages map[string]string
}

func (s pageStorage) ReadFileStream(_ context.Context, p string) (io.ReadCloser, error) {
	body, ok := s.pages[p]
	if !ok {
		return nil, errors.New("not found")
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

// Oracle: migration 0119's contract for older pages — the pages of one
// add-sources call become one crawl named by their common address; a web
// search across hosts and a page without an address stay unrecorded; a run
// twice records nothing new; the topic's folder placement carries over.
func TestLegacyCrawlBackfill(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	var kbID, owner, folder string
	if err := pool.QueryRow(ctx, `INSERT INTO knowledge_bases (name, description, visibility) VALUES ('crawl-backfill', 'fixture', 'public') RETURNING id::text`).Scan(&kbID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, kbID) }) //nolint:errcheck
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('crawl-bf-'||gen_random_uuid(), 'x', 'user') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, owner) }) //nolint:errcheck
	if err := pool.QueryRow(ctx, `INSERT INTO user_file_folders (owner_user_id, name) VALUES ($1::uuid, 'Web') RETURNING id::text`, owner).Scan(&folder); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_source_folders (owner_user_id, kind, source_key, folder_id) VALUES ($1::uuid, 'crawl', 'topic:'||$2, $3::uuid)`, owner, kbID, folder); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 9, 28, 13, 1, 42, 0, time.UTC)
	pages := map[string]string{}
	add := func(name string, at time.Time, body string) string {
		t.Helper()
		path := "crawl-bf/" + kbID + "/" + name
		if body != "" {
			pages[path] = body
		}
		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO files (kb_id, name, type, status, origin, storage_path, uploaded_by, created_at)
			VALUES ($1::uuid, $2, 'text/markdown', 'completed', 'crawl', $3, $4::uuid, $5) RETURNING id::text`,
			kbID, name, path, owner, at).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	page := func(u string) string { return "# T\nSource: " + u + "\n\nText" }
	a := add("a.md", t0, page("https://www.uni-giessen.de/plone/hilfe/a"))
	b := add("b.md", t0.Add(time.Second), page("https://www.uni-giessen.de/plone/kurse"))
	none := add("c.md", t0.Add(2*time.Second), "")
	s1 := add("s1.md", t0.Add(time.Hour), page("https://example.org/x"))
	s2 := add("s2.md", t0.Add(time.Hour+time.Second), page("https://other.org/y"))
	single := add("one.md", t0.Add(3*time.Hour), page("https://example.com/one?id=7"))

	bf := files.NewLegacyCrawlBackfill(pool, pageStorage{pages: pages})
	n, err := bf.Backfill(ctx)
	if err != nil || n != 2 {
		t.Fatalf("backfill = %d, %v; want a crawl and a page", n, err)
	}
	crawlOf := func(id string) (crawl, start string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE(f.web_crawl_id::text, ''), COALESCE(c.start_url, '')
			  FROM files f LEFT JOIN web_crawls c ON c.id = f.web_crawl_id WHERE f.id = $1::uuid`, id).Scan(&crawl, &start); err != nil {
			t.Fatal(err)
		}
		return
	}
	ca, start := crawlOf(a)
	if cb, _ := crawlOf(b); ca == "" || cb != ca || start != "https://www.uni-giessen.de/plone" {
		t.Fatalf("a %q, b %q, start %q", ca, cb, start)
	}
	kindOf := func(id string) string {
		t.Helper()
		var k string
		if err := pool.QueryRow(ctx, `SELECT c.kind FROM files f JOIN web_crawls c ON c.id = f.web_crawl_id WHERE f.id = $1::uuid`, id).Scan(&k); err != nil {
			t.Fatal(err)
		}
		return k
	}
	// A group of one page is a fetched page (0121), a group of several a crawl.
	if k := kindOf(a); k != files.WebSourceCrawl {
		t.Fatalf("crawl kind %q", k)
	}
	if k := kindOf(single); k != files.WebSourcePage {
		t.Fatalf("single page kind %q", k)
	}
	if _, u := crawlOf(single); u != "https://example.com/one?id=7" {
		t.Fatalf("single page named %q, want its full address", u)
	}
	for _, id := range []string{none, s1, s2} {
		if c, _ := crawlOf(id); c != "" {
			t.Fatalf("file %s got crawl %s, want none", id, c)
		}
	}
	var placed string
	if err := pool.QueryRow(ctx, `SELECT folder_id::text FROM user_source_folders WHERE owner_user_id = $1::uuid AND kind = 'crawl' AND source_key = $2`, owner, ca).Scan(&placed); err != nil || placed != folder {
		t.Fatalf("crawl folder = %q, %v; want %s", placed, err, folder)
	}
	if n, err := bf.Backfill(ctx); err != nil || n != 0 {
		t.Fatalf("second run = %d, %v; want 0", n, err)
	}
}
