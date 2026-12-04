package files

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/storage"
)

// legacyCrawlGap is the most time between two pages of one add-sources call:
// a call inserts its pages one after the other within seconds, and two
// crawls a person starts are minutes apart.
const legacyCrawlGap = 2 * time.Minute

// legacyCrawlHeadBytes is how much of a page's Markdown is read for its
// "Source: <url>" line (the second line add-sources writes).
const legacyCrawlHeadBytes = 4096

// LegacyCrawlBackfill records the crawls of pages added before crawls were
// recorded (migration 0123), so the library lists each as one entry named by
// its start address instead of one "crawled pages" entry per topic.
//
// The pages of one add-sources call are the ones of a topic and importer
// added within legacyCrawlGap of each other. Their start address is the
// common prefix of their own addresses ("Source:" in each page): the same
// scheme and host, then the path segments they share. A group whose pages
// span several hosts (a web search, not a crawl) or that has no address
// stays unrecorded, as do pages without one.
type LegacyCrawlBackfill struct {
	pool    *pgxpool.Pool
	storage storage.Storage
}

func NewLegacyCrawlBackfill(pool *pgxpool.Pool, stor storage.Storage) *LegacyCrawlBackfill {
	return &LegacyCrawlBackfill{pool: pool, storage: stor}
}

// legacyPage is one crawled copy without a crawl.
type legacyPage struct {
	ID, KBID, UploadedBy, StoragePath string
	CreatedAt                         time.Time
	URL                               string
}

// Run waits a little after start, backfills once, then idles until ctx ends
// (the maintenance loop restarts a returning task).
func (b *LegacyCrawlBackfill) Run(ctx context.Context) {
	start := time.NewTimer(2 * time.Minute)
	defer start.Stop()
	select {
	case <-ctx.Done():
		return
	case <-start.C:
	}
	n, err := b.Backfill(ctx)
	switch {
	case err != nil:
		slog.Warn("legacy crawl backfill failed", "recorded", n, "error", err)
	case n > 0:
		slog.Info("legacy crawl backfill", "recorded", n)
	}
	<-ctx.Done()
}

// Backfill records the crawls it can tell apart and returns how many.
func (b *LegacyCrawlBackfill) Backfill(ctx context.Context) (int, error) {
	rows, err := b.pool.Query(ctx, `
		SELECT id::text, kb_id::text, COALESCE(uploaded_by::text, ''), storage_path, created_at
		  FROM files
		 WHERE origin = 'crawl' AND web_crawl_id IS NULL
		 ORDER BY kb_id, uploaded_by NULLS FIRST, created_at, id`)
	if err != nil {
		return 0, fmt.Errorf("list legacy crawl pages: %w", err)
	}
	pages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (legacyPage, error) {
		var p legacyPage
		err := row.Scan(&p.ID, &p.KBID, &p.UploadedBy, &p.StoragePath, &p.CreatedAt)
		return p, err
	})
	if err != nil {
		return 0, fmt.Errorf("list legacy crawl pages: %w", err)
	}
	recorded := 0
	for _, group := range groupLegacyPages(pages) {
		if ctx.Err() != nil {
			return recorded, ctx.Err()
		}
		var ids []string
		var urls []string
		for _, p := range group {
			u := b.pageURL(ctx, p.StoragePath)
			if u == "" {
				continue
			}
			ids = append(ids, p.ID)
			urls = append(urls, u)
		}
		start := commonStartURL(urls)
		if start == "" {
			continue
		}
		// One page is named by its own full address (its query too).
		if len(urls) == 1 && len(urls[0]) <= maxCrawlURLBytes {
			start = urls[0]
		}
		ok, err := b.record(ctx, group[0], start, ids)
		if err != nil {
			return recorded, err
		}
		if ok {
			recorded++
		}
	}
	return recorded, nil
}

// pageURL reads a page's "Source: <url>" line; "" when it has none.
func (b *LegacyCrawlBackfill) pageURL(ctx context.Context, path string) string {
	rc, err := b.storage.ReadFileStream(ctx, path)
	if err != nil {
		return ""
	}
	defer rc.Close() //nolint:errcheck
	return sourceLine(io.LimitReader(rc, legacyCrawlHeadBytes))
}

// sourceLine returns the URL of the first "Source: " line among the first
// lines of a page (add-sources writes it right under the title).
func sourceLine(r io.Reader) string {
	sc := bufio.NewScanner(r)
	for i := 0; i < 5 && sc.Scan(); i++ {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "Source: "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// groupLegacyPages splits pages (sorted by topic, importer and time) into the
// add-sources calls they came from.
func groupLegacyPages(pages []legacyPage) [][]legacyPage {
	var out [][]legacyPage
	for i, p := range pages {
		if i > 0 {
			prev := pages[i-1]
			if prev.KBID == p.KBID && prev.UploadedBy == p.UploadedBy && p.CreatedAt.Sub(prev.CreatedAt) <= legacyCrawlGap {
				out[len(out)-1] = append(out[len(out)-1], p)
				continue
			}
		}
		out = append(out, []legacyPage{p})
	}
	return out
}

// commonStartURL is the address the pages share: their scheme and host, and
// the path segments every page has in front ("https://host/a/b"). "" when
// there is no page with an http(s) address or the hosts differ.
func commonStartURL(raw []string) string {
	var scheme, host string
	var common []string
	first := true
	for _, s := range raw {
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		segs := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
		if len(segs) == 1 && segs[0] == "" {
			segs = nil
		}
		if first {
			scheme, host, common, first = u.Scheme, strings.ToLower(u.Host), segs, false
			continue
		}
		if !strings.EqualFold(u.Host, host) {
			return ""
		}
		n := 0
		for n < len(common) && n < len(segs) && common[n] == segs[n] {
			n++
		}
		common = common[:n]
	}
	if first {
		return ""
	}
	out := scheme + "://" + host + "/" + strings.Join(common, "/")
	if len(out) > maxCrawlURLBytes {
		return ""
	}
	return out
}

// record writes one crawl for a group and points its pages at it, unless
// another run recorded them meanwhile. A folder the owner put the topic's
// older crawled pages in (key "topic:<kbId>") holds the new crawl too.
func (b *LegacyCrawlBackfill) record(ctx context.Context, first legacyPage, startURL string, ids []string) (bool, error) {
	var done bool
	// One page on its own is a fetched page (a web search result), not a crawl.
	kind := WebSourceCrawl
	if len(ids) == 1 {
		kind = WebSourcePage
	}
	err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
		var free int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM (
				SELECT 1 FROM files WHERE id = ANY($1::uuid[]) AND web_crawl_id IS NULL FOR UPDATE
			) f`, ids).Scan(&free); err != nil {
			return fmt.Errorf("lock legacy crawl pages: %w", err)
		}
		if free != len(ids) {
			return nil
		}
		var crawlID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO web_crawls (kb_id, start_url, created_by, created_at, kind)
			VALUES ($1::uuid, $2, (SELECT id FROM users WHERE id = NULLIF($3, '')::uuid), $4, $5)
			RETURNING id::text`, first.KBID, startURL, first.UploadedBy, first.CreatedAt, kind).Scan(&crawlID); err != nil {
			return fmt.Errorf("record legacy crawl: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE files SET web_crawl_id = $1::uuid WHERE id = ANY($2::uuid[])`, crawlID, ids); err != nil {
			return fmt.Errorf("link legacy crawl pages: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_source_folders (owner_user_id, kind, source_key, folder_id)
			SELECT owner_user_id, 'crawl', $1, folder_id FROM user_source_folders
			 WHERE kind = 'crawl' AND source_key = 'topic:' || $2
			ON CONFLICT DO NOTHING`, crawlID, first.KBID); err != nil {
			return fmt.Errorf("keep legacy crawl folder: %w", err)
		}
		done = true
		return nil
	})
	return done, err
}
