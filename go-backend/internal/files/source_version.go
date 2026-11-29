package files

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
)

// CodeSourceReplaced is the error code of a read of a copy a replace
// removed whose old version is gone too; the body names the copy that took
// its place (sourceReplacedError).
const CodeSourceReplaced = "source_replaced"

// sourceReplacedError is the 404 body for CodeSourceReplaced. ReplacedBy is
// omitted when no copy in the chain is left in the topic.
type sourceReplacedError struct {
	Error      string `json:"error"`
	Code       string `json:"code"`
	ReplacedBy string `json:"replacedBy,omitempty"`
}

// Source version states (GET /api/files/{id}/version).
const (
	sourceStateCurrent  = "current"
	sourceStateReplaced = "replaced"
)

// sourceVersionResponse is the body of GET /api/files/{id}/version.
type sourceVersionResponse struct {
	State string `json:"state"`
	// OldVersion (replaced state only, always set there): the copy still
	// reads as the cited version (the older library file exists); the file
	// routes serve it under its id.
	OldVersion *bool `json:"oldVersion,omitempty"`
	// ReplacedBy: the copy that holds the replaced one's place now, with
	// its name and type (a replace may change the format).
	ReplacedBy     string `json:"replacedBy,omitempty"`
	ReplacedByName string `json:"replacedByName,omitempty"`
	ReplacedByMime string `json:"replacedByMime,omitempty"`
}

// Version handles GET /api/files/{id}/version: whether a cited source is
// the topic's current copy or one a replace removed (migration 0111), and
// then whether its old version still opens and which copy took its place.
// The source panel asks before it offers the full view and the download.
// Gate: view on the copy's topic plus seeSources or seeCitations, read as a
// preview role like the other file routes; it reveals no content, only the
// state and an id in that topic. 404 for an id that is neither.
func (h *Handler) Version(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "Authentication required")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid file ID")
		return
	}
	preview, ok := requestPreview(w, r)
	if !ok {
		return
	}
	file, err := h.store.GetFileByID(ctx, id.String())
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	res := sourceVersionResponse{State: sourceStateCurrent}
	var kbID string
	if file != nil {
		kbID = file.KbID
	} else {
		rep, err := h.store.ResolveReplaced(ctx, id.String())
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, err)
			return
		}
		if rep == nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "File not found")
			return
		}
		kbID = rep.KbID
		old := rep.Old != nil
		res = sourceVersionResponse{State: sourceStateReplaced, OldVersion: &old,
			ReplacedBy: rep.CurrentID, ReplacedByName: rep.CurrentName, ReplacedByMime: rep.CurrentMime}
	}
	kb, err := h.store.GetKBByID(ctx, kbID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if kb == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Knowledge base not found")
		return
	}
	role, caps, err := h.sourceAccess(ctx, kb, user, preview)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	// The state is about a cited source: it is for whoever may see the
	// sources or the citations, not for a viewer the topic hides both from.
	if !kbaccess.AtLeast(role, kbaccess.RoleView) || !(caps.SeeSources || caps.SeeCitations) {
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "Access denied")
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, res)
}
