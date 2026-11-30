// Package libfacts records cheap facts about a library file when it is
// parsed (user_files.token_count / page_count / summary, migration 0115,
// Atlas#244): how many tokens its parsed text has, how many pages a
// paginated format has, and a short summary. A listing reads them without
// parsing the file again. Missing facts are filled on the next parse; there
// is no bulk backfill.
package libfacts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/parser"
)

// Missing says which facts a library file still lacks.
type Missing struct {
	Counts  bool // token_count or page_count is NULL
	Summary bool // summary is NULL
}

// Store keeps the facts. PGStore implements it.
type Store interface {
	// MissingFacts reports what the file lacks (nothing for a missing file).
	MissingFacts(ctx context.Context, userFileID string) (Missing, error)
	// RecordCounts fills the token and page counts where they are NULL, each
	// on its own (a text-only parse leaves pages for a later paginated one);
	// pages <= 0 leaves page_count as it is.
	RecordCounts(ctx context.Context, userFileID string, tokens, pages int) error
	// RecordSummary stores the summary where none is stored.
	RecordSummary(ctx context.Context, userFileID, summary string) error
}

// Pages is the page count of a paginated parse — its highest page number,
// since a parser leaves blank pages out — and 0 for an unpaginated one.
func Pages(res *parser.ParseResult) int {
	if res == nil {
		return 0
	}
	n := 0
	for _, pg := range res.Pages {
		n = max(n, pg.PageNumber)
	}
	return n
}

// Text is the parse's full text: Text, or the pages joined in order.
func Text(res *parser.ParseResult) string {
	if res == nil {
		return ""
	}
	if res.Text != "" || len(res.Pages) == 0 {
		return res.Text
	}
	parts := make([]string, 0, len(res.Pages))
	for _, pg := range res.Pages {
		parts = append(parts, pg.Text)
	}
	return strings.Join(parts, "\n\n")
}

// RecordCountsIfMissing stores the token and page counts of res when the file
// has none. A degraded or empty parse records nothing: it may miss text a
// complete parse has. countTokens is the cl100k estimate the chat budget
// uses (chat.CountTokensApprox).
func RecordCountsIfMissing(ctx context.Context, store Store, userFileID string, res *parser.ParseResult, missing Missing, countTokens func(string) int) error {
	if !missing.Counts || res == nil || res.Degraded {
		return nil
	}
	text := Text(res)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return store.RecordCounts(ctx, userFileID, countTokens(text), Pages(res))
}

// SummaryExcerptRunes bounds the text a summary is written from: the start
// of the document, in document order.
const SummaryExcerptRunes = 12000

// Excerpt is the start of text, cut on a rune boundary at max runes.
func Excerpt(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	n := 0
	for i := range text {
		if n == max {
			return text[:i]
		}
		n++
	}
	return text
}

// PGStore is the Postgres-backed Store.
type PGStore struct{ pool *pgxpool.Pool }

// NewStore wraps pool.
func NewStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// MissingFacts implements Store.
func (s *PGStore) MissingFacts(ctx context.Context, userFileID string) (Missing, error) {
	if _, err := uuid.Parse(userFileID); err != nil {
		return Missing{}, nil
	}
	var m Missing
	err := s.pool.QueryRow(ctx,
		`SELECT token_count IS NULL OR page_count IS NULL, summary IS NULL FROM user_files WHERE id = $1::uuid`, userFileID).Scan(&m.Counts, &m.Summary)
	if errors.Is(err, pgx.ErrNoRows) {
		return Missing{}, nil
	}
	if err != nil {
		return Missing{}, fmt.Errorf("libfacts: missing facts: %w", err)
	}
	return m, nil
}

// RecordCounts implements Store.
func (s *PGStore) RecordCounts(ctx context.Context, userFileID string, tokens, pages int) error {
	if _, err := uuid.Parse(userFileID); err != nil {
		return nil
	}
	var pageArg any
	if pages > 0 {
		pageArg = pages
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE user_files
		SET token_count = COALESCE(token_count, $2), page_count = COALESCE(page_count, $3::int)
		WHERE id = $1::uuid AND (token_count IS NULL OR (page_count IS NULL AND $3::int IS NOT NULL))`,
		userFileID, tokens, pageArg); err != nil {
		return fmt.Errorf("libfacts: record counts: %w", err)
	}
	return nil
}

// RecordSummary implements Store.
func (s *PGStore) RecordSummary(ctx context.Context, userFileID, summary string) error {
	if _, err := uuid.Parse(userFileID); err != nil {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE user_files SET summary = $2 WHERE id = $1::uuid AND summary IS NULL`, userFileID, summary); err != nil {
		return fmt.Errorf("libfacts: record summary: %w", err)
	}
	return nil
}
