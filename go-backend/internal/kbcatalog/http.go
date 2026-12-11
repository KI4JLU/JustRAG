package kbcatalog

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
)

// Handler serves topic discovery.
type Handler struct {
	store Store
}

// NewHandler creates a Handler over store.
func NewHandler(store Store) *Handler {
	return &Handler{store: store}
}

// Catalog handles GET /api/kb/catalog?q=&category=&joined=&limit=&offset=.
// Staged topics require membership. limit defaults to and is capped at
// MaxLimit; X-Total-Count names the size of the filtered list.
func (h *Handler) Catalog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}

	q := r.URL.Query()
	p := Params{
		UserID:      user.ID,
		SysRole:     user.Role,
		Query:       strings.TrimSpace(q.Get("q")),
		CategoryIDs: q["category"],
	}
	// A malformed id would fail the ::uuid[] cast in the query: a 400, not a 500.
	for _, id := range p.CategoryIDs {
		if _, err := uuid.Parse(id); err != nil || len(id) != 36 {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "category must be a category id")
			return
		}
	}
	var err error
	if v := q.Get("joined"); v != "" {
		if p.JoinedOnly, err = strconv.ParseBool(v); err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "joined must be a boolean")
			return
		}
	}
	for name, dst := range map[string]*int{"limit": &p.Limit, "offset": &p.Offset} {
		if v := q.Get(name); v != "" {
			if *dst, err = strconv.Atoi(v); err != nil || *dst < 0 {
				httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, name+" must be a non-negative integer")
				return
			}
		}
	}

	entries, total, err := h.store.Catalog(ctx, p)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to list the catalog: %w", err))
		return
	}
	if entries == nil {
		entries = []CatalogEntry{}
	}
	// The body stays a bare array (clients of previous images map over it);
	// the size of the whole filtered list rides in a header. A page past the
	// end has no row to read it from and says nothing.
	if len(entries) > 0 || p.Offset == 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, entries)
}
