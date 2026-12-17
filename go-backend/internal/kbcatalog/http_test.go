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
	got     kbcatalog.Params
	called  bool
	catalog []kbcatalog.CatalogEntry
	total   int
}

func (f *fakeStore) Catalog(_ context.Context, p kbcatalog.Params) ([]kbcatalog.CatalogEntry, int, error) {
	f.got, f.called = p, true
	return f.catalog, f.total, nil
}

func TestCatalogPassesFiltersAndReturnsJSON(t *testing.T) {
	store := &fakeStore{catalog: []kbcatalog.CatalogEntry{
		{ID: "kb-1", Name: "IT-Handbuch", Joined: true},
	}}
	h := kbcatalog.NewHandler(store)

	req := httptest.NewRequest(http.MethodGet, "/api/kb/catalog?q=hand&category=00000000-0000-0000-0000-0000000000c1&category=00000000-0000-0000-0000-0000000000c2", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "user-1", Role: auth.RoleUser}))
	rec := httptest.NewRecorder()
	h.Catalog(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body)
	}
	if store.got.Query != "hand" || store.got.UserID != "user-1" || store.got.SysRole != auth.RoleUser {
		t.Fatalf("params = %+v, want query hand for user-1", store.got)
	}
	if len(store.got.CategoryIDs) != 2 {
		t.Fatalf("categoryIds = %v, want two", store.got.CategoryIDs)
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

// Oracle: the route's contract in API.md — joined, limit and offset reach the
// store, the filtered total rides in X-Total-Count, and malformed values are
// a 400 before the store is asked.
func TestCatalogPagingParams(t *testing.T) {
	store := &fakeStore{catalog: []kbcatalog.CatalogEntry{{ID: "kb-1"}}, total: 7}
	h := kbcatalog.NewHandler(store)
	req := httptest.NewRequest(http.MethodGet, "/api/kb/catalog?joined=true&limit=24&offset=48", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "user-1", Role: auth.RoleUser}))
	rec := httptest.NewRecorder()
	h.Catalog(rec, req)
	if rec.Code != http.StatusOK || !store.got.JoinedOnly || store.got.Limit != 24 || store.got.Offset != 48 {
		t.Fatalf("status %d params %+v, want joined page 24@48", rec.Code, store.got)
	}
	if got := rec.Header().Get("X-Total-Count"); got != "7" {
		t.Fatalf("X-Total-Count = %q, want 7", got)
	}
	for _, query := range []string{"joined=maybe", "limit=-1", "offset=x"} {
		store := &fakeStore{}
		req := httptest.NewRequest(http.MethodGet, "/api/kb/catalog?"+query, nil)
		req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "user-1", Role: auth.RoleUser}))
		rec := httptest.NewRecorder()
		kbcatalog.NewHandler(store).Catalog(rec, req)
		if rec.Code != http.StatusBadRequest || store.called {
			t.Errorf("%s: status %d (store called %v), want 400 before the store", query, rec.Code, store.called)
		}
	}
}

// A category that is no canonical uuid would fail the query's ::uuid[] cast:
// the handler answers 400 before the store is asked.
func TestCatalogRejectsMalformedCategory(t *testing.T) {
	for _, category := range []string{"c1", "urn:uuid:00000000-0000-0000-0000-000000000001", "00000000000000000000000000000001"} {
		store := &fakeStore{}
		req := httptest.NewRequest(http.MethodGet, "/api/kb/catalog?category="+category, nil)
		req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "user-1", Role: auth.RoleUser}))
		rec := httptest.NewRecorder()
		kbcatalog.NewHandler(store).Catalog(rec, req)
		if rec.Code != http.StatusBadRequest || store.called {
			t.Errorf("category %q: status %d, store called %v; want 400 before the store", category, rec.Code, store.called)
		}
	}
}
