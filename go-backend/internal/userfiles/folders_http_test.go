package userfiles

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// folderSpy records what the folder handlers pass to the store.
type folderSpy struct {
	*fakeStore
	upd      *FolderUpdate
	moveIDs  []string
	moveDest *string
	err      error
}

func (s *folderSpy) UpdateFolder(_ context.Context, _, id string, upd FolderUpdate) (*Folder, error) {
	s.upd = &upd
	if s.err != nil {
		return nil, s.err
	}
	return &Folder{ID: id, Name: "x"}, nil
}

func (s *folderSpy) MoveFiles(_ context.Context, _ string, ids []string, folderID *string) (int, error) {
	s.moveIDs, s.moveDest = ids, folderID
	return len(ids), s.err
}

func folderHarness(spy *folderSpy) *harness {
	h := newHarness(0)
	spy.fakeStore = h.store
	hd := NewHandler(spy, nil, h.stor, fakeLimits{}, fakeQuota(0))
	h.mux.HandleFunc("PATCH /api/library/folders/{id}", hd.UpdateFolder)
	h.mux.HandleFunc("POST /api/library/files/move", hd.MoveFiles)
	return h
}

// Oracle: the API.md contract — a present "parentId" moves (null = top
// level), an absent one leaves the parent; an empty patch is 400.
func TestUpdateFolder_ParentPresence(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	cases := []struct {
		name, body string
		status     int
		move       bool
		toTop      bool
		rename     bool
	}{
		{"rename only", `{"name":"Neu"}`, 200, false, false, true},
		{"move to top", `{"parentId":null}`, 200, true, true, false},
		{"move into", `{"parentId":"22222222-2222-2222-2222-222222222222"}`, 200, true, false, false},
		{"empty", `{}`, 400, false, false, false},
		{"bad json", `{`, 400, false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spy := &folderSpy{}
			rec := folderHarness(spy).do(userA(), httptest.NewRequest(http.MethodPatch, "/api/library/folders/"+id, strings.NewReader(c.body)))
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d (%s)", rec.Code, c.status, rec.Body.String())
			}
			if c.status != 200 {
				if spy.upd != nil {
					t.Fatal("store reached on a refused patch")
				}
				return
			}
			if spy.upd.MoveParent != c.move || (spy.upd.Parent == nil) != (c.toTop || !c.move) || (spy.upd.Name != nil) != c.rename {
				t.Fatalf("update %+v", *spy.upd)
			}
		})
	}
}

func TestUpdateFolder_Errors(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{ErrFolderNotFound, 404}, {ErrInvalidName, 400}, {ErrFolderNameTaken, 409}, {ErrFolderCycle, 400},
	}
	for _, c := range cases {
		spy := &folderSpy{err: c.err}
		rec := folderHarness(spy).do(userA(), httptest.NewRequest(http.MethodPatch, "/api/library/folders/x", strings.NewReader(`{"name":"a"}`)))
		if rec.Code != c.status {
			t.Fatalf("%v: status %d, want %d", c.err, rec.Code, c.status)
		}
	}
}

func TestMoveFiles_Validation(t *testing.T) {
	spy := &folderSpy{}
	h := folderHarness(spy)
	if rec := h.do(userA(), httptest.NewRequest(http.MethodPost, "/api/library/files/move", strings.NewReader(`{"ids":[],"folderId":null}`))); rec.Code != 400 {
		t.Fatalf("empty ids: %d", rec.Code)
	}
	if rec := h.do(userA(), httptest.NewRequest(http.MethodPost, "/api/library/files/move", strings.NewReader(`{"ids":["a"]}`))); rec.Code != 400 || spy.moveIDs != nil {
		t.Fatalf("missing folderId must not move to the top level: %d", rec.Code)
	}
	if rec := h.do("", httptest.NewRequest(http.MethodPost, "/api/library/files/move", strings.NewReader(`{"ids":["a"]}`))); rec.Code != 401 {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	rec := h.do(userA(), httptest.NewRequest(http.MethodPost, "/api/library/files/move", strings.NewReader(`{"ids":["a","b"],"folderId":null}`)))
	if rec.Code != 200 || spy.moveDest != nil || len(spy.moveIDs) != 2 || !strings.Contains(rec.Body.String(), `"moved":2`) {
		t.Fatalf("move to top: %d %s", rec.Code, rec.Body.String())
	}
}
