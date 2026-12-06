//go:build integration

package userfiles_test

import (
	"context"
	"testing"

	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: GET /api/library/sources lists the synced sources of the topics
// the caller owns — nobody else's — and each crawl with its pages (recorded
// crawl, or the topic for a page crawled before); a source moves into a
// folder and back, and deleting the folder moves it up.
func TestSources_ListMoveAndFolderDelete(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	owner := seedUser(t, pool)
	other := seedUser(t, pool)
	mine := seedKB(t, pool)
	second := seedKB(t, pool)
	theirs := seedKB(t, pool)
	for _, m := range []struct{ kb, user string }{{mine, owner}, {second, owner}, {theirs, other}} {
		if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, m.kb, m.user); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = ANY($1::uuid[])`, []string{mine, second, theirs}) //nolint:errcheck
	})
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var feed, crawl string
	if err := pool.QueryRow(ctx, `INSERT INTO rss_feeds (kb_id, url, title) VALUES ($1::uuid, 'https://example.org/rss', 'Feed') RETURNING id::text`, mine).Scan(&feed); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO rss_feeds (kb_id, url, title) VALUES ($1::uuid, 'https://example.org/theirs', 'Theirs')`, theirs)
	exec(`INSERT INTO files (kb_id, name, type, size, status, origin, rss_feed_id, storage_path)
	      VALUES ($1::uuid, 'item.md', 'text/markdown', 12, 'completed', 'rss', $2::uuid, 'x/item.md')`, mine, feed)
	if err := pool.QueryRow(ctx, `INSERT INTO web_crawls (kb_id, start_url) VALUES ($1::uuid, 'https://example.org/') RETURNING id::text`, mine).Scan(&crawl); err != nil {
		t.Fatal(err)
	}
	st := userfiles.NewStore(pool)
	page := func(name, crawlID string) string {
		t.Helper()
		f := newFile(owner, sha(name), 5)
		f.Origin = userfiles.OriginCrawl
		uf := mustInsert(t, st, f)
		exec(`INSERT INTO files (kb_id, name, type, size, status, origin, storage_path, user_file_id, web_crawl_id)
		      VALUES ($1::uuid, $2, 'text/markdown', 5, 'completed', 'crawl', $3, $4::uuid, NULLIF($5, '')::uuid)`,
			mine, name, uf.StoragePath, uf.ID, crawlID)
		return uf.ID
	}
	p1 := page("p1", crawl)
	old := page("p2", "")
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM files WHERE kb_id = ANY($1::uuid[])`, []string{mine, second}) }) //nolint:errcheck

	// A second topic of the owner crawls p1 again, and a page whose bytes
	// were first uploaded: both belong to that crawl too.
	var crawl2 string
	if err := pool.QueryRow(ctx, `INSERT INTO web_crawls (kb_id, start_url) VALUES ($1::uuid, 'https://example.net/') RETURNING id::text`, second).Scan(&crawl2); err != nil {
		t.Fatal(err)
	}
	copyInto := func(kb, ufID, crawlID string) {
		t.Helper()
		exec(`INSERT INTO files (kb_id, name, type, size, status, origin, storage_path, user_file_id, web_crawl_id)
		      SELECT $1::uuid, name, 'text/markdown', 5, 'completed', 'crawl', storage_path, id, NULLIF($3, '')::uuid
		        FROM user_files WHERE id = $2::uuid`, kb, ufID, crawlID)
	}
	copyInto(second, p1, crawl2)
	uploaded := mustInsert(t, st, newFile(owner, sha("up"), 5))
	copyInto(second, uploaded.ID, crawl2)
	// A crawled page whose crawled copies are all gone is no crawl's.
	gone := page("p3", "")
	exec(`DELETE FROM files WHERE user_file_id = $1::uuid`, gone)

	src := userfiles.NewSourceStore(pool)
	byKey := func() map[string]userfiles.Source {
		t.Helper()
		list, err := src.ListSources(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]userfiles.Source{}
		for _, s := range list {
			out[s.Kind+" "+s.Key] = s
		}
		return out
	}
	got := byKey()
	if len(got) != 4 {
		t.Fatalf("sources = %+v, want the feed, two crawls and the topic's older crawl", got)
	}
	if c := got["crawl "+crawl2]; len(c.FileIDs) != 2 || len(c.KBs) != 1 || c.KBs[0].KBID != second {
		t.Fatalf("second crawl = %+v, want p1 and the uploaded page", c)
	}
	for _, s := range got {
		for _, id := range s.FileIDs {
			if id == gone {
				t.Fatalf("a page without crawled copies is in %s %s", s.Kind, s.Key)
			}
		}
	}
	rss := got["rss https://example.org/rss"]
	if rss.EntryCount != 1 || rss.Size != 12 || len(rss.KBs) != 1 || rss.KBs[0].SourceID != feed {
		t.Fatalf("rss = %+v", rss)
	}
	if c := got["crawl "+crawl]; c.URL != "https://example.org/" || len(c.FileIDs) != 1 || c.FileIDs[0] != p1 {
		t.Fatalf("crawl = %+v", c)
	}
	if c := got["crawl topic:"+mine]; len(c.FileIDs) != 1 || c.FileIDs[0] != old {
		t.Fatalf("older crawl = %+v", c)
	}

	parent, err := st.CreateFolder(ctx, owner, "Web", nil)
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateFolder(ctx, owner, "Feeds", &parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	ref := userfiles.SourceRef{Kind: userfiles.SourceRSS, Key: "https://example.org/rss"}
	if n, err := src.MoveSources(ctx, owner, []userfiles.SourceRef{ref, ref}, &child.ID); err != nil || n != 1 {
		t.Fatalf("move = %d, %v", n, err)
	}
	if f := byKey()["rss https://example.org/rss"].FolderID; f == nil || *f != child.ID {
		t.Fatalf("folder = %v, want %s", f, child.ID)
	}
	// Another owner's folder: not found.
	foreign, err := st.CreateFolder(ctx, other, "X", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.MoveSources(ctx, owner, []userfiles.SourceRef{ref}, &foreign.ID); err != userfiles.ErrFolderNotFound {
		t.Fatalf("foreign folder: %v", err)
	}
	if err := st.DeleteFolder(ctx, owner, child.ID); err != nil {
		t.Fatal(err)
	}
	if f := byKey()["rss https://example.org/rss"].FolderID; f == nil || *f != parent.ID {
		t.Fatalf("after deleting its folder: %v, want the parent %s", f, parent.ID)
	}
	if err := st.DeleteFolder(ctx, owner, parent.ID); err != nil {
		t.Fatal(err)
	}
	if f := byKey()["rss https://example.org/rss"].FolderID; f != nil {
		t.Fatalf("after deleting the top folder: %v, want the top level", *f)
	}
	if n, err := src.MoveSources(ctx, owner, []userfiles.SourceRef{ref, ref}, nil); err != nil || n != 1 {
		t.Fatalf("move to the top level = %d, %v; want 1", n, err)
	}
}
