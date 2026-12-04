package files_test

import (
	"context"
	"encoding/json"
	"fmt"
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
	// A page sent without a crawl (a web search result) is a fetched page
	// (the „Web" filter reads the origin).
	if lib.ingestOrigins[0] != userfiles.OriginURL {
		t.Fatalf("library origin = %v, want url", lib.ingestOrigins)
	}
	c := store.created[0]
	if c.UserFileID != "uf-p" || c.Origin != "url" || c.UploadedBy != ingestUser().ID || c.Type != "text/markdown" {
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

type fakeCrawls struct {
	kbID, startURL, userID string
	calls                  int
	kinds                  []string
	deleted                []string
}

func (f *fakeCrawls) DeleteUnusedWebCrawl(_ context.Context, crawlID string) error {
	f.deleted = append(f.deleted, crawlID)
	return nil
}

func (f *fakeCrawls) CreateWebCrawl(_ context.Context, kbID, startURL, userID, kind string) (string, error) {
	f.calls++
	f.kinds = append(f.kinds, kind)
	if kind == files.WebSourcePage {
		return fmt.Sprintf("page-%d", f.calls), nil
	}
	f.kbID, f.startURL, f.userID = kbID, startURL, userID
	return "crawl-1", nil
}

// Oracle: migration 0123's contract — the pages of one add-sources call with
// a crawl are recorded as one crawl of the topic, and each copy points at it;
// without a crawl each page is a web source of its own (0125); a start URL
// that is not http(s) is a 400.
func TestAddSources_RecordsTheCrawl(t *testing.T) {
	owner := "kb-owner-1"
	kb := &kbaccess.KnowledgeBase{ID: "kb-1", UserID: &owner}
	var ingestErr error
	post := func(body string) (*httptest.ResponseRecorder, *mockStore, *fakeCrawls) {
		store := &mockStore{kb: kb}
		h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), &optEnqueuer{})
		h.SetLibrary(&fakeLibrary{ingestErr: ingestErr, ingested: &userfiles.UserFile{ID: "uf-p", Name: "A_x.md", Mime: "text/markdown", StoragePath: libPath + "/uf-p"}})
		crawls := &fakeCrawls{}
		h.SetCrawlRecorder(crawls)
		req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/add-sources", strings.NewReader(body))
		req.SetPathValue("id", "kb-1")
		rr := httptest.NewRecorder()
		h.AddSources(rr, withKBAccess(withUser(req, ingestUser()), kb))
		return rr, store, crawls
	}
	page := `"pages":[{"title":"A","url":"https://example.com/a","content":"one"}]`

	rr, store, crawls := post(`{` + page + `,"crawl":{"startUrl":" https://example.com/ "}}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if crawls.calls != 1 || crawls.kbID != "kb-1" || crawls.startURL != "https://example.com/" || crawls.userID != ingestUser().ID {
		t.Fatalf("crawl = %+v", crawls)
	}
	if store.created[0].WebCrawlID != "crawl-1" {
		t.Fatalf("copy crawl = %q, want crawl-1", store.created[0].WebCrawlID)
	}
	if len(crawls.deleted) != 0 {
		t.Fatalf("a crawl with a page was deleted: %v", crawls.deleted)
	}

	rr, store, crawls = post(`{` + page + `}`)
	if rr.Code != http.StatusCreated || crawls.calls != 1 || crawls.kinds[0] != files.WebSourcePage || store.created[0].WebCrawlID != "page-1" || store.created[0].Origin != "url" {
		t.Fatalf("no crawl: %d, calls %d %v, copy %+v", rr.Code, crawls.calls, crawls.kinds, store.created[0])
	}

	// A page without an http(s) address stays a plain file.
	rr, store, crawls = post(`{"pages":[{"title":"A","url":"","content":"one"}]}`)
	if rr.Code != http.StatusCreated || crawls.calls != 0 || store.created[0].WebCrawlID != "" {
		t.Fatalf("no address: %d, calls %d, copy crawl %q", rr.Code, crawls.calls, store.created[0].WebCrawlID)
	}

	// A page source whose page failed goes again.
	ingestErr = &userfiles.QuotaError{UsedBytes: 900, QuotaBytes: 1000}
	rr, _, crawls = post(`{` + page + `}`)
	if rr.Code < 400 || len(crawls.deleted) != 1 || crawls.deleted[0] != "page-1" {
		t.Fatalf("failed page: %d, deleted %v", rr.Code, crawls.deleted)
	}
	ingestErr = nil

	rr, _, crawls = post(`{` + page + `,"crawl":{"startUrl":"javascript:alert(1)"}}`)
	if rr.Code != http.StatusBadRequest || crawls.calls != 0 {
		t.Fatalf("bad start URL: %d, calls %d", rr.Code, crawls.calls)
	}

	// A call whose first page fails adds nothing: its crawl goes again.
	ingestErr = &userfiles.QuotaError{UsedBytes: 900, QuotaBytes: 1000}
	rr, _, crawls = post(`{` + page + `,"crawl":{"startUrl":"https://example.com/"}}`)
	if rr.Code < 400 || len(crawls.deleted) != 1 || crawls.deleted[0] != "crawl-1" {
		t.Fatalf("failed first page: %d, deleted %v", rr.Code, crawls.deleted)
	}
}
