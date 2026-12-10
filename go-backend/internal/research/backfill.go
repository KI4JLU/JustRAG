package research

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/files"
)

// legacyChatTypes are the chats.type values of research stored as a chat:
// web research before Atlas#314, and the academic import before it was
// removed.
var legacyChatTypes = []string{"research", "academic-research"}

// ReportWriter stores a report as a library source (*files.ResearchSourceWriter).
type ReportWriter interface {
	WriteReport(ctx context.Context, r files.ResearchReport) (files.SavedReport, error)
}

// legacyMinAge keeps the backfill off a chat an old server's worker may
// still be writing during a rolling upgrade: longer than any research job
// ran (its timeout, plus a margin).
const legacyMinAge = 3 * time.Hour

// legacyRecheck is how often the backfill looks again while research chats
// too young to move are left.
const legacyRecheck = time.Hour

// legacyLockKey serialises the backfill across workers that run the
// maintenance loop (pg_try_advisory_lock).
const legacyLockKey int64 = 0x7265_7365_6172_6368 // "research"

// LegacyChatBackfill turns the research chats from before Atlas#314 into
// library files: each report becomes a research library file of the chat's
// owner, with a research_runs row as its metadata (legacy_chat_id = the
// chat). Then the chat goes. A chat without a report (a run that was
// cancelled or failed after its chat was created) just goes.
//
// The report stays in its owner's library only: a research chat was
// private to its author, so it is not made a source other topic members
// see (the owner can add it to the topic from the library). Follow-up turns
// asked in the chat are kept in the file, after the report.
//
// The writer must not meter the library quota (userfiles.Ingester.Unmetered):
// the reports were the users' already.
//
// Resumable: the same report again is the same library file (dedup by
// content), and the run row is unique per chat.
type LegacyChatBackfill struct {
	pool   *pgxpool.Pool
	writer ReportWriter
	minAge time.Duration
	// owner limits the backfill to one user's chats ("" = everyone's).
	owner string
}

// NewLegacyChatBackfill wires the backfill.
func NewLegacyChatBackfill(pool *pgxpool.Pool, writer ReportWriter) *LegacyChatBackfill {
	return &LegacyChatBackfill{pool: pool, writer: writer, minAge: legacyMinAge}
}

// WithMinAge sets how long a chat must have been idle before it is moved
// (tests: 0).
func (b *LegacyChatBackfill) WithMinAge(d time.Duration) *LegacyChatBackfill {
	b.minAge = d
	return b
}

// WithOwner limits the backfill to userID's chats (tests: other users' chats
// in a shared database stay untouched).
func (b *LegacyChatBackfill) WithOwner(userID string) *LegacyChatBackfill {
	b.owner = userID
	return b
}

// Run waits a little after start, then backfills, and again every hour
// while research chats are left (too young to move yet, or failed); then it
// idles until ctx ends.
func (b *LegacyChatBackfill) Run(ctx context.Context) {
	wait := 2 * time.Minute
	for {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		moved, dropped, left, err := b.backfillLocked(ctx)
		switch {
		case err != nil:
			slog.Warn("legacy research backfill failed", "moved", moved, "dropped", dropped, "error", err)
		case moved+dropped > 0:
			slog.Info("legacy research backfill", "moved", moved, "dropped", dropped, "left", left)
		}
		if err == nil && left == 0 {
			<-ctx.Done()
			return
		}
		wait = legacyRecheck
	}
}

// backfillLocked runs Backfill unless another worker does, and counts the
// research chats left afterwards.
func (b *LegacyChatBackfill) backfillLocked(ctx context.Context) (moved, dropped, left int, err error) {
	conn, err := b.pool.Acquire(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("acquire: %w", err)
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, legacyLockKey).Scan(&got); err != nil {
		return 0, 0, 0, fmt.Errorf("lock: %w", err)
	}
	if !got {
		return 0, 0, 1, nil // another worker is at it; look again later
	}
	defer func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, uerr := conn.Exec(uctx, `SELECT pg_advisory_unlock($1)`, legacyLockKey); uerr != nil {
			slog.Warn("legacy research backfill: unlock", "error", uerr)
		}
	}()
	moved, dropped, err = b.Backfill(ctx)
	if err != nil {
		return moved, dropped, 0, err
	}
	if err := b.pool.QueryRow(ctx, `SELECT count(*)::int FROM chats WHERE type = ANY($1::text[])`, legacyChatTypes).Scan(&left); err != nil {
		return moved, dropped, 0, fmt.Errorf("count research chats: %w", err)
	}
	return moved, dropped, left, nil
}

// legacyChat is one research chat to turn into a library file.
type legacyChat struct {
	ID, UserID, KBID, Title string
	CreatedAt, UpdatedAt    time.Time
	Messages                []legacyMessage
}

type legacyMessage struct {
	Role, Content string
	Sources       []byte
}

// Backfill moves every research chat idle for minAge and returns how many
// became library files (moved) and how many without a report were deleted
// (dropped). A chat that fails is logged and left for the next pass.
func (b *LegacyChatBackfill) Backfill(ctx context.Context) (moved, dropped int, err error) {
	chats, err := b.load(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, c := range chats {
		if ctx.Err() != nil {
			return moved, dropped, ctx.Err()
		}
		conv := convertLegacy(c)
		if conv.report == "" {
			gone, err := b.deleteChat(ctx, c)
			if err != nil {
				slog.Warn("legacy research backfill: delete empty chat", "chatId", c.ID, "error", err)
				continue
			}
			if gone {
				dropped++
			}
			continue
		}
		gone, err := b.move(ctx, c, conv)
		if err != nil {
			slog.Warn("legacy research backfill: chat", "chatId", c.ID, "error", err)
			continue
		}
		if gone {
			moved++
		}
	}
	return moved, dropped, nil
}

// load lists the research chats idle for minAge with their messages.
func (b *LegacyChatBackfill) load(ctx context.Context) ([]legacyChat, error) {
	rows, err := b.pool.Query(ctx, `
		SELECT c.id::text, c.user_id::text, COALESCE(kb.id::text, ''), COALESCE(c.title, ''),
		       c.created_at, c.updated_at
		  FROM chats c
		  LEFT JOIN knowledge_bases kb ON kb.id = c.kb_id
		 WHERE c.type = ANY($1::text[])
		   AND ($3 = '' OR c.user_id = NULLIF($3, '')::uuid)
		   AND c.updated_at <= now() - make_interval(secs => $2)
		   AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.chat_id = c.id
		                    AND m.created_at > now() - make_interval(secs => $2))
		 ORDER BY c.created_at, c.id`, legacyChatTypes, b.minAge.Seconds(), b.owner)
	if err != nil {
		return nil, fmt.Errorf("list research chats: %w", err)
	}
	chats, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (legacyChat, error) {
		var c legacyChat
		err := row.Scan(&c.ID, &c.UserID, &c.KBID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("list research chats: %w", err)
	}
	for i := range chats {
		rows, err := b.pool.Query(ctx, `
			SELECT m.role, COALESCE(m.content, ''), m.sources::jsonb
			  FROM messages m WHERE m.chat_id = $1::uuid
			 ORDER BY m.created_at, (m.role = 'user') DESC, m.id`, chats[i].ID)
		if err != nil {
			return nil, fmt.Errorf("list research chat messages: %w", err)
		}
		chats[i].Messages, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (legacyMessage, error) {
			var m legacyMessage
			err := row.Scan(&m.Role, &m.Content, &m.Sources)
			return m, err
		})
		if err != nil {
			return nil, fmt.Errorf("list research chat messages: %w", err)
		}
	}
	return chats, nil
}

// legacyConversion is a research chat as a report.
type legacyConversion struct {
	goal, report string
	sources      []ReportSource
}

// convertLegacy reads c's goal (its first question, else its title), its
// report (the first non-empty answer) with that answer's sources, and
// appends every later turn to the report, so nothing the chat held is lost.
func convertLegacy(c legacyChat) legacyConversion {
	var conv legacyConversion
	reportAt := -1
	for i, m := range c.Messages {
		if conv.goal == "" && m.Role == "user" {
			conv.goal = strings.TrimSpace(m.Content)
		}
		if isAnswer(m.Role) && strings.TrimSpace(m.Content) != "" {
			reportAt = i
			break
		}
	}
	if conv.goal == "" {
		conv.goal = strings.TrimSpace(c.Title)
	}
	if conv.goal == "" {
		conv.goal = "Research"
	}
	if reportAt < 0 {
		return conv
	}
	rep := c.Messages[reportAt]
	conv.sources = legacySources(rep.Sources)
	var sb strings.Builder
	sb.WriteString(strings.TrimSpace(rep.Content))
	heading := false
	for _, m := range c.Messages[reportAt+1:] {
		text := strings.TrimSpace(m.Content)
		if text == "" {
			continue
		}
		if !heading {
			sb.WriteString("\n\n## Nachfragen")
			heading = true
		}
		if isAnswer(m.Role) {
			sb.WriteString("\n\n" + text)
			if add := legacySources(m.Sources); len(add) > 0 {
				conv.sources = appendNewSources(conv.sources, add)
			} else if note := chatSourceNote(m.Sources); note != "" {
				// A follow-up answered from the topic cites its documents,
				// which have no address for the source list.
				sb.WriteString("\n\n_Quellen: " + note + "_")
			}
		} else {
			sb.WriteString("\n\n**Frage:** " + text)
		}
	}
	conv.report = sb.String()
	return conv
}

func isAnswer(role string) bool { return role == "ai" || role == "assistant" }

// legacyPaper is the academic import's paper (worker.AcademicPaperRef before
// it was removed), as its chats stored them.
type legacyPaper struct {
	Title   string   `json:"title"`
	Authors []string `json:"authors"`
	Year    int      `json:"year"`
	DOI     string   `json:"doi"`
	URL     string   `json:"url"`
}

// legacySources reads a stored answer's sources: web research findings
// ([]Finding), or the academic import's papers ([]legacyPaper).
func legacySources(raw []byte) []ReportSource {
	if len(raw) == 0 {
		return nil
	}
	var findings []Finding
	if json.Unmarshal(raw, &findings) == nil {
		if s := CitedSources(findings); len(s) > 0 {
			return s
		}
	}
	var papers []legacyPaper
	if json.Unmarshal(raw, &papers) != nil {
		return nil
	}
	var out []ReportSource
	for _, p := range papers {
		u := strings.TrimSpace(p.URL)
		if u == "" && strings.TrimSpace(p.DOI) != "" {
			u = "https://doi.org/" + strings.TrimSpace(p.DOI)
		}
		title := strings.TrimSpace(p.Title)
		if u == "" || title == "" {
			continue
		}
		if len(p.Authors) > 0 {
			title = strings.Join(p.Authors, ", ") + ": " + title
		}
		if p.Year > 0 {
			title += fmt.Sprintf(" (%d)", p.Year)
		}
		out = appendNewSources(out, []ReportSource{{Title: title, URL: u}})
	}
	return out
}

// chatSource is an ordinary chat answer's source (chat.ChatSource), as a
// follow-up answered from the topic stored it.
type chatSource struct {
	FileName string `json:"fileName"`
	Pages    []int  `json:"pages"`
}

// chatSourceNote names a follow-up's documents with their pages
// ("a.pdf (S. 3, 4); b.docx"), "" when raw holds none.
func chatSourceNote(raw []byte) string {
	var srcs []chatSource
	if len(raw) == 0 || json.Unmarshal(raw, &srcs) != nil {
		return ""
	}
	seen := map[string]bool{}
	var parts []string
	for _, s := range srcs {
		name := strings.TrimSpace(s.FileName)
		if name == "" {
			continue
		}
		label := name
		if len(s.Pages) > 0 {
			pages := make([]string, len(s.Pages))
			for i, p := range s.Pages {
				pages[i] = strconv.Itoa(p)
			}
			label += " (S. " + strings.Join(pages, ", ") + ")"
		}
		if !seen[label] {
			seen[label] = true
			parts = append(parts, label)
		}
	}
	return strings.Join(parts, "; ")
}

// appendNewSources appends the sources of add whose address is not in to yet.
func appendNewSources(to, add []ReportSource) []ReportSource {
	seen := make(map[string]bool, len(to))
	for _, s := range to {
		seen[s.URL] = true
	}
	for _, s := range add {
		if !seen[s.URL] {
			seen[s.URL] = true
			to = append(to, s)
		}
	}
	return to
}

// move writes c's report as a library file, records its run and deletes the
// chat; gone is false when the chat changed meanwhile and stays (its run
// row and file stay too; the next pass sees the chat again). A later pass
// over such a chat writes its new content as a new version of the file the
// earlier pass wrote, and moves the run row to it: the library shows one
// report with its earlier version, not two unrelated ones.
func (b *LegacyChatBackfill) move(ctx context.Context, c legacyChat, conv legacyConversion) (gone bool, err error) {
	mode := "kb"
	if len(conv.sources) > 0 {
		mode = "web"
	}
	var earlier string
	if err := b.pool.QueryRow(ctx, `
		SELECT COALESCE((SELECT user_file_id::text FROM research_runs WHERE legacy_chat_id = $1::uuid), '')`,
		c.ID).Scan(&earlier); err != nil {
		return false, fmt.Errorf("find earlier pass: %w", err)
	}
	saved, err := b.writer.WriteReport(ctx, files.ResearchReport{
		OwnerID:            c.UserID,
		Goal:               conv.goal,
		Markdown:           ReportMarkdown(conv.goal, "de", conv.report, conv.sources),
		ReplacesUserFileID: earlier,
	})
	if err != nil {
		return false, err
	}
	urls, err := json.Marshal(SourceURLs(conv.sources))
	if err != nil {
		return false, fmt.Errorf("marshal urls: %w", err)
	}
	var kb *string
	if c.KBID != "" {
		kb = &c.KBID
	}
	if _, err := b.pool.Exec(ctx, `
		INSERT INTO research_runs (user_id, kb_id, goal, mode, language, status, source_urls,
		                           user_file_id, legacy_chat_id, created_at, finished_at)
		VALUES ($1::uuid, $2::uuid, $3, $4, 'de', 'complete', $5::jsonb, $6::uuid, $7::uuid, $8, $9)
		ON CONFLICT (legacy_chat_id) WHERE legacy_chat_id IS NOT NULL DO UPDATE
		SET goal = EXCLUDED.goal, mode = EXCLUDED.mode, source_urls = EXCLUDED.source_urls,
		    user_file_id = EXCLUDED.user_file_id, finished_at = EXCLUDED.finished_at`,
		c.UserID, kb, conv.goal, mode, urls, saved.UserFileID, c.ID, c.CreatedAt, c.UpdatedAt); err != nil {
		return false, fmt.Errorf("record run: %w", err)
	}
	return b.deleteChat(ctx, c)
}

// deleteChat removes a research chat if it still holds the messages it was
// read with; its messages and their links follow through their chats FKs
// (a research chat has no agent session or run).
func (b *LegacyChatBackfill) deleteChat(ctx context.Context, c legacyChat) (bool, error) {
	tag, err := b.pool.Exec(ctx, `
		DELETE FROM chats c WHERE c.id = $1::uuid AND c.type = ANY($2::text[])
		   AND (SELECT count(*) FROM messages m WHERE m.chat_id = c.id) = $3`,
		c.ID, legacyChatTypes, len(c.Messages))
	if err != nil {
		return false, fmt.Errorf("delete chat: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
