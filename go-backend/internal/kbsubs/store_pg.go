// Package kbsubs owns a user's subscription state for public knowledge bases
// and the catalog query that lists them. A subscription is display comfort
// only — access to a published public KB comes from rule 4 of
// kbaccess.EffectiveRole and needs no row here.
package kbsubs

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbstartpage"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// The two states a stored subscription row can carry. A user with no row at
// all is governed by the KB's auto_subscribe flag.
const (
	StateSubscribed = "subscribed"
	StateOptedOut   = "opted_out"
)

// CatalogEntry is one card in the discovery popup.
type CatalogEntry struct {
	ID          string   `json:"id"          db:"id"`
	Name        string   `json:"name"        db:"name"`
	Description *string  `json:"description" db:"description"`
	Subscribed  bool     `json:"subscribed"  db:"subscribed"`
	CategoryIDs []string `json:"categoryIds" db:"category_ids"`

	// The caller's own topic filters (migration 0086, internal/kbfilters).
	// IsFavorite is orthogonal to Subscribed above: Subscribed answers "is
	// this tile in my overview", IsFavorite "did I star it for the Favoriten
	// chip". UserCategoryIDs are the caller's private categories, unrelated
	// to the admin-curated CategoryIDs next to them.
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
}

// Store is the subscription data layer. PGStore is its only implementation.
type Store interface {
	SetState(ctx context.Context, kbID, userID, state string) error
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

// SetState upserts the caller's subscription row. Opting out is stored rather
// than deleted: the row is what overrides a KB's auto_subscribe flag for this
// user, so deleting it would let the tile reappear on the next page load.
func (s *PGStore) SetState(ctx context.Context, kbID, userID, state string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO kb_subscriptions (kb_id, user_id, state)
		VALUES ($1::uuid, $2::uuid, $3)
		ON CONFLICT (kb_id, user_id) DO UPDATE SET state = EXCLUDED.state`,
		kbID, userID, state)
	if err != nil {
		return fmt.Errorf("SetState(%s): %w", state, err)
	}
	return nil
}

// SubscribedSQL reports whether the caller ($1) sees public topic kb in their
// overview. The topic overview, the catalog and the paged chat history all
// read it, so they agree on what "subscribed" means.
//
// An explicit opt-out hides the topic for everyone, members included. The
// Favoriten star is a pure favorites toggle: it writes this row and touches
// neither membership nor chats, so it has to win over both arms below —
// otherwise a curator (or the demoted ex-owner of a freshly published topic)
// could never take their own topic out of Favoriten. They find it again in
// the catalog, which lists staged topics to their members for this reason.
//
// Members see the topic even while it is staged (not yet published): that is
// what makes staging usable for the people meant to fill and test it.
// Ordinary subscribers, explicit or automatic, need it published.
const SubscribedSQL = `(
	NOT EXISTS (SELECT 1 FROM kb_subscriptions s
	            WHERE s.kb_id = kb.id AND s.user_id = $1::uuid AND s.state = 'opted_out')
	AND (
		EXISTS (SELECT 1 FROM kb_members m WHERE m.kb_id = kb.id AND m.user_id = $1::uuid)
		OR (kb.is_published AND (
			kb.auto_subscribe OR EXISTS (
				SELECT 1 FROM kb_subscriptions s
				WHERE s.kb_id = kb.id AND s.user_id = $1::uuid AND s.state = 'subscribed'
			)
		))
	)
)`

// Catalog lists the public KBs this user may discover, annotated with whether
// they currently see each one in their overview. Filtering happens in SQL
// rather than in Go so the LIMIT applies to the filtered set.
//
// Rows are the published public KBs plus any *staged* one the caller holds a
// kb_members row on. That second arm is what makes the Favoriten star
// reversible: the star writes an opt-out (never a membership change), and
// without the arm a curator who un-favorited their own staged KB would have
// no surface left to find it on.
//
// `subscribed` mirrors ListGlobalKnowledgeBases exactly — opt-out loses to
// nothing, and absent one it is membership, an explicit subscription, or
// auto_subscribe — so the star in the catalog shows the state the overview
// actually has, and toggling it moves the KB between the two sections.
//
// The displayed description falls back to header_text: knowledge_bases.description
// has no editor in the UI, while header_text is the blurb an admin actually
// writes and the Favoriten card already renders. The search predicate spans
// all three columns for the same reason — searching a field nobody can fill
// looks like a broken search.
func (s *PGStore) Catalog(ctx context.Context, userID, query string, categoryIDs []string) ([]CatalogEntry, error) {
	const catalogLimit = 200

	sql := `
		SELECT kb.id::text, kb.name,
		       COALESCE(NULLIF(kb.description, ''), NULLIF(kb.header_text, '')) AS description,
		       ` + SubscribedSQL + ` AS subscribed,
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
		       fs.last_ingested_at
		FROM knowledge_bases kb
		-- The card's file count and „Stand": the same definitions as the KB
		-- list's kbStatsJoins (internal/kb), evaluated per returned row.
		LEFT JOIN LATERAL (
		    SELECT COUNT(*) AS file_count,
		           MAX(COALESCE(progress_updated_at, created_at))
		               FILTER (WHERE status IN ('completed','partial')) AS last_ingested_at
		    FROM files f WHERE f.kb_id = kb.id
		) fs ON true
		WHERE kb.visibility = 'public'
		  AND (kb.is_published = true OR EXISTS (
		        SELECT 1 FROM kb_members m WHERE m.kb_id = kb.id AND m.user_id = $1::uuid
		      ))
		  AND ($2 = '' OR kb.name ILIKE '%' || $2 || '%'
		       OR COALESCE(kb.description, '') ILIKE '%' || $2 || '%'
		       OR COALESCE(kb.header_text, '') ILIKE '%' || $2 || '%')
		  AND (cardinality($3::uuid[]) = 0 OR EXISTS (
		        SELECT 1 FROM kb_category_links l
		        WHERE l.kb_id = kb.id AND l.category_id = ANY($3::uuid[])
		      ))
		ORDER BY kb.name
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
