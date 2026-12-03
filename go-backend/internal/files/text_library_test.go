package files_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/userfiles"
)

func textReq(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/text", strings.NewReader(body))
	req.SetPathValue("id", "kb-1")
	return withKBAccess(withUser(req, ownerUser()), defaultKB())
}

// Oracle: KI4JLU/Atlas#241 — a text source is a library file of its author
// and the KB row a copy of it (userFileId set, origin text, the KB keeps the
// title); the same text twice in one topic is 409 already_in_kb.
func TestAddTextSource_ViaLibrary(t *testing.T) {
	store := &mockStore{}
	enq := &optEnqueuer{}
	h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), enq)
	uf := &userfiles.UserFile{ID: "uf-t", Name: "Ablauf.txt", Mime: "text/plain", Size: 5, StoragePath: libPath + "/uf-t"}
	lib := &fakeLibrary{ingested: uf}
	h.SetLibrary(lib)

	rr := httptest.NewRecorder()
	h.AddTextSource(rr, textReq(`{"title":"Ablauf","content":"Hallo"}`))
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if len(lib.ingestOrigins) != 1 || lib.ingestOrigins[0] != userfiles.OriginText {
		t.Fatalf("library origin = %v, want text", lib.ingestOrigins)
	}
	if len(store.created) != 1 {
		t.Fatalf("created = %+v", store.created)
	}
	c := store.created[0]
	if c.UserFileID != "uf-t" || c.Origin != "text" || c.Name != "Ablauf" || c.StoragePath != libPath+"/uf-t" || c.Type != "text/plain" {
		t.Fatalf("CreateFile = %+v", c)
	}
	var p jobs.FileProcessingPayload
	if err := json.Unmarshal(enq.tasks[0].Payload(), &p); err != nil {
		t.Fatal(err)
	}
	if p.UserFileID != "uf-t" || p.FilePath != libPath+"/uf-t" {
		t.Fatalf("payload = %+v", p)
	}

	// The same text again: the library dedups to uf-t, which this KB holds.
	store.copies = map[string]string{"uf-t": "existing-row"}
	rr = httptest.NewRecorder()
	h.AddTextSource(rr, textReq(`{"title":"Ablauf 2","content":"Hallo"}`))
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), `"code":"already_in_kb"`) {
		t.Fatalf("duplicate: %d %s", rr.Code, rr.Body.String())
	}
}

func TestTextLibraryName(t *testing.T) {
	long := strings.Repeat("ä", 140) // 280 bytes
	for in, want := range map[string]string{
		"Ablauf": "Ablauf.txt", "notes.md": "notes.md", "a.TXT": "a.TXT", "v1.2": "v1.2.txt",
		"Reise/Antrag": "Reise-Antrag.txt", " a\\b ": "a-b.txt", "x.markdown": "x.markdown",
		long: strings.Repeat("ä", 125) + ".txt", // 250 bytes + .txt, cut on a rune boundary
	} {
		if got := userfiles.TextLibraryName(in); got != want {
			t.Errorf("TextLibraryName(%q) = %q, want %q", in, got, want)
		}
	}
}
