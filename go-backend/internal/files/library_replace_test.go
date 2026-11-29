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

type replaceKBs struct {
	kbs   map[string]*kbaccess.KnowledgeBase
	roles map[string]string
}

func (r replaceKBs) GetKBByID(_ context.Context, id string) (*kbaccess.KnowledgeBase, error) {
	return r.kbs[id], nil
}

func (r replaceKBs) GetKBRole(_ context.Context, kbID, _ string) (string, error) {
	return r.roles[kbID], nil
}

type spyVersions struct{ calls [][3]string }

func (s *spyVersions) SetReplaces(_ context.Context, owner, id, older string) error {
	s.calls = append(s.calls, [3]string{owner, id, older})
	return nil
}

type spyUFDeleter struct{ deleted []string }

func (s *spyUFDeleter) DeleteUserFile(_ context.Context, _, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}

const (
	ufOld = "11111111-1111-1111-1111-111111111111"
	ufNew = "22222222-2222-2222-2222-222222222222"
)

func replaceHarness(oldKBs []userfiles.KBLink) (*files.Handler, *mockStore, *spyVersions, *spyUFDeleter) {
	store := &mockStore{}
	h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), &optEnqueuer{})
	old := libFile(ufOld)
	old.KBs = oldKBs
	h.SetLibrary(&fakeLibrary{known: map[string]*userfiles.UserFile{ufOld: old, ufNew: libFile(ufNew)}})
	owner := "user-1"
	kbs := replaceKBs{
		kbs: map[string]*kbaccess.KnowledgeBase{
			"kb-own":  {ID: "kb-own", UserID: &owner},
			"kb-view": {ID: "kb-view"},
		},
		roles: map[string]string{"kb-own": "owner", "kb-view": "view"},
	}
	v, d := &spyVersions{}, &spyUFDeleter{}
	h.SetLibraryReplace(v, d, kbs)
	return h, store, v, d
}

func replaceReq(id, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/library/files/"+id+"/replace", strings.NewReader(body))
	req.SetPathValue("id", id)
	return withUser(req, ownerUser())
}

type replaceResp struct {
	Relinked []string `json:"relinked"`
	Skipped  []struct {
		KBID   string `json:"kbId"`
		Reason string `json:"reason"`
	} `json:"skipped"`
	OldDeleted bool `json:"oldDeleted"`
}

// Oracle: the #242 decision — replace = relink: every topic using A gets B
// and loses A's copy; B records that it replaces A; deleteOld deletes A only
// when no topic was left on it.
func TestReplaceLibraryFile_RelinksAndRecords(t *testing.T) {
	h, store, v, d := replaceHarness([]userfiles.KBLink{{KBID: "kb-own", FileID: "copy-a"}})
	rr := httptest.NewRecorder()
	h.ReplaceLibraryFile(rr, replaceReq(ufOld, `{"withId":"`+ufNew+`","deleteOld":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var resp replaceResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if len(resp.Relinked) != 1 || resp.Relinked[0] != "kb-own" || len(resp.Skipped) != 0 || !resp.OldDeleted {
		t.Fatalf("resp = %+v", resp)
	}
	if len(store.created) != 1 || store.created[0].UserFileID != ufNew || store.created[0].KbID != "kb-own" {
		t.Fatalf("created = %+v", store.created)
	}
	if len(store.deletedIDs) != 1 || store.deletedIDs[0] != "copy-a" {
		t.Fatalf("old copy not removed: %+v", store.deletedIDs)
	}
	if len(v.calls) != 1 || v.calls[0] != [3]string{"user-1", ufNew, ufOld} {
		t.Fatalf("SetReplaces = %+v", v.calls)
	}
	if len(d.deleted) != 1 || d.deleted[0] != ufOld {
		t.Fatalf("old file not deleted: %+v", d.deleted)
	}
}

func TestReplaceLibraryFile_SkipsTopicsWithoutRights(t *testing.T) {
	h, store, _, d := replaceHarness([]userfiles.KBLink{{KBID: "kb-own", FileID: "copy-a"}, {KBID: "kb-view", FileID: "copy-b"}})
	rr := httptest.NewRecorder()
	h.ReplaceLibraryFile(rr, replaceReq(ufOld, `{"withId":"`+ufNew+`","deleteOld":true}`))
	var resp replaceResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if rr.Code != 200 || len(resp.Skipped) != 1 || resp.Skipped[0].KBID != "kb-view" || resp.Skipped[0].Reason != "forbidden" {
		t.Fatalf("resp = %d %+v", rr.Code, resp)
	}
	for _, id := range store.deletedIDs {
		if id == "copy-b" {
			t.Fatal("a topic without rights lost the old copy")
		}
	}
	if resp.OldDeleted || len(d.deleted) != 0 {
		t.Fatal("deleteOld must not delete A while a topic still uses it")
	}
}

func TestReplaceLibraryFile_Refusals(t *testing.T) {
	h, _, _, _ := replaceHarness(nil)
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
		h.ReplaceLibraryFile(rr, replaceReq(c.id, c.body))
		if rr.Code != c.status {
			t.Errorf("%s: %d, want %d", name, rr.Code, c.status)
		}
	}
}
