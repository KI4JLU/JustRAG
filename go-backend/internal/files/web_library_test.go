package files_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/userfiles"
)

// Oracle: the #241 decision — a crawled or searched page becomes a library
// file of the topic's owner (the importer only for a public topic, which has
// none); the topic copy records the importer as uploader; a page the topic
// already holds is skipped, not duplicated.
func TestAddSources_ViaLibrary_OwnedByTopicOwner(t *testing.T) {
	owner := "kb-owner-1"
	kb := &kbaccess.KnowledgeBase{ID: "kb-1", UserID: &owner}
	store := &mockStore{kb: kb}
	h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), &optEnqueuer{})
	lib := &fakeLibrary{ingested: &userfiles.UserFile{ID: "uf-p", Name: "A_x.md", Mime: "text/markdown", StoragePath: libPath + "/uf-p"}}
	h.SetLibrary(lib)

	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/add-sources",
		strings.NewReader(`{"pages":[{"title":"A","url":"https://example.com/a","content":"one"}]}`))
	req.SetPathValue("id", "kb-1")
	req = withKBAccess(withUser(req, ingestUser()), kb)
	rr := httptest.NewRecorder()
	h.AddSources(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if len(lib.ingestOwners) != 1 || lib.ingestOwners[0] != owner {
		t.Fatalf("library owner = %v, want the topic owner", lib.ingestOwners)
	}
	c := store.created[0]
	if c.UserFileID != "uf-p" || c.Origin != "crawl" || c.UploadedBy != ingestUser().ID || c.Type != "text/markdown" {
		t.Fatalf("CreateFile = %+v", c)
	}

	// The same page again: skipped.
	store.copies = map[string]string{"uf-p": "row-1"}
	rr = httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/add-sources",
		strings.NewReader(`{"pages":[{"title":"A","url":"https://example.com/a","content":"one"}]}`))
	req2.SetPathValue("id", "kb-1")
	h.AddSources(rr, withKBAccess(withUser(req2, ingestUser()), kb))
	var resp struct {
		Files   []json.RawMessage `json:"files"`
		Skipped []struct {
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if rr.Code != http.StatusCreated || len(resp.Files) != 0 || len(resp.Skipped) != 1 || resp.Skipped[0].Reason != "already_in_kb" {
		t.Fatalf("duplicate page: %d %s", rr.Code, rr.Body.String())
	}
}

func TestAddSources_ViaLibrary_PublicTopicFallsBackToImporter(t *testing.T) {
	kb := &kbaccess.KnowledgeBase{ID: "kb-pub", IsGlobal: true}
	store := &mockStore{kb: kb}
	h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), &optEnqueuer{})
	lib := &fakeLibrary{ingested: &userfiles.UserFile{ID: "uf-q", StoragePath: libPath + "/uf-q"}}
	h.SetLibrary(lib)
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-pub/add-sources",
		strings.NewReader(`{"pages":[{"title":"B","url":"https://example.com/b","content":"two"}]}`))
	req.SetPathValue("id", "kb-pub")
	rr := httptest.NewRecorder()
	h.AddSources(rr, withKBAccess(withUser(req, ingestUser()), kb))
	if rr.Code != http.StatusCreated || len(lib.ingestOwners) != 1 || lib.ingestOwners[0] != ingestUser().ID {
		t.Fatalf("public topic: %d owners=%v", rr.Code, lib.ingestOwners)
	}
}

// Oracle: the review — an editor hitting the topic owner's quota learns the
// code, not the owner's usage numbers.
func TestAddSources_ViaLibrary_QuotaIsGenericForEditors(t *testing.T) {
	owner := "kb-owner-1"
	kb := &kbaccess.KnowledgeBase{ID: "kb-1", UserID: &owner}
	h := files.NewHandlerWithEnqueuer(&mockStore{kb: kb}, &mockStorage{}, noopChunks(), &optEnqueuer{})
	h.SetLibrary(&fakeLibrary{ingestErr: &userfiles.QuotaError{UsedBytes: 900, QuotaBytes: 1000}})
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/add-sources",
		strings.NewReader(`{"pages":[{"title":"A","url":"https://example.com/a","content":"one"}]}`))
	req.SetPathValue("id", "kb-1")
	rr := httptest.NewRecorder()
	h.AddSources(rr, withKBAccess(withUser(req, ingestUser()), kb))
	if rr.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rr.Body.String(), `"code":"quota_exceeded"`) || strings.Contains(rr.Body.String(), "usedBytes") {
		t.Fatalf("editor quota: %d %s", rr.Code, rr.Body.String())
	}
}
