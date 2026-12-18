package files_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/files"
)

// Oracle: Atlas#370 — a website goes into the sources without anyone seeing
// it first, so an error page, a binary file and a page without text are
// refused with a code and leave no file behind.
func TestFetchURL_RefusesPagesThatAreNoSource(t *testing.T) {
	cases := []struct {
		name, served, text string
		status             int
		want               int
		code               string
	}{
		{"page", "text/html", "Hello", 200, http.StatusCreated, ""},
		{"unknown status and type", "", "Hello", 0, http.StatusCreated, ""},
		{"not found", "text/html", "Diese Seite existiert leider nicht.", 404, http.StatusBadGateway, "page_unreachable"},
		{"server error", "text/html", "Oops", 500, http.StatusBadGateway, "page_unreachable"},
		{"pdf", "application/pdf", "%PDF garbage", 200, http.StatusUnsupportedMediaType, "unsupported_file_type"},
		{"html without text", "text/html", "", 200, http.StatusUnprocessableEntity, "no_text"},
		{"plain text is kept as it is", "text/plain", "", 200, http.StatusCreated, ""},
		{"feed", "application/atom+xml", "", 200, http.StatusCreated, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer files.StubPageForTest(tc.status, tc.served, tc.text)()
			kb := defaultKB()
			store := &mockStore{kb: kb, createFile: &files.FileRecord{ID: "f1"}}
			h := defaultIngestHandler(store)
			req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/fetch-url", strings.NewReader(`{"url":"https://example.com/page"}`))
			req.SetPathValue("id", "kb-1")
			rr := httptest.NewRecorder()
			h.FetchURL(rr, withKBAccess(withUser(req, ingestUser()), kb))

			if rr.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.want, rr.Body.String())
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Code != tc.code {
				t.Errorf("code = %q, want %q", body.Code, tc.code)
			}
			if stored := len(store.created) == 1; stored != (tc.want == http.StatusCreated) {
				t.Errorf("stored = %v with status %d", stored, rr.Code)
			}
		})
	}
}

// Oracle: API.md — a refused address answers 400 page_unreachable with a fixed
// text; what it resolved to and who could not resolve it stay in the log.
func TestFetchURL_RefusedAddressTellsNothingInternal(t *testing.T) {
	for name, addr := range map[string]string{
		"private ip":  "http://10.1.2.3/",
		"localhost":   "http://localhost:3000/",
		"credentials": "https://reader:secret@93.184.216.34/news",
		"user only":   "https://joe@93.184.216.34/",
	} {
		t.Run(name, func(t *testing.T) {
			kb := defaultKB()
			store := &mockStore{kb: kb, createFile: &files.FileRecord{ID: "f1"}}
			req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/fetch-url", strings.NewReader(`{"url":"`+addr+`"}`))
			req.SetPathValue("id", "kb-1")
			rr := httptest.NewRecorder()
			defaultIngestHandler(store).FetchURL(rr, withKBAccess(withUser(req, ingestUser()), kb))

			var body map[string]string
			if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if rr.Code != http.StatusBadRequest || body["code"] != "page_unreachable" || body["error"] != "This address cannot be loaded" {
				t.Errorf("answer = %d %v", rr.Code, body)
			}
			if len(store.created) != 0 {
				t.Error("a file was stored")
			}
		})
	}
}

// Oracle: a sync must not replace a stored page with what adding the address
// would refuse, such as a PDF whose bytes read as text.
func TestFetchSyncPage_RefusesWhatIsNoPage(t *testing.T) {
	cases := []struct {
		name, served, text string
		status             int
		ok                 bool
	}{
		{"page", "text/html", "Hello", 200, true},
		{"pdf", "application/pdf", "%PDF garbage", 200, false},
		{"not found", "text/html", "Not found", 404, false},
		{"page stored as html", "text/html", "", 200, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer files.StubPageForTest(tc.status, tc.served, tc.text)()
			page, err := files.FetchSyncPageForTest(t.Context(), "https://example.com/page")
			if (err == nil) != tc.ok || (page != nil) != tc.ok {
				t.Errorf("page = %v, err = %v, want ok = %v", page, err, tc.ok)
			}
		})
	}
}
