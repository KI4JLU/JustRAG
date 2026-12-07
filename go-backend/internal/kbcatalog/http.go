package kbcatalog

import (
	"fmt"
	"net/http"
	"strings"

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

// Catalog handles GET /api/kb/catalog. Staged topics require membership.
func (h *Handler) Catalog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	categoryIDs := r.URL.Query()["category"]

	entries, err := h.store.Catalog(ctx, user.ID, query, categoryIDs)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to list the catalog: %w", err))
		return
	}
	if entries == nil {
		entries = []CatalogEntry{}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, entries)
}
