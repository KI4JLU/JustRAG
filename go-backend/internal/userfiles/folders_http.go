package userfiles

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/justrag/go-backend/internal/httputil"
)

// folderBodyMaxBytes caps a folder request body.
const folderBodyMaxBytes = 16 << 10

// moveBodyMaxBytes caps POST /api/library/files/move (500 uuids and framing).
const moveBodyMaxBytes = 64 << 10

func (h *Handler) folderFail(w http.ResponseWriter, r *http.Request, err error) {
	writeFolderError(w, r, err)
}

// writeFolderError answers a folder store error (also for source moves).
func writeFolderError(w http.ResponseWriter, r *http.Request, err error) {
	ctx := r.Context()
	switch {
	case errors.Is(err, ErrFolderNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Folder not found")
	case errors.Is(err, ErrInvalidName):
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid name")
	case errors.Is(err, ErrFolderNameTaken):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "folder_name_taken", "a folder of this name already exists here")
	case errors.Is(err, ErrFolderCycle):
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "a folder cannot move into itself")
	default:
		httputil.WriteInternalErrorCtx(ctx, w, err)
	}
}

// ListFolders handles GET /api/library/folders.
func (h *Handler) ListFolders(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	items, err := h.store.ListFolders(r.Context(), uid)
	if err != nil {
		h.folderFail(w, r, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, map[string]any{"items": items})
}

// CreateFolder handles POST /api/library/folders {"name", "parentId"?}.
func (h *Handler) CreateFolder(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var body struct {
		Name     string  `json:"name"`
		ParentID *string `json:"parentId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, folderBodyMaxBytes)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}
	f, err := h.store.CreateFolder(r.Context(), uid, body.Name, body.ParentID)
	if err != nil {
		h.folderFail(w, r, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusCreated, f)
}

// UpdateFolder handles PATCH /api/library/folders/{id} {"name"?, "parentId"?}:
// a present "parentId" moves the folder, null to the top level.
func (h *Handler) UpdateFolder(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, folderBodyMaxBytes)).Decode(&raw); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}
	var upd FolderUpdate
	if v, ok := raw["name"]; ok {
		var name string
		if err := json.Unmarshal(v, &name); err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid name")
			return
		}
		upd.Name = &name
	}
	if v, ok := raw["parentId"]; ok {
		if err := json.Unmarshal(v, &upd.Parent); err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
			return
		}
		upd.MoveParent = true
	}
	if upd.Name == nil && !upd.MoveParent {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "nothing to update")
		return
	}
	f, err := h.store.UpdateFolder(r.Context(), uid, r.PathValue("id"), upd)
	if err != nil {
		h.folderFail(w, r, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, f)
}

// DeleteFolder handles DELETE /api/library/folders/{id}: the folder goes, its
// files and subfolders move up to its parent.
func (h *Handler) DeleteFolder(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	if err := h.store.DeleteFolder(r.Context(), uid, r.PathValue("id")); err != nil {
		h.folderFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MoveFiles handles POST /api/library/files/move {"ids", "folderId"}:
// folderId null moves the files to the top level.
func (h *Handler) MoveFiles(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, moveBodyMaxBytes)).Decode(&raw); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}
	var body struct {
		IDs      []string
		FolderID *string
	}
	// folderId is required: null (the top level) must be said, not implied.
	dest, hasDest := raw["folderId"]
	if !hasDest || json.Unmarshal(raw["ids"], &body.IDs) != nil || json.Unmarshal(dest, &body.FolderID) != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(body.IDs) == 0 || len(body.IDs) > MaxMoveFiles {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "ids must contain 1-500 ids")
		return
	}
	n, err := h.store.MoveFiles(r.Context(), uid, body.IDs, body.FolderID)
	if err != nil {
		h.folderFail(w, r, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, map[string]int{"moved": n})
}
