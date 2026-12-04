//go:build integration

package userfiles_test

import (
	"context"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/libscreen"
	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: Atlas#246 / migration 0120 — a library file's verdict is written
// once (a second record keeps the first), and the library row reports it:
// injectionFlag with the finding when flagged, nothing for a clean file.
func TestLibraryVerdict_RecordedOnceAndListed(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ls := libscreen.NewStore(pool)
	ctx := context.Background()
	owner := seedUser(t, pool)
	flagged := mustInsert(t, st, newFile(owner, sha("e"), 5))
	clean := mustInsert(t, st, newFile(owner, sha("f"), 5))

	if v, err := ls.LibraryVerdict(ctx, flagged.ID); err != nil || v.Screened {
		t.Fatalf("new file: %+v, %v; want unscreened", v, err)
	}
	hit := []byte(`{"rule":"ignore_previous","position":3,"snippet":"Ignore all","screened_at":"2026-11-30T10:00:00Z","rules_version":1}`)
	if v, err := ls.RecordLibraryVerdict(ctx, flagged.ID, true, hit); err != nil || !v.Flag {
		t.Fatalf("record hit: %+v, %v", v, err)
	}
	if v, err := ls.RecordLibraryVerdict(ctx, flagged.ID, false, []byte(`{"screened_at":"2026-11-30T11:00:00Z","rules_version":1}`)); err != nil || !v.Flag {
		t.Errorf("second record: %+v, %v; want the first verdict kept", v, err)
	}
	if _, err := ls.RecordLibraryVerdict(ctx, clean.ID, false, []byte(`{"screened_at":"2026-11-30T10:00:00Z","rules_version":1}`)); err != nil {
		t.Fatal(err)
	}

	got, err := st.Get(ctx, owner, flagged.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.InjectionFlag || !got.InjectionScreened || !strings.Contains(string(got.InjectionDetail), "ignore_previous") {
		t.Errorf("flagged Get: flag=%v screened=%v detail=%s", got.InjectionFlag, got.InjectionScreened, got.InjectionDetail)
	}
	got, err = st.Get(ctx, owner, clean.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.InjectionFlag || !got.InjectionScreened || got.InjectionDetail != nil {
		t.Errorf("clean Get: flag=%v screened=%v detail=%s; want screened, no flag, no detail", got.InjectionFlag, got.InjectionScreened, got.InjectionDetail)
	}
}

// Oracle: libscreen.RulesVersion's contract — a verdict of an older rules
// version counts as none, so the chat path's ensureScreened screens again.
func TestLibraryVerdict_OlderRulesVersionIsUnscreened(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	owner := seedUser(t, pool)
	old := mustInsert(t, st, newFile(owner, sha("g"), 5))
	if _, err := pool.Exec(ctx, `UPDATE user_files SET injection_flag = false,
		injection_detail = jsonb_build_object('screened_at', '2026-11-30T10:00:00Z', 'rules_version', $2::int - 1)
		WHERE id = $1::uuid`, old.ID, libscreen.RulesVersion); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, owner, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.InjectionScreened {
		t.Error("an older rules version's verdict reads as screened")
	}
}
