package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/libscreen"
	"github.com/justrag/go-backend/internal/userfiles"
)

// MessageAttachment is one file attached to a user message, as the message
// history reports it (GET /api/chats/{id}/messages).
type MessageAttachment struct {
	UserFileID string `json:"userFileId"`
	Name       string `json:"name"`
	Mime       string `json:"mime"`
	Size       int64  `json:"size"`
	// InjectionFlag / InjectionDetail: the library file's screening verdict
	// (Atlas#246), as on GET /api/library/files; detail only when flagged.
	InjectionFlag   bool            `json:"injectionFlag,omitempty"`
	InjectionDetail json.RawMessage `json:"injectionDetail,omitempty"`
}

// attachedFile is one message_attachments row joined with its user_files
// row: everything the answer path needs to read the file's text.
type attachedFile struct {
	MessageID string
	Position  int
	File      *userfiles.UserFile
}

// AttachmentStore is the chat-store surface of chat attachments (migration
// 0090). Satisfied by *PGStore.
type AttachmentStore interface {
	// MessageAttachments returns the attachments of the given messages,
	// ordered by message (in the order of messageIDs) and position.
	MessageAttachments(ctx context.Context, messageIDs []string) ([]attachedFile, error)
	// ChatScopedAttachments returns the chat-scoped user_files ids (with
	// owner) attached anywhere in chatID, for cleanup after the chat goes.
	ChatScopedAttachments(ctx context.Context, chatID string) ([]userFileRef, error)
}

// userFileRef names a user file together with its owner.
type userFileRef struct {
	ID      string
	OwnerID string
}

var _ AttachmentStore = (*PGStore)(nil)

// linkAttachmentsSQL fails on an id without a user_files row: a question must
// not lose its document unnoticed.
const linkAttachmentsSQL = `
		INSERT INTO message_attachments (message_id, user_file_id, position)
		SELECT $1::uuid, a.user_file_id, a.pos
		  FROM unnest($2::uuid[], $3::int[]) AS a(user_file_id, pos)
		ON CONFLICT (message_id, user_file_id) DO NOTHING`

// linkAnswerFilesSQL skips such an id: a finished answer is worth more than
// the link to a file the user deleted meanwhile. The lock waits for a delete
// in progress and then skips its row; it is the one the foreign key takes.
const linkAnswerFilesSQL = `
		INSERT INTO message_attachments (message_id, user_file_id, position)
		SELECT $1::uuid, a.user_file_id, a.pos
		  FROM unnest($2::uuid[], $3::int[]) AS a(user_file_id, pos)
		  JOIN user_files uf ON uf.id = a.user_file_id
		   FOR KEY SHARE OF uf
		ON CONFLICT (message_id, user_file_id) DO NOTHING`

// insertMessageAttachments links ids to messageID, a message of role, in tx,
// in order.
func insertMessageAttachments(ctx context.Context, tx pgx.Tx, messageID, role string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	positions := make([]int32, len(ids))
	for i := range ids {
		positions[i] = int32(i)
	}
	sql := linkAttachmentsSQL
	if role == "ai" {
		sql = linkAnswerFilesSQL
	}
	if _, err := tx.Exec(ctx, sql, messageID, ids, positions); err != nil {
		return fmt.Errorf("AddMessage insert attachments: %w", err)
	}
	return nil
}

func (s *PGStore) MessageAttachments(ctx context.Context, messageIDs []string) ([]attachedFile, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT ma.message_id::text, ma.position,
		       uf.id::text, uf.owner_user_id::text, uf.name, uf.mime, uf.size,
		       uf.sha256::text, uf.storage_path, uf.scope, uf.created_at,
		       uf.injection_flag, CASE WHEN uf.injection_flag THEN uf.injection_detail END,
		       `+libscreen.CurrentVerdictSQL("uf.injection_detail")+`, uf.token_count
		  FROM message_attachments ma
		  JOIN user_files uf ON uf.id = ma.user_file_id
		  JOIN unnest($1::uuid[]) WITH ORDINALITY AS m(id, ord) ON m.id = ma.message_id
		 ORDER BY m.ord, ma.position`, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("MessageAttachments: %w", err)
	}
	defer rows.Close()
	var out []attachedFile
	for rows.Next() {
		var (
			a  attachedFile
			uf userfiles.UserFile
			at time.Time
		)
		if err := rows.Scan(&a.MessageID, &a.Position, &uf.ID, &uf.OwnerUserID, &uf.Name, &uf.Mime,
			&uf.Size, &uf.SHA256, &uf.StoragePath, &uf.Scope, &at,
			&uf.InjectionFlag, &uf.InjectionDetail, &uf.InjectionScreened, &uf.Tokens); err != nil {
			return nil, fmt.Errorf("MessageAttachments scan: %w", err)
		}
		uf.CreatedAt = at
		uf.KBs = []userfiles.KBLink{}
		a.File = &uf
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("MessageAttachments rows: %w", err)
	}
	return out, nil
}

func (s *PGStore) ChatScopedAttachments(ctx context.Context, chatID string) ([]userFileRef, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT uf.id::text, uf.owner_user_id::text
		  FROM message_attachments ma
		  JOIN messages m ON m.id = ma.message_id
		  JOIN user_files uf ON uf.id = ma.user_file_id
		 WHERE m.chat_id = $1::uuid AND uf.scope = 'chat'`, chatID)
	if err != nil {
		return nil, fmt.Errorf("ChatScopedAttachments: %w", err)
	}
	defer rows.Close()
	var out []userFileRef
	for rows.Next() {
		var r userFileRef
		if err := rows.Scan(&r.ID, &r.OwnerID); err != nil {
			return nil, fmt.Errorf("ChatScopedAttachments scan: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ChatScopedAttachments rows: %w", err)
	}
	return out, nil
}
