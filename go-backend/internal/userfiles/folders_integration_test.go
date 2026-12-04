//go:build integration

package userfiles_test

import (
	"context"
	"errors"
	"testing"

	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: migration 0116's comment and API.md — owner-scoped folders, one
// name per level (case-insensitive), no cycles, deleting a folder moves its
// contents up, moving files into another owner's folder is refused.
func TestFolders(t *testing.T) {
	ctx := context.Background()
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	a, b := seedUser(t, pool), seedUser(t, pool)

	top, err := st.CreateFolder(ctx, a, " Berichte ", nil)
	if err != nil || top.Name != "Berichte" || top.ParentID != nil {
		t.Fatalf("create top: %+v %v", top, err)
	}
	if _, err := st.CreateFolder(ctx, a, "berichte", nil); !errors.Is(err, userfiles.ErrFolderNameTaken) {
		t.Fatalf("same name at top level: %v", err)
	}
	if _, err := st.CreateFolder(ctx, b, "Berichte", nil); err != nil {
		t.Fatalf("another owner may use the name: %v", err)
	}
	sub, err := st.CreateFolder(ctx, a, "2026", &top.ID)
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}
	if _, err := st.CreateFolder(ctx, b, "x", &top.ID); !errors.Is(err, userfiles.ErrFolderNotFound) {
		t.Fatalf("foreign parent: %v", err)
	}
	if _, err := st.CreateFolder(ctx, a, "  ", nil); !errors.Is(err, userfiles.ErrInvalidName) {
		t.Fatalf("blank name: %v", err)
	}
	if _, err := st.CreateFolder(ctx, a, "a\x00b", nil); !errors.Is(err, userfiles.ErrInvalidName) {
		t.Fatalf("NUL in name: %v", err)
	}
	urn := "urn:uuid:" + top.ID
	if f, err := st.CreateFolder(ctx, a, "urn-child", &urn); err != nil || f.ParentID == nil || *f.ParentID != top.ID {
		t.Fatalf("urn parent: %+v %v", f, err)
	} else if err := st.DeleteFolder(ctx, a, "urn:uuid:"+f.ID); err != nil {
		t.Fatalf("urn delete: %v", err)
	}

	// A subfolder named like its parent moves up when the parent goes.
	same, _ := st.CreateFolder(ctx, a, "Gleich", nil)
	if _, err := st.CreateFolder(ctx, a, "gleich", &same.ID); err != nil {
		t.Fatalf("same-name child: %v", err)
	}
	if err := st.DeleteFolder(ctx, a, same.ID); err != nil {
		t.Fatalf("delete parent of a same-name child: %v", err)
	}

	// Cycles.
	if _, err := st.UpdateFolder(ctx, a, top.ID, userfiles.FolderUpdate{MoveParent: true, Parent: &sub.ID}); !errors.Is(err, userfiles.ErrFolderCycle) {
		t.Fatalf("move into own child: %v", err)
	}
	if _, err := st.UpdateFolder(ctx, a, top.ID, userfiles.FolderUpdate{MoveParent: true, Parent: &top.ID}); !errors.Is(err, userfiles.ErrFolderCycle) {
		t.Fatalf("move into itself: %v", err)
	}
	if _, err := st.UpdateFolder(ctx, b, top.ID, userfiles.FolderUpdate{Name: strp("y")}); !errors.Is(err, userfiles.ErrFolderNotFound) {
		t.Fatalf("foreign rename: %v", err)
	}

	// Files move in; another owner's folder is refused.
	f := mustInsert(t, st, newFile(a, sha("f"), 10))
	if n, err := st.MoveFiles(ctx, a, []string{f.ID}, &sub.ID); err != nil || n != 1 {
		t.Fatalf("move file: %d %v", n, err)
	}
	if got, _ := st.Get(ctx, a, f.ID); got.FolderID == nil || *got.FolderID != sub.ID {
		t.Fatalf("folderId after move: %+v", got.FolderID)
	}
	if n, err := st.MoveFiles(ctx, b, []string{f.ID}, nil); err != nil || n != 0 {
		t.Fatalf("foreign file moved: %d %v", n, err)
	}
	bf, _ := st.CreateFolder(ctx, b, "fremd", nil)
	if _, err := st.MoveFiles(ctx, a, []string{f.ID}, &bf.ID); !errors.Is(err, userfiles.ErrFolderNotFound) {
		t.Fatalf("move into foreign folder: %v", err)
	}

	// Deleting the sub folder moves its file up to top.
	if err := st.DeleteFolder(ctx, a, sub.ID); err != nil {
		t.Fatalf("delete sub: %v", err)
	}
	if got, _ := st.Get(ctx, a, f.ID); got.FolderID == nil || *got.FolderID != top.ID {
		t.Fatalf("file not moved up: %+v", got.FolderID)
	}
	// Deleting top moves the file to the top level.
	if err := st.DeleteFolder(ctx, a, top.ID); err != nil {
		t.Fatalf("delete top: %v", err)
	}
	if got, _ := st.Get(ctx, a, f.ID); got.FolderID != nil {
		t.Fatalf("file not at top level: %v", *got.FolderID)
	}
	// Only the same-name child, moved up to the top level, is left.
	if list, _ := st.ListFolders(ctx, a); len(list) != 1 || list[0].Name != "gleich" || list[0].ParentID != nil {
		t.Fatalf("folders left: %+v", list)
	}
}

func strp(s string) *string { return &s }
