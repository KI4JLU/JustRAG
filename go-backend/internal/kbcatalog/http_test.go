package kbcatalog_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbcatalog"
)

type fakeStore struct {
	gotUserID string

	catalog        []kbcatalog.CatalogEntry
	gotQuery       string
	gotCategoryIDs []string
}

func (f *fakeStore) Catalog(_ context.Context, userID, query string, categoryIDs []string) ([]kbcatalog.CatalogEntry, error) {
	f.gotUserID, f.gotQuery, f.gotCategoryIDs = userID, query, categoryIDs
	return f.catalog, nil
}

func TestCatalogPassesFiltersAndReturnsJSON(t *testing.T) {
	store := &fakeStore{catalog: []kbcatalog.CatalogEntry{
		{ID: "kb-1", Name: "IT-Handbuch", Joined: true},
	}}
	h := kbcatalog.NewHandler(store)

	req := httptest.NewRequest(http.MethodGet, "/api/kb/catalog?q=hand&category=c1&category=c2", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "user-1", Role: auth.RoleUser}))
	rec := httptest.NewRecorder()
	h.Catalog(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body)
	}
	if store.gotQuery != "hand" {
		t.Fatalf("query = %q, want hand", store.gotQuery)
	}
	if len(store.gotCategoryIDs) != 2 {
		t.Fatalf("categoryIds = %v, want two", store.gotCategoryIDs)
	}
	var got []kbcatalog.CatalogEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got) != 1 || !got[0].Joined {
		t.Fatalf("got %+v", got)
	}
}

// An empty catalog must serialise as [] and not null: the frontend maps over
// it directly.
func TestCatalogEmptyReturnsArray(t *testing.T) {
	h := kbcatalog.NewHandler(&fakeStore{})
	req := httptest.NewRequest(http.MethodGet, "/api/kb/catalog", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "user-1", Role: auth.RoleUser}))
	rec := httptest.NewRecorder()
	h.Catalog(rec, req)

	if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
		t.Fatalf("body = %q, want []", body)
	}
}
