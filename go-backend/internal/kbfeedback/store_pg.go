package kbfeedback

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/pgxutil"
)

var (
	// ErrNotFound means the item does not exist in this topic, or does not
	// count (an owner's own feedback, a preview chat).
	ErrNotFound = errors.New("kbfeedback: not found")
	// ErrTooSoon means the members were asked to rate the topic less than
	// RemindInterval ago.
	ErrTooSoon = errors.New("kbfeedback: reminded too recently")
)

// RemindInterval is how often an owner may ask the members to rate.
const RemindInterval = 7 * 24 * time.Hour

// causesWindowDays is how far back "Häufige Ursachen" looks.
const causesWindowDays = 90

// Whose feedback counts is one rule for ratings, answer feedback and
// reminders: everybody's except the people who run the topic — those whose
// effective role on it (kbaccess.EffectiveRole) is admin or owner. That is a
// KB admin or owner by membership, a superadmin on any topic and a system
// admin on a public one. kbaccess.ManagesKBSQL is the ladder's SQL mirror for
// that question; nothing here re-derives it.

// countedChat is true for a chat whose feedback counts: not started in a
// role preview, and not by someone who runs the topic.
func countedChat(alias string) string {
	return alias + `.preview_role IS NULL AND NOT ` + kbaccess.ManagesKBSQL(alias+".kb_id", alias+".user_id")
}

// countedRater is true for a rating that counts: not by someone who runs the
// topic. Alias r = kb_ratings.
var countedRater = `NOT ` + kbaccess.ManagesKBSQL("r.kb_id", "r.user_id")

// CountsSQL is the counting rule for the user whose id is the SQL expression
// userID on the topic kbID, for the queries of internal/kbpublication.
func CountsSQL(kbID, userID string) string {
	return `NOT ` + kbaccess.ManagesKBSQL(kbID, userID)
}

const reporterName = `COALESCE(NULLIF(btrim(concat_ws(' ', u.first_name, u.last_name)), ''), u.username)`

// openAnswer / openRating define an open feedback item: a negative answer
// feedback, or a rating of three stars or less with a comment, that no
// resolution closed yet. Aliases m = messages, r = kb_ratings.
const (
	openAnswer = `m.feedback = 'negative' AND m.feedback_resolution_id IS NULL`
	openRating = `r.stars <= 3 AND btrim(COALESCE(r.comment, '')) <> '' AND r.resolution_id IS NULL`
)

// feedbackAt is when an answer feedback was given. Feedback from before
// migration 0040 has no feedback_updated_at; the answer's own time stands in.
const feedbackAt = `m.created_at`

// sourceFiles expands m.sources into its distinct cited file ids and names.
// sources is a jsonb array of chat sources (chat.ChatSource) or NULL.
const sourceFiles = `LATERAL (
	SELECT DISTINCT e->>'fileId' AS file_id, e->>'fileName' AS file_name
	FROM jsonb_array_elements(CASE WHEN jsonb_typeof(m.sources) = 'array' THEN m.sources ELSE '[]'::jsonb END) e
	WHERE COALESCE(e->>'fileId', '') <> '') sf`

// Store is the feedback data layer. PGStore is its only implementation.
type Store interface {
	Summary(ctx context.Context, kbID string, th Thresholds) (*Summary, error)
	ListItems(ctx context.Context, kbID string, q ListQuery) ([]Item, *ItemCursor, error)
	Detail(ctx context.Context, kbID, itemID string) (*ItemDetail, error)
	Resolve(ctx context.Context, kbID, actorID string, in ResolveInput) (*ResolveResult, error)

	GetRating(ctx context.Context, kbID, userID string, maxAgeDays int) (*MyRating, error)
	RateIfAllowed(ctx context.Context, kbID, userID string, stars int, comment *string) (bool, error)
	DeleteRating(ctx context.Context, kbID, userID string) error
	MarkReminded(ctx context.Context, kbID string) (time.Time, error)
	UnratedUsers(ctx context.Context, kbID string, maxAgeDays int) ([]string, error)
	Counts(ctx context.Context, kbIDs []string, th Thresholds) (map[string]TopicCounts, error)
	FeedbackCounts(ctx context.Context, kbID, userID string) (counted bool, err error)
}

// PGStore is the Postgres-backed Store.
type PGStore struct{ pool *pgxpool.Pool }

// NewStore creates a PGStore over the main pool.
func NewStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

var _ Store = (*PGStore)(nil)

// RatingSummary is the topic's rating as it counts for publication.
type RatingSummary struct {
	Count   int     `json:"count"`
	Average float64 `json:"average"`
	// Distribution holds the number of ratings per star, index 0 = 1 star.
	Distribution [5]int `json:"distribution"`
}

// AnswerSummary counts the counted answer feedback.
type AnswerSummary struct {
	Positive    int `json:"positive"`
	Negative    int `json:"negative"`
	WithComment int `json:"withComment"`
}

// UsageSummary is the topic's use by everyone, from the KB usage counters
// (kb_usage_daily, mig 0141): the chats and messages stored for it, deleted
// ones included. Messages are questions and answers together, as in the KB
// analytics. Turns that store no chat (MCP) are not counted. Summed as bigint:
// all-time totals of a busy topic must not overflow int4.
type UsageSummary struct {
	Chats    int `json:"chats"`
	Messages int `json:"messages"`
}

// Cause is a source that keeps showing up in negatively rated answers.
type Cause struct {
	FileID     string     `json:"fileId"`
	FileName   string     `json:"fileName"`
	Negative   int        `json:"negative"`
	Positive   int        `json:"positive"`
	Outdated   int        `json:"outdated"`
	ImportedAt *time.Time `json:"importedAt,omitempty"`
}

// Summary is the head of the owner's feedback view and the input of the
// publication checkup.
type Summary struct {
	Rating  RatingSummary `json:"rating"`
	Answers AnswerSummary `json:"answers"`
	Usage   UsageSummary  `json:"usage"`
	// Open is the number of open items; Overdue those older than
	// Thresholds.MaxOpenDays.
	Open    int `json:"open"`
	Overdue int `json:"overdue"`
	// Causes are the sources cited in two or more negatively rated answers
	// of the last 90 days, most first (at most five).
	Causes []Cause `json:"causes"`
	// Unsupported counts the negatively rated answers of the last 90 days
	// that cited no source.
	Unsupported int        `json:"unsupported"`
	Thresholds  Thresholds `json:"thresholds"`
}

// TopicCounts is what a list of topics needs of each one's feedback (the
// admins' queue, the global topics): the counted rating and the open items.
type TopicCounts struct {
	Rating  RatingSummary
	Open    int
	Overdue int
}

// Counts computes TopicCounts for several topics at once, a fixed number of
// queries whatever their number. A topic without ratings or items gets a
// zero entry. Summary computes the same numbers for one topic through it.
func (s *PGStore) Counts(ctx context.Context, kbIDs []string, th Thresholds) (map[string]TopicCounts, error) {
	out := make(map[string]TopicCounts, len(kbIDs))
	for _, id := range kbIDs {
		out[id] = TopicCounts{}
	}
	if len(kbIDs) == 0 {
		return out, nil
	}
	ratings, err := pgxutil.QueryRows[struct {
		KBID  string `db:"kb_id"`
		Stars int    `db:"stars"`
		N     int    `db:"n"`
	}](ctx, s.pool, `
		SELECT r.kb_id::text AS kb_id, r.stars::int AS stars, COUNT(*)::int AS n
		FROM kb_ratings r
		WHERE r.kb_id = ANY($1::uuid[])
		  AND r.updated_at > now() - make_interval(days => $2)
		  AND `+countedRater+`
		GROUP BY r.kb_id, r.stars`, kbIDs, th.RatingMaxAgeDays)
	if err != nil {
		return nil, fmt.Errorf("Counts: ratings: %w", err)
	}
	sums := map[string]int{}
	for _, r := range ratings {
		c := out[r.KBID]
		if r.Stars >= 1 && r.Stars <= 5 {
			c.Rating.Distribution[r.Stars-1] = r.N
			c.Rating.Count += r.N
			sums[r.KBID] += r.Stars * r.N
		}
		out[r.KBID] = c
	}
	for id, sum := range sums {
		c := out[id]
		if c.Rating.Count > 0 {
			c.Rating.Average = float64(sum) / float64(c.Rating.Count)
		}
		out[id] = c
	}

	open, err := pgxutil.QueryRows[struct {
		KBID    string `db:"kb_id"`
		Open    int    `db:"open"`
		Overdue int    `db:"overdue"`
	}](ctx, s.pool, `
		WITH open_items AS (
			SELECT m.kb_id, (`+feedbackAt+`)::timestamptz AS at
			FROM kb_answer_feedback m
			WHERE m.kb_id = ANY($1::uuid[]) AND m.feedback IS NOT NULL AND `+openAnswer+` AND `+countedChat("m")+`
			UNION ALL
			SELECT r.kb_id, r.updated_at FROM kb_ratings r
			WHERE r.kb_id = ANY($1::uuid[]) AND `+openRating+` AND `+countedRater+`
		)
		SELECT kb_id::text AS kb_id, COUNT(*)::int AS open,
		       COUNT(*) FILTER (WHERE at < now() - make_interval(days => $2))::int AS overdue
		FROM open_items GROUP BY kb_id`, kbIDs, th.MaxOpenDays)
	if err != nil {
		return nil, fmt.Errorf("Counts: open: %w", err)
	}
	for _, o := range open {
		c := out[o.KBID]
		c.Open, c.Overdue = o.Open, o.Overdue
		out[o.KBID] = c
	}
	return out, nil
}

// Summary computes the topic's feedback summary.
func (s *PGStore) Summary(ctx context.Context, kbID string, th Thresholds) (*Summary, error) {
	out := &Summary{Thresholds: th, Causes: []Cause{}}

	counts, err := s.Counts(ctx, []string{kbID}, th)
	if err != nil {
		return nil, fmt.Errorf("Summary: %w", err)
	}
	c := counts[kbID]
	out.Rating, out.Open, out.Overdue = c.Rating, c.Open, c.Overdue

	err = s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE m.feedback = 'positive')::int,
		       COUNT(*) FILTER (WHERE m.feedback = 'negative')::int,
		       COUNT(*) FILTER (WHERE btrim(COALESCE(m.feedback_comment, '')) <> '')::int
		FROM kb_answer_feedback m
		WHERE m.kb_id = $1::uuid AND m.feedback IS NOT NULL
		  AND `+feedbackAt+` > now() - make_interval(days => $2)
		  AND `+countedChat("m"), kbID, th.RatingMaxAgeDays).
		Scan(&out.Answers.Positive, &out.Answers.Negative, &out.Answers.WithComment)
	if err != nil {
		return nil, fmt.Errorf("Summary: answers: %w", err)
	}

	causes, err := pgxutil.QueryRows[Cause](ctx, s.pool, `
		WITH cited AS (
			SELECT sf.file_id, sf.file_name, m.feedback, m.feedback_reason
			FROM kb_answer_feedback m
			CROSS JOIN `+sourceFiles+`
			WHERE m.kb_id = $1::uuid AND m.feedback IS NOT NULL
			  AND `+feedbackAt+` > now() - make_interval(days => $2)
			  AND `+countedChat("m")+`
		)
		SELECT ct.file_id, COALESCE(f.name, MAX(ct.file_name), '') AS file_name,
		       COUNT(*) FILTER (WHERE ct.feedback = 'negative')::int AS negative,
		       COUNT(*) FILTER (WHERE ct.feedback = 'positive')::int AS positive,
		       COUNT(*) FILTER (WHERE ct.feedback_reason = 'outdated')::int AS outdated,
		       f.created_at::timestamptz AS imported_at
		FROM cited ct
		LEFT JOIN files f ON f.id::text = ct.file_id AND f.kb_id = $1::uuid
		GROUP BY ct.file_id, f.name, f.created_at
		HAVING COUNT(*) FILTER (WHERE ct.feedback = 'negative') >= 2
		ORDER BY negative DESC, outdated DESC
		LIMIT 5`, kbID, causesWindowDays)
	if err != nil {
		return nil, fmt.Errorf("Summary: causes: %w", err)
	}
	if causes != nil {
		out.Causes = causes
	}

	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(chats), 0)::bigint,
		       COALESCE(SUM(user_messages::bigint) + SUM(ai_messages::bigint), 0)::bigint
		FROM kb_usage_daily WHERE kb_id = $1::uuid`, kbID).
		Scan(&out.Usage.Chats, &out.Usage.Messages)
	if err != nil {
		return nil, fmt.Errorf("Summary: usage: %w", err)
	}

	err = s.pool.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM kb_answer_feedback m
		WHERE m.kb_id = $1::uuid AND m.feedback = 'negative'
		  AND `+feedbackAt+` > now() - make_interval(days => $2)
		  AND (m.sources IS NULL OR jsonb_typeof(m.sources) <> 'array' OR jsonb_array_length(m.sources) = 0)
		  AND `+countedChat("m"), kbID, causesWindowDays).Scan(&out.Unsupported)
	if err != nil {
		return nil, fmt.Errorf("Summary: unsupported: %w", err)
	}
	return out, nil
}

// The item states the list can filter by.
const (
	StateOpen     = "open"
	StateResolved = "resolved"
	StatePositive = "positive"
	StateAll      = "all"
)

// ValidState reports whether s is a list state.
func ValidState(s string) bool {
	return s == StateOpen || s == StateResolved || s == StatePositive || s == StateAll
}

// ListQuery selects the items of one list page.
type ListQuery struct {
	State string
	// After continues a list: only items after this one in the list's
	// order (newest first, then the item id), so items sharing a timestamp
	// are neither skipped nor repeated across a page boundary.
	After *ItemCursor
	Limit int
	// MaxOpenDays marks open items older than this many days as overdue.
	MaxOpenDays int
}

// ItemCursor is a position in the feedback list: the created_at and the
// prefixed id (Item.ID) of the last item of a page. The list orders and
// continues by both, as the approvals queue and the technical reports page
// by (created_at, id).
type ItemCursor struct {
	CreatedAt time.Time
	ID        string
}

// Encode returns the opaque cursor string.
func (c ItemCursor) Encode() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID))
}

// DecodeItemCursor parses a cursor string; the id must be a valid item id.
func DecodeItemCursor(raw string) (*ItemCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("decode cursor: %w", err)
	}
	at, id, ok := strings.Cut(string(b), "|")
	if !ok {
		return nil, errors.New("decode cursor: malformed")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, fmt.Errorf("decode cursor: %w", err)
	}
	kind, u, ok := splitItemID(id)
	if !ok {
		return nil, errors.New("decode cursor: invalid item id")
	}
	return &ItemCursor{CreatedAt: t, ID: kind + ":" + u}, nil
}

// Item is one feedback item in the owner's list. ID is "a:<message id>" for
// an answer feedback and "r:<rating id>" for a rating; neither leads to the
// person who gave it.
type Item struct {
	ID      string  `json:"id"         db:"id"`
	Kind    string  `json:"kind"       db:"kind"` // "answer" | "rating"
	Rating  *string `json:"rating,omitempty" db:"rating"`
	Stars   *int    `json:"stars,omitempty"  db:"stars"`
	Reason  *string `json:"reason,omitempty" db:"reason"`
	Comment *string `json:"comment,omitempty" db:"comment"`
	// Shared: the giver consented to show question and answer.
	Shared       bool    `json:"shared" db:"shared"`
	ReporterName *string `json:"reporterName,omitempty" db:"reporter_name"`
	// Question is the start of the question, only when Shared.
	Question   *string    `json:"question,omitempty" db:"question"`
	CreatedAt  time.Time  `json:"createdAt" db:"created_at"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty" db:"resolved_at"`
	Resolution *string    `json:"resolution,omitempty" db:"resolution"`
	Open       bool       `json:"open" db:"open"`
	Overdue    bool       `json:"overdue" db:"-"`
}

// ListItems lists one page of the topic's feedback items, newest first and
// by id among equal timestamps (byte order, COLLATE "C", in the ORDER BY and
// the cursor condition alike). next is the cursor of the following page,
// nil on the last one.
func (s *PGStore) ListItems(ctx context.Context, kbID string, q ListQuery) (items []Item, next *ItemCursor, err error) {
	var answerCond, ratingCond string
	switch q.State {
	case StateOpen:
		answerCond, ratingCond = openAnswer, openRating
	case StateResolved:
		answerCond, ratingCond = "m.feedback_resolution_id IS NOT NULL", "r.resolution_id IS NOT NULL"
	case StatePositive:
		answerCond, ratingCond = "m.feedback = 'positive'", "r.stars >= 4"
	default:
		answerCond, ratingCond = "true", "true"
	}
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var afterAt, afterID any
	if q.After != nil {
		afterAt, afterID = q.After.CreatedAt, q.After.ID
	}
	items, err = pgxutil.QueryRows[Item](ctx, s.pool, `
		SELECT * FROM (
			SELECT 'a:' || m.id::text AS id, 'answer' AS kind, m.feedback AS rating,
			       NULL::int AS stars, m.feedback_reason AS reason, m.feedback_comment AS comment,
			       m.feedback_shared AS shared, (`+reporterName+`) AS reporter_name,
			       CASE WHEN m.feedback_shared THEN left(m.question, 300) END AS question,
			       (`+feedbackAt+`)::timestamptz AS created_at,
			       fr.created_at AS resolved_at, fr.action AS resolution,
			       (`+openAnswer+`) AS open
			FROM kb_answer_feedback m
			LEFT JOIN users u ON u.id = m.user_id AND m.feedback_named
			LEFT JOIN kb_feedback_resolutions fr ON fr.id = m.feedback_resolution_id
			WHERE m.kb_id = $1::uuid AND m.feedback IS NOT NULL AND `+countedChat("m")+` AND `+answerCond+`
			UNION ALL
			SELECT 'r:' || r.id::text, 'rating', NULL, r.stars::int, NULL, r.comment, false, NULL, NULL,
			       r.updated_at, fr.created_at, fr.action, (`+openRating+`)
			FROM kb_ratings r
			LEFT JOIN kb_feedback_resolutions fr ON fr.id = r.resolution_id
			WHERE r.kb_id = $1::uuid AND `+countedRater+` AND `+ratingCond+`
		) x
		WHERE ($2::timestamptz IS NULL OR (x.created_at, x.id COLLATE "C") < ($2::timestamptz, $3::text COLLATE "C"))
		ORDER BY x.created_at DESC, x.id COLLATE "C" DESC
		LIMIT $4`, kbID, afterAt, afterID, limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("ListItems: %w", err)
	}
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		next = &ItemCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	cutoff := time.Now().Add(-time.Duration(q.MaxOpenDays) * 24 * time.Hour)
	for i := range items {
		items[i].Overdue = items[i].Open && q.MaxOpenDays > 0 && items[i].CreatedAt.Before(cutoff)
	}
	if items == nil {
		items = []Item{}
	}
	return items, next, nil
}

// CitedFile is one source an answer cited, with how the counted answers
// citing it were rated.
type CitedFile struct {
	Index      int        `json:"index"`
	FileID     string     `json:"fileId"`
	FileName   string     `json:"fileName"`
	Pages      []int      `json:"pages,omitempty"`
	Negative   int        `json:"negative"`
	Positive   int        `json:"positive"`
	ImportedAt *time.Time `json:"importedAt,omitempty"`
}

// ItemDetail is one item with everything the owner may see of it.
type ItemDetail struct {
	Item
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
	// Answer, Sources, RoleID and SettingsVersion are set only for a
	// shared answer feedback.
	Answer          *string     `json:"answer,omitempty"`
	Sources         []CitedFile `json:"sources,omitempty"`
	RoleID          *string     `json:"roleId,omitempty"`
	SettingsVersion *int        `json:"settingsVersion,omitempty"`
	// RelatedOpen are the other open answer items that cite one of the
	// same sources (for "close them too"), newest first and at most
	// MaxResolveItems-1, so the item and all of them fit one resolve call.
	RelatedOpen []string `json:"relatedOpen"`
}

// Detail loads one item.
func (s *PGStore) Detail(ctx context.Context, kbID, itemID string) (*ItemDetail, error) {
	kind, id, ok := splitItemID(itemID)
	if !ok {
		return nil, ErrNotFound
	}
	if kind == "r" {
		return s.ratingDetail(ctx, kbID, id)
	}
	return s.answerDetail(ctx, kbID, id)
}

func (s *PGStore) ratingDetail(ctx context.Context, kbID, id string) (*ItemDetail, error) {
	d := &ItemDetail{RelatedOpen: []string{}}
	var stars int
	err := s.pool.QueryRow(ctx, `
		SELECT r.stars, r.comment, r.updated_at, fr.created_at, fr.action, (`+openRating+`)
		FROM kb_ratings r
		LEFT JOIN kb_feedback_resolutions fr ON fr.id = r.resolution_id
		WHERE r.kb_id = $1::uuid AND r.id = $2::uuid AND `+countedRater, kbID, id).
		Scan(&stars, &d.Comment, &d.CreatedAt, &d.ResolvedAt, &d.Resolution, &d.Open)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("Detail: rating: %w", err)
	}
	d.ID, d.Kind, d.Stars = "r:"+id, "rating", &stars
	return d, nil
}

// citedSource is the part of a stored chat source the detail shows.
type citedSource struct {
	Index    int    `json:"index"`
	FileID   string `json:"fileId"`
	FileName string `json:"fileName"`
	Pages    []int  `json:"pages"`
}

func (s *PGStore) answerDetail(ctx context.Context, kbID, id string) (*ItemDetail, error) {
	d := &ItemDetail{RelatedOpen: []string{}}
	var (
		rating           string
		answer, question *string
		sourcesRaw       []byte
		roleID           *string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT m.feedback, m.feedback_reason, m.feedback_comment, m.feedback_shared,
		       (`+feedbackAt+`)::timestamptz, fr.created_at, fr.action, (`+openAnswer+`),
		       m.answer, m.question, m.sources, m.role_id, `+reporterName+`,
		       s.payload - 'messages'
		FROM kb_answer_feedback m
		LEFT JOIN users u ON u.id = m.user_id AND m.feedback_named
		LEFT JOIN kb_feedback_resolutions fr ON fr.id = m.feedback_resolution_id
		LEFT JOIN kb_feedback_snapshots s ON s.message_id = m.id AND NOT s.technical
		WHERE m.kb_id = $1::uuid AND m.id = $2::uuid AND m.feedback IS NOT NULL AND `+countedChat("m"),
		kbID, id).Scan(&rating, &d.Reason, &d.Comment, &d.Shared, &d.CreatedAt, &d.ResolvedAt,
		&d.Resolution, &d.Open, &answer, &question, &sourcesRaw, &roleID, &d.ReporterName, &d.Snapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("Detail: answer: %w", err)
	}
	d.ID, d.Kind, d.Rating = "a:"+id, "answer", &rating

	var sources []citedSource
	if len(sourcesRaw) > 0 {
		// A sources column that does not decode as a list of chat sources
		// (an older shape) just shows no sources.
		_ = json.Unmarshal(sourcesRaw, &sources)
	}
	fileIDs := make([]string, 0, len(sources))
	seen := map[string]bool{}
	for _, src := range sources {
		if src.FileID != "" && !seen[src.FileID] {
			seen[src.FileID] = true
			fileIDs = append(fileIDs, src.FileID)
		}
	}

	if len(fileIDs) > 0 {
		related, err := pgxutil.QueryRows[struct {
			ID string `db:"id"`
		}](ctx, s.pool, `
			SELECT 'a:' || m.id::text AS id
			FROM kb_answer_feedback m
			CROSS JOIN `+sourceFiles+`
			WHERE m.kb_id = $1::uuid AND m.feedback IS NOT NULL AND `+openAnswer+`
			  AND `+countedChat("m")+` AND m.id <> $2::uuid AND sf.file_id = ANY($3::text[])
			GROUP BY m.id
			ORDER BY MAX(m.created_at) DESC, m.id
			LIMIT $4`,
			kbID, id, fileIDs, MaxResolveItems-1)
		if err != nil {
			return nil, fmt.Errorf("Detail: related: %w", err)
		}
		for _, r := range related {
			d.RelatedOpen = append(d.RelatedOpen, r.ID)
		}
	}

	if !d.Shared {
		return d, nil
	}
	d.Question, d.Answer, d.RoleID = question, answer, roleID
	if len(d.Snapshot) > 0 {
		return d, nil
	}

	var version int
	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(number), 0) FROM kb_settings_versions
		WHERE kb_id = $1::uuid AND created_at <= $2`, kbID, d.CreatedAt).Scan(&version)
	if err != nil {
		return nil, fmt.Errorf("Detail: settings version: %w", err)
	}
	if version > 0 {
		d.SettingsVersion = &version
	}

	type fileStat struct {
		FileID     string     `db:"file_id"`
		Negative   int        `db:"negative"`
		Positive   int        `db:"positive"`
		ImportedAt *time.Time `db:"imported_at"`
	}
	stats := map[string]fileStat{}
	if len(fileIDs) > 0 {
		rows, err := pgxutil.QueryRows[fileStat](ctx, s.pool, `
			SELECT sf.file_id,
			       COUNT(*) FILTER (WHERE m.feedback = 'negative')::int AS negative,
			       COUNT(*) FILTER (WHERE m.feedback = 'positive')::int AS positive,
			       MAX(f.created_at)::timestamptz AS imported_at
			FROM kb_answer_feedback m
			CROSS JOIN `+sourceFiles+`
			LEFT JOIN files f ON f.id::text = sf.file_id AND f.kb_id = $1::uuid
			WHERE m.kb_id = $1::uuid AND m.feedback IS NOT NULL AND `+countedChat("m")+`
			  AND sf.file_id = ANY($2::text[])
			GROUP BY sf.file_id`, kbID, fileIDs)
		if err != nil {
			return nil, fmt.Errorf("Detail: file stats: %w", err)
		}
		for _, r := range rows {
			stats[r.FileID] = r
		}
	}
	d.Sources = make([]CitedFile, 0, len(sources))
	for _, src := range sources {
		st := stats[src.FileID]
		d.Sources = append(d.Sources, CitedFile{
			Index: src.Index, FileID: src.FileID, FileName: src.FileName, Pages: src.Pages,
			Negative: st.Negative, Positive: st.Positive, ImportedAt: st.ImportedAt,
		})
	}
	return d, nil
}

// Resolution actions.
var resolutionActions = map[string]bool{
	"source_updated": true, "rule_added": true, "start_page_changed": true, "no_change": true, "other": true,
}

// ValidAction reports whether a is a resolution action.
func ValidAction(a string) bool { return resolutionActions[a] }

// ResolveInput closes one or more items.
type ResolveInput struct {
	ItemIDs []string
	Action  string
	Note    string
	Notify  bool
}

// ResolveResult tells the caller whom to notify.
type ResolveResult struct {
	Resolved int
	// Givers are the people whose feedback was closed (distinct).
	Givers []string
}

// Resolve closes the items in one transaction. Items of other topics, that
// do not count or that are already resolved (another admin, a stale view)
// are skipped, so a resolution never overwrites an earlier one or notifies
// a giver twice; none at all is ErrNotFound.
func (s *PGStore) Resolve(ctx context.Context, kbID, actorID string, in ResolveInput) (*ResolveResult, error) {
	var answerIDs, ratingIDs []string
	for _, id := range in.ItemIDs {
		kind, raw, ok := splitItemID(id)
		if !ok {
			continue
		}
		if kind == "a" {
			answerIDs = append(answerIDs, raw)
		} else {
			ratingIDs = append(ratingIDs, raw)
		}
	}
	if len(answerIDs) == 0 && len(ratingIDs) == 0 {
		return nil, ErrNotFound
	}
	res := &ResolveResult{}
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var note any
		if strings.TrimSpace(in.Note) != "" {
			note = strings.TrimSpace(in.Note)
		}
		var resID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO kb_feedback_resolutions (kb_id, resolved_by, action, note, notified)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5) RETURNING id::text`,
			kbID, actorID, in.Action, note, in.Notify).Scan(&resID); err != nil {
			return fmt.Errorf("insert resolution: %w", err)
		}
		givers := map[string]bool{}
		collect := func(rows pgx.Rows) error {
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			res.Resolved += len(ids)
			for _, id := range ids {
				if id != "" {
					givers[id] = true
				}
			}
			return nil
		}
		if len(answerIDs) > 0 {
			// A submission locks the live message before changing its copy. Use
			// the same lock order so a resolution sees one version of the item.
			if _, err := tx.Exec(ctx, `
				SELECT m.id FROM messages m JOIN chats c ON c.id = m.chat_id
				WHERE c.kb_id = $1 AND m.id = ANY($2::uuid[]) ORDER BY m.id FOR UPDATE OF m`, kbID, answerIDs); err != nil {
				return fmt.Errorf("lock feedback answers: %w", err)
			}
			rows, err := tx.Query(ctx, `
				UPDATE messages m SET feedback_resolution_id = $3::uuid
				FROM chats c
				WHERE m.chat_id = c.id AND m.id IN (
					SELECT m.id FROM kb_answer_feedback m
					WHERE m.kb_id = $1::uuid AND m.id = ANY($2::uuid[]) AND `+countedChat("m")+`
					  AND NOT EXISTS (SELECT 1 FROM kb_feedback_snapshots s WHERE s.message_id = m.id AND NOT s.technical))
				  AND m.feedback_reason IS DISTINCT FROM 'technical'
				  AND m.feedback_resolution_id IS NULL
				RETURNING c.user_id::text`, kbID, answerIDs, resID)
			if err != nil {
				return fmt.Errorf("resolve answers: %w", err)
			}
			if err := collect(rows); err != nil {
				return fmt.Errorf("resolve answers: %w", err)
			}
		}
		if len(answerIDs) > 0 {
			rows, err := tx.Query(ctx, `
				UPDATE kb_feedback_snapshots s SET resolution_id = $3::uuid
				WHERE NOT s.technical AND s.resolution_id IS NULL AND s.message_id IN (
					SELECT m.id FROM kb_answer_feedback m
					WHERE m.kb_id = $1::uuid AND m.id = ANY($2::uuid[]) AND `+countedChat("m")+`)
				RETURNING COALESCE(s.user_id::text, '')`, kbID, answerIDs, resID)
			if err != nil {
				return fmt.Errorf("resolve copied answers: %w", err)
			}
			if err := collect(rows); err != nil {
				return fmt.Errorf("resolve copied answers: %w", err)
			}
		}
		if len(ratingIDs) > 0 {
			rows, err := tx.Query(ctx, `
				UPDATE kb_ratings r SET resolution_id = $3::uuid
				WHERE r.kb_id = $1::uuid AND r.id = ANY($2::uuid[]) AND `+countedRater+`
				  AND r.resolution_id IS NULL
				RETURNING r.user_id::text`, kbID, ratingIDs, resID)
			if err != nil {
				return fmt.Errorf("resolve ratings: %w", err)
			}
			if err := collect(rows); err != nil {
				return fmt.Errorf("resolve ratings: %w", err)
			}
		}
		if res.Resolved == 0 {
			return ErrNotFound
		}
		for id := range givers {
			res.Givers = append(res.Givers, id)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("Resolve: %w", err)
	}
	return res, nil
}

// MyRating is the caller's own rating of a topic and what the rating prompt
// needs to decide whether to ask.
type MyRating struct {
	Stars     *int       `json:"stars,omitempty"`
	Comment   *string    `json:"comment,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	// Current is true while the rating counts: changed within
	// Thresholds.RatingMaxAgeDays. An older one is shown as the start of a
	// new rating; the topic's summary and reminders treat its author as
	// unrated.
	Current bool `json:"current"`
	// ChatCount is the number of the caller's own chats in the topic
	// (previews not included).
	ChatCount int `json:"chatCount"`
	// Counts is false for the people who run the topic (effective role
	// admin or owner): their rating does not count, so the prompt does not
	// ask them.
	Counts bool `json:"counts"`
	// JoinRequired is true on a published public topic the caller has not
	// joined (kbaccess.RequiresJoin): they cannot rate it before joining.
	JoinRequired bool `json:"joinRequired,omitempty"`
	// NotPublishedReadOnly is true for a self-joined reader of a staged
	// public topic (kbaccess.StagedReadOnly): they cannot rate it until it
	// is published again.
	NotPublishedReadOnly bool `json:"notPublishedReadOnly,omitempty"`
}

// joinRequiredSQL mirrors kbaccess.RequiresJoin for the user whose id is the
// SQL expression userID: a published public topic without an active
// kb_members row of theirs.
func joinRequiredSQL(kbID, userID string) string {
	return `EXISTS (SELECT 1 FROM knowledge_bases jk WHERE jk.id = ` + kbID + `
		AND jk.visibility = 'public' AND jk.is_published
		AND NOT EXISTS (SELECT 1 FROM kb_members jm WHERE jm.kb_id = jk.id AND jm.user_id = ` + userID + `
		                AND ` + kbaccess.ActiveMemberSQL("jm") + `))`
}

// stagedReadOnlySQL mirrors kbaccess.StagedReadOnly for the user whose id is
// the SQL expression userID: an active self-joined view row on a staged
// public topic, for someone who is no system admin. An explicit grant clears
// joined_public, so the row's role is view.
func stagedReadOnlySQL(kbID, userID string) string {
	return `EXISTS (SELECT 1 FROM knowledge_bases sk
		JOIN kb_members sm ON sm.kb_id = sk.id AND sm.user_id = ` + userID + `
		     AND sm.joined_public AND sm.role = 'view' AND ` + kbaccess.ActiveMemberSQL("sm") + `
		JOIN users su ON su.id = sm.user_id AND su.role NOT IN ('admin', 'superadmin')
		WHERE sk.id = ` + kbID + ` AND sk.visibility = 'public' AND NOT sk.is_published)`
}

// GetRating loads userID's rating of the topic. maxAgeDays is
// Thresholds.RatingMaxAgeDays, the age up to which a rating is current.
func (s *PGStore) GetRating(ctx context.Context, kbID, userID string, maxAgeDays int) (*MyRating, error) {
	out := &MyRating{}
	err := s.pool.QueryRow(ctx, `
		SELECT r.stars::int, r.comment, r.updated_at,
		       COALESCE(r.updated_at > now() - make_interval(days => $3), false),
		       (SELECT COUNT(*)::int FROM chats c
		        WHERE c.kb_id = $1::uuid AND c.user_id = $2::uuid AND c.preview_role IS NULL),
		       `+CountsSQL("$1::uuid", "$2::uuid")+`,
		       `+joinRequiredSQL("$1::uuid", "$2::uuid")+`,
		       `+stagedReadOnlySQL("$1::uuid", "$2::uuid")+`
		FROM (SELECT 1) one
		LEFT JOIN kb_ratings r ON r.kb_id = $1::uuid AND r.user_id = $2::uuid`, kbID, userID, maxAgeDays).
		Scan(&out.Stars, &out.Comment, &out.UpdatedAt, &out.Current, &out.ChatCount, &out.Counts, &out.JoinRequired,
			&out.NotPublishedReadOnly)
	if err != nil {
		return nil, fmt.Errorf("GetRating: %w", err)
	}
	return out, nil
}

// mayRateSQL is the condition under which the user whose id is the SQL
// expression userID may rate the topic kbID: an own chat in it (previews
// not counted), on a published public topic a membership, and on a staged
// one no self-join (the use rule of kbaccess.RequireKBUse). The handler
// explains a refusal from MyRating.
func mayRateSQL(kbID, userID string) string {
	return `EXISTS (SELECT 1 FROM chats uc WHERE uc.kb_id = ` + kbID + ` AND uc.user_id = ` + userID + `
		AND uc.preview_role IS NULL) AND NOT ` + joinRequiredSQL(kbID, userID) + `
		AND NOT ` + stagedReadOnlySQL(kbID, userID)
}

// RateIfAllowed stores userID's rating in one statement with the check that
// userID may rate (mayRateSQL), so a change between check and write cannot
// slip a rating through. A changed rating is open again. It reports whether
// the rating was stored.
func (s *PGStore) RateIfAllowed(ctx context.Context, kbID, userID string, stars int, comment *string) (bool, error) {
	var c any
	if comment != nil && strings.TrimSpace(*comment) != "" {
		c = strings.TrimSpace(*comment)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO kb_ratings (kb_id, user_id, stars, comment)
		SELECT $1::uuid, $2::uuid, $3, $4
		WHERE `+mayRateSQL("$1::uuid", "$2::uuid")+`
		ON CONFLICT (kb_id, user_id) DO UPDATE
		SET stars = EXCLUDED.stars, comment = EXCLUDED.comment,
		    resolution_id = NULL, updated_at = now()`, kbID, userID, stars, c)
	if err != nil {
		return false, fmt.Errorf("RateIfAllowed: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// DeleteRating removes userID's rating; none is not an error.
func (s *PGStore) DeleteRating(ctx context.Context, kbID, userID string) error {
	if _, err := s.pool.Exec(ctx,
		`DELETE FROM kb_ratings WHERE kb_id = $1::uuid AND user_id = $2::uuid`, kbID, userID); err != nil {
		return fmt.Errorf("DeleteRating: %w", err)
	}
	return nil
}

// MarkReminded records that the members were asked to rate now. It fails
// with ErrTooSoon (and returns when the next reminder is possible) when the
// last one is less than RemindInterval ago.
func (s *PGStore) MarkReminded(ctx context.Context, kbID string) (time.Time, error) {
	var last *time.Time
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`SELECT rating_reminded_at FROM knowledge_bases WHERE id = $1::uuid FOR UPDATE`, kbID).
			Scan(&last); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("load: %w", err)
		}
		if last != nil && time.Since(*last) < RemindInterval {
			return ErrTooSoon
		}
		_, err := tx.Exec(ctx,
			`UPDATE knowledge_bases SET rating_reminded_at = now() WHERE id = $1::uuid`, kbID)
		return err
	})
	switch {
	case errors.Is(err, ErrTooSoon):
		return last.Add(RemindInterval), ErrTooSoon
	case errors.Is(err, ErrNotFound):
		return time.Time{}, ErrNotFound
	case err != nil:
		return time.Time{}, fmt.Errorf("MarkReminded: %w", err)
	}
	return time.Now().Add(RemindInterval), nil
}

// UnratedUsers lists the people whose rating would count, who chatted in
// the topic, may rate it (joined, on a published public topic; no self-join
// of a staged one) and have no
// current rating of it: none, or one older than
// maxAgeDays (Thresholds.RatingMaxAgeDays), which no longer counts either.
func (s *PGStore) UnratedUsers(ctx context.Context, kbID string, maxAgeDays int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT c.user_id::text
		FROM chats c
		WHERE c.kb_id = $1::uuid AND `+countedChat("c")+`
		  AND NOT `+joinRequiredSQL("c.kb_id", "c.user_id")+`
		  AND NOT `+stagedReadOnlySQL("c.kb_id", "c.user_id")+`
		  AND NOT EXISTS (SELECT 1 FROM kb_ratings r WHERE r.kb_id = c.kb_id AND r.user_id = c.user_id
		                    AND r.updated_at > now() - make_interval(days => $2))`, kbID, maxAgeDays)
	if err != nil {
		return nil, fmt.Errorf("UnratedUsers: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("UnratedUsers: %w", err)
	}
	return ids, nil
}

// FeedbackCounts reports whether userID's feedback on the topic counts (not
// someone who runs it, see countedChat).
func (s *PGStore) FeedbackCounts(ctx context.Context, kbID, userID string) (bool, error) {
	var counted bool
	err := s.pool.QueryRow(ctx, `SELECT `+CountsSQL("$1::uuid", "$2::uuid"), kbID, userID).Scan(&counted)
	if err != nil {
		return false, fmt.Errorf("FeedbackCounts: %w", err)
	}
	return counted, nil
}

// splitItemID splits "a:<uuid>" / "r:<uuid>" into kind and a canonical
// uuid; ok is false for anything else.
func splitItemID(id string) (kind, raw string, ok bool) {
	k, v, found := strings.Cut(id, ":")
	if !found || (k != "a" && k != "r") {
		return "", "", false
	}
	u, err := parseUUID(v)
	if err != nil {
		return "", "", false
	}
	return k, u, true
}
