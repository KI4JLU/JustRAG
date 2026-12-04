// Package libaccess decides what the agent library tools — list_library,
// read_file, search_files (agents release, Atlas#247) — may reach. It adds
// no access check of its own: a library file is its owner's alone
// (userfiles.Store.Get, owner-scoped), and a topic copy is reached through
// kbaccess.ResolvePreviewCapabilities — seeSources to list it, previewSources
// to read it. Whatever the caller may not reach is ErrNotFound, never
// "forbidden": a tool must not reveal that a file or topic exists.
package libaccess

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/userfiles"
)

// ErrNotFound: missing, or not the caller's to reach.
var ErrNotFound = errors.New("libaccess: not found")

// Caller is who runs a tool call.
type Caller struct {
	UserID  string
	SysRole string // users.role (user, admin, superadmin)
	// PreviewRole is the chat's stored preview role (chats.preview_role,
	// "" for none): a tool in a preview chat sees no more than the preview.
	PreviewRole string
}

// Need is what a tool call does with a topic copy.
type Need int

const (
	// List names the copy (list_library, search_files hits): seeSources.
	List Need = iota
	// Read returns its text (read_file): previewSources.
	Read
)

// Library resolves library files owner-scoped. *userfiles.PGStore
// implements it.
type Library interface {
	Get(ctx context.Context, ownerID, id string) (*userfiles.UserFile, error)
}

// Copies resolves a KB copy (a files row) to its KB.
type Copies interface {
	// KBOfFile returns the copy's kb_id, "" when there is no such row.
	KBOfFile(ctx context.Context, fileID string) (string, error)
}

// Resolver is the tools' one access decision.
type Resolver struct {
	lib    Library
	kbs    kbaccess.KBStore
	copies Copies
}

// New builds a Resolver over the library store, the KB access store and the
// copy lookup.
func New(lib Library, kbs kbaccess.KBStore, copies Copies) *Resolver {
	return &Resolver{lib: lib, kbs: kbs, copies: copies}
}

// LibraryFile returns the caller's own library file. Another user's file, a
// chat attachment (not a library file), a missing one and a malformed id are
// all ErrNotFound. Its topic links keep only the topics the caller may still
// list: an uploader who lost access to a topic does not learn about it here.
func (r *Resolver) LibraryFile(ctx context.Context, c Caller, id string) (*userfiles.UserFile, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return nil, ErrNotFound
	}
	uf, err := r.lib.Get(ctx, c.UserID, parsed.String())
	if errors.Is(err, userfiles.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("libaccess: library file: %w", err)
	}
	if !uf.IsLibrary() {
		return nil, ErrNotFound
	}
	visible := make([]userfiles.KBLink, 0, len(uf.KBs))
	for _, l := range uf.KBs {
		ok, err := r.allowed(ctx, c, l.KBID, List)
		if err != nil {
			return nil, err
		}
		if ok {
			visible = append(visible, l)
		}
	}
	uf.KBs = visible
	return uf, nil
}

// TopicCopy checks that the caller may use the KB copy fileID for need and
// returns its KB id. A topic the caller cannot see, or a capability the
// caller lacks there, is ErrNotFound.
func (r *Resolver) TopicCopy(ctx context.Context, c Caller, fileID string, need Need) (string, error) {
	parsed, err := uuid.Parse(fileID)
	if err != nil {
		return "", ErrNotFound
	}
	kbID, err := r.copies.KBOfFile(ctx, parsed.String())
	if err != nil {
		return "", fmt.Errorf("libaccess: copy: %w", err)
	}
	if kbID == "" {
		return "", ErrNotFound
	}
	ok, err := r.allowed(ctx, c, kbID, need)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotFound
	}
	return kbID, nil
}

// SearchableKBs keeps the KBs whose copies the caller may search (list):
// search_files searches topic copies only, never a user-level index. One
// capability check per distinct KB; a tool hands it the few topics a search
// names, not every topic of the deployment.
func (r *Resolver) SearchableKBs(ctx context.Context, c Caller, kbIDs []string) ([]string, error) {
	out := make([]string, 0, len(kbIDs))
	seen := make(map[string]bool, len(kbIDs))
	for _, raw := range kbIDs {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			continue
		}
		id := parsed.String()
		if seen[id] {
			continue
		}
		seen[id] = true
		ok, err := r.allowed(ctx, c, id, List)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, id)
		}
	}
	return out, nil
}

// allowed is the one decision: kbaccess's capabilities for the caller on
// kbID (preview-lowered), seeSources for List, previewSources for Read.
func (r *Resolver) allowed(ctx context.Context, c Caller, kbID string, need Need) (bool, error) {
	caps, err := kbaccess.ResolvePreviewCapabilities(ctx, r.kbs, kbID, c.UserID, c.SysRole, c.PreviewRole)
	if err != nil {
		return false, fmt.Errorf("libaccess: capabilities: %w", err)
	}
	if need == Read {
		return caps.PreviewSources, nil
	}
	return caps.SeeSources, nil
}

// PGCopies is the Postgres-backed Copies.
type PGCopies struct{ pool *pgxpool.Pool }

// NewPGCopies wraps pool.
func NewPGCopies(pool *pgxpool.Pool) *PGCopies { return &PGCopies{pool: pool} }

// KBOfFile implements Copies.
func (p *PGCopies) KBOfFile(ctx context.Context, fileID string) (string, error) {
	var kbID string
	err := p.pool.QueryRow(ctx, `SELECT kb_id::text FROM files WHERE id = $1::uuid`, fileID).Scan(&kbID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("kb of file: %w", err)
	}
	return kbID, nil
}
