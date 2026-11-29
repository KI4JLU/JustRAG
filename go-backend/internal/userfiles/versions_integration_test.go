//go:build integration

package userfiles_test

import (
	"context"
	"errors"
	"testing"

	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: migration 0110 and the #242 contract — replaces links two files of
// one owner (never across owners, never to itself); candidates are the
// owner's same-extension files with the same normalised name.
func TestVersions(t *testing.T) {
	ctx := context.Background()
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	a, b := seedUser(t, pool), seedUser(t, pool)

	nf := func(owner, s, name string) *userfiles.UserFile {
		f := newFile(owner, sha(s), 10)
		f.Name = name
		return mustInsert(t, st, f)
	}
	v1 := nf(a, "1", "Haushalt_2025.xlsx")
	nf(a, "2", "Haushalt-final.pdf") // other extension
	nf(a, "3", "Reisekosten.xlsx")   // other name
	nf(b, "4", "Haushalt.xlsx")      // other owner
	v2 := nf(a, "5", "haushalt (1).xlsx")

	got, err := st.VersionCandidates(ctx, a, v2.ID)
	if err != nil || len(got) != 1 || got[0].ID != v1.ID {
		t.Fatalf("candidates = %+v %v", got, err)
	}

	if err := st.SetReplaces(ctx, a, v2.ID, v1.ID); err != nil {
		t.Fatalf("SetReplaces: %v", err)
	}
	if f, _ := st.Get(ctx, a, v2.ID); f.ReplacesID == nil || *f.ReplacesID != v1.ID {
		t.Fatalf("replacesId = %v", f.ReplacesID)
	}
	if err := st.SetReplaces(ctx, a, v2.ID, v2.ID); !errors.Is(err, userfiles.ErrSelfReplace) {
		t.Fatalf("self: %v", err)
	}
	foreign := nf(b, "6", "x.xlsx")
	if err := st.SetReplaces(ctx, a, v2.ID, foreign.ID); !errors.Is(err, userfiles.ErrNotFound) {
		t.Fatalf("foreign older: %v", err)
	}
}
