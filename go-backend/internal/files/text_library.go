package files

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// bytesFile is an in-memory multipart.File, so a text source goes through
// the same library ingest as an upload.
type bytesFile struct{ *bytes.Reader }

func (bytesFile) Close() error { return nil }

// textViaLibrary is AddTextSource's library-backed tail: the text becomes a
// library file of its author (deduplicated by content, quota-checked) and
// the KB row is a copy of it — so it is listed in Dateien, can be used in
// other topics, and unlinking it from this topic keeps it. The same text
// twice in one topic is 409 already_in_kb, as for an upload.
func (h *Handler) textViaLibrary(w http.ResponseWriter, r *http.Request, user *auth.Claims, kbID, title string, content []byte) {
	ctx := r.Context()
	name := userfiles.TextLibraryName(title)
	up := &uploadcheck.Upload{
		File:     bytesFile{bytes.NewReader(content)},
		Header:   &multipart.FileHeader{Filename: name, Size: int64(len(content))},
		MimeType: "text/plain",
	}
	uf, _, err := h.library.Ingest(ctx, user.ID, up)
	if err != nil {
		var qe *userfiles.QuotaError
		if errors.As(err, &qe) {
			userfiles.WriteQuotaExceeded(ctx, w, qe)
			return
		}
		logctx.From(ctx).Error("text source: library ingest failed", "kbId", kbID, "error", err)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "Failed to store text content")
		return
	}
	existing, err := h.store.GetKBCopy(ctx, kbID, uf.ID)
	if err != nil {
		logctx.From(ctx).Error("text source: GetKBCopy failed", "kbId", kbID, "error", err)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "Failed to create file record")
		return
	}
	if existing != "" {
		httputil.WriteJSONCtx(ctx, w, http.StatusConflict, map[string]any{"error": skipAlreadyInKB, "code": skipAlreadyInKB, "fileId": existing})
		return
	}
	rec, err := h.store.CreateFile(ctx, CreateFileData{
		KbID:        kbID,
		UploadedBy:  user.ID,
		Name:        title,
		Type:        "text/plain",
		Size:        len(content),
		Origin:      "text",
		StoragePath: uf.StoragePath,
		UserFileID:  uf.ID,
	})
	if err != nil {
		if pgxutil.IsUniqueViolation(err) {
			httputil.WriteJSONCtx(ctx, w, http.StatusConflict, map[string]any{"error": skipAlreadyInKB, "code": skipAlreadyInKB})
			return
		}
		logctx.From(ctx).Error("text source: create file record failed", "kbId", kbID, "error", err)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "Failed to create file record")
		return
	}
	if err := h.enqueueFileProcessing(rec, kbID, uf.StoragePath, title, "text/plain", uf.ID); err != nil {
		logctx.From(ctx).Error("failed to enqueue text processing job", "fileId", rec.ID, "error", err)
		h.removeLibraryBackedRow(ctx, rec.ID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to queue for processing")
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusCreated, rec)
}
