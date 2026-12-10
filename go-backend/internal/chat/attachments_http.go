package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// multipartFramingBytes is the request-body allowance above the file cap for
// the multipart boundaries and part headers (a 255-byte file name included).
const multipartFramingBytes = 64 << 10

// AttachmentIngester stores an upload as a user file of a given scope.
// Satisfied by *userfiles.Ingester.
type AttachmentIngester interface {
	IngestScoped(ctx context.Context, ownerID string, up *uploadcheck.Upload, scope string) (*userfiles.UserFile, bool, error)
}

// UserFileDeleter removes a chat attachment with its blob and caches, but
// only if nothing references it any more; the check and the delete share one
// transaction (a zero staleBefore skips the age check). Satisfied by
// *cascade.Deleter.
type UserFileDeleter interface {
	DeleteChatAttachment(ctx context.Context, ownerID, userFileID string, staleBefore time.Time) (bool, error)
}

// WithChatAttachments wires chat attachments (migration 0090). They also
// read files and text through the library chat wiring (WithLibraryChat).
func WithChatAttachments(store AttachmentStore, ingester AttachmentIngester, deleter UserFileDeleter, limits uploadcheck.Limits) HandlerOption {
	return func(h *Handler) {
		h.attachmentFiles = store
		h.attachIngester = ingester
		h.attachDeleter = deleter
		h.attachLimits = limits
	}
}

func (h *Handler) chatAttachmentsWired() bool {
	return h.attachmentFiles != nil && h.attachIngester != nil && h.attachDeleter != nil &&
		h.attachLimits != nil && h.libraryFiles != nil && h.libraryText != nil && h.aiResolver != nil
}

// attachmentCleanupTimeout bounds the detached delete of a rejected or
// orphaned attachment.
const attachmentCleanupTimeout = 30 * time.Second

// chatAttachmentResponse is the 201 body of an upload.
type chatAttachmentResponse struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Mime   string `json:"mime"`
	Size   int64  `json:"size"`
	Tokens int    `json:"tokens"`
	// The library file's screening verdict (Atlas#246), read or recorded
	// while the text was read; both omitted unless flagged.
	InjectionFlag   bool            `json:"injectionFlag,omitempty"`
	InjectionDetail json.RawMessage `json:"injectionDetail,omitempty"`
}

// UploadChatAttachment handles POST /api/kb/{id}/chat/attachments: one
// multipart "file" (or a JSON {"userFileId"} naming a file the caller already
// has, see attachLibraryFile), stored as a chat-scoped user file (or the caller's
// existing file with the same bytes), parsed and counted now, so a file the
// chat cannot use is refused before the message is sent. KB-scoped because
// the token budget is the default chat model's; nothing KB-bound is stored.
// Auth + KB view are enforced by the route chain.
func (h *Handler) UploadChatAttachment(w http.ResponseWriter, r *http.Request) {
	// The file is parsed before the answer (Docling, then the built-in
	// fallback, up to libraryParseTimeout), which can outlast the server's
	// global WriteTimeout; past it the connection would be dropped silently.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(attachmentUploadWriteTimeout))
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	if !h.chatAttachmentsWired() {
		httputil.WriteErrorCtx(ctx, w, http.StatusServiceUnavailable, "chat attachments are not available")
		return
	}
	parsed, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	kbID := parsed.String()
	ctx = logctx.Attach(logctx.WithUser(logctx.WithKB(ctx, kbID), user.ID))

	if isJSONRequest(r) {
		h.attachLibraryFile(ctx, w, r, user.ID, kbID)
		return
	}

	// The route is exempt from the global request-body cap; this is its own.
	// The cap is on the file, so the body may exceed it by the multipart
	// framing; a refusal names the file cap either way.
	maxFile := ChatAttachmentsMaxFileBytes(ctx, h.siteConfigReader)
	r.Body = http.MaxBytesReader(w, r.Body, maxFile+multipartFramingBytes)
	up, err := uploadcheck.Parse(w, r, h.attachLimits)
	if err != nil {
		var ue *uploadcheck.Error
		if errors.As(err, &ue) {
			if ue.Code == uploadcheck.CodeFileTooLarge && ue.LimitBytes > maxFile {
				ue = uploadcheck.FileTooLarge(maxFile)
			}
			ue.Write(ctx, w)
			return
		}
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	defer up.File.Close()
	if up.Header.Size > maxFile {
		uploadcheck.FileTooLarge(maxFile).Write(ctx, w)
		return
	}

	uf, created, err := h.attachIngester.IngestScoped(ctx, user.ID, up, userfiles.ScopeChat)
	if err != nil {
		var qe *userfiles.QuotaError
		if errors.As(err, &qe) {
			userfiles.WriteQuotaExceeded(ctx, w, qe)
			return
		}
		logctx.From(ctx).Error("chat.attachments: store upload", "error", err)
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	// A refusal below removes a file this request created; a dedup hit is
	// the user's existing file and stays.
	rollback := func() {
		if created {
			h.deleteAttachmentFile(ctx, user.ID, uf.ID)
		}
	}

	text, err := h.attachmentText(ctx, uf)
	if err != nil {
		rollback()
		status, code, msg := attachmentTextError(err, uf.Name)
		if status == http.StatusInternalServerError {
			logctx.From(ctx).Error("chat.attachments: read text", "error", err, "user_file_id", uf.ID)
			httputil.WriteErrorCtx(ctx, w, status, msg)
			return
		}
		httputil.WriteCodedErrorCtx(ctx, w, status, code, msg)
		return
	}
	lim, err := h.resolveAttachmentLimits(ctx, kbID)
	if err != nil {
		rollback()
		logctx.From(ctx).Error("chat.attachments: resolve limits", "error", err)
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	tokens := h.attachTokens.count(ctx, lim, uf.ID, text)
	if tokens > lim.budget {
		rollback()
		writeTooLargeForContext(ctx, w, tokens, lim.budget)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusCreated, chatAttachmentResponse{
		ID: uf.ID, Name: uf.Name, Mime: uf.Mime, Size: uf.Size, Tokens: tokens,
		InjectionFlag: uf.InjectionFlag, InjectionDetail: uf.InjectionDetail,
	})
}

// attachmentUploadWriteTimeout bounds an attachment upload's answer: the wait
// for a parse slot, the parse budget, and a minute for storing, counting and
// a slow client. Below nginx's proxy_read_timeout (300 s).
const attachmentUploadWriteTimeout = LibraryAdmissionWait + libraryParseTimeout + time.Minute

// attachLibraryRequestMaxBytes caps the JSON body of an attach by id.
const attachLibraryRequestMaxBytes = 4 << 10

type attachLibraryRequest struct {
	UserFileID string `json:"userFileId"`
}

func isJSONRequest(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// attachLibraryFile attaches a file the caller already owns (a library file,
// or an earlier attachment) by id: the same text and budget checks as an
// upload. No file record and no KB copy are created (a cache miss may fill
// the file's parsed-text cache, as any read does). Nothing is indexed and no KB copy is made, so
// it needs no addSources; another user's id is 404 like a missing one.
func (h *Handler) attachLibraryFile(ctx context.Context, w http.ResponseWriter, r *http.Request, userID, kbID string) {
	// The whole body must be one JSON object within the cap: no trailing
	// value, no padding past it.
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, attachLibraryRequestMaxBytes))
	var body attachLibraryRequest
	if err != nil || json.Unmarshal(raw, &body) != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	parsed, err := uuid.Parse(body.UserFileID)
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "file not found")
		return
	}
	uf, err := h.libraryFiles.Get(ctx, userID, parsed.String())
	if errors.Is(err, userfiles.ErrNotFound) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "file not found")
		return
	}
	if err != nil {
		logctx.From(ctx).Error("chat.attachments: get library file", "error", err, "user_file_id", parsed.String())
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	text, err := h.attachmentText(ctx, uf)
	if err != nil {
		status, code, msg := attachmentTextError(err, uf.Name)
		if status == http.StatusInternalServerError {
			logctx.From(ctx).Error("chat.attachments: read text", "error", err, "user_file_id", uf.ID)
			httputil.WriteErrorCtx(ctx, w, status, msg)
			return
		}
		httputil.WriteCodedErrorCtx(ctx, w, status, code, msg)
		return
	}
	lim, err := h.resolveAttachmentLimits(ctx, kbID)
	if err != nil {
		logctx.From(ctx).Error("chat.attachments: resolve limits", "error", err)
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	tokens := h.attachTokens.count(ctx, lim, uf.ID, text)
	if tokens > lim.budget {
		writeTooLargeForContext(ctx, w, tokens, lim.budget)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, chatAttachmentResponse{
		ID: uf.ID, Name: uf.Name, Mime: uf.Mime, Size: uf.Size, Tokens: tokens,
		InjectionFlag: uf.InjectionFlag, InjectionDetail: uf.InjectionDetail,
	})
}

// attachmentTextError maps a text-read failure to the upload / send status and
// error code: 415 when no parser handles the format, 422 when a supported file
// cannot be read, has no text or takes too long. A 500 carries no code.
func attachmentTextError(err error, name string) (int, string, string) {
	switch {
	case errors.Is(err, ErrUnsupportedType):
		return http.StatusUnsupportedMediaType, uploadcheck.CodeUnsupportedFileType, "unsupported file type"
	case errors.Is(err, ErrUnparseable):
		return http.StatusUnprocessableEntity, uploadcheck.CodeFileUnreadable, fmt.Sprintf("the file %q could not be read", name)
	case errors.Is(err, ErrLibraryParseTimeout):
		return http.StatusUnprocessableEntity, uploadcheck.CodeParseTimeout, fmt.Sprintf("the file %q took too long to read", name)
	case errors.Is(err, errAttachmentText):
		return http.StatusUnprocessableEntity, uploadcheck.CodeNoText, "the file contained no extractable text"
	default:
		return http.StatusInternalServerError, "", "failed to read the file"
	}
}

// writeTooLargeForContext answers 422 too_large_for_context: the documents
// would not fit the answer model's attachment budget.
func writeTooLargeForContext(ctx context.Context, w http.ResponseWriter, tokens, limit int) {
	httputil.WriteJSONCtx(ctx, w, http.StatusUnprocessableEntity, map[string]any{
		"error":  "too_large_for_context",
		"code":   "too_large_for_context",
		"tokens": tokens,
		"limit":  limit,
	})
}

// deleteAttachmentFile removes a chat attachment that nothing references,
// detached from the request so a client disconnect cannot leave it behind.
// A file that was sent, added to a KB or promoted to the library in the
// meantime stays. Best effort: the userfiles pending sweep removes what this
// misses.
func (h *Handler) deleteAttachmentFile(ctx context.Context, ownerID, userFileID string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), attachmentCleanupTimeout)
	defer cancel()
	if _, err := h.attachDeleter.DeleteChatAttachment(dctx, ownerID, userFileID, time.Time{}); err != nil {
		logctx.From(ctx).Warn("chat.attachments: delete attachment (best effort)", "user_file_id", userFileID, "error", err)
	}
}

// turnAttachmentError is a send refusal decided by validateTurnAttachments.
type turnAttachmentError struct {
	status int
	// code is the machine-readable error code; empty for refusals clients
	// cannot cause by the file itself (count, combination, 5xx).
	code string
	msg  string
	// fileName names the attachment a file refusal is about: the send refers
	// to its attachments by id, so the client could not name it otherwise.
	fileName string
	// tokens/limit are set for too_large_for_context.
	tokens, limit int
}

func (e *turnAttachmentError) write(ctx context.Context, w http.ResponseWriter) {
	if e.limit > 0 {
		writeTooLargeForContext(ctx, w, e.tokens, e.limit)
		return
	}
	if e.code != "" && e.fileName != "" {
		httputil.WriteJSONCtx(ctx, w, e.status, map[string]string{"error": e.msg, "code": e.code, "fileName": e.fileName})
		return
	}
	if e.code != "" {
		httputil.WriteCodedErrorCtx(ctx, w, e.status, e.code, e.msg)
		return
	}
	httputil.WriteErrorCtx(ctx, w, e.status, e.msg)
}

// validateTurnAttachments checks a send's attachmentIds before anything is
// written (no chat, no usage row): count, combination with other turn kinds,
// ownership, readable text and the budget of the new documents. Returns the
// resolved attachments and the turn's limits (zero when there are none).
func (h *Handler) validateTurnAttachments(ctx context.Context, body sendMessageRequest, userID, kbID string) ([]newAttachment, *attachmentLimits, *turnAttachmentError) {
	if len(body.AttachmentIDs) == 0 {
		return nil, nil, nil
	}
	if !h.chatAttachmentsWired() {
		return nil, nil, &turnAttachmentError{status: http.StatusServiceUnavailable, msg: "chat attachments are not available"}
	}
	if max := ChatAttachmentsMaxPerMessage(ctx, h.siteConfigReader); len(body.AttachmentIDs) > max {
		return nil, nil, &turnAttachmentError{status: http.StatusBadRequest, msg: fmt.Sprintf("at most %d attachments per message", max)}
	}
	// A fresh comparison run answers from its own orchestrator, which reads
	// no chat attachments. A comparison follow-up (attachmentId without
	// modes) is fine: it only adds the comparison block to the system prompt.
	if len(body.ComparisonModes) > 0 {
		return nil, nil, &turnAttachmentError{status: http.StatusBadRequest, msg: "attachmentIds cannot be combined with a document comparison run"}
	}
	if body.RegenerateOfMessageID != "" {
		return nil, nil, &turnAttachmentError{status: http.StatusBadRequest, msg: "a regenerated answer keeps its question's attachments"}
	}

	lim, err := h.resolveAttachmentLimits(ctx, kbID)
	if err != nil {
		logctx.From(ctx).Error("chat.attachments: resolve limits", "error", err)
		return nil, nil, &turnAttachmentError{status: http.StatusInternalServerError, msg: "failed to read the attachments"}
	}
	seen := make(map[string]bool, len(body.AttachmentIDs))
	out := make([]newAttachment, 0, len(body.AttachmentIDs))
	total := 0
	for _, raw := range body.AttachmentIDs {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			return nil, nil, &turnAttachmentError{status: http.StatusNotFound, msg: "attachment not found"}
		}
		id := parsed.String()
		if seen[id] {
			continue
		}
		seen[id] = true
		uf, err := h.libraryFiles.Get(ctx, userID, id)
		if errors.Is(err, userfiles.ErrNotFound) {
			return nil, nil, &turnAttachmentError{status: http.StatusNotFound, msg: "attachment not found"}
		}
		if err != nil {
			logctx.From(ctx).Error("chat.attachments: get file", "error", err, "user_file_id", id)
			return nil, nil, &turnAttachmentError{status: http.StatusInternalServerError, msg: "failed to read the attachments"}
		}
		text, err := h.attachmentText(ctx, uf)
		if err != nil {
			status, code, msg := attachmentTextError(err, uf.Name)
			if status == http.StatusInternalServerError {
				logctx.From(ctx).Error("chat.attachments: read text", "error", err, "user_file_id", id)
			}
			return nil, nil, &turnAttachmentError{status: status, code: code, msg: msg, fileName: uf.Name}
		}
		tokens := h.attachTokens.count(ctx, lim, uf.ID, text)
		total += tokens
		out = append(out, newAttachment{file: uf, text: text, tokens: tokens})
	}
	if total > lim.budget {
		return nil, nil, &turnAttachmentError{status: http.StatusUnprocessableEntity, tokens: total, limit: lim.budget}
	}
	return out, &lim, nil
}

// prepareTurnDocuments builds the turn's documents from the conversation and
// the validated new attachments. The conversation's attachment links are
// read first; lim is resolved (a model, maybe a provider lookup) only when
// documents exist and the send did not resolve it already. Fail-soft: a
// store or model error leaves the turn without the earlier documents
// (logged); the new attachments were already checked.
func (h *Handler) prepareTurnDocuments(ctx context.Context, kbID, lang string, lim *attachmentLimits, convRows []MessageRow, extraMessageIDs []string, news []newAttachment) *turnDocuments {
	if h.attachmentFiles == nil || h.libraryText == nil {
		return nil
	}
	earlier, err := h.conversationAttachments(ctx, convRows, extraMessageIDs)
	if err != nil {
		logctx.From(ctx).Warn("chat.attachments: load earlier attachments; turn proceeds without them", "error", err)
		earlier = nil
	}
	if len(earlier) == 0 && len(news) == 0 {
		return nil
	}
	if lim == nil {
		resolved, err := h.resolveAttachmentLimits(ctx, kbID)
		if err != nil {
			logctx.From(ctx).Warn("chat.attachments: resolve limits; turn proceeds without documents", "error", err)
			return nil
		}
		lim = &resolved
	}
	return h.buildTurnDocuments(ctx, lang, *lim, earlier, news)
}

// conversationAttachments returns the attachments of the user messages in
// convRows (in conversation order), then those of extraMessageIDs (a
// regenerated question).
func (h *Handler) conversationAttachments(ctx context.Context, convRows []MessageRow, extraMessageIDs []string) ([]attachedFile, error) {
	var msgIDs []string
	for _, r := range convRows {
		if r.Role == "user" {
			msgIDs = append(msgIDs, r.ID)
		}
	}
	msgIDs = append(msgIDs, extraMessageIDs...)
	if len(msgIDs) == 0 {
		return nil, nil
	}
	return h.attachmentFiles.MessageAttachments(ctx, msgIDs)
}

// cleanupChatAttachments deletes the chat-scoped files the deleted chat
// referenced that nothing else references any more. refs were collected
// before the chat went. Best effort; the pending sweep catches the rest.
func (h *Handler) cleanupChatAttachments(ctx context.Context, refs []userFileRef) {
	if len(refs) == 0 || h.attachmentFiles == nil || h.attachDeleter == nil {
		return
	}
	for _, ref := range refs {
		h.deleteAttachmentFile(ctx, ref.OwnerID, ref.ID)
	}
}

// fillMessageAttachments sets Attachments on rows with one batched query: the
// files of a question, and those code_exec wrote for an answer. Fail-soft: an
// error leaves the history without chips.
func (h *Handler) fillMessageAttachments(ctx context.Context, rows []MessageRow) {
	if h.attachmentFiles == nil || len(rows) == 0 {
		return
	}
	ids := make([]string, 0, len(rows))
	byID := make(map[string]int, len(rows))
	for i, r := range rows {
		ids = append(ids, r.ID)
		byID[r.ID] = i
	}
	atts, err := h.attachmentFiles.MessageAttachments(ctx, ids)
	if err != nil {
		logctx.From(ctx).Warn("chat.attachments: load message attachments", "error", err)
		return
	}
	for _, a := range atts {
		i, ok := byID[a.MessageID]
		if !ok {
			continue
		}
		rows[i].Attachments = append(rows[i].Attachments, MessageAttachment{
			UserFileID: a.File.ID, Name: a.File.Name, Mime: a.File.Mime, Size: a.File.Size,
			InjectionFlag: a.File.InjectionFlag, InjectionDetail: a.File.InjectionDetail,
		})
	}
}
