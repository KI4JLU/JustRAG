package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// bytesFile is an in-memory multipart.File, so a text or web source goes
// through the same library ingest as an upload.
type bytesFile struct{ *bytes.Reader }

func (bytesFile) Close() error { return nil }

// librarySource is a source the server made itself (a pasted text, a fetched
// page) that becomes a library file and the topic's copy of it.
type librarySource struct {
	OwnerID      string // owns the library file (author for text, topic owner for web pages)
	UploaderID   string // who added it to the topic
	KBID         string
	LibName      string // the library file's name (with an extension)
	KBName       string // the topic copy's name
	Mime         string
	Origin       string
	Content      []byte
	SeparateCopy bool   // the author confirmed an independent text file
	WebCrawlID   string // a crawled page's crawl (files.web_crawl_id); "" for none
}

// alreadyInKBError: the topic already holds a copy of the same library file.
type alreadyInKBError struct{ FileID string }

func (e *alreadyInKBError) Error() string { return "already in KB" }

// addLibrarySource ingests s into its owner's library (deduplicated by
// content, quota-checked) and adds the topic's copy, then queues its ingest.
// Errors: *alreadyInKBError, *userfiles.QuotaError, or an internal one.
func (h *Handler) addLibrarySource(ctx context.Context, s librarySource) (*FileRecord, error) {
	up := &uploadcheck.Upload{
		File:     bytesFile{bytes.NewReader(s.Content)},
		Header:   &multipart.FileHeader{Filename: s.LibName, Size: int64(len(s.Content))},
		MimeType: s.Mime,
	}
	var uf *userfiles.UserFile
	var created bool
	var err error
	if s.SeparateCopy {
		uf, created, err = h.library.IngestSeparateText(ctx, s.OwnerID, up)
	} else {
		uf, created, err = h.library.IngestOrigin(ctx, s.OwnerID, up, s.Origin)
	}
	if err != nil {
		return nil, err
	}
	return h.linkLibrarySource(ctx, s, uf, created)
}

func (h *Handler) linkLibrarySource(ctx context.Context, s librarySource, uf *userfiles.UserFile, created bool) (*FileRecord, error) {
	// A library file this call created goes again if the topic copy fails,
	// so a failed import charges nobody's quota (only while unused).
	cleanup := func() {
		if created && h.userFileDeleter != nil {
			if _, err := h.userFileDeleter.DeleteUserFileIfUnused(context.WithoutCancel(ctx), s.OwnerID, uf.ID); err != nil {
				logctx.From(ctx).Warn("library source: remove unused new file", "userFileId", uf.ID, "error", err)
			}
		}
	}
	existing, err := h.store.GetKBCopy(ctx, s.KBID, uf.ID)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("get KB copy: %w", err)
	}
	if existing != "" {
		return nil, &alreadyInKBError{FileID: existing}
	}
	data := CreateFileData{
		KbID:        s.KBID,
		UploadedBy:  s.UploaderID,
		Name:        s.KBName,
		Type:        s.Mime,
		Size:        len(s.Content),
		Origin:      s.Origin,
		StoragePath: uf.StoragePath,
		UserFileID:  uf.ID,
		WebCrawlID:  s.WebCrawlID,
	}
	if s.Origin == userfiles.OriginText {
		data.TextContentHash = uf.SHA256
	}
	rec, err := h.store.CreateFile(ctx, data)
	if err != nil {
		if pgxutil.IsUniqueViolation(err) {
			return nil, &alreadyInKBError{}
		}
		cleanup()
		return nil, fmt.Errorf("create file record: %w", err)
	}
	queue, timeout := jobs.QueueQuick, jobs.TimeoutFor(jobs.TypeFileProcessing)
	if s.Origin == "url" {
		queue, timeout = jobs.QueueHeavy, jobs.TimeoutFor(jobs.TypeURLProcessing)
	}
	if err := h.enqueueFileProcessingOn(queue, timeout, rec, s.KBID, uf.StoragePath, s.KBName, s.Mime, uf.ID); err != nil {
		h.removeLibraryBackedRow(ctx, rec.ID)
		cleanup()
		return nil, fmt.Errorf("enqueue processing: %w", err)
	}
	return rec, nil
}

func writeDuplicateText(ctx context.Context, w http.ResponseWriter, kbID string, file *userfiles.UserFile) {
	for _, link := range file.KBs {
		if link.KBID == kbID {
			writeLibrarySourceError(ctx, w, &alreadyInKBError{FileID: link.FileID}, "", true)
			return
		}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusConflict, map[string]any{
		"error": "duplicate_content", "code": "duplicate_content",
		"file": map[string]any{"id": file.ID, "name": file.Name, "createdAt": file.CreatedAt, "kbs": file.KBs},
	})
}

func writeDuplicateUnavailable(ctx context.Context, w http.ResponseWriter) {
	const code = "duplicate_file_unavailable"
	httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, code, code)
}

// writeLibrarySourceError answers an addLibrarySource failure: 409
// already_in_kb, 413 quota_exceeded, else 500 with msg. The quota body names
// the library owner's usage, so it goes only to the owner; an editor
// importing into someone else's topic gets the bare code.
func writeLibrarySourceError(ctx context.Context, w http.ResponseWriter, err error, msg string, callerIsOwner bool) {
	var dup *alreadyInKBError
	var qe *userfiles.QuotaError
	switch {
	case errors.As(err, &dup):
		body := map[string]any{"error": skipAlreadyInKB, "code": skipAlreadyInKB}
		if dup.FileID != "" {
			body["fileId"] = dup.FileID
		}
		httputil.WriteJSONCtx(ctx, w, http.StatusConflict, body)
	case errors.As(err, &qe) && callerIsOwner:
		userfiles.WriteQuotaExceeded(ctx, w, qe)
	case errors.As(err, &qe):
		httputil.WriteJSONCtx(ctx, w, http.StatusRequestEntityTooLarge, map[string]any{"error": "quota_exceeded", "code": "quota_exceeded"})
	default:
		logctx.From(ctx).Error("library source failed", "error", err)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, msg)
	}
}

// webSourceOwner is the owner of a fetched page's library file: the topic's
// owner (Atlas#241), so the page outlives the importer leaving the topic; a
// public topic has no owner, and the importer owns it there.
func webSourceOwner(ctx context.Context, user *auth.Claims) string {
	if access := kbaccess.AccessFromContext(ctx); access != nil && access.KB != nil && access.KB.UserID != nil && *access.KB.UserID != "" {
		return *access.KB.UserID
	}
	return user.ID
}

// textViaLibrary is AddTextSource's library-backed tail: the text becomes a
// library file of its author and the KB row a copy of it — listed in
// Dateien, usable in other topics, kept when unlinked. The same text twice in
// one topic is 409 already_in_kb, as for an upload.
func (h *Handler) textViaLibrary(w http.ResponseWriter, r *http.Request, user *auth.Claims, kbID string, req addTextSourceRequest) {
	ctx := r.Context()
	content := []byte(req.Content)
	sum := sha256.Sum256(content)
	hash := hex.EncodeToString(sum[:])
	copyID, err := h.library.GetKBCopyByHash(ctx, kbID, user.ID, hash)
	if err != nil {
		writeLibrarySourceError(ctx, w, err, "Failed to check existing text", true)
		return
	}
	if copyID != "" {
		writeLibrarySourceError(ctx, w, &alreadyInKBError{FileID: copyID}, "", true)
		return
	}
	preferredID := ""
	if req.OnDuplicate != "" {
		preferredID = req.DuplicateOf
	}
	existing, err := h.library.ListedByHash(ctx, user.ID, hash, preferredID)
	if err != nil && !errors.Is(err, userfiles.ErrNotFound) {
		writeLibrarySourceError(ctx, w, err, "Failed to check existing text", true)
		return
	}
	source := librarySource{
		OwnerID: user.ID, UploaderID: user.ID, KBID: kbID,
		LibName: userfiles.TextLibraryName(req.Title), KBName: req.Title,
		Mime: "text/plain", Origin: userfiles.OriginText, Content: content,
	}
	if existing != nil {
		if req.OnDuplicate == "" || existing.ID != preferredID {
			writeDuplicateText(ctx, w, kbID, existing)
			return
		}
		source.SeparateCopy = req.OnDuplicate == createSeparateText
	}
	var rec *FileRecord
	if req.OnDuplicate == useExistingText {
		if existing == nil {
			writeDuplicateUnavailable(ctx, w)
			return
		}
		rec, err = h.linkLibrarySource(ctx, source, existing, false)
		// Deletion can also win between confirmation and the topic insert.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == "files_user_file_id_fkey" {
			writeDuplicateUnavailable(ctx, w)
			return
		}
	} else {
		rec, err = h.addLibrarySource(ctx, source)
		var conflict *userfiles.DuplicateTextError
		if errors.As(err, &conflict) {
			writeDuplicateText(ctx, w, kbID, conflict.File)
			return
		}
	}
	if err != nil {
		writeLibrarySourceError(ctx, w, err, "Failed to store text content", true)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusCreated, rec)
}
