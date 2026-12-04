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

// UnusedUserFileDeleter deletes a library file only while no topic holds it
// (implemented by *cascade.Deleter).
type UnusedUserFileDeleter interface {
	DeleteUserFileIfUnused(ctx context.Context, ownerID, userFileID string) (bool, error)
}

// ReplaceStore is the files-side state of a replace (implemented by *PGStore).
type ReplaceStore interface {
	MarkPendingReplace(ctx context.Context, newCopy, oldCopy string, deleteOld bool) (bool, error)
	// PendingReplace reports the copy pending to take oldCopy's place
	// ("" for none), and whether oldCopy itself is still pending to take
	// another copy's place (an earlier replace not finished yet).
	PendingReplace(ctx context.Context, oldCopy string) (successor string, replacing bool, err error)
}

// ReplaceFinalizer finishes a pending replace once the new copy is indexed
// (implemented by *SwapFinalizer; the worker calls it too).
type ReplaceFinalizer interface {
	FinalizeReplace(ctx context.Context, fileID string) error
}

// SetLibraryReplace wires POST /api/library/files/{id}/replace.
func (h *Handler) SetLibraryReplace(v LibraryVersions, rs ReplaceStore, fin ReplaceFinalizer, del UnusedUserFileDeleter) {
	h.libraryVersions, h.replaceStore, h.replaceFinalizer, h.userFileDeleter = v, rs, fin, del
}

type replaceRequest struct {
	WithID    string `json:"withId"`
	DeleteOld bool   `json:"deleteOld"`
}

type replaceOutcome struct {
	KBID string `json:"kbId"`
	// Done: the old copy is gone already. Pending: it goes once the new
	// copy is indexed.
	Done bool `json:"done"`
}

type replaceSkipped struct {
	KBID   string `json:"kbId"`
	Reason string `json:"reason"`
}

// Skip reasons of a replace, per topic (besides kb_full).
const (
	replaceSkipForbidden = "forbidden" // the caller may not add and remove sources there
	replaceSkipNotFound  = "not_found" // the topic is gone
	replaceSkipError     = "error"     // this topic failed; the others went ahead
	replaceSkipBusy      = "busy"      // the new copy there is the target of another pending replace
)

// ReplaceLibraryFile handles POST /api/library/files/{id}/replace
// {"withId", "deleteOld"}: every topic that uses library file A ({id}) as a
// source gets B instead. B is added there (ingested, or its index copied
// where the fingerprint matches); A's copy stays searchable until B's is
// indexed, then the worker removes it (SwapFinalizer). B records that it
// replaces A. Library files are immutable, so this relinks rather than
// overwriting.
//
// A topic where the caller may not both add and remove sources (`addSources`
// and `manageSources`, the ladder the routes use) is skipped and keeps A, as
// is a full topic, or one whose copy of B already takes another file's place
// (busy). `deleteOld` deletes A once no topic holds it any more — the last
// swap checks — so never while a skipped topic still holds it. Not available
// in a role preview.
func (h *Handler) ReplaceLibraryFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "Authentication required")
		return
	}
	if refusePreviewWrite(w, r) {
		return
	}
	if h.library == nil || h.libraryVersions == nil || h.replaceStore == nil || h.replaceFinalizer == nil {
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

	// Both must be library files of the caller (a chat attachment is not).
	older, err := h.library.Get(ctx, user.ID, oldID)
	if err == nil && !older.IsLibrary() {
		err = userfiles.ErrNotFound
	}
	if err == nil {
		var newer *userfiles.UserFile
		if newer, err = h.library.Get(ctx, user.ID, newID); err == nil && !newer.IsLibrary() {
			err = userfiles.ErrNotFound
		}
	}
	if errors.Is(err, userfiles.ErrNotFound) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "File not found")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	// The lineage first: it holds whatever happens to the topics below.
	if err := h.libraryVersions.SetReplaces(ctx, user.ID, newID, oldID); err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}

	relinked := []replaceOutcome{}
	skipped := []replaceSkipped{}
	for _, link := range older.KBs {
		done, reason := h.relinkOne(ctx, user, link, oldID, newID, req.DeleteOld)
		if reason != "" {
			skipped = append(skipped, replaceSkipped{KBID: link.KBID, Reason: reason})
			continue
		}
		relinked = append(relinked, replaceOutcome{KBID: link.KBID, Done: done})
	}

	// A file no topic holds (none ever did, or every swap is done already)
	// goes now; otherwise the last swap deletes it (FinalizeReplace).
	deleteScheduled := req.DeleteOld && len(relinked) > 0
	if req.DeleteOld && h.userFileDeleter != nil {
		if gone, err := h.userFileDeleter.DeleteUserFileIfUnused(ctx, user.ID, oldID); err != nil {
			logctx.From(ctx).Warn("replace: delete unused old file", "userFileId", oldID, "error", err)
		} else if gone {
			deleteScheduled = true
		}
	}
	if len(skipped) > 0 {
		// A skipped topic keeps A, so it is never deleted by this replace.
		deleteScheduled = false
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{
		"relinked": relinked, "skipped": skipped, "deleteOldScheduled": deleteScheduled,
	})
}

// relinkOne moves one topic from the old file's copy to newID: B's copy is
// added (or found) and marked as taking the old copy's place; the finalizer
// removes the old copy at once if B's copy is indexed already. done reports
// that; reason is a skip reason ("" = relinked). A failure in this topic is
// logged and reported as "error" so the other topics still go ahead.
func (h *Handler) relinkOne(ctx context.Context, user *auth.Claims, link userfiles.KBLink, oldID, newID string, deleteOld bool) (done bool, reason string) {
	log := logctx.From(ctx).With("kbId", link.KBID)
	kb, err := h.store.GetKBByID(ctx, link.KBID)
	if err != nil {
		log.Error("replace: load topic", "error", err)
		return false, replaceSkipError
	}
	if kb == nil {
		return false, replaceSkipNotFound
	}
	member, err := h.store.GetKBRole(ctx, link.KBID, user.ID)
	if err != nil {
		log.Error("replace: load role", "error", err)
		return false, replaceSkipError
	}
	caps := kbaccess.CapabilitiesFor(kb, kbaccess.EffectiveRole(kb, user.Role, member))
	if !caps.AddSources || !caps.ManageSources {
		return false, replaceSkipForbidden
	}
	// Busy before the new file is added here, so a refused replace leaves
	// the topic as it was: another replace of the same copy is under way,
	// or the copy is still taking an older one's place (replacing it now
	// would leave that older copy behind). A repeat of the very same
	// replace — its swap failed to finish — goes on to finish it.
	successor, replacing, err := h.replaceStore.PendingReplace(ctx, link.FileID)
	if err != nil {
		log.Error("replace: check pending", "error", err)
		return false, replaceSkipError
	}
	if replacing {
		return false, replaceSkipBusy
	}
	if successor != "" {
		mine, err := h.store.GetKBCopy(ctx, link.KBID, newID)
		if err != nil {
			log.Error("replace: find new copy", "error", err)
			return false, replaceSkipError
		}
		if mine != successor {
			return false, replaceSkipBusy
		}
	}
	res, err := h.AddLibraryFiles(ctx, user.ID, link.KBID, kb.IsGlobal, []string{newID})
	if err != nil {
		log.Error("replace: add new copy", "error", err)
		return false, replaceSkipError
	}
	if len(res) != 1 || (res[0].Status != AddStatusAdded && res[0].Status != AddStatusDuplicate) {
		if len(res) == 1 && res[0].Error != "" {
			return false, res[0].Error
		}
		return false, skipKBFull
	}
	newCopy := res[0].FileID
	if newCopy == "" {
		if newCopy, err = h.store.GetKBCopy(ctx, link.KBID, newID); err != nil || newCopy == "" {
			log.Error("replace: find new copy", "error", err)
			return false, replaceSkipError
		}
	}
	marked, err := h.replaceStore.MarkPendingReplace(ctx, newCopy, link.FileID, deleteOld)
	if err != nil {
		log.Error("replace: mark pending", "error", err)
		return false, replaceSkipError
	}
	if !marked {
		// Lost a race with another replace after the check. The copy added
		// here stays: another replace may have adopted it meanwhile.
		return false, replaceSkipBusy
	}
	// B already indexed in this topic (it was there before): swap now.
	if err := h.replaceFinalizer.FinalizeReplace(ctx, newCopy); err != nil {
		log.Warn("replace: finalize now failed; the worker retries on the next ingest", "error", err)
		return false, ""
	}
	left, err := h.store.GetKBCopy(ctx, link.KBID, oldID)
	return err == nil && left == "", ""
}

// canonUUID parses s and returns its canonical form.
func canonUUID(s string) (string, bool) {
	u, err := uuid.Parse(s)
	if err != nil {
		return "", false
	}
	return u.String(), true
}
