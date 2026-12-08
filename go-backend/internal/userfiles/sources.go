package userfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/httputil"
)

// Kinds of synced sources the library lists (user_source_folders.kind).
const (
	SourceRSS        = "rss"
	SourceConfluence = "confluence"
	SourceGit        = "git"
	SourceCrawl      = "crawl"
)

const (
	// maxSourceMoves caps POST /api/library/sources/move.
	maxSourceMoves = 500
	// maxSourceKeyBytes caps a source key (an RSS or repository URL): the
	// key is in user_source_folders' primary key, and a B-tree entry holds at
	// most about 2.7 kB.
	maxSourceKeyBytes = 2048
	// crawlTopicKeyPrefix keys the pages a topic crawled before crawls were
	// recorded (migration 0123): one entry per topic.
	crawlTopicKeyPrefix = "topic:"
)

// Source is a synced source in the caller's library: an RSS feed, a
// Confluence space, a git repository or a crawl. It is one entry, as the
// sources list shows it; its items are not listed. RSS feeds, spaces and
// repositories live in their topics (rss_feeds, confluence_sources,
// git_repo_sources and their files), so the library keeps only the folder
// a user put one in. A crawl's pages are the caller's library files
// (FileIDs); the library shows them only through their crawl.
//
// Topics that subscribe to the same feed, space or repository share one
// entry (Key).
type Source struct {
	Kind string `json:"kind"`
	// Key names the source for its kind: the feed URL, "<connection>/<space>/<root page>",
	// "<repository URL>@<branch>", the crawl's id, or "topic:<kbId>" for the
	// pages a topic crawled before crawls were recorded.
	Key   string `json:"key"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
	// CreatedAt is the earliest subscription (crawl, page); UpdatedAt the
	// newest item (CreatedAt when there is none).
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// EntryCount and Size are the largest subscription's (topics that follow
	// the same feed hold the same items).
	EntryCount int        `json:"entryCount"`
	Size       int64      `json:"size"`
	FolderID   *string    `json:"folderId,omitempty"`
	KBs        []SourceKB `json:"kbs"`
	// FileIDs are a crawl's pages: library files of the caller.
	FileIDs []string `json:"fileIds,omitempty"`
}

// SourceKB is one topic's subscription (feed, space, repository or crawl).
type SourceKB struct {
	KBID     string `json:"kbId"`
	SourceID string `json:"sourceId,omitempty"`
	Status   string `json:"status,omitempty"`
}

// SourceRef names a source for a move.
type SourceRef struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
}

// SourceStore reads the caller's synced sources and keeps their folders.
type SourceStore interface {
	ListSources(ctx context.Context, ownerID string) ([]Source, error)
	MoveSources(ctx context.Context, ownerID string, refs []SourceRef, folderID *string) (int, error)
}

// PGSourceStore is the Postgres SourceStore.
type PGSourceStore struct{ pool *pgxpool.Pool }

func NewSourceStore(pool *pgxpool.Pool) *PGSourceStore { return &PGSourceStore{pool: pool} }

// subRow is one subscription with its items' totals; groupSources folds the
// rows into Sources.
type subRow struct {
	Kind, Key, Title, URL, KBID, SourceID, Status string
	CreatedAt                                     time.Time
	Count                                         int
	Size                                          int64
	Newest                                        *time.Time
	FileID                                        string // crawl: one page per row
}

// syncedSubsSQL lists the subscriptions of one kind in the topics the owner
// owns (the rule a fetched web page's library file follows), with their
// files' count, size and newest time. Oldest first: groupSources takes the
// title of the first row, and a Confluence source can have another name in
// each topic. %[1]s is the source table, %[2]s the
// files column that points at it, %[3]s the key, %[4]s the title and %[5]s
// the URL expressions over s.
const syncedSubsSQL = `
	SELECT %[3]s, %[4]s, %[5]s, s.kb_id::text, s.id::text, s.status, s.created_at,
	       COALESCE(f.n, 0), COALESCE(f.bytes, 0), f.newest
	  FROM %[1]s s
	  JOIN kb_members m ON m.kb_id = s.kb_id AND m.user_id = $1::uuid AND m.role = 'owner'
	  LEFT JOIN LATERAL (
	        SELECT count(*)::int AS n, COALESCE(sum(size), 0)::bigint AS bytes, max(created_at) AS newest
	          FROM files WHERE %[2]s = s.id) f ON true
	 ORDER BY s.created_at, s.id`

// ListSources returns the caller's synced sources, newest first.
func (s *PGSourceStore) ListSources(ctx context.Context, ownerID string) ([]Source, error) {
	var subs []subRow
	kinds := []struct{ kind, table, col, key, title, url string }{
		{SourceRSS, "rss_feeds", "rss_feed_id", "s.url", "COALESCE(s.title, '')", "s.url"},
		{SourceConfluence, "confluence_sources", "confluence_source_id",
			// Keyed by the owner, not the connection: the connection goes away and
			// comes back (Atlas#289) and the source must keep its folder.
			"COALESCE(s.owner_user_id, s.kb_id)::text || '/' || s.space_key || '/' || COALESCE(s.root_page_id, '')",
			// The title the topic shows (confluence.confluenceSourceTitleSQL).
			"COALESCE(NULLIF(s.display_name, ''), NULLIF(s.root_page_title, ''), NULLIF(s.space_name, ''), s.space_key)", "''"},
		{SourceGit, "git_repo_sources", "git_repo_source_id",
			"s.repo_url || '@' || COALESCE(s.branch, '')", "''", "s.repo_url"},
	}
	for _, k := range kinds {
		rows, err := s.pool.Query(ctx, fmt.Sprintf(syncedSubsSQL, k.table, k.col, k.key, k.title, k.url), ownerID)
		if err != nil {
			return nil, fmt.Errorf("list %s sources: %w", k.kind, err)
		}
		got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (subRow, error) {
			r := subRow{Kind: k.kind}
			var created time.Time
			err := row.Scan(&r.Key, &r.Title, &r.URL, &r.KBID, &r.SourceID, &r.Status, &created, &r.Count, &r.Size, &r.Newest)
			r.CreatedAt = created
			return r, err
		})
		if err != nil {
			return nil, fmt.Errorf("list %s sources: %w", k.kind, err)
		}
		subs = append(subs, got...)
	}
	// Crawled pages: the caller's library files under every recorded crawl
	// a topic copy of them came from (once per crawl), whatever the file's
	// first origin. A crawled file with no recorded copy goes under the topic
	// of its first crawled copy. Like every synced source, both count only
	// topics the caller owns: there the caller may remove them. A page with
	// neither (its crawled copies are gone) is no crawl's: the library lists
	// it as a file. A page only crawled elsewhere (a public topic it was
	// imported into) is not listed at all (listedFileSQL).
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (f.web_crawl_id, uf.id)
		       f.web_crawl_id::text, wc.start_url, wc.kb_id::text, wc.created_at, uf.size, uf.created_at, uf.id::text
		  FROM user_files uf
		  JOIN files f ON f.user_file_id = uf.id AND f.web_crawl_id IS NOT NULL
		  JOIN web_crawls wc ON wc.id = f.web_crawl_id
		  JOIN kb_members m ON m.kb_id = wc.kb_id AND m.user_id = $1::uuid AND m.role = 'owner'
		 WHERE uf.owner_user_id = $1::uuid AND uf.scope = 'library'
		UNION ALL
		SELECT '', '', c.kb_id::text, uf.created_at, uf.size, uf.created_at, uf.id::text
		  FROM user_files uf
		  JOIN LATERAL (
		        SELECT f.kb_id FROM files f
		          JOIN kb_members m ON m.kb_id = f.kb_id AND m.user_id = $1::uuid AND m.role = 'owner'
		         WHERE f.user_file_id = uf.id AND f.origin = 'crawl'
		         ORDER BY f.created_at, f.id LIMIT 1) c ON true
		 WHERE uf.owner_user_id = $1::uuid AND uf.scope = 'library' AND uf.origin = 'crawl'
		   AND NOT EXISTS (SELECT 1 FROM files f
		                     JOIN web_crawls wc ON wc.id = f.web_crawl_id
		                     JOIN kb_members m ON m.kb_id = wc.kb_id AND m.user_id = $1::uuid AND m.role = 'owner'
		                    WHERE f.user_file_id = uf.id)
		 ORDER BY 6, 7`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list crawls: %w", err)
	}
	pages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (subRow, error) {
		r := subRow{Kind: SourceCrawl, Count: 1}
		var crawlID string
		var newest time.Time
		err := row.Scan(&crawlID, &r.URL, &r.KBID, &r.CreatedAt, &r.Size, &newest, &r.FileID)
		r.Newest = &newest
		r.SourceID = crawlID
		r.Key = crawlID
		if crawlID == "" {
			r.Key = crawlTopicKeyPrefix + r.KBID
		}
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("list crawls: %w", err)
	}
	subs = append(subs, pages...)

	rows, err = s.pool.Query(ctx, `SELECT kind, source_key, folder_id::text FROM user_source_folders WHERE owner_user_id = $1::uuid`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list source folders: %w", err)
	}
	folders := map[SourceRef]string{}
	var ref SourceRef
	var folder string
	if _, err := pgx.ForEachRow(rows, []any{&ref.Kind, &ref.Key, &folder}, func() error {
		folders[ref] = folder
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list source folders: %w", err)
	}
	return groupSources(subs, folders), nil
}

// groupSources folds subscriptions into one Source per (kind, key): the
// subscriptions' topics, the count and size of the largest one (most items,
// then most bytes), the earliest creation and the newest item (the earliest
// creation when there is none). A crawl gathers its pages (one row each).
// Newest first.
func groupSources(subs []subRow, folders map[SourceRef]string) []Source {
	at := map[SourceRef]int{}
	out := []Source{}
	newest := []*time.Time{}
	for _, r := range subs {
		ref := SourceRef{Kind: r.Kind, Key: r.Key}
		i, ok := at[ref]
		if !ok {
			i = len(out)
			at[ref] = i
			src := Source{Kind: r.Kind, Key: r.Key, Title: r.Title, URL: r.URL, CreatedAt: r.CreatedAt, KBs: []SourceKB{}}
			if f, ok := folders[ref]; ok {
				src.FolderID = &f
			}
			out = append(out, src)
			newest = append(newest, nil)
		}
		src := &out[i]
		if src.Title == "" {
			src.Title = r.Title
		}
		if r.CreatedAt.Before(src.CreatedAt) {
			src.CreatedAt = r.CreatedAt
		}
		if r.Newest != nil && (newest[i] == nil || r.Newest.After(*newest[i])) {
			newest[i] = r.Newest
		}
		if r.Kind == SourceCrawl {
			src.EntryCount++
			src.Size += r.Size
			src.FileIDs = append(src.FileIDs, r.FileID)
			if !hasKB(src.KBs, r.KBID) {
				src.KBs = append(src.KBs, SourceKB{KBID: r.KBID, SourceID: r.SourceID})
			}
			continue
		}
		if r.Count > src.EntryCount || (r.Count == src.EntryCount && r.Size > src.Size) {
			src.EntryCount, src.Size = r.Count, r.Size
		}
		src.KBs = append(src.KBs, SourceKB{KBID: r.KBID, SourceID: r.SourceID, Status: r.Status})
	}
	for i := range out {
		out[i].UpdatedAt = out[i].CreatedAt
		if newest[i] != nil {
			out[i].UpdatedAt = *newest[i]
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func hasKB(kbs []SourceKB, kbID string) bool {
	for _, k := range kbs {
		if k.KBID == kbID {
			return true
		}
	}
	return false
}

// validSourceRef reports whether ref names a source the library can hold.
func validSourceRef(ref SourceRef) bool {
	switch ref.Kind {
	case SourceRSS, SourceConfluence, SourceGit, SourceCrawl:
	default:
		return false
	}
	return ref.Key != "" && len(ref.Key) <= maxSourceKeyBytes && !strings.ContainsRune(ref.Key, 0)
}

// MoveSources puts the owner's sources refs into folderID (nil = the top
// level) and returns how many distinct sources it moved. A ref need not name
// a source that exists now: a placement of a source that is gone matches
// nothing.
func (s *PGSourceStore) MoveSources(ctx context.Context, ownerID string, refs []SourceRef, folderID *string) (int, error) {
	folderID, ok := canonOptID(folderID)
	if !ok {
		return 0, ErrFolderNotFound
	}
	seen := make(map[SourceRef]bool, len(refs))
	var kinds, keys []string
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			kinds, keys = append(kinds, r.Kind), append(keys, r.Key)
		}
	}
	var moved int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockOwnerFolders(ctx, tx, ownerID); err != nil {
			return err
		}
		if folderID == nil {
			_, err := tx.Exec(ctx, `
				DELETE FROM user_source_folders
				 WHERE owner_user_id = $1::uuid AND (kind, source_key) IN (SELECT * FROM unnest($2::text[], $3::text[]))`,
				ownerID, kinds, keys)
			moved = len(kinds)
			return err
		}
		ok, err := ownedFolder(ctx, tx, ownerID, *folderID)
		if err != nil {
			return fmt.Errorf("check folder: %w", err)
		}
		if !ok {
			return ErrFolderNotFound
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO user_source_folders (owner_user_id, kind, source_key, folder_id)
			SELECT $1::uuid, k, key, $4::uuid FROM unnest($2::text[], $3::text[]) AS r(k, key)
			ON CONFLICT (owner_user_id, kind, source_key) DO UPDATE SET folder_id = EXCLUDED.folder_id`,
			ownerID, kinds, keys, *folderID)
		if err != nil {
			return err
		}
		moved = int(tag.RowsAffected())
		return nil
	})
	switch {
	case errors.Is(err, ErrFolderNotFound), isForeignKeyViolation(err):
		return 0, ErrFolderNotFound
	case err != nil:
		return 0, fmt.Errorf("MoveSources: %w", err)
	}
	return moved, nil
}

// SourcesHandler serves /api/library/sources.
type SourcesHandler struct{ store SourceStore }

func NewSourcesHandler(store SourceStore) *SourcesHandler { return &SourcesHandler{store: store} }

// List handles GET /api/library/sources.
func (h *SourcesHandler) List(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	items, err := h.store.ListSources(r.Context(), uid)
	if err != nil {
		httputil.WriteInternalErrorCtx(r.Context(), w, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, map[string]any{"items": items})
}

// Move handles POST /api/library/sources/move
// {"sources": [{kind, key}] (1..500), "folderId": string|null}.
func (h *SourcesHandler) Move(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var body struct {
		Sources  []SourceRef     `json:"sources"`
		FolderID json.RawMessage `json:"folderId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, moveBodyMaxBytes*4)).Decode(&body); err != nil ||
		len(body.Sources) == 0 || len(body.Sources) > maxSourceMoves || len(body.FolderID) == 0 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "sources must hold 1-500 entries and folderId must be set (null for the top level)")
		return
	}
	for _, ref := range body.Sources {
		if !validSourceRef(ref) {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid source")
			return
		}
	}
	var folderID *string
	if string(body.FolderID) != "null" {
		var id string
		if err := json.Unmarshal(body.FolderID, &id); err != nil || strings.TrimSpace(id) == "" {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid folderId")
			return
		}
		folderID = &id
	}
	moved, err := h.store.MoveSources(r.Context(), uid, body.Sources, folderID)
	if err != nil {
		writeFolderError(w, r, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, map[string]any{"moved": moved})
}
