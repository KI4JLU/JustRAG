package files_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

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

func TestAddTextSource_DuplicateDecision(t *testing.T) {
	for _, tc := range []struct {
		name, choice, duplicateOf string
		listed, inKB, hidden      bool
		status                    int
		code                      string
	}{
		{name: "ask", listed: true, status: 409, code: "duplicate_content"},
		{name: "empty choice", choice: `""`, listed: true, status: 409, code: "duplicate_content"},
		{name: "reuse exact row", choice: `"use_existing"`, duplicateOf: "original", listed: true, status: 201},
		{name: "create independent row", choice: `"create_new"`, duplicateOf: "original", listed: true, status: 201},
		{name: "missing confirmed id", choice: `"use_existing"`, listed: true, status: 409, code: "duplicate_content"},
		{name: "stale confirmed id", choice: `"create_new"`, duplicateOf: "stale", listed: true, status: 409, code: "duplicate_content"},
		{name: "invalid choice", choice: `"replace"`, status: 400},
		{name: "null choice", choice: `null`, status: 400},
		{name: "non-string choice", choice: `3`, status: 400},
		{name: "already linked", listed: true, inKB: true, status: 409, code: "already_in_kb"},
		{name: "already linked before creating", choice: `"create_new"`, duplicateOf: "original", listed: true, inKB: true, status: 409, code: "already_in_kb"},
		{name: "hidden hit", hidden: true, status: 201},
		{name: "hidden hit with choice", choice: `"create_new"`, duplicateOf: "original", hidden: true, status: 201},
		{name: "use missing file", choice: `"use_existing"`, duplicateOf: "gone", status: 409, code: "duplicate_file_unavailable"},
		{name: "use no longer listed file", choice: `"use_existing"`, duplicateOf: "original", hidden: true, status: 409, code: "duplicate_file_unavailable"},
		{name: "hidden already in topic", hidden: true, inKB: true, status: 409, code: "already_in_kb"},
		{name: "create with stale id and no match", choice: `"create_new"`, duplicateOf: "stale", status: 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := &userfiles.UserFile{ID: "original", Name: "old.txt", StoragePath: "original-path", CreatedAt: time.Unix(42, 0).UTC(),
				KBs: []userfiles.KBLink{{KBID: "other", FileID: "copy", Status: "completed"}}}
			lib := &fakeLibrary{ingested: libFile("fresh")}
			if tc.listed {
				lib.listed = old
			}
			if tc.hidden {
				lib.ingested, lib.deduplicated = old, true
			}
			store, enq := &mockStore{}, &optEnqueuer{}
			if tc.inKB {
				lib.copyByHash = "copy"
			}
			h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), enq)
			h.SetLibrary(lib)
			body := `{"title":"New/name","content":"Hallo","duplicateOf":"` + tc.duplicateOf + `"`
			if tc.choice != "" {
				body += `,"onDuplicate":` + tc.choice
			}
			rr := httptest.NewRecorder()
			h.AddTextSource(rr, textReq(body+"}"))
			var got struct {
				Code, FileID string
				File         *userfiles.UserFile
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if rr.Code != tc.status || got.Code != tc.code {
				t.Fatalf("response: %d %s", rr.Code, rr.Body.String())
			}
			if got.Code == "duplicate_content" {
				hash := sha256.Sum256([]byte("Hallo"))
				if lib.lookupOwner != "user-1" || lib.lookupHash != hex.EncodeToString(hash[:]) ||
					got.File == nil || got.File.ID != old.ID || got.File.Name != old.Name || !got.File.CreatedAt.Equal(old.CreatedAt) || !slices.Equal(got.File.KBs, old.KBs) {
					t.Fatalf("wrong duplicate or lookup: %s", rr.Body.String())
				}
			}
			if tc.inKB && got.FileID != "copy" {
				t.Fatalf("missing topic copy: %s", rr.Body.String())
			}
			if tc.status != http.StatusCreated {
				if len(lib.ingestOwners) != 0 || len(store.created) != 0 || len(enq.tasks) != 0 || lib.separateName != "" {
					t.Fatal("refusal wrote to the library, topic or queue")
				}
				return
			}
			wantFile, wantIngest := lib.ingested, 1
			if tc.listed && tc.choice == `"use_existing"` {
				wantFile, wantIngest = old, 0
			}
			if len(lib.ingestOrigins) != wantIngest || len(store.created) != 1 || store.created[0].UserFileID != wantFile.ID || store.created[0].StoragePath != wantFile.StoragePath || len(enq.tasks) != 1 {
				t.Fatalf("ingest = %v, linked = %+v, jobs = %d", lib.ingestOrigins, store.created, len(enq.tasks))
			}
			wantSeparateName := ""
			if tc.listed && tc.choice == `"create_new"` {
				wantSeparateName = "New-name.txt"
			}
			if lib.separateName != wantSeparateName {
				t.Fatalf("separate file name %q want %q", lib.separateName, wantSeparateName)
			}
		})
	}
}

func TestReuseDeletedDuringTopicInsert(t *testing.T) {
	store := &mockStore{createErr: &pgconn.PgError{Code: "23503", ConstraintName: "files_user_file_id_fkey"}}
	queue := &optEnqueuer{}
	lib := &fakeLibrary{listed: libFile("original")}
	h := files.NewHandlerWithEnqueuer(store, &mockStorage{}, noopChunks(), queue)
	h.SetLibrary(lib)
	w := httptest.NewRecorder()
	h.AddTextSource(w, textReq(`{"title":"New","content":"Hallo","onDuplicate":"use_existing","duplicateOf":"original"}`))
	var body struct{ Code string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusConflict || body.Code != "duplicate_file_unavailable" {
		t.Fatalf("reuse response: %d %s", w.Code, w.Body)
	}
	if len(lib.ingestOwners) != 0 || len(queue.tasks) != 0 {
		t.Fatal("reuse attempted ingest or queued a job after the file disappeared")
	}
}
