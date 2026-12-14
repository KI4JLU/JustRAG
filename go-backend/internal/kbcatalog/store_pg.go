// Package kbcatalog serves public topic discovery.
package kbcatalog

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbaccess"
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
	// CanOpen: the topic opens without joining first — the caller is a
	// member (the catalog lists a staged topic only to its members, so a
	// system admin's rung alone never shows one here). A published topic
	// takes a membership from system admins too (kbaccess.RequiresJoin).
	// False means the topic opens through joining. A self-joined reader of
	// a staged topic opens it as well, read-only: the KB payload's
	// chatReadOnly (kbaccess.StagedReadOnly) says so, not this flag.
	CanOpen     bool `json:"canOpen"   db:"-"`
	IsPublished bool `json:"-"         db:"is_published"`
	// Total is the number of entries the filters match before LIMIT/OFFSET.
	Total int `json:"-" db:"total"`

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
	// Every active kb_members row: the people who joined plus those who run
	// it.
	MemberCount int `json:"memberCount" db:"member_count"`
}

// displayName is a user's name as the catalog shows it (alias u).
const displayName = `COALESCE(NULLIF(btrim(concat_ws(' ', u.first_name, u.last_name)), ''), u.username)`

// MaxLimit caps one catalog page; it is also the page size when the request
// names none.
const MaxLimit = 200

// Params selects one page of the catalog for a caller.
type Params struct {
	UserID, SysRole string
	Query           string
	CategoryIDs     []string
	// JoinedOnly keeps the topics the caller is a member of.
	JoinedOnly    bool
	Limit, Offset int
}

// Store supplies the catalog rows.
type Store interface {
	// Catalog returns one page and the number of entries matching the
	// filters in all pages.
	Catalog(ctx context.Context, p Params) ([]CatalogEntry, int, error)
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
//
// Filters (search, category, joined) apply before LIMIT/OFFSET, so a page is
// a page of the filtered list; total counts the whole filtered list.
//
// Plan shape: the page CTE filters, counts (the window runs before LIMIT)
// and pages the topics on knowledge_bases and the caller's membership only;
// it is MATERIALIZED, so the card metadata — file stats, admins, member
// count, filters — is computed for the page's rows alone, not for every
// topic the filters match.
func (s *PGStore) Catalog(ctx context.Context, p Params) ([]CatalogEntry, int, error) {
	sql := `
		WITH page AS MATERIALIZED (
		    SELECT kb.id, kb.name, kb.description, kb.is_published, kb.created_by, kb.start_page,
		           m.user_id IS NOT NULL AS joined, m.role AS my_role,
		           count(*) OVER () AS total
		    FROM knowledge_bases kb
		    -- An expert review's access that has expired is no membership.
		    LEFT JOIN kb_members m ON m.kb_id = kb.id AND m.user_id = $1::uuid AND ` + kbaccess.ActiveMemberSQL("m") + `
		    WHERE kb.visibility = 'public'
		      AND (kb.is_published OR m.user_id IS NOT NULL)
		      -- $2 is escaped (pgxutil.EscapeLike): % and _ match themselves.
		      AND ($2 = '' OR kb.name ILIKE '%' || $2 || '%' ESCAPE '\'
		           OR COALESCE(kb.description, '') ILIKE '%' || $2 || '%' ESCAPE '\'
		           OR COALESCE(kb.header_text, '') ILIKE '%' || $2 || '%' ESCAPE '\')
		      AND (cardinality($3::uuid[]) = 0 OR EXISTS (
		            SELECT 1 FROM kb_category_links l
		            WHERE l.kb_id = kb.id AND l.category_id = ANY($3::uuid[])
		          ))
		      AND (NOT $4 OR m.user_id IS NOT NULL)
		    ORDER BY kb.name, kb.id
		    LIMIT $5 OFFSET $6
		)
		SELECT kb.id::text, kb.name,
		       NULLIF(btrim(kb.description), '') AS description,
		       kb.joined, kb.my_role,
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
		       (SELECT count(*)::int FROM kb_members cm
		         WHERE cm.kb_id = kb.id AND ` + kbaccess.ActiveMemberSQL("cm") + `) AS member_count,
		       kb.is_published,
		       kb.total::int AS total
		FROM page kb
		-- The card's file count and „Stand": the same definitions as the KB
		-- list's kbStatsJoins (internal/kb), evaluated per page row.
		LEFT JOIN LATERAL (
		    SELECT COUNT(*) AS file_count,
		           MAX(COALESCE(progress_updated_at, created_at))
		               FILTER (WHERE status IN ('completed','partial')) AS last_ingested_at
		    FROM files f WHERE f.kb_id = kb.id
		) fs ON true
		ORDER BY kb.name, kb.id`

	categoryIDs := p.CategoryIDs
	if categoryIDs == nil {
		categoryIDs = []string{}
	}
	limit := p.Limit
	if limit <= 0 || limit > MaxLimit {
		limit = MaxLimit
	}
	offset := max(p.Offset, 0)
	rows, err := pgxutil.QueryRows[CatalogEntry](ctx, s.pool, sql, p.UserID, pgxutil.EscapeLike(p.Query), categoryIDs, p.JoinedOnly, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("Catalog: %w", err)
	}
	total := 0
	for i := range rows {
		total = rows[i].Total
		if !rows[i].Configured {
			rows[i].Colors = kbstartpage.DefaultColors()
		}
		rows[i].CanOpen = canOpen(rows[i], p.SysRole)
	}
	return rows, total, nil
}

// canOpen is the join half of kbaccess.RequireKBUse for a catalog row: some
// role on the ladder, and a membership when the topic is published. The
// staged read-only rule (kbaccess.StagedReadOnly) is left out on purpose:
// such a reader opens the topic and reads it (see CatalogEntry.CanOpen).
func canOpen(e CatalogEntry, sysRole string) bool {
	// Every catalog entry is public: Shared adds no rung there (IsGlobal's).
	kb := &kbaccess.KnowledgeBase{ID: e.ID, IsGlobal: true, IsPublished: e.IsPublished}
	member := ""
	if e.MyRole != nil {
		member = *e.MyRole
	}
	return kbaccess.EffectiveRole(kb, sysRole, member) != "" && !kbaccess.RequiresJoin(kb, member)
}
