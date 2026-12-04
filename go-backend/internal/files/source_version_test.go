package files_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/kbaccess"
)

const (
	replacedCopyID = "0b7d1c2e-3f40-4a5b-8c6d-7e8f9a0b1c2d"
	currentCopyID  = "1c8e2d3f-4051-4b6c-9d7e-8f9a0b1c2d3e"
)

// replacedStore is a KB whose old copy a replace removed: GetFileByID finds
// nothing, ResolveReplaced resolves rep.
func replacedStore(rep *files.Replacement, role string) *mockStore {
	owner := "someone-else"
	return &mockStore{
		kb:       &kbaccess.KnowledgeBase{ID: "kb-1", UserID: &owner},
		role:     role,
		replaced: rep,
	}
}

// hiddenSources turns every viewer flag off (the zero value fails closed).
func hiddenSources(m *mockStore) *mockStore {
	m.kb.Sources = kbaccess.SourcePermissions{}
	return m
}

func oldVersion() *files.FileInfo {
	return &files.FileInfo{ID: replacedCopyID, KbID: "kb-1", Name: "Ordnung-2024.pdf", Type: "application/pdf", StoragePath: strPtr("library/u/old")}
}

func serveReplaced(t *testing.T, store *mockStore, route string) *httptest.ResponseRecorder {
	t.Helper()
	h := files.NewHandler(store, &mockStorage{stream: io.NopCloser(bytes.NewReader([]byte("%PDF-old")))}, noopChunks())
	req := newRequest(http.MethodGet, "/api/files/"+replacedCopyID+"/"+route)
	req.SetPathValue("id", replacedCopyID)
	req = withUser(req, ownerUser())
	rr := httptest.NewRecorder()
	switch route {
	case "preview":
		h.Preview(rr, req)
	case "download":
		h.Download(rr, req)
	case "version":
		h.Version(rr, req)
	default:
		t.Fatalf("unknown route %q", route)
	}
	return rr
}

// Oracle: migration 0111 — while the older library file exists, the
// removed copy's id reads as the old version (its own name and bytes).
func TestReplacedCopy_ServesTheOldVersion(t *testing.T) {
	store := replacedStore(&files.Replacement{KbID: "kb-1", CurrentID: currentCopyID, Old: oldVersion()}, kbaccess.RoleView)
	store.kb.Sources = everyFlag
	for _, route := range []string{"preview", "download"} {
		rr := serveReplaced(t, store, route)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200; body %s", route, rr.Code, rr.Body.String())
		}
		if rr.Body.String() != "%PDF-old" {
			t.Errorf("%s: body %q, want the old blob", route, rr.Body.String())
		}
		if cd := rr.Header().Get("Content-Disposition"); !bytes.Contains([]byte(cd), []byte("Ordnung-2024.pdf")) {
			t.Errorf("%s: disposition %q, want the old copy's name", route, cd)
		}
	}
}

// Once the old version is gone, the refusal names the copy that took its
// place — only after the topic's gate, which a stranger fails first.
func TestReplacedCopy_GoneNamesTheCurrentCopy(t *testing.T) {
	rep := &files.Replacement{KbID: "kb-1", CurrentID: currentCopyID}
	viewer := replacedStore(rep, kbaccess.RoleView)
	viewer.kb.Sources = everyFlag
	rr := serveReplaced(t, viewer, "preview")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rr.Code)
	}
	var body struct {
		Code       string `json:"code"`
		ReplacedBy string `json:"replacedBy"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != files.CodeSourceReplaced || body.ReplacedBy != currentCopyID {
		t.Errorf("body %+v, want source_replaced naming %s", body, currentCopyID)
	}

	stranger := serveReplaced(t, replacedStore(rep, ""), "preview")
	if stranger.Code != http.StatusForbidden || bytes.Contains(stranger.Body.Bytes(), []byte(currentCopyID)) {
		t.Errorf("stranger: status %d body %s, want 403 without the id", stranger.Code, stranger.Body.String())
	}
}

func TestVersion(t *testing.T) {
	owner := "user-1"
	cases := []struct {
		name  string
		store *mockStore
		code  int
		want  string
	}{
		{"current copy", &mockStore{
			file: &files.FileInfo{ID: replacedCopyID, KbID: "kb-1", Name: "a.pdf"},
			kb:   &kbaccess.KnowledgeBase{ID: "kb-1", UserID: &owner}, role: kbaccess.RoleOwner,
		}, http.StatusOK, `{"state":"current"}`},
		{"replaced, old version kept", replacedStore(&files.Replacement{KbID: "kb-1", CurrentID: currentCopyID, CurrentName: "Ordnung-2025.docx", CurrentMime: "application/msword", Old: oldVersion()}, kbaccess.RoleView),
			http.StatusOK, `{"state":"replaced","oldVersion":true,"replacedBy":"` + currentCopyID + `","replacedByName":"Ordnung-2025.docx","replacedByMime":"application/msword"}`},
		{"replaced, nothing left", replacedStore(&files.Replacement{KbID: "kb-1"}, kbaccess.RoleView),
			http.StatusOK, `{"state":"replaced","oldVersion":false}`},
		{"unknown id", replacedStore(nil, kbaccess.RoleView), http.StatusNotFound, ""},
		{"no access to the topic", replacedStore(&files.Replacement{KbID: "kb-1", CurrentID: currentCopyID}, ""), http.StatusForbidden, ""},
		{"viewer without sources or citations", hiddenSources(replacedStore(&files.Replacement{KbID: "kb-1", CurrentID: currentCopyID}, kbaccess.RoleView)),
			http.StatusForbidden, ""},
	}
	for _, tc := range cases {
		if tc.store.kb != nil && tc.store.role == kbaccess.RoleView && tc.name != "viewer without sources or citations" {
			tc.store.kb.Sources = kbaccess.SourcePermissions{ViewerSeeCitations: true}
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := serveReplaced(t, tc.store, "version")
			if rr.Code != tc.code {
				t.Fatalf("status %d, want %d; body %s", rr.Code, tc.code, rr.Body.String())
			}
			if tc.want != "" && string(bytes.TrimSpace(rr.Body.Bytes())) != tc.want {
				t.Errorf("body %s, want %s", rr.Body.String(), tc.want)
			}
		})
	}
}
