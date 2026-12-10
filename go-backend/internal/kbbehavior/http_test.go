package kbbehavior

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/store"
)

type fakeStore struct {
	saved   *Behavior
	missing bool
	names   *Names
}

func (f *fakeStore) Load(_ context.Context, kbID string) (Settings, error) {
	if f.missing {
		return Settings{}, fmt.Errorf("kb %s: %w", kbID, store.ErrNotFound)
	}
	if f.saved != nil {
		stored, legacy := ForStorage(*f.saved)
		return Settings{Behavior: Effective(&stored, legacy, "de"), Customized: true, Language: "de"}, nil
	}
	return Settings{Behavior: Effective(nil, nil, "de"), Language: "de"}, nil
}

func (f *fakeStore) Names(context.Context) Names {
	if f.names != nil {
		return *f.names
	}
	return DefaultNames()
}

func (f *fakeStore) Save(_ context.Context, _ string, b Behavior) error {
	if f.missing {
		return store.ErrNotFound
	}
	f.saved = &b
	return nil
}

func do(t *testing.T, h http.HandlerFunc, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/kb/kb-1/behavior", strings.NewReader(body))
	req.SetPathValue("id", "kb-1")
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// Oracle: a refused body leaves the stored behavior untouched and answers 400
// with the validation reason; a valid one is saved and read back.
func TestPut(t *testing.T) {
	f := &fakeStore{}
	h := &Handler{store: f}

	rec := do(t, h.Put, http.MethodPut, `{"version":1,"activeRoleId":"nope","customRoles":[],"roleRules":{}}`)
	if rec.Code != http.StatusBadRequest || f.saved != nil {
		t.Fatalf("invalid: code=%d saved=%v body=%s", rec.Code, f.saved, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `active role \"nope\" does not exist`) {
		t.Errorf("reason missing: %s", rec.Body)
	}

	rec = do(t, h.Put, http.MethodPut, `{"version":1,"activeRoleId":"summary","customRoles":[],"roleRules":{},"extra":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: code=%d", rec.Code)
	}

	rec = do(t, h.Put, http.MethodPut, `{"version":1,"activeRoleId":"summary","customRoles":[],"roleRules":{}}`)
	if rec.Code != http.StatusOK || f.saved == nil {
		t.Fatalf("valid: code=%d body=%s", rec.Code, rec.Body)
	}
	var s Settings
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Customized || s.Behavior.ActiveRoleID != "summary" || !RulesFor(s.Behavior, "summary", "de").Rules["pages"] {
		t.Errorf("response = %+v", s)
	}
}

func TestGetMissingKB(t *testing.T) {
	f := &fakeStore{missing: true}
	h := &Handler{store: f}
	if rec := do(t, h.Get, http.MethodGet, ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing KB: code=%d", rec.Code)
	}
}

func TestCatalogHandlerLanguage(t *testing.T) {
	h := &Handler{store: &fakeStore{}}
	for q, want := range map[string]string{"en": "en", "de": "de", "fr": "de", "": "de"} {
		req := httptest.NewRequest(http.MethodGet, "/api/kb-behavior/catalog?lang="+q, nil)
		rec := httptest.NewRecorder()
		h.Catalog(rec, req)
		var c Catalog
		if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || c.Language != want {
			t.Errorf("lang=%q: got %q (%v)", q, c.Language, err)
		}
	}
}

// Oracle: the catalog serves the prompts as written and, next to them, the
// names their placeholders resolve to.
func TestCatalog_CarriesNames(t *testing.T) {
	h := &Handler{store: &fakeStore{names: &Names{Assistant: "Kira", Institution: "TUM", System: "Wissen"}}}
	req := httptest.NewRequest(http.MethodGet, "/api/kb-behavior/catalog?lang=en", nil)
	rec := httptest.NewRecorder()
	h.Catalog(rec, req)
	var c Catalog
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if c.Language != "en" || c.Names != (Names{Assistant: "Kira", Institution: "TUM", System: "Wissen"}) {
		t.Fatalf("catalog = lang %q names %+v", c.Language, c.Names)
	}
}
