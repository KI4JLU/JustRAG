//go:build integration

package userfiles_test

import (
	"context"
	"testing"

	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: migration 0118's contract — a library file records where it came
// from when it is created (upload by default), the list returns it, and a
// dedup hit keeps the first origin.
func TestOrigin_StoredListedAndKeptOnDedup(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	owner := seedUser(t, pool)

	up := mustInsert(t, st, newFile(owner, sha("o1"), 10))
	if up.Origin != userfiles.OriginUpload {
		t.Fatalf("default origin %q, want upload", up.Origin)
	}
	page := newFile(owner, sha("o2"), 10)
	page.Origin = userfiles.OriginURL
	web := mustInsert(t, st, page)
	if web.Origin != userfiles.OriginURL {
		t.Fatalf("web page origin %q, want url", web.Origin)
	}

	items, _, err := st.List(ctx, owner, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range items {
		got[f.ID] = f.Origin
	}
	if got[up.ID] != userfiles.OriginUpload || got[web.ID] != userfiles.OriginURL {
		t.Fatalf("listed origins %v", got)
	}

	// The same bytes uploaded again: the existing web page, still url.
	row, created, err := st.Insert(ctx, newFile(owner, sha("o2"), 10))
	if err != nil || created || row.ID != web.ID || row.Origin != userfiles.OriginURL {
		t.Fatalf("dedup hit = %+v created=%v err=%v, want the url row unchanged", row, created, err)
	}
}

// Oracle: the CHECK of migration 0118 — only the four library origins.
func TestOrigin_RejectsUnknown(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	owner := seedUser(t, pool)
	f := newFile(owner, sha("o3"), 1)
	f.Origin = "rss"
	if _, _, err := st.Insert(context.Background(), f); err == nil {
		t.Fatal("insert with origin rss succeeded, want the CHECK to refuse it")
	}
}
