//go:build integration

package userfiles_test

import (
	"context"
	"slices"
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

// Atlas#289: a Confluence source outlives its connection. The library lists
// it under the same key before the disconnect, while it is an orphan and
// after a new connection — a NULL connection must not break the endpoint
// (it hid every other source of the owner) and the folder placement, which
// is keyed by it, must not be lost.
func TestSources_ConfluenceKeySurvivesDisconnect(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	owner := seedUser(t, pool)
	kb := seedKB(t, pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, kb, owner)
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = $1::uuid`, kb) }) //nolint:errcheck
	exec(`INSERT INTO rss_feeds (kb_id, url, title) VALUES ($1::uuid, 'https://example.org/rss', 'Feed')`, kb)

	var conn string
	if err := pool.QueryRow(ctx, `INSERT INTO confluence_connections (user_id, token) VALUES ($1::uuid, 'enc') RETURNING id::text`, owner).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO confluence_sources (kb_id, connection_id, space_key, owner_user_id) VALUES ($1::uuid, $2::uuid, 'ENG', $3::uuid)`, kb, conn, owner)

	src := userfiles.NewSourceStore(pool)
	confluenceKey := func() string {
		t.Helper()
		list, err := src.ListSources(ctx, owner)
		if err != nil {
			t.Fatalf("ListSources: %v", err)
		}
		var key string
		var rss bool
		for _, s := range list {
			switch s.Kind {
			case userfiles.SourceConfluence:
				key = s.Key
			case userfiles.SourceRSS:
				rss = true
			}
		}
		if key == "" || !rss {
			t.Fatalf("sources = %+v, want the Confluence source and the feed", list)
		}
		return key
	}

	before := confluenceKey()
	exec(`DELETE FROM confluence_connections WHERE id = $1::uuid`, conn)
	if orphan := confluenceKey(); orphan != before {
		t.Errorf("key changed to %q after the disconnect, want %q", orphan, before)
	}
	exec(`INSERT INTO confluence_connections (user_id, token) VALUES ($1::uuid, 'enc2')`, owner)
	exec(`UPDATE confluence_sources SET connection_id = (SELECT id FROM confluence_connections WHERE user_id = $1::uuid) WHERE owner_user_id = $1::uuid`, owner)
	if after := confluenceKey(); after != before {
		t.Errorf("key changed to %q after the reconnect, want %q", after, before)
	}
}

// Oracle: a page imported into a topic the caller doesn't own is that
// topic's source, neither a crawl nor a file in the caller's list; the same
// page in a topic they own is listed, and a page in no topic, or one only
// shared from the library, stays a file. Uploading a hidden page's bytes
// lists it.
func TestSources_PagesOnlyThroughOwnedTopics(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	owner := seedUser(t, pool)
	other := seedUser(t, pool)
	mine := seedKB(t, pool)
	theirs := seedKB(t, pool)
	public := seedKB(t, pool) // no owner
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($3::uuid, $4::uuid, 'owner'), ($3::uuid, $2::uuid, 'edit')`,
		mine, owner, theirs, other)
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM files WHERE kb_id = ANY($1::uuid[])`, []string{mine, theirs, public})      //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = ANY($1::uuid[])`, []string{mine, theirs, public}) //nolint:errcheck
	})
	crawlIn := func(kb string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO web_crawls (kb_id, start_url) VALUES ($1::uuid, 'https://example.org/') RETURNING id::text`, kb).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	st := userfiles.NewStore(pool)
	page := func(name, origin string, kbs ...string) string {
		t.Helper()
		f := newFile(owner, sha(name), 5)
		f.Origin = origin
		uf := mustInsert(t, st, f)
		for _, kb := range kbs {
			exec(`INSERT INTO files (kb_id, name, type, size, status, origin, storage_path, user_file_id, web_crawl_id)
			      VALUES ($1::uuid, $2, 'text/markdown', 5, 'completed', $3, $4, $5::uuid, $6::uuid)`,
				kb, name, origin, uf.StoragePath, uf.ID, crawlIn(kb))
		}
		return uf.ID
	}
	inPublic := page("pub", userfiles.OriginCrawl, public)
	inTheirs := page("theirs", userfiles.OriginURL, theirs)
	inBoth := page("both", userfiles.OriginCrawl, public, mine)
	loose := page("loose", userfiles.OriginURL)
	// A page from before crawls were recorded, first crawled into the public
	// topic, then into the caller's: it belongs to the caller's topic.
	legacy := page("legacy", userfiles.OriginCrawl)
	exec(`INSERT INTO files (kb_id, name, type, size, status, origin, storage_path, user_file_id, created_at)
	      SELECT kb, 'legacy', 'text/markdown', 5, 'completed', 'crawl', storage_path, id, at
	        FROM user_files, (VALUES ($2::uuid, now() - interval '1 hour'), ($3::uuid, now())) v(kb, at)
	       WHERE id = $1::uuid`, legacy, public, mine)
	// The same, but the public topic's copy has a recorded crawl.
	mixed := page("mixed", userfiles.OriginCrawl, public)
	copyInto := func(id, kb, origin string) {
		t.Helper()
		exec(`INSERT INTO files (kb_id, name, type, size, status, origin, storage_path, user_file_id)
		      SELECT $2::uuid, name, 'text/markdown', 5, 'completed', $3, storage_path, id FROM user_files WHERE id = $1::uuid`, id, kb, origin)
	}
	copyInto(mixed, mine, "crawl")
	// A loose page added to another person's topic from the library.
	shared := page("shared", userfiles.OriginURL)
	copyInto(shared, theirs, "upload")

	list, err := userfiles.NewSourceStore(pool).ListSources(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	var pages []string
	for _, s := range list {
		for _, k := range s.KBs {
			if k.KBID != mine {
				t.Fatalf("source %s %s lists topic %s the caller doesn't own", s.Kind, s.Key, k.KBID)
			}
		}
		pages = append(pages, s.FileIDs...)
	}
	slices.Sort(pages)
	want := []string{inBoth, legacy, mixed}
	slices.Sort(want)
	if !slices.Equal(pages, want) {
		t.Fatalf("crawled pages = %v, want only the pages in the owned topic %v", pages, want)
	}

	files, total, err := st.List(ctx, owner, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, f := range files {
		listed[f.ID] = true
	}
	if listed[inPublic] || listed[inTheirs] {
		t.Fatalf("pages only in topics the caller doesn't own are listed: %v", files)
	}
	if !listed[inBoth] || !listed[loose] || !listed[legacy] || !listed[mixed] || !listed[shared] || total != len(files) {
		t.Fatalf("files = %v (total %d), want the owned-topic pages, the loose page and the shared page", files, total)
	}

	// A hidden page is no earlier version of an upload; a listed one is.
	exec(`UPDATE user_files SET name = 'guide.md' WHERE id = ANY($1::uuid[])`, []string{inPublic, loose})
	up := newFile(owner, sha("upload"), 5)
	up.Name = "guide.md"
	cands, err := st.VersionCandidates(ctx, owner, mustInsert(t, st, up).ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].ID != loose {
		t.Fatalf("version candidates = %v, want only the listed page %s", cands, loose)
	}

	// Another web import of the hidden page keeps it hidden, an upload of its
	// bytes lists it; a listed page keeps its origin.
	for _, c := range []struct{ name, id, origin, want string }{
		{"pub", inPublic, userfiles.OriginURL, userfiles.OriginCrawl},
		{"pub", inPublic, userfiles.OriginUpload, userfiles.OriginUpload},
		{"loose", loose, userfiles.OriginUpload, userfiles.OriginURL},
	} {
		f := newFile(owner, sha(c.name), 5)
		f.Origin = c.origin
		row, created, err := st.Insert(ctx, f)
		if err != nil || created || row.ID != c.id || row.Origin != c.want {
			t.Fatalf("%s insert of %s = %+v, created %v, %v; want the existing file with origin %s", c.origin, c.name, row, created, err, c.want)
		}
	}
}

// The library lists a Confluence source by the name the user gave it, else its
// page, else its space's name, else the space key — the title the topic shows.
func TestSources_ConfluenceTitleFollowsTheNameLadder(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	owner := seedUser(t, pool)
	kb := seedKB(t, pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, kb, owner)
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = $1::uuid`, kb) }) //nolint:errcheck
	exec(`INSERT INTO confluence_sources (kb_id, space_key, owner_user_id) VALUES ($1::uuid, 'VERW002', $2::uuid)`, kb, owner)

	src := userfiles.NewSourceStore(pool)
	title := func() string {
		t.Helper()
		list, err := src.ListSources(ctx, owner)
		if err != nil {
			t.Fatalf("ListSources: %v", err)
		}
		for _, s := range list {
			if s.Kind == userfiles.SourceConfluence {
				return s.Title
			}
		}
		t.Fatalf("no Confluence source in %+v", list)
		return ""
	}
	for _, step := range []struct{ sql, want string }{
		{``, "VERW002"},
		{`UPDATE confluence_sources SET space_name = 'Verwaltung' WHERE kb_id = $1::uuid`, "Verwaltung"},
		{`UPDATE confluence_sources SET root_page_title = 'Handbuch' WHERE kb_id = $1::uuid`, "Handbuch"},
		{`UPDATE confluence_sources SET display_name = 'Mein Name' WHERE kb_id = $1::uuid`, "Mein Name"},
		{`UPDATE confluence_sources SET display_name = '', root_page_title = '' WHERE kb_id = $1::uuid`, "Verwaltung"},
	} {
		if step.sql != "" {
			exec(step.sql, kb)
		}
		if got := title(); got != step.want {
			t.Fatalf("title = %q, want %q", got, step.want)
		}
	}
}

// The same space in two topics is one library entry. It reads by the name in
// the topic that added it first, whichever row was written last.
func TestSources_ConfluenceTitleIsTheOldestTopics(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	owner := seedUser(t, pool)
	older, newer := seedKB(t, pool), seedKB(t, pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, kb := range []string{newer, older} {
		exec(`INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, kb, owner)
		t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = $1::uuid`, kb) }) //nolint:errcheck
	}
	exec(`INSERT INTO confluence_sources (kb_id, space_key, owner_user_id, display_name, created_at) VALUES
		($1::uuid, 'ENG', $3::uuid, 'Newer', now()), ($2::uuid, 'ENG', $3::uuid, 'Older', now() - interval '1 day')`, newer, older, owner)

	list, err := userfiles.NewSourceStore(pool).ListSources(ctx, owner)
	if err != nil {
		t.Fatalf("ListSources: %v", err)
	}
	if len(list) != 1 || list[0].Title != "Older" || len(list[0].KBs) != 2 {
		t.Fatalf("sources = %+v, want one entry of both topics titled Older", list)
	}
}
