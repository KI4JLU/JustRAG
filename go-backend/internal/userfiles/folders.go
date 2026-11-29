package userfiles

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/pgxutil"
)

// ErrFolderNotFound means the folder does not exist for this owner (another
// owner's folder and a malformed id included).
var ErrFolderNotFound = errors.New("library folder not found")

// ErrFolderNameTaken means the target level already has a folder of that
// name (case-insensitively).
var ErrFolderNameTaken = errors.New("library folder name taken")

// ErrFolderCycle means a move would put a folder into itself or below itself.
var ErrFolderCycle = errors.New("library folder cycle")

// maxFolderNameRunes bounds a folder name (the column is varchar(255)).
const maxFolderNameRunes = 255

// MaxMoveFiles bounds one POST /api/library/files/move.
const MaxMoveFiles = 500

// Folder is one folder of a user's library (migration 0109).
type Folder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ParentID  *string   `json:"parentId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// FolderUpdate is a PATCH: a nil field is left as it is. MoveParent with a
// nil Parent moves the folder to the top level.
type FolderUpdate struct {
	Name       *string
	MoveParent bool
	Parent     *string
}

// cleanFolderName trims name and checks it: 1..255 runes, one line.
func cleanFolderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxFolderNameRunes || strings.ContainsAny(name, "\r\n") {
		return "", ErrInvalidName
	}
	return name, nil
}

const folderCols = `id::text, name, parent_id::text, created_at`

func scanFolder(row pgx.Row) (*Folder, error) {
	var f Folder
	if err := row.Scan(&f.ID, &f.Name, &f.ParentID, &f.CreatedAt); err != nil {
		return nil, err
	}
	return &f, nil
}

func (s *PGStore) ListFolders(ctx context.Context, ownerID string) ([]Folder, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+folderCols+` FROM user_file_folders
		WHERE owner_user_id = $1::uuid ORDER BY lower(name), id`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("ListFolders: %w", err)
	}
	defer rows.Close()
	out := []Folder{}
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, fmt.Errorf("ListFolders scan: %w", err)
		}
		out = append(out, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ListFolders rows: %w", err)
	}
	return out, nil
}

// ownedFolder reports whether id is a folder of ownerID, in q's view.
func ownedFolder(ctx context.Context, q pgxutil.Querier, ownerID, id string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_file_folders WHERE id = $1::uuid AND owner_user_id = $2::uuid)`,
		id, ownerID).Scan(&ok)
	return ok, err
}

func (s *PGStore) CreateFolder(ctx context.Context, ownerID, name string, parentID *string) (*Folder, error) {
	name, err := cleanFolderName(name)
	if err != nil {
		return nil, err
	}
	if parentID != nil && !validID(*parentID) {
		return nil, ErrFolderNotFound
	}
	// The parent check is in the INSERT itself, so a parent deleted meanwhile
	// inserts nothing.
	f, err := scanFolder(s.pool.QueryRow(ctx, `
		INSERT INTO user_file_folders (owner_user_id, parent_id, name)
		SELECT $1::uuid, $2::uuid, $3
		 WHERE $2::uuid IS NULL
		    OR EXISTS (SELECT 1 FROM user_file_folders WHERE id = $2::uuid AND owner_user_id = $1::uuid)
		RETURNING `+folderCols, ownerID, parentID, name))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, ErrFolderNotFound
	case pgxutil.IsUniqueViolation(err):
		return nil, ErrFolderNameTaken
	case err != nil:
		return nil, fmt.Errorf("CreateFolder: %w", err)
	}
	return f, nil
}

func (s *PGStore) UpdateFolder(ctx context.Context, ownerID, id string, upd FolderUpdate) (*Folder, error) {
	if !validID(id) {
		return nil, ErrFolderNotFound
	}
	var name *string
	if upd.Name != nil {
		n, err := cleanFolderName(*upd.Name)
		if err != nil {
			return nil, err
		}
		name = &n
	}
	if upd.MoveParent && upd.Parent != nil && !validID(*upd.Parent) {
		return nil, ErrFolderNotFound
	}
	var out *Folder
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The owner's folders are locked for the move check, so two moves
		// cannot each pass it and close a cycle together.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM user_file_folders WHERE owner_user_id = $1::uuid FOR UPDATE`, ownerID); err != nil {
			return fmt.Errorf("lock folders: %w", err)
		}
		if ok, err := ownedFolder(ctx, tx, ownerID, id); err != nil {
			return fmt.Errorf("check folder: %w", err)
		} else if !ok {
			return ErrFolderNotFound
		}
		if upd.MoveParent && upd.Parent != nil {
			ok, err := ownedFolder(ctx, tx, ownerID, *upd.Parent)
			if err != nil {
				return fmt.Errorf("check parent: %w", err)
			}
			if !ok {
				return ErrFolderNotFound
			}
			// The new parent must not be the folder or one of its descendants.
			var cycle bool
			if err := tx.QueryRow(ctx, `
				WITH RECURSIVE sub AS (
				    SELECT id FROM user_file_folders WHERE id = $1::uuid
				    UNION
				    SELECT c.id FROM user_file_folders c JOIN sub ON c.parent_id = sub.id
				)
				SELECT EXISTS (SELECT 1 FROM sub WHERE id = $2::uuid)`, id, *upd.Parent).Scan(&cycle); err != nil {
				return fmt.Errorf("cycle check: %w", err)
			}
			if cycle {
				return ErrFolderCycle
			}
		}
		f, err := scanFolder(tx.QueryRow(ctx, `
			UPDATE user_file_folders
			   SET name = COALESCE($3, name),
			       parent_id = CASE WHEN $4 THEN $5::uuid ELSE parent_id END
			 WHERE id = $1::uuid AND owner_user_id = $2::uuid
			RETURNING `+folderCols, id, ownerID, name, upd.MoveParent, upd.Parent))
		if err != nil {
			return err
		}
		out = f
		return nil
	})
	switch {
	case errors.Is(err, ErrFolderNotFound), errors.Is(err, ErrFolderCycle):
		return nil, err
	case pgxutil.IsUniqueViolation(err):
		return nil, ErrFolderNameTaken
	case err != nil:
		return nil, fmt.Errorf("UpdateFolder: %w", err)
	}
	return out, nil
}

// DeleteFolder removes a folder; its files and subfolders move up to its
// parent (the top level for a top-level folder). Nothing in it is deleted.
func (s *PGStore) DeleteFolder(ctx context.Context, ownerID, id string) error {
	if !validID(id) {
		return ErrFolderNotFound
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var parent *string
		err := tx.QueryRow(ctx, `SELECT parent_id::text FROM user_file_folders
			WHERE id = $1::uuid AND owner_user_id = $2::uuid FOR UPDATE`, id, ownerID).Scan(&parent)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrFolderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock folder: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE user_files SET folder_id = $2::uuid
			WHERE folder_id = $1::uuid AND owner_user_id = $3::uuid`, id, parent, ownerID); err != nil {
			return fmt.Errorf("move files up: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE user_file_folders SET parent_id = $2::uuid
			WHERE parent_id = $1::uuid AND owner_user_id = $3::uuid`, id, parent, ownerID); err != nil {
			return fmt.Errorf("move folders up: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_file_folders WHERE id = $1::uuid`, id); err != nil {
			return fmt.Errorf("delete folder: %w", err)
		}
		return nil
	})
	switch {
	case errors.Is(err, ErrFolderNotFound):
		return err
	case pgxutil.IsUniqueViolation(err):
		return ErrFolderNameTaken
	case err != nil:
		return fmt.Errorf("DeleteFolder: %w", err)
	}
	return nil
}

// MoveFiles puts the owner's library files ids into folderID (nil = the top
// level) and returns how many moved. Ids that are not the owner's library
// files are skipped; a folder that is not the owner's is ErrFolderNotFound.
func (s *PGStore) MoveFiles(ctx context.Context, ownerID string, ids []string, folderID *string) (int, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if validID(id) {
			valid = append(valid, id)
		}
	}
	if folderID != nil && !validID(*folderID) {
		return 0, ErrFolderNotFound
	}
	// The folder check is in the UPDATE, so a folder deleted meanwhile moves nothing.
	tag, err := s.pool.Exec(ctx, `
		UPDATE user_files SET folder_id = $3::uuid
		 WHERE owner_user_id = $1::uuid AND id = ANY($2::uuid[]) AND scope = 'library'
		   AND ($3::uuid IS NULL
		        OR EXISTS (SELECT 1 FROM user_file_folders WHERE id = $3::uuid AND owner_user_id = $1::uuid))`,
		ownerID, valid, folderID)
	if err != nil {
		return 0, fmt.Errorf("MoveFiles: %w", err)
	}
	if tag.RowsAffected() == 0 && folderID != nil {
		ok, err := ownedFolder(ctx, s.pool, ownerID, *folderID)
		if err != nil {
			return 0, fmt.Errorf("MoveFiles check folder: %w", err)
		}
		if !ok {
			return 0, ErrFolderNotFound
		}
	}
	return int(tag.RowsAffected()), nil
}
