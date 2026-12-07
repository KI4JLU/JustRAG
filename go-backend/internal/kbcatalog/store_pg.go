// Package kbcatalog serves public topic discovery.
package kbcatalog

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbstartpage"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// CatalogEntry is one card in the discovery popup.
type CatalogEntry struct {
	ID          string   `json:"id"          db:"id"`
	Name        string   `json:"name"        db:"name"`
	Description *string  `json:"description" db:"description"`
	Joined      bool     `json:"joined"       db:"joined"`
	MyRole      *string  `json:"myRole"       db:"my_role"`
	CategoryIDs []string `json:"categoryIds" db:"category_ids"`

	// Personal filters and the platform category serve different chip rows.
	IsFavorite      bool     `json:"isFavorite"      db:"is_favorite"`
	UserCategoryIDs []string `json:"userCategoryIds" db:"user_category_ids"`

	// What the card shows: the start page's colours (the default ones while
	// the KB has no start page, null when it chose none), the number of
	// files and when content was last ingested (nil before the first
	// successful ingest).
	Colors         *kbstartpage.Colors `json:"colors"                   db:"colors"`
	Configured     bool                `json:"-"                        db:"configured"`
	FileCount      int                 `json:"fileCount"                db:"file_count"`
	LastIngestedAt *time.Time          `json:"lastIngestedAt,omitempty" db:"last_ingested_at"`

	// Who is behind the topic, by display name (first and last name, else
	// the username): the creator (nil when unknown or deleted) and the
	// members with role admin or owner, in the order they got it.
	CreatedBy *string  `json:"createdBy" db:"created_by"`
	Admins    []string `json:"admins"    db:"admins"`
	// Every kb_members row: the people who joined plus those who run it.
	MemberCount int `json:"memberCount" db:"member_count"`
}

// displayName is a user's name as the catalog shows it (alias u).
const displayName = `COALESCE(NULLIF(btrim(concat_ws(' ', u.first_name, u.last_name)), ''), u.username)`

// Store supplies the catalog rows.
type Store interface {
	Catalog(ctx context.Context, userID, query string, categoryIDs []string) ([]CatalogEntry, error)
}

// PGStore is the Postgres-backed Store.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a PGStore over the main pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertion.
var _ Store = (*PGStore)(nil)

// Catalog includes staged topics for members who are filling or reviewing
// them. The description is the start page's own (knowledge_bases.description);
// the legacy header_text is matched by the search but never shown.
func (s *PGStore) Catalog(ctx context.Context, userID, query string, categoryIDs []string) ([]CatalogEntry, error) {
	const catalogLimit = 200

	sql := `
		SELECT kb.id::text, kb.name,
		       NULLIF(btrim(kb.description), '') AS description,
		       m.user_id IS NOT NULL AS joined, m.role AS my_role,
		       COALESCE(
		         (SELECT array_agg(l.category_id::text) FROM kb_category_links l WHERE l.kb_id = kb.id),
		         ARRAY[]::text[]
		       ) AS category_ids,
		       -- Per-user topic filters, joined here for the same reason the
		       -- KB list queries join them: the chip row filters one payload
		       -- client-side, so a follow-up request per card would be an N+1.
		       EXISTS (SELECT 1 FROM kb_favorites fav
		               WHERE fav.kb_id = kb.id AND fav.user_id = $1::uuid) AS is_favorite,
		       COALESCE(
		         (SELECT array_agg(ucl.category_id::text) FROM kb_user_category_links ucl
		          WHERE ucl.kb_id = kb.id AND ucl.user_id = $1::uuid),
		         ARRAY[]::text[]
		       ) AS user_category_ids,
		       kb.start_page->'colors' AS colors,
		       kb.start_page IS NOT NULL AS configured,
		       COALESCE(fs.file_count, 0)::int AS file_count,
		       fs.last_ingested_at,
		       (SELECT ` + displayName + ` FROM users u WHERE u.id = kb.created_by) AS created_by,
		       COALESCE(
		         (SELECT array_agg(` + displayName + ` ORDER BY am.created_at, am.user_id)
		          FROM kb_members am JOIN users u ON u.id = am.user_id
		          WHERE am.kb_id = kb.id AND am.role IN ('admin', 'owner')),
		         ARRAY[]::text[]
		       ) AS admins,
		       (SELECT count(*)::int FROM kb_members cm WHERE cm.kb_id = kb.id) AS member_count
		FROM knowledge_bases kb
		LEFT JOIN kb_members m ON m.kb_id = kb.id AND m.user_id = $1::uuid
		-- The card's file count and „Stand": the same definitions as the KB
		-- list's kbStatsJoins (internal/kb), evaluated per returned row.
		LEFT JOIN LATERAL (
		    SELECT COUNT(*) AS file_count,
		           MAX(COALESCE(progress_updated_at, created_at))
		               FILTER (WHERE status IN ('completed','partial')) AS last_ingested_at
		    FROM files f WHERE f.kb_id = kb.id
		) fs ON true
		WHERE kb.visibility = 'public'
		  AND (kb.is_published OR m.user_id IS NOT NULL)
		  AND ($2 = '' OR kb.name ILIKE '%' || $2 || '%'
		       OR COALESCE(kb.description, '') ILIKE '%' || $2 || '%'
		       OR COALESCE(kb.header_text, '') ILIKE '%' || $2 || '%')
		  AND (cardinality($3::uuid[]) = 0 OR EXISTS (
		        SELECT 1 FROM kb_category_links l
		        WHERE l.kb_id = kb.id AND l.category_id = ANY($3::uuid[])
		      ))
		ORDER BY kb.name, kb.id
		LIMIT $4`

	if categoryIDs == nil {
		categoryIDs = []string{}
	}
	rows, err := pgxutil.QueryRows[CatalogEntry](ctx, s.pool, sql, userID, query, categoryIDs, catalogLimit)
	if err != nil {
		return nil, fmt.Errorf("Catalog: %w", err)
	}
	for i := range rows {
		if !rows[i].Configured {
			rows[i].Colors = kbstartpage.DefaultColors()
		}
	}
	return rows, nil
}
