package kbaccess

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/pgxutil"
)

// PGStore is a PostgreSQL-backed implementation of the kbaccess KBStore interface.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a new PGStore backed by pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertion.
var _ KBStore = (*PGStore)(nil)

// kbRow is an internal struct with db tags for scanning knowledge_bases.
type kbRow struct {
	ID                    string  `db:"id"`
	UserID                *string `db:"user_id"`
	IsGlobal              bool    `db:"is_global"`
	IsPublished           bool    `db:"is_published"`
	Shared                bool    `db:"shared"`
	ViewerSeeSources      bool    `db:"viewer_see_sources"`
	ViewerPreviewSources  bool    `db:"viewer_preview_sources"`
	ViewerDownloadSources bool    `db:"viewer_download_sources"`
	ViewerSeeCitations    bool    `db:"viewer_see_citations"`
	EditorSeeSources      bool    `db:"editor_see_sources"`
	EditorAddSources      bool    `db:"editor_add_sources"`
	EditorPreviewSources  bool    `db:"editor_preview_sources"`
	EditorDownloadSources bool    `db:"editor_download_sources"`
	EditorSeeCitations    bool    `db:"editor_see_citations"`
}

// GetKBByID returns the knowledge base with the given ID, or nil if not found.
func (s *PGStore) GetKBByID(ctx context.Context, id string) (*KnowledgeBase, error) {
	// visibility ist seit Migration 0065 die Schreibwahrheit; is_global ist nur
	// noch eine generierte Spiegelspalte und faellt im Cleanup-Release. Der
	// Alias haelt kbRow.IsGlobal und damit EffectiveRole unveraendert.
	// The source-permission flags (migration 0089) ride along, so every
	// consumer of this lookup — RequireKBRole and the handler-internal checks
	// that share it — sees the same flags CapabilitiesFor resolves.
	const sql = `SELECT kb.id, kb.user_id, (kb.visibility = 'public') AS is_global, kb.is_published,
	                    ` + SharedSQL + ` AS shared,
	                    kb.viewer_see_sources, kb.viewer_preview_sources, kb.viewer_download_sources,
	                    kb.viewer_see_citations, kb.editor_see_sources, kb.editor_add_sources,
	                    kb.editor_preview_sources, kb.editor_download_sources, kb.editor_see_citations
	             FROM knowledge_bases kb WHERE kb.id = $1`

	rows, err := pgxutil.QueryRows[kbRow](ctx, s.pool, sql, id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}

	r := rows[0]
	return &KnowledgeBase{
		ID:          r.ID,
		UserID:      r.UserID,
		IsGlobal:    r.IsGlobal,
		IsPublished: r.IsPublished,
		Shared:      r.Shared,
		Sources: SourcePermissions{
			ViewerSeeSources:      r.ViewerSeeSources,
			ViewerPreviewSources:  r.ViewerPreviewSources,
			ViewerDownloadSources: r.ViewerDownloadSources,
			ViewerSeeCitations:    r.ViewerSeeCitations,
			EditorSeeSources:      r.EditorSeeSources,
			EditorAddSources:      r.EditorAddSources,
			EditorPreviewSources:  r.EditorPreviewSources,
			EditorDownloadSources: r.EditorDownloadSources,
			EditorSeeCitations:    r.EditorSeeCitations,
		},
	}, nil
}

// kbRoleRow is an internal struct with db tags for scanning kb_members.
type kbRoleRow struct {
	Role string `db:"role"`
}

// GetKBRole returns the explicit kb_members role for (kbID, userID), or "" when
// the user has no row or only an expired one (ActiveMemberSQL). Implicit roles
// (superadmin, systemadmin on a public KB, any user on a published public KB)
// are resolved in the middleware, not here — the store answers only what is
// stored.
func (s *PGStore) GetKBRole(ctx context.Context, kbID, userID string) (string, error) {
	const sql = `SELECT m.role FROM kb_members m WHERE m.kb_id = $1 AND m.user_id = $2 AND ` + activeMember + ` LIMIT 1`

	rows, err := pgxutil.QueryRows[kbRoleRow](ctx, s.pool, sql, kbID, userID)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	return rows[0].Role, nil
}

// IsSelfJoined reports whether the caller's kb_members row is a self-join of
// a public KB (joined_public, migration 0130). False without a row or with
// an expired one.
func (s *PGStore) IsSelfJoined(ctx context.Context, kbID, userID string) (bool, error) {
	var joined bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM kb_members m
		               WHERE m.kb_id = $1 AND m.user_id = $2 AND m.joined_public AND `+activeMember+`)`,
		kbID, userID).Scan(&joined)
	if err != nil {
		return false, fmt.Errorf("IsSelfJoined: %w", err)
	}
	return joined, nil
}
