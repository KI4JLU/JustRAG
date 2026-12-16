package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/usage"
)

type turnMessageStore interface {
	CreateChatWithRoleTx(ctx context.Context, tx pgx.Tx, kbID, userID, title, roleID, previewRole string) (*ChatRow, error)
	AddMessageTx(ctx context.Context, tx pgx.Tx, p AddMessageParams) (*MessageRow, error)
	SettleTurnAnswer(ctx context.Context, tx pgx.Tx, id string, p AddMessageParams, traceID, enhancedQuery *string) error
	SettleTurnMetadata(ctx context.Context, tx pgx.Tx, id string, verification *MessageVerification, steps []TrajectoryEvent) error
}

type asyncKBTurns struct {
	runner   *chatturn.Runner
	reader   *chatturn.Handler
	messages turnMessageStore
}

// WithAsyncTurns wires the runner and the same reader used by the resume API.
func WithAsyncTurns(runner *chatturn.Runner, reader *chatturn.Handler, messages *PGStore) HandlerOption {
	return func(h *Handler) {
		h.asyncTurns = &asyncKBTurns{runner: runner, reader: reader, messages: messages}
	}
}

// idempotencyKey reads the structured string used by Idempotency-Key.
// An absent key gets a new ID so clients can opt in to deduplication.
func idempotencyKey(header http.Header) (string, error) {
	values := header.Values("Idempotency-Key")
	if len(values) == 0 {
		return uuid.NewString(), nil
	}
	invalid := errors.New("Idempotency-Key must be a quoted string of 1 to 128 characters")
	if len(values) != 1 {
		return "", invalid
	}
	raw := strings.TrimSpace(values[0])
	if len(raw) < 3 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return "", invalid
	}
	var key strings.Builder
	raw = raw[1 : len(raw)-1]
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		switch {
		case b == '\\':
			i++
			if i >= len(raw) || (raw[i] != '\\' && raw[i] != '"') {
				return "", invalid
			}
			b = raw[i]
		case b < ' ' || b > '~' || b == '"':
			return "", invalid
		}
		key.WriteByte(b)
		if key.Len() > 128 {
			return "", invalid
		}
	}
	if strings.TrimSpace(key.String()) == "" {
		return "", invalid
	}
	return key.String(), nil
}

func (h *Handler) sendAsyncKBChat(ctx context.Context, w http.ResponseWriter, user *auth.Claims, kbID, preview, requestID string, body sendMessageRequest, attachments []newAttachment, limits *attachmentLimits) {
	chatPreview := preview
	if body.ChatID != "" {
		var ok bool
		_, chatPreview, ok = h.resolveOrCreateChat(ctx, w, body.ChatID, kbID, user.ID, body.Message, body.RoleID, preview)
		if !ok {
			return
		}
	}
	anchor, ok := h.resolveTurnAnchor(ctx, w, body.ChatID, &body)
	if !ok {
		return
	}

	in := kbChatInput{body: body, kbID: kbID, userID: user.ID, anchor: anchor, attachments: attachments, attachLimits: limits}
	admission := h.asyncAdmission(ctx, in, chatPreview, requestID)
	admission.CheckAccess = func(ctx context.Context, turn chatturn.Snapshot) error {
		return h.asyncTurns.reader.CheckOwnerAccess(ctx, user, turn.ChatID)
	}
	started, _ := turnStartFrom(ctx)
	access := kbaccess.AccessFromContext(ctx)
	if access != nil && chatPreview != "" && chatPreview != preview {
		access = access.WithPreview(chatPreview)
	}
	turn, _, err := h.asyncTurns.runner.Start(ctx, admission, func(ctx context.Context, turn chatturn.Snapshot, sink *chatturn.Sink) error {
		ctx = h.withTurnRecorders(withTurnStart(logctx.Attach(auth.WithUser(ctx, user)), started))
		if access != nil {
			ctx = kbaccess.WithAccess(ctx, access)
		}
		run := in
		run.chatID = turn.ChatID
		stream := &chatStream{async: &asyncChatStream{
			sink: sink, filter: NewCitationFilter(), turn: turn, messages: h.asyncTurns.messages,
		}}
		run.anchor.admitted = stream.async
		stream.emit(ctx, map[string]string{"chatId": turn.ChatID, "userMessageId": turn.QuestionMessageID})
		stream.emit(ctx, map[string]any{"turn": map[string]string{"id": turn.ID, "chatId": turn.ChatID, "status": string(turn.Status)}})
		return h.executeKBChat(ctx, nil, run, stream)
	})
	if err != nil {
		writeAsyncAdmissionError(ctx, w, err)
		return
	}
	if turn.AGUI != nil {
		writeAsyncAdmissionError(ctx, w, chatturn.ErrNotFound)
		return
	}
	h.asyncTurns.reader.Attach(ctx, w, turn, user, preview)
}

// errRetryStale refuses the retry of a failed answer that another tab already
// retried or wrote below.
var errRetryStale = errors.New("the failed answer is no longer the last one")

func writeAsyncAdmissionError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case chatturn.WriteAdmissionError(ctx, w, err):
	case errors.Is(err, errRetryStale):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "message_anchor_changed", errRetryStale.Error())
	case errors.Is(err, chatturn.ErrNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "chat or question not found")
	case errors.Is(err, chatturn.ErrConfigUnavailable):
		logctx.From(ctx).Warn("chat.send: read async turn setting", "error", err)
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusServiceUnavailable, "chat_turn_config_unavailable", chatturn.ErrConfigUnavailable.Error())
	case errors.Is(err, chatturn.ErrDisabled), errors.Is(err, chatturn.ErrDraining):
		httputil.WriteErrorCtx(ctx, w, http.StatusServiceUnavailable, err.Error())
	default:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("admit KB chat turn: %w", err))
	}
}

func (h *Handler) asyncAdmission(ctx context.Context, in kbChatInput, preview, requestID string) chatturn.Admission {
	event := kbChatUsage(ctx, in.kbID, in.userID)
	admit := chatturn.Admission{
		UserID: in.userID, ChatID: in.body.ChatID, ClientRequestID: requestID, Kind: chatturn.RAG,
		RecordUsage: func(ctx context.Context, tx pgx.Tx) error { return usage.Insert(ctx, tx, event) },
	}
	if admit.ChatID == "" {
		admit.CreateChat = func(ctx context.Context, tx pgx.Tx) (string, error) {
			chat, err := h.asyncTurns.messages.CreateChatWithRoleTx(ctx, tx, in.kbID, in.userID, chatTitle(in.body.Message), in.body.RoleID, preview)
			if err != nil {
				return "", err
			}
			return chat.ID, nil
		}
	}
	if re := in.anchor.Regenerate; re != nil && re.FailedID != "" {
		admit.InsertQuestion = func(ctx context.Context, tx pgx.Tx, chatID string) (string, error) {
			removed, err := chatturn.RemoveFailedTx(ctx, tx, chatID, re.FailedID)
			if err == nil && !removed {
				err = errRetryStale
			}
			return re.UserMsg.ID, err
		}
	} else if re != nil {
		admit.RegenerateQuestionID = in.anchor.Regenerate.UserMsg.ID
	} else {
		ids := make([]string, 0, len(in.attachments))
		for _, att := range in.attachments {
			ids = append(ids, att.file.ID)
		}
		admit.InsertQuestion = func(ctx context.Context, tx pgx.Tx, chatID string) (string, error) {
			anchor := in.anchor
			anchor.insertQuestion = func(ctx context.Context, p AddMessageParams) (*MessageRow, error) {
				return h.asyncTurns.messages.AddMessageTx(ctx, tx, p)
			}
			question, err := h.resolveTurnUserMessage(ctx, AddMessageParams{
				ChatID: chatID, Role: "user", Content: in.body.Message, AttachmentIDs: ids,
			}, anchor)
			if err != nil {
				return "", err
			}
			return question.ID, nil
		}
	}
	return admit
}

// The no-parent history query can see this turn's own admitted rows, which
// belong to the current prompt rather than the prior conversation.
func excludeAdmittedMessages(rows []MessageRow, turn chatturn.Snapshot) []MessageRow {
	out := make([]MessageRow, 0, len(rows))
	for _, row := range rows {
		if row.ID != turn.QuestionMessageID && row.ID != turn.AnswerMessageID {
			out = append(out, row)
		}
	}
	return out
}
