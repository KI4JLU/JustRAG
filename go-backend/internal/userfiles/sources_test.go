package userfiles

import (
	"strings"
	"testing"
	"time"
)

// Oracle: the library's synced-source contract — one entry per (kind, key)
// whatever the number of subscribing topics, with the largest subscription's
// count and size, the newest item's time, the user's folder; a crawl gathers
// its pages; newest first.
func TestGroupSources(t *testing.T) {
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	at := func(h int) *time.Time { v := t0.Add(time.Duration(h) * time.Hour); return &v }
	subs := []subRow{
		{Kind: SourceRSS, Key: "https://hrz/rss", Title: "", KBID: "kb1", SourceID: "fa", Status: "active", CreatedAt: *at(0), Count: 39, Size: 100, Newest: at(9)},
		{Kind: SourceRSS, Key: "https://hrz/rss", Title: "Aktuelles", KBID: "kb2", SourceID: "fb", Status: "error", CreatedAt: *at(1), Count: 12, Size: 30, Newest: at(5)},
		{Kind: SourceGit, Key: "https://github.com/x/y@main", KBID: "kb1", SourceID: "g1", Status: "active", CreatedAt: *at(2), Count: 0},
		{Kind: SourceCrawl, Key: "c1", URL: "https://example.org/", KBID: "kb1", SourceID: "c1", CreatedAt: *at(3), Count: 1, Size: 5, Newest: at(4), FileID: "p1"},
		{Kind: SourceCrawl, Key: "c1", URL: "https://example.org/", KBID: "kb1", SourceID: "c1", CreatedAt: *at(3), Count: 1, Size: 7, Newest: at(6), FileID: "p2"},
	}
	folder := "d1"
	got := groupSources(subs, map[SourceRef]string{{Kind: SourceRSS, Key: "https://hrz/rss"}: folder})
	if len(got) != 3 {
		t.Fatalf("got %d sources, want 3: %+v", len(got), got)
	}
	rss, crawl, git := got[0], got[1], got[2]
	if rss.Kind != SourceRSS || crawl.Kind != SourceCrawl || git.Kind != SourceGit {
		t.Fatalf("order %s, %s, %s; want newest item first", rss.Kind, crawl.Kind, git.Kind)
	}
	if rss.Title != "Aktuelles" || rss.EntryCount != 39 || rss.Size != 100 || len(rss.KBs) != 2 || !rss.UpdatedAt.Equal(*at(9)) || !rss.CreatedAt.Equal(*at(0)) {
		t.Fatalf("rss = %+v", rss)
	}
	if rss.FolderID == nil || *rss.FolderID != folder || git.FolderID != nil {
		t.Fatalf("folders: rss %v, git %v", rss.FolderID, git.FolderID)
	}
	if crawl.EntryCount != 2 || crawl.Size != 12 || len(crawl.FileIDs) != 2 || len(crawl.KBs) != 1 || !crawl.UpdatedAt.Equal(*at(6)) {
		t.Fatalf("crawl = %+v", crawl)
	}
	if !git.UpdatedAt.Equal(*at(2)) || git.EntryCount != 0 {
		t.Fatalf("git = %+v, want its creation as update", git)
	}
}

func TestValidSourceRef(t *testing.T) {
	for _, c := range []struct {
		ref  SourceRef
		want bool
	}{
		{SourceRef{Kind: SourceRSS, Key: "https://x"}, true},
		{SourceRef{Kind: SourceCrawl, Key: "topic:kb1"}, true},
		{SourceRef{Kind: "upload", Key: "x"}, false},
		{SourceRef{Kind: SourceGit, Key: ""}, false},
		{SourceRef{Kind: SourceRSS, Key: "https://x\x00"}, false},
		{SourceRef{Kind: SourceRSS, Key: "https://" + strings.Repeat("x", maxSourceKeyBytes)}, false},
	} {
		if got := validSourceRef(c.ref); got != c.want {
			t.Errorf("validSourceRef(%+v) = %v, want %v", c.ref, got, c.want)
		}
	}
}

// Oracle: the contract's grouping rules hold whatever order the rows come
// in — count and size are one subscription's (most items, then most bytes),
// and a source without items is updated at its earliest creation.
func TestGroupSources_OrderIndependent(t *testing.T) {
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	rows := []subRow{
		{Kind: SourceGit, Key: "r@main", KBID: "kb1", CreatedAt: t0.Add(2 * time.Hour), Count: 3, Size: 10},
		{Kind: SourceGit, Key: "r@main", KBID: "kb2", CreatedAt: t0, Count: 2, Size: 50},
		{Kind: SourceGit, Key: "r@main", KBID: "kb3", CreatedAt: t0.Add(time.Hour), Count: 3, Size: 20},
	}
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 0, 2}} {
		subs := make([]subRow, len(order))
		for i, j := range order {
			subs[i] = rows[j]
		}
		got := groupSources(subs, nil)
		if len(got) != 1 {
			t.Fatalf("order %v: %d sources", order, len(got))
		}
		g := got[0]
		if g.EntryCount != 3 || g.Size != 20 || !g.UpdatedAt.Equal(t0) || !g.CreatedAt.Equal(t0) {
			t.Fatalf("order %v: %+v, want 3 entries, 20 bytes, updated at the earliest creation", order, g)
		}
	}
}
