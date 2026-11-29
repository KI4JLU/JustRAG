package files_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/userfiles"
)

type spyVersions struct{ calls [][3]string }

func (s *spyVersions) SetReplaces(_ context.Context, owner, id, older string) error {
	s.calls = append(s.calls, [3]string{owner, id, older})
	return nil
}

// spyReplaceStore records the pending marks; busy copies refuse a mark.
type spyReplaceStore struct {
	pending   map[string]string // new copy -> old copy
	deleteOld map[string]bool
	busy      bool   // MarkPendingReplace refuses (a race lost after the add)
	successor string // PendingReplace: the copy another replace has pending
	replacing bool   // PendingReplace: the old copy is still taking another's place
}

func (s *spyReplaceStore) PendingReplace(context.Context, string) (string, bool, error) {
	return s.successor, s.replacing, nil
}

func (s *spyReplaceStore) MarkPendingReplace(_ context.Context, newCopy, oldCopy string, deleteOld bool) (bool, error) {
	if s.busy {
		return false, nil
	}
	s.pending[newCopy] = oldCopy
	s.deleteOld[newCopy] = deleteOld
	return true, nil
}

type spyFinalizer struct{ calls []string }

func (s *spyFinalizer) FinalizeReplace(_ context.Context, id string) error {
	s.calls = append(s.calls, id)
	return nil
}

type spyUnused struct{ calls []string }

func (s *spyUnused) DeleteUserFileIfUnused(_ context.Context, _, id string) (bool, error) {
	s.calls = append(s.calls, id)
	return false, nil
}

const (
	ufOld = "11111111-1111-1111-1111-111111111111"
	ufNew = "22222222-2222-2222-2222-222222222222"
)

type replaceEnv struct {
	h     *files.Handler
	store *mockStore
	v     *spyVersions
	rs    *spyReplaceStore
	fin   *spyFinalizer
	del   *spyUnused
}

// replaceHarness: user-1 owns kb-own (add + manage) and only views kb-view.
func replaceHarness(oldKBs []userfiles.KBLink) replaceEnv {
	owner := "user-1"
	store := &mockStore{kbByID: map[string]*kbaccess.KnowledgeBase{
		"kb-own":  {ID: "kb-own", UserID: &owner},
		"kb-view": {ID: "kb-view"},
	}, roleByKB: map[string]string{"kb-own": "owner", "kb-view": "view"}}
	h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), &optEnqueuer{})
	old := libFile(ufOld)
	old.KBs = oldKBs
	h.SetLibrary(&fakeLibrary{known: map[string]*userfiles.UserFile{ufOld: old, ufNew: libFile(ufNew)}})
	e := replaceEnv{h: h, store: store, v: &spyVersions{}, rs: &spyReplaceStore{pending: map[string]string{}, deleteOld: map[string]bool{}}, fin: &spyFinalizer{}, del: &spyUnused{}}
	h.SetLibraryReplace(e.v, e.rs, e.fin, e.del)
	return e
}

func replaceReq(id, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/library/files/"+id+"/replace", strings.NewReader(body))
	req.SetPathValue("id", id)
	return withUser(req, ownerUser())
}

type replaceResp struct {
	Relinked []struct {
		KBID string `json:"kbId"`
		Done bool   `json:"done"`
	} `json:"relinked"`
	Skipped []struct {
		KBID   string `json:"kbId"`
		Reason string `json:"reason"`
	} `json:"skipped"`
	DeleteOldScheduled bool `json:"deleteOldScheduled"`
}

// Oracle: the #242 decision plus the review — replace = relink: each topic
// gets B, marked as taking the place of A's copy, which stays until B's copy
// is indexed (the finalizer); the lineage is recorded first; deleteOld only
// schedules the delete for when no topic uses A.
func TestReplaceLibraryFile_DefersTheSwap(t *testing.T) {
	e := replaceHarness([]userfiles.KBLink{{KBID: "kb-own", FileID: "copy-a"}})
	rr := httptest.NewRecorder()
	e.h.ReplaceLibraryFile(rr, replaceReq(ufOld, `{"withId":"`+ufNew+`","deleteOld":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var resp replaceResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if len(resp.Relinked) != 1 || resp.Relinked[0].KBID != "kb-own" || len(resp.Skipped) != 0 || !resp.DeleteOldScheduled {
		t.Fatalf("resp = %+v", resp)
	}
	if len(e.store.created) != 1 || e.store.created[0].UserFileID != ufNew || e.store.created[0].KbID != "kb-own" {
		t.Fatalf("created = %+v", e.store.created)
	}
	if len(e.store.deletedIDs) != 0 {
		t.Fatalf("the old copy must stay until the new one is indexed: %+v", e.store.deletedIDs)
	}
	if len(e.rs.pending) != 1 {
		t.Fatalf("pending = %+v", e.rs.pending)
	}
	for _, old := range e.rs.pending {
		if old != "copy-a" {
			t.Fatalf("pending old copy = %q", old)
		}
	}
	if len(e.v.calls) != 1 || e.v.calls[0] != [3]string{"user-1", ufNew, ufOld} {
		t.Fatalf("SetReplaces = %+v", e.v.calls)
	}
	for newCopy, del := range e.rs.deleteOld {
		if !del {
			t.Fatalf("swap %s lost the delete intent", newCopy)
		}
	}
	if len(e.del.calls) != 1 || e.del.calls[0] != ufOld {
		t.Fatalf("immediate unused check = %+v", e.del.calls)
	}
}

func TestReplaceLibraryFile_SkipsTopicsWithoutRights(t *testing.T) {
	e := replaceHarness([]userfiles.KBLink{{KBID: "kb-own", FileID: "copy-a"}, {KBID: "kb-view", FileID: "copy-b"}})
	rr := httptest.NewRecorder()
	e.h.ReplaceLibraryFile(rr, replaceReq(ufOld, `{"withId":"`+ufNew+`","deleteOld":true}`))
	var resp replaceResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if rr.Code != 200 || len(resp.Skipped) != 1 || resp.Skipped[0].KBID != "kb-view" || resp.Skipped[0].Reason != "forbidden" {
		t.Fatalf("resp = %d %+v", rr.Code, resp)
	}
	for _, old := range e.rs.pending {
		if old == "copy-b" {
			t.Fatal("a topic without rights was relinked")
		}
	}
	if resp.DeleteOldScheduled {
		t.Fatal("deleteOld must not be reported as scheduled while a topic keeps A")
	}
}

// Oracle: the review — a copy already targeted by another pending replace is
// not overwritten; the topic is reported busy.
func TestReplaceLibraryFile_BusyTarget(t *testing.T) {
	e := replaceHarness([]userfiles.KBLink{{KBID: "kb-own", FileID: "copy-a"}})
	e.rs.busy = true
	rr := httptest.NewRecorder()
	e.h.ReplaceLibraryFile(rr, replaceReq(ufOld, `{"withId":"`+ufNew+`"}`))
	var resp replaceResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if rr.Code != 200 || len(resp.Skipped) != 1 || resp.Skipped[0].Reason != "busy" || len(resp.Relinked) != 0 {
		t.Fatalf("resp = %d %+v", rr.Code, resp)
	}
}

// Oracle: a replace that finds the copy taken by another replace, or the
// copy still taking an older one's place, is busy before it adds anything,
// so the topic is left as it was.
func TestReplaceLibraryFile_TakenAddsNothing(t *testing.T) {
	for name, set := range map[string]func(*spyReplaceStore){
		"another successor pending": func(s *spyReplaceStore) { s.successor = "copy-other" },
		"old copy still replacing":  func(s *spyReplaceStore) { s.replacing = true },
	} {
		t.Run(name, func(t *testing.T) {
			e := replaceHarness([]userfiles.KBLink{{KBID: "kb-own", FileID: "copy-a"}})
			set(e.rs)
			rr := httptest.NewRecorder()
			e.h.ReplaceLibraryFile(rr, replaceReq(ufOld, `{"withId":"`+ufNew+`"}`))
			var resp replaceResp
			_ = json.Unmarshal(rr.Body.Bytes(), &resp)
			if rr.Code != 200 || len(resp.Skipped) != 1 || resp.Skipped[0].Reason != "busy" {
				t.Fatalf("resp = %d %+v", rr.Code, resp)
			}
			if len(e.store.created) != 0 {
				t.Fatalf("a busy topic got a copy: %+v", e.store.created)
			}
		})
	}
}

// Oracle: a repeat of the very same replace, whose swap did not finish, is
// not busy: it finds its own pending copy and finishes the swap.
func TestReplaceLibraryFile_RepeatFinishesItsSwap(t *testing.T) {
	e := replaceHarness([]userfiles.KBLink{{KBID: "kb-own", FileID: "copy-a"}})
	e.store.copies = map[string]string{ufNew: "copy-b"}
	e.rs.successor = "copy-b"
	rr := httptest.NewRecorder()
	e.h.ReplaceLibraryFile(rr, replaceReq(ufOld, `{"withId":"`+ufNew+`"}`))
	var resp replaceResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if rr.Code != 200 || len(resp.Skipped) != 0 || len(resp.Relinked) != 1 {
		t.Fatalf("resp = %d %+v", rr.Code, resp)
	}
	if len(e.fin.calls) != 1 {
		t.Fatalf("finalizer calls %v, want one", e.fin.calls)
	}
}

func TestReplaceLibraryFile_Refusals(t *testing.T) {
	e := replaceHarness(nil)
	for name, c := range map[string]struct {
		id, body string
		status   int
	}{
		"self":      {ufOld, `{"withId":"` + ufOld + `"}`, 400},
		"foreign":   {ufOld, `{"withId":"33333333-3333-3333-3333-333333333333"}`, 404},
		"malformed": {"x", `{"withId":"` + ufNew + `"}`, 404},
		"bad body":  {ufOld, `{`, 400},
	} {
		rr := httptest.NewRecorder()
		e.h.ReplaceLibraryFile(rr, replaceReq(c.id, c.body))
		if rr.Code != c.status {
			t.Errorf("%s: %d, want %d", name, rr.Code, c.status)
		}
	}
	rr := httptest.NewRecorder()
	req := replaceReq(ufOld, `{"withId":"`+ufNew+`"}`)
	req.Header.Set("X-KB-Preview-Role", "view")
	e.h.ReplaceLibraryFile(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Errorf("preview write: %d, want 403", rr.Code)
	}
}
