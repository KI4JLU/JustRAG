//go:build integration

package userfiles_test

import (
	"context"
	"testing"

	"github.com/justrag/go-backend/internal/libfacts"
	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: Atlas#244 / migration 0121 — counts and summary are recorded once
// (a later record keeps the first), an unpaginated file has no page count,
// and the library row reports what is known.
func TestLibraryFacts_RecordedOnceAndListed(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	fs := libfacts.NewStore(pool)
	ctx := context.Background()
	owner := seedUser(t, pool)
	f := mustInsert(t, st, newFile(owner, sha("g"), 5))
	plain := mustInsert(t, st, newFile(owner, sha("h"), 5))

	if m, err := fs.MissingFacts(ctx, f.ID); err != nil || !m.Counts || !m.Summary {
		t.Fatalf("new file missing = %+v, %v; want both", m, err)
	}
	got, err := st.Get(ctx, owner, f.ID)
	if err != nil || got.Tokens != nil || got.Pages != nil || got.Summary != nil {
		t.Fatalf("new file facts: %+v %+v %+v (%v); want none", got.Tokens, got.Pages, got.Summary, err)
	}

	if err := fs.RecordCounts(ctx, f.ID, 1200, 4); err != nil {
		t.Fatal(err)
	}
	if err := fs.RecordCounts(ctx, f.ID, 9, 9); err != nil {
		t.Fatal(err)
	}
	if err := fs.RecordSummary(ctx, f.ID, "Eine Urlaubsregelung."); err != nil {
		t.Fatal(err)
	}
	if err := fs.RecordSummary(ctx, f.ID, "anders"); err != nil {
		t.Fatal(err)
	}
	if err := fs.RecordCounts(ctx, plain.ID, 30, 0); err != nil {
		t.Fatal(err)
	}

	got, err = st.Get(ctx, owner, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tokens == nil || *got.Tokens != 1200 || got.Pages == nil || *got.Pages != 4 || got.Summary == nil || *got.Summary != "Eine Urlaubsregelung." {
		t.Errorf("facts = %v %v %v, want the first record", got.Tokens, got.Pages, got.Summary)
	}
	if m, _ := fs.MissingFacts(ctx, f.ID); m.Counts || m.Summary {
		t.Errorf("missing after record = %+v", m)
	}
	got, err = st.Get(ctx, owner, plain.ID)
	if err != nil || got.Tokens == nil || *got.Tokens != 30 || got.Pages != nil {
		t.Errorf("unpaginated facts = %v pages %v (%v); want 30 tokens, no pages", got.Tokens, got.Pages, err)
	}
}

// Oracle: Atlas#244 review — a text-only parse records tokens and leaves the
// page count to a later paginated parse.
func TestLibraryFacts_PagesFilledLater(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	fs := libfacts.NewStore(pool)
	ctx := context.Background()
	owner := seedUser(t, pool)
	f := mustInsert(t, st, newFile(owner, sha("i"), 5))

	if err := fs.RecordCounts(ctx, f.ID, 100, 0); err != nil {
		t.Fatal(err)
	}
	if m, _ := fs.MissingFacts(ctx, f.ID); !m.Counts {
		t.Error("pages still unknown: counts must count as missing")
	}
	if err := fs.RecordCounts(ctx, f.ID, 999, 7); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, owner, f.ID)
	if err != nil || got.Tokens == nil || *got.Tokens != 100 || got.Pages == nil || *got.Pages != 7 {
		t.Errorf("facts = %v / %v (%v); want the first tokens and the later pages", got.Tokens, got.Pages, err)
	}
}
