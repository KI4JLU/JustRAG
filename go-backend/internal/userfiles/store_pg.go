package userfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/libscreen"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/uploadcheck"
)

// ErrNotFound means the library file does not exist for this owner. Another
// owner's file and a malformed id are deliberately indistinguishable from a
// missing one.
var ErrNotFound = errors.New("user file not found")

// ErrInvalidName means a rename target is empty or longer than 255 bytes.
var ErrInvalidName = errors.New("invalid file name")

// DuplicateTextError carries the listed file that won an ordinary text insert.
type DuplicateTextError struct{ File *UserFile }

func (e *DuplicateTextError) Error() string { return "duplicate text content" }

const maxNameBytes = 255

// Scopes of a user_files row (migration 0090).
const (
	// ScopeLibrary is a library file: listed, usable in KBs and library chats.
	ScopeLibrary = "library"
	// ScopeChat is a chat attachment: owner-only, not listed in the library,
	// deleted with the chats that reference it.
	ScopeChat = "chat"
)

// UserFile is one library file.
type UserFile struct {
	ID          string `json:"id"`
	OwnerUserID string `json:"-"`
	Name        string `json:"name"`
	Mime        string `json:"mime"`
	Size        int64  `json:"size"`
	SHA256      string `json:"-"`
	StoragePath string `json:"-"`
	// Scope is ScopeLibrary or ScopeChat. Not serialised: the library API only
	// ever lists library files.
	Scope     string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
	// Origin is where the file came from (migration 0122): OriginUpload,
	// OriginText, OriginURL, OriginCrawl or OriginResearch. Set when the
	// row is created.
	Origin string `json:"origin"`
	// FolderID is the library folder the file sits in (migration 0116);
	// omitted at the top level.
	FolderID *string `json:"folderId,omitempty"`
	// ReplacesID is the older library file this one replaces (migration
	// 0117); omitted when it replaces none.
	ReplacesID *string `json:"replacesId,omitempty"`
	// InjectionFlag: the prompt-injection screen, run once per library file
	// (migration 0120, Atlas#246), found instruction-shaped text. Advisory
	// only. InjectionDetail is the finding ({rule, position, snippet,
	// screened_at}, untrusted document text), present only when flagged.
	InjectionFlag   bool            `json:"injectionFlag,omitempty"`
	InjectionDetail json.RawMessage `json:"injectionDetail,omitempty"`
	// InjectionScreened: a verdict of the current screen rules
	// (libscreen.RulesVersion) is stored, clean or flagged.
	InjectionScreened bool `json:"-"`
	// Tokens, Pages and Summary are recorded when the file is parsed
	// (migration 0121, Atlas#244): the cl100k estimate of its text, the page
	// count of a paginated format, a short fast-tier summary. Omitted while
	// unknown.
	Tokens  *int     `json:"tokens,omitempty"`
	Pages   *int     `json:"pages,omitempty"`
	Summary *string  `json:"summary,omitempty"`
	KBs     []KBLink `json:"kbs"` // always non-nil ([]), filled by Get/List
	// Research is the run that wrote a research report (OriginResearch,
	// migration 0133), filled by Get/List; omitted for other files.
	Research *ResearchMeta `json:"research,omitempty"`
}

// ResearchMeta is what a research report's library entry shows about the
// run that wrote it (research_runs).
type ResearchMeta struct {
	RunID     string    `json:"runId"`
	Goal      string    `json:"goal"`
	Mode      string    `json:"mode"`
	Language  string    `json:"language"`
	KBID      string    `json:"kbId,omitempty"` // the topic it ran in; omitted once that is gone
	CreatedAt time.Time `json:"createdAt"`
	URLs      []string  `json:"urls"`
}

// IsLibrary reports whether f is a library file (not a chat attachment).
func (f *UserFile) IsLibrary() bool { return f.Scope != ScopeChat }

// KBLink is one KB copy of a library file.
type KBLink struct {
	KBID   string `json:"kbId"`
	FileID string `json:"fileId"`
	Status string `json:"status"`
}

// KBUsage is one row of the usage listing (impact preview for delete dialogs).
type KBUsage struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Visibility  string `json:"visibility"`
	MemberCount int    `json:"memberCount"`
	// CitedOnly: the KB holds no copy, but answers in it cite a copy a
	// replace removed, and they open this file as that old version
	// (migration 0118). Deleting it makes them open the newer copy.
	CitedOnly bool `json:"citedOnly,omitempty"`
}

// NewUserFile is the insert payload.
type NewUserFile struct {
	SeparateCopy bool   // an explicitly independent row and blob for identical text
	ID           string // caller-generated (uuid.New) so the blob key is known before insert
	OwnerUserID  string
	Name, Mime   string
	Size         int64
	SHA256       string
	StoragePath  string
	// Scope is ScopeLibrary (the default when empty) or ScopeChat.
	Scope string
	// Origin is OriginUpload (the default when empty), OriginText, OriginURL,
	// OriginCrawl or OriginResearch. A dedup hit keeps the existing row's
	// origin, unless an upload or text hits a page the library does not list
	// (listedFileSQL), or a research report hits an upload, a text or such a
	// page.
	Origin string
}

// Origins of a library file (user_files.origin), the files.origin values of
// the imports that create one.
const (
	OriginUpload = "upload"
	OriginText   = "text"
	OriginURL    = "url"
	OriginCrawl  = "crawl"
	// OriginResearch is a web research report (migration 0133, Atlas#314).
	OriginResearch = "research"
)

// Store is the library data layer. PGStore is its only implementation.
type Store interface {
	// Insert creates a SeparateCopy independently. An ordinary text insert that
	// hits a listed file returns *DuplicateTextError. Other dedup hits return
	// the existing file with created=false, promoting hidden files when needed.
	Insert(ctx context.Context, f NewUserFile) (row *UserFile, created bool, err error)
	// Get returns the owner's file (ErrNotFound for a missing id OR another
	// owner's id), library file or chat attachment alike.
	Get(ctx context.Context, ownerID, id string) (*UserFile, error)
	// List returns the owner's library files; chat attachments are not listed.
	List(ctx context.Context, ownerID string, limit, offset int) ([]UserFile, int, error)
	Rename(ctx context.Context, ownerID, id, name string) (*UserFile, error)
	Usage(ctx context.Context, ownerID, id string) ([]KBUsage, error)
	UsedBytes(ctx context.Context, ownerID string) (int64, error)
	// ChatAttachmentBytes is the part of UsedBytes held by chat attachments,
	// which the library list does not show.
	ChatAttachmentBytes(ctx context.Context, ownerID string) (int64, error)
	// QuotaOverride returns users.file_quota_bytes (nil = not set).
	QuotaOverride(ctx context.Context, ownerID string) (*int64, error)
	// ListIDsByOwner returns every user_files id of ownerID, both scopes
	// (user-delete fan-out).
	ListIDsByOwner(ctx context.Context, ownerID string) ([]string, error)
	// Promote turns the owner's chat attachment into a library file. A no-op
	// for a library file; ErrNotFound for a missing or foreign id.
	Promote(ctx context.Context, ownerID, id string) error

	// Folders (migration 0116, folders.go).
	ListFolders(ctx context.Context, ownerID string) ([]Folder, error)
	CreateFolder(ctx context.Context, ownerID, name string, parentID *string) (*Folder, error)
	UpdateFolder(ctx context.Context, ownerID, id string, upd FolderUpdate) (*Folder, error)
	DeleteFolder(ctx context.Context, ownerID, id string) error
	MoveFiles(ctx context.Context, ownerID string, ids []string, folderID *string) (int, error)

	// Versions (migration 0117, versions.go).
	SetReplaces(ctx context.Context, ownerID, id, replacesID string) error
	VersionCandidates(ctx context.Context, ownerID, id string) ([]VersionCandidate, error)
}

// PGStore is the Postgres-backed Store.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a PGStore over the main pool.
func NewStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

var _ Store = (*PGStore)(nil)

// fileCols reads InjectionScreened as "a verdict of the current screen
// rules", so a libscreen.RulesVersion bump screens the file again.
var fileCols = `id::text, owner_user_id::text, name, mime, size, sha256::text, storage_path, scope, created_at, origin, folder_id::text, replaces_id::text,
	injection_flag, CASE WHEN injection_flag THEN injection_detail END, ` + libscreen.CurrentVerdictSQL("injection_detail") + `,
	token_count, page_count, summary`

func scanFile(row pgx.Row) (*UserFile, error) {
	var f UserFile
	if err := row.Scan(&f.ID, &f.OwnerUserID, &f.Name, &f.Mime, &f.Size, &f.SHA256, &f.StoragePath, &f.Scope, &f.CreatedAt, &f.Origin, &f.FolderID, &f.ReplacesID,
		&f.InjectionFlag, &f.InjectionDetail, &f.InjectionScreened,
		&f.Tokens, &f.Pages, &f.Summary); err != nil {
		return nil, err
	}
	f.KBs = []KBLink{}
	return &f, nil
}

// validID reports whether s parses as a uuid; malformed ids map to ErrNotFound
// instead of a SQL cast error.
func validID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}

func (s *PGStore) Insert(ctx context.Context, f NewUserFile) (*UserFile, bool, error) {
	scope := f.Scope
	if scope == "" {
		scope = ScopeLibrary
	}
	if f.Origin == "" {
		f.Origin = OriginUpload
	}
	// A second pass covers a dedup hit whose chat-scoped row the pending sweep
	// deleted between the lookup and the refresh/promotion below: the INSERT
	// then succeeds with the caller's freshly stored blob.
	for attempt := 0; ; attempt++ {
		row, created, err := s.insertOnce(ctx, f, scope)
		if errors.Is(err, errDedupRowVanished) && attempt == 0 {
			continue
		}
		if errors.Is(err, errDedupRowVanished) {
			return nil, false, ErrNotFound
		}
		return row, created, err
	}
}

// errDedupRowVanished means the existing row of a dedup hit was deleted (or
// changed scope) before Insert could refresh or promote it.
var errDedupRowVanished = errors.New("user file dedup row vanished")

func (s *PGStore) insertOnce(ctx context.Context, f NewUserFile, scope string) (*UserFile, bool, error) {
	row, err := scanFile(s.pool.QueryRow(ctx, `
		INSERT INTO user_files (id, owner_user_id, name, mime, size, sha256, storage_path, scope, origin, separate_copy_id)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, CASE WHEN $10 THEN $1::uuid END)
		ON CONFLICT ON CONSTRAINT user_files_owner_sha256_key DO NOTHING
		RETURNING `+fileCols,
		f.ID, f.OwnerUserID, f.Name, f.Mime, f.Size, f.SHA256, f.StoragePath, scope, f.Origin, f.SeparateCopy))
	if err == nil {
		return row, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	row, err = scanFile(s.pool.QueryRow(ctx,
		`SELECT `+fileCols+` FROM user_files WHERE id = (SELECT id FROM ordinary_user_file_hashes WHERE owner_user_id = $1::uuid AND sha256 = $2)`,
		f.OwnerUserID, f.SHA256))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, errDedupRowVanished
	}
	if err != nil {
		return nil, false, err
	}
	if scope == ScopeLibrary && f.Origin == OriginText {
		return s.resolveTextConflict(ctx, f.OwnerUserID, row.ID)
	}
	switch {
	case scope == ScopeLibrary && row.Scope == ScopeChat:
		// Uploading bytes to the library that the user already attached in a
		// chat makes that attachment a library file (ordinary uploads deduplicate across scopes).
		if err := s.Promote(ctx, f.OwnerUserID, row.ID); err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, false, errDedupRowVanished
			}
			return nil, false, err
		}
	case scope == ScopeChat && row.Scope == ScopeChat:
		// Attaching the same bytes again restarts the pending sweep's grace
		// (it keys on updated_at): otherwise a re-attached copy of a file
		// first attached more than OrphanGrace ago could be swept before the
		// message it is attached to is sent.
		tag, err := s.pool.Exec(ctx,
			`UPDATE user_files SET updated_at = now() WHERE id = $1::uuid AND owner_user_id = $2::uuid AND scope = 'chat'`,
			row.ID, f.OwnerUserID)
		if err != nil {
			return nil, false, fmt.Errorf("refresh chat attachment: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil, false, errDedupRowVanished
		}
	}
	if scope == ScopeLibrary && f.Origin == OriginUpload {
		// The user now keeps these bytes as a file of their own: a page the
		// list hides takes the new origin, or the upload would not show up.
		if _, err := s.pool.Exec(ctx,
			`UPDATE user_files uf SET origin = $3 WHERE uf.id = $1::uuid AND uf.owner_user_id = $2::uuid AND NOT (`+listedFileSQL+`)`,
			row.ID, f.OwnerUserID, f.Origin); err != nil {
			return nil, false, fmt.Errorf("list deduplicated page: %w", err)
		}
	}
	if scope == ScopeLibrary && f.Origin == OriginResearch && row.Origin != OriginResearch {
		// A research report whose bytes the user already holds as an upload,
		// a text or a hidden page becomes that report: otherwise the library
		// would show it without the run that wrote it (no rerun, no export).
		// A listed URL or crawl page keeps its origin, its source syncs it.
		if _, err := s.pool.Exec(ctx,
			`UPDATE user_files uf SET origin = 'research' WHERE uf.id = $1::uuid AND uf.owner_user_id = $2::uuid
			    AND (uf.origin IN ('upload', 'text') OR NOT (`+listedFileSQL+`))`,
			row.ID, f.OwnerUserID); err != nil {
			return nil, false, fmt.Errorf("mark deduplicated research report: %w", err)
		}
	}
	// The dedup hit may already be linked into KBs; report them like Get does.
	row, err = s.Get(ctx, f.OwnerUserID, row.ID)
	if errors.Is(err, ErrNotFound) {
		return nil, false, errDedupRowVanished
	}
	if err != nil {
		return nil, false, err
	}
	return row, false, nil
}

// A hidden match may become a personal file. Only the request that actually
// promotes it can link it without confirmation. A competing text insert
// sees the listed row and gets the same choice as a preflight hit.
func (s *PGStore) resolveTextConflict(ctx context.Context, ownerID, id string) (*UserFile, bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE user_files uf SET scope = 'library',
		origin = CASE WHEN `+listedFileSQL+` THEN uf.origin ELSE 'text' END
		WHERE uf.id = $1::uuid AND uf.owner_user_id = $2::uuid
		  AND (uf.scope = 'chat' OR NOT (`+listedFileSQL+`))`, id, ownerID)
	if err != nil {
		return nil, false, err
	}
	file, err := s.Get(ctx, ownerID, id)
	if errors.Is(err, ErrNotFound) {
		return nil, false, errDedupRowVanished
	}
	if err != nil {
		return nil, false, err
	}
	if tag.RowsAffected() == 0 {
		return nil, false, &DuplicateTextError{File: file}
	}
	return file, false, nil
}

func (s *PGStore) Get(ctx context.Context, ownerID, id string) (*UserFile, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	return s.fileWithKBs(ctx, s.pool.QueryRow(ctx,
		`SELECT `+fileCols+` FROM user_files WHERE id = $1::uuid AND owner_user_id = $2::uuid`, id, ownerID))
}

// GetKBCopyByHash also finds a topic copy backed by an independent library file.
func (s *PGStore) GetKBCopyByHash(ctx context.Context, kbID, ownerID, hash string) (string, error) {
	return TopicCopyByHash(ctx, s.pool, kbID, ownerID, hash)
}

// TopicCopyByHash runs on the pool during preflight and inside the topic insert transaction.
func TopicCopyByHash(ctx context.Context, q pgxutil.Querier, kbID, ownerID, hash string) (string, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT f.id::text FROM files f JOIN user_files uf ON uf.id = f.user_file_id
		WHERE f.kb_id = $1 AND uf.owner_user_id = $2 AND uf.sha256 = $3
		ORDER BY f.created_at, f.id LIMIT 1`, kbID, ownerID, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// ListedByHash returns the preferred listed match if present, else the ordinary
// listed row, else the oldest listed copy (id breaks ties), or ErrNotFound.
func (s *PGStore) ListedByHash(ctx context.Context, ownerID, hash, preferredID string) (*UserFile, error) {
	return s.fileWithKBs(ctx, s.pool.QueryRow(ctx,
		`SELECT `+fileCols+` FROM user_files uf WHERE uf.owner_user_id = $1::uuid AND uf.sha256 = $2
		AND uf.scope = 'library' AND `+listedFileSQL+`
		ORDER BY (uf.id::text = $3) DESC, (uf.separate_copy_id IS NOT NULL), uf.created_at, uf.id LIMIT 1`, ownerID, hash, preferredID))
}

func (s *PGStore) fileWithKBs(ctx context.Context, row pgx.Row) (*UserFile, error) {
	f, err := scanFile(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.fillKBs(ctx, []UserFile{*f}, func(i int, l KBLink) { f.KBs = append(f.KBs, l) }); err != nil {
		return nil, err
	}
	if err := s.fillResearch(ctx, []UserFile{*f}, func(_ int, m *ResearchMeta) { f.Research = m }); err != nil {
		return nil, err
	}
	return f, nil
}

func (s *PGStore) List(ctx context.Context, ownerID string, limit, offset int) ([]UserFile, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*)::int FROM user_files uf WHERE uf.owner_user_id = $1::uuid AND uf.scope = 'library' AND `+listedFileSQL, ownerID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+fileCols+` FROM user_files uf
		WHERE uf.owner_user_id = $1::uuid AND uf.scope = 'library' AND `+listedFileSQL+`
		ORDER BY uf.created_at DESC, uf.id LIMIT $2 OFFSET $3`, ownerID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	items := []UserFile{}
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, *f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := s.fillKBs(ctx, items, func(i int, l KBLink) { items[i].KBs = append(items[i].KBs, l) }); err != nil {
		return nil, 0, err
	}
	if err := s.fillResearch(ctx, items, func(i int, m *ResearchMeta) { items[i].Research = m }); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// fillResearch loads the runs that wrote the research reports among files
// with one query and calls set(index, meta) for each.
func (s *PGStore) fillResearch(ctx context.Context, files []UserFile, set func(i int, m *ResearchMeta)) error {
	idx := map[string]int{}
	var ids []string
	for i, f := range files {
		if f.Origin == OriginResearch {
			ids = append(ids, f.ID)
			idx[f.ID] = i
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (user_file_id) user_file_id::text, id::text, goal, mode, language,
		       COALESCE(kb_id::text, ''), created_at, source_urls
		  FROM research_runs WHERE user_file_id = ANY($1::uuid[])
		 ORDER BY user_file_id, created_at DESC`, ids)
	if err != nil {
		return fmt.Errorf("load research runs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ufID string
		var raw []byte
		m := &ResearchMeta{}
		if err := rows.Scan(&ufID, &m.RunID, &m.Goal, &m.Mode, &m.Language, &m.KBID, &m.CreatedAt, &raw); err != nil {
			return fmt.Errorf("load research runs: %w", err)
		}
		if err := json.Unmarshal(raw, &m.URLs); err != nil || m.URLs == nil {
			m.URLs = []string{}
		}
		set(idx[ufID], m)
	}
	return rows.Err()
}

// listedFileSQL keeps a library file (alias uf) in the caller's list unless
// it is a web page (origin url or crawl) that was imported into a topic and
// is in none the caller owns: such a page (imported into a public topic) is
// that topic's source, managed there. It stays reachable by id but is not
// listed. A page in no topic is listed, as a file of its own, and so is one
// the caller only shared from the library (from-library copies have
// files.origin 'upload').
const listedFileSQL = `NOT (uf.origin IN ('url', 'crawl')
	AND EXISTS (SELECT 1 FROM files f WHERE f.user_file_id = uf.id AND f.origin IN ('url', 'crawl'))
	AND NOT EXISTS (SELECT 1 FROM files f
	                  JOIN kb_members m ON m.kb_id = f.kb_id AND m.user_id = uf.owner_user_id AND m.role = 'owner'
	                 WHERE f.user_file_id = uf.id))`

// fillKBs loads the KB copies of files with one query and calls add(index, link)
// for each, in creation order.
func (s *PGStore) fillKBs(ctx context.Context, files []UserFile, add func(i int, l KBLink)) error {
	if len(files) == 0 {
		return nil
	}
	ids := make([]string, len(files))
	idx := make(map[string]int, len(files))
	for i, f := range files {
		ids[i] = f.ID
		idx[f.ID] = i
	}
	rows, err := s.pool.Query(ctx, `
		SELECT user_file_id::text, kb_id::text, id::text, status::text
		  FROM files WHERE user_file_id = ANY($1::uuid[]) ORDER BY created_at`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ufID string
		var l KBLink
		if err := rows.Scan(&ufID, &l.KBID, &l.FileID, &l.Status); err != nil {
			return err
		}
		add(idx[ufID], l)
	}
	return rows.Err()
}

func (s *PGStore) Rename(ctx context.Context, ownerID, id, name string) (*UserFile, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxNameBytes {
		return nil, ErrInvalidName
	}
	// The extension picks the parser (and the spreadsheet size gate) when the
	// file is added to a KB, so a rename must not change it and must still
	// pass the upload filename rules.
	var oldName string
	if err := s.pool.QueryRow(ctx,
		`SELECT name FROM user_files WHERE id = $1::uuid AND owner_user_id = $2::uuid`,
		id, ownerID).Scan(&oldName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !strings.EqualFold(filepath.Ext(name), filepath.Ext(oldName)) || uploadcheck.ValidateName(name) != nil {
		return nil, ErrInvalidName
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE user_files SET name = $3, updated_at = now() WHERE id = $1::uuid AND owner_user_id = $2::uuid`,
		id, ownerID, name)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.Get(ctx, ownerID, id)
}

type usageRow struct {
	ID          string `db:"id"`
	Name        string `db:"name"`
	Visibility  string `db:"visibility"`
	MemberCount int    `db:"member_count"`
	CitedOnly   bool   `db:"cited_only"`
}

func (s *PGStore) Usage(ctx context.Context, ownerID, id string) ([]KBUsage, error) {
	if _, err := s.Get(ctx, ownerID, id); err != nil {
		return nil, err
	}
	// The KBs holding a copy, then those that only cite a removed copy
	// whose old version is this file (file_replacements).
	rows, err := pgxutil.QueryRows[usageRow](ctx, s.pool, `
		SELECT kb.id::text AS id, kb.name AS name, kb.visibility::text AS visibility,
		       (SELECT COUNT(*)::int FROM kb_members m WHERE m.kb_id = kb.id) AS member_count,
		       u.cited_only
		  FROM (
		        SELECT f.kb_id, false AS cited_only FROM files f WHERE f.user_file_id = $2::uuid
		        UNION
		        SELECT r.kb_id, true FROM file_replacements r
		         WHERE r.old_user_file_id = $2::uuid
		           AND NOT EXISTS (SELECT 1 FROM files f WHERE f.user_file_id = $2::uuid AND f.kb_id = r.kb_id)
		       ) u
		  JOIN knowledge_bases kb ON kb.id = u.kb_id
		  JOIN user_files uf ON uf.id = $2::uuid AND uf.owner_user_id = $1::uuid
		 ORDER BY u.cited_only, kb.name`, ownerID, id)
	if err != nil {
		return nil, err
	}
	out := make([]KBUsage, len(rows))
	for i, r := range rows {
		out[i] = KBUsage(r)
	}
	return out, nil
}

func (s *PGStore) UsedBytes(ctx context.Context, ownerID string) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx,
		`SELECT COALESCE(SUM(size), 0)::bigint FROM user_files WHERE owner_user_id = $1::uuid`, ownerID).Scan(&n)
	return n, err
}

func (s *PGStore) ChatAttachmentBytes(ctx context.Context, ownerID string) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx,
		`SELECT COALESCE(SUM(size), 0)::bigint FROM user_files WHERE owner_user_id = $1::uuid AND scope = 'chat'`, ownerID).Scan(&n)
	return n, err
}

func (s *PGStore) QuotaOverride(ctx context.Context, ownerID string) (*int64, error) {
	var q *int64
	err := s.pool.QueryRow(ctx, `SELECT file_quota_bytes FROM users WHERE id = $1::uuid`, ownerID).Scan(&q)
	if err != nil {
		return nil, err
	}
	return q, nil
}

func (s *PGStore) ListIDsByOwner(ctx context.Context, ownerID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM user_files WHERE owner_user_id = $1::uuid ORDER BY created_at`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *PGStore) Promote(ctx context.Context, ownerID, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	// updated_at is left alone: the file's content and name did not change.
	tag, err := s.pool.Exec(ctx,
		`UPDATE user_files SET scope = 'library' WHERE id = $1::uuid AND owner_user_id = $2::uuid`, id, ownerID)
	if err != nil {
		return fmt.Errorf("promote user file: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
