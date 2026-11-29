package files

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/userfiles"
)

// LibraryVersions records "B replaces A" (implemented by *userfiles.PGStore).
type LibraryVersions interface {
	SetReplaces(ctx context.Context, ownerID, id, replacesID string) error
}

// UserFileDeleter deletes a library file everywhere (implemented by
// *cascade.Deleter; the only path that may delete a library blob).
type UserFileDeleter interface {
	DeleteUserFile(ctx context.Context, ownerID, userFileID string) error
}

// SetLibraryReplace wires POST /api/library/files/{id}/replace.
func (h *Handler) SetLibraryReplace(v LibraryVersions, del UserFileDeleter, kbs kbaccess.KBStore) {
	h.libraryVersions, h.userFileDeleter, h.kbAccess = v, del, kbs
}

type replaceRequest struct {
	WithID    string `json:"withId"`
	DeleteOld bool   `json:"deleteOld"`
}

type replaceSkipped struct {
	KBID   string `json:"kbId"`
	Reason string `json:"reason"`
}

// Skip reasons of a replace, per topic.
const (
	replaceSkipForbidden = "forbidden" // the caller may not add and remove sources there
	replaceSkipNotFound  = "not_found" // the topic is gone
)

// ReplaceLibraryFile handles POST /api/library/files/{id}/replace
// {"withId", "deleteOld"}: every topic that uses library file A ({id}) as a
// source gets B instead — B is added there (ingested, or its index copied
// where the fingerprint matches) and A's copy is removed — and B is recorded
// as replacing A. Library files are immutable, so this relinks rather than
// overwriting: citations of A keep resolving while A exists.
//
// A topic where the caller may not both add and remove sources (`addSources`
// and `manageSources`, the same ladder the routes use) is skipped and keeps
// A, as is a full topic. `deleteOld` then deletes A everywhere — but only
// when no topic was skipped, so no topic loses A without getting B.
func (h *Handler) ReplaceLibraryFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "Authentication required")
		return
	}
	if h.library == nil || h.libraryVersions == nil || h.kbAccess == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Not found")
		return
	}
	var req replaceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	oldID, ok1 := canonUUID(r.PathValue("id"))
	newID, ok2 := canonUUID(req.WithID)
	if !ok1 || !ok2 {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "File not found")
		return
	}
	if oldID == newID {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "a file cannot replace itself")
		return
	}
	older, err := h.library.Get(ctx, user.ID, oldID)
	if err == nil {
		_, err = h.library.Get(ctx, user.ID, newID)
	}
	if errors.Is(err, userfiles.ErrNotFound) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "File not found")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}

	relinked := []string{}
	skipped := []replaceSkipped{}
	for _, link := range older.KBs {
		reason, err := h.relinkOne(ctx, user, link, newID)
		if err != nil {
			logctx.From(ctx).Error("replace: relink failed", "kbId", link.KBID, "error", err)
			httputil.WriteInternalErrorCtx(ctx, w, err)
			return
		}
		if reason != "" {
			skipped = append(skipped, replaceSkipped{KBID: link.KBID, Reason: reason})
			continue
		}
		relinked = append(relinked, link.KBID)
	}
	if err := h.libraryVersions.SetReplaces(ctx, user.ID, newID, oldID); err != nil {
		logctx.From(ctx).Error("replace: record relation failed", "error", err)
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}

	oldDeleted := false
	if req.DeleteOld && len(skipped) == 0 && h.userFileDeleter != nil {
		if err := h.userFileDeleter.DeleteUserFile(ctx, user.ID, oldID); err != nil {
			// The relink stands; the old file stays and can be deleted again.
			logctx.From(ctx).Error("replace: delete old file failed", "userFileId", oldID, "error", err)
		} else {
			oldDeleted = true
		}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{
		"relinked": relinked, "skipped": skipped, "oldDeleted": oldDeleted,
	})
}

// relinkOne moves one topic from the old file's copy to newID. It returns a
// skip reason ("" = relinked) or an infrastructure error.
func (h *Handler) relinkOne(ctx context.Context, user *auth.Claims, link userfiles.KBLink, newID string) (string, error) {
	kb, err := h.kbAccess.GetKBByID(ctx, link.KBID)
	if err != nil {
		return "", err
	}
	if kb == nil {
		return replaceSkipNotFound, nil
	}
	member, err := h.kbAccess.GetKBRole(ctx, link.KBID, user.ID)
	if err != nil {
		return "", err
	}
	caps := kbaccess.CapabilitiesFor(kb, kbaccess.EffectiveRole(kb, user.Role, member))
	if !caps.AddSources || !caps.ManageSources {
		return replaceSkipForbidden, nil
	}
	res, err := h.AddLibraryFiles(ctx, user.ID, link.KBID, kb.IsGlobal, []string{newID})
	if err != nil {
		return "", err
	}
	if len(res) != 1 || (res[0].Status != AddStatusAdded && res[0].Status != AddStatusDuplicate) {
		if len(res) == 1 && res[0].Error != "" {
			return res[0].Error, nil
		}
		return skipKBFull, nil
	}
	// The topic holds the new file now; its copy of the old one goes. Only
	// the KB row and its index: the old file's blob belongs to the library.
	h.removeLibraryBackedRow(ctx, link.FileID)
	return "", nil
}

// canonUUID parses s and returns its canonical form.
func canonUUID(s string) (string, bool) {
	u, err := uuid.Parse(s)
	if err != nil {
		return "", false
	}
	return u.String(), true
}
