// Package libscreen screens a library file for prompt injection once and
// keeps the verdict with the file (user_files.injection_flag /
// injection_detail, migration 0120), so every path that reads the file —
// topic ingest of a library copy, chat attachments, library chat, the
// publish screen — reads the same verdict instead of screening again
// (Atlas#246). Like the topic screen it is a flag, never a filter.
//
// It also owns the two screen settings (ingest_screening_enabled,
// ingest_screening_window_runes), which internal/processor and
// internal/chat both read; processor cannot be imported by chat.
package libscreen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/promptsafety"
)

// SiteConfigReader reads one site_config value (nil when unset).
type SiteConfigReader interface {
	GetSiteConfigValue(ctx context.Context, key string) (*string, error)
}

// Enabled reports the ingest_screening_enabled kill switch. Default ON — the
// screen is a flag, not a filter, so the safe default is "tell me"; only an
// explicit "false"/"0" turns it off.
func Enabled(ctx context.Context, reader SiteConfigReader) bool {
	if reader == nil {
		return true
	}
	val, err := reader.GetSiteConfigValue(ctx, "ingest_screening_enabled")
	if err != nil {
		logctx.From(ctx).Warn("libscreen: failed to read site config",
			"key", "ingest_screening_enabled", "error", err)
		return true
	}
	if val == nil {
		return true
	}
	switch strings.TrimSpace(*val) {
	case "false", "0":
		return false
	default:
		return true
	}
}

const (
	windowDefault = 600
	windowMin     = 100
	windowMax     = 5000
)

// WindowRunes sizes the sliding window the screen matches in
// (ingest_screening_window_runes, default 600, clamped to [100, 5000]).
// Clamped rather than rejected: an out-of-range value must not silently
// disable screening, and a window below the longest pattern would do exactly
// that. An unparseable value falls back to the default.
func WindowRunes(ctx context.Context, reader SiteConfigReader) int {
	if reader == nil {
		return windowDefault
	}
	val, err := reader.GetSiteConfigValue(ctx, "ingest_screening_window_runes")
	if err != nil || val == nil {
		return windowDefault
	}
	n, convErr := strconv.Atoi(strings.TrimSpace(*val))
	if convErr != nil {
		logctx.From(ctx).Warn("libscreen: invalid site config value; using default",
			"key", "ingest_screening_window_runes", "default", windowDefault)
		return windowDefault
	}
	return min(max(n, windowMin), windowMax)
}

// RulesVersion names the screen a stored library verdict came from. Bump it
// when promptsafety's screen rules change what they find: every library
// file is then screened again on its next read, and a verdict of an older
// version counts as none.
const RulesVersion = 1

// CurrentVerdictSQL is a SQL boolean over the injection_detail column col:
// true when a verdict of the current RulesVersion is stored, as
// LibraryVerdict reads it. Readers that skip screening on a stored verdict
// select it, so a version bump screens their files again.
func CurrentVerdictSQL(col string) string {
	return fmt.Sprintf(`COALESCE(%s->'rules_version' = '%d'::jsonb, false)`, col, RulesVersion)
}

// hitDetail is the detail of a hit: the Finding, flat, plus screened_at and
// the rules version.
type hitDetail struct {
	promptsafety.Finding
	ScreenedAt   time.Time `json:"screened_at"`
	RulesVersion int       `json:"rules_version"`
}

// cleanDetail is the detail of a clean pass: the timestamp and the rules
// version, no rule, so "clean" and "never screened" (NULL) stay apart.
type cleanDetail struct {
	ScreenedAt   time.Time `json:"screened_at"`
	RulesVersion int       `json:"rules_version"`
}

// Screen runs the screen over text and returns the verdict and its detail in
// the persisted shape (files.injection_detail, user_files.injection_detail).
func Screen(text string, windowRunes int, now time.Time) (flag bool, finding promptsafety.Finding, detail []byte, err error) {
	finding, hit := promptsafety.ScreenText(text, windowRunes)
	if hit {
		detail, err = json.Marshal(hitDetail{Finding: finding, ScreenedAt: now.UTC(), RulesVersion: RulesVersion})
	} else {
		detail, err = json.Marshal(cleanDetail{ScreenedAt: now.UTC(), RulesVersion: RulesVersion})
	}
	return hit, finding, detail, err
}

// Verdict is a library file's stored verdict.
type Verdict struct {
	Screened bool            // a verdict of the current RulesVersion is stored
	Flag     bool            // the screen hit
	Detail   json.RawMessage // the persisted detail; nil when not screened
}

// Store keeps the verdicts. PGStore implements it.
type Store interface {
	// LibraryVerdict returns the file's stored verdict (zero Verdict for a
	// missing file).
	LibraryVerdict(ctx context.Context, userFileID string) (Verdict, error)
	// RecordLibraryVerdict stores the verdict unless one is stored already,
	// and returns whichever is stored afterwards.
	RecordLibraryVerdict(ctx context.Context, userFileID string, flag bool, detail []byte) (Verdict, error)
}

// Ensure returns the library file's verdict, screening text first when none
// of the current RulesVersion is stored: once per file, whichever path
// parses it first. text must be the file's complete parsed text — not a
// degraded parse, not chunk text — and a blank text records nothing (a clean
// verdict would claim a check that never happened).
func Ensure(ctx context.Context, store Store, reader SiteConfigReader, userFileID, text string) (Verdict, error) {
	v, err := store.LibraryVerdict(ctx, userFileID)
	if err != nil || v.Screened || strings.TrimSpace(text) == "" {
		return v, err
	}
	flag, _, detail, err := Screen(text, WindowRunes(ctx, reader), time.Now())
	if err != nil {
		return Verdict{}, fmt.Errorf("libscreen: marshal detail: %w", err)
	}
	return store.RecordLibraryVerdict(ctx, userFileID, flag, detail)
}

// PGStore is the Postgres-backed Store.
type PGStore struct{ pool *pgxpool.Pool }

// NewStore wraps pool.
func NewStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// LibraryVerdict implements Store.
func (s *PGStore) LibraryVerdict(ctx context.Context, userFileID string) (Verdict, error) {
	if _, err := uuid.Parse(userFileID); err != nil {
		return Verdict{}, nil
	}
	var v Verdict
	var detail []byte
	err := s.pool.QueryRow(ctx,
		`SELECT injection_flag, injection_detail FROM user_files WHERE id = $1::uuid`, userFileID).Scan(&v.Flag, &detail)
	if errors.Is(err, pgx.ErrNoRows) {
		return Verdict{}, nil
	}
	if err != nil {
		return Verdict{}, fmt.Errorf("libscreen: read verdict: %w", err)
	}
	v.Screened, v.Detail = detail != nil && detailVersion(detail) == RulesVersion, detail
	if !v.Screened {
		return Verdict{}, nil
	}
	return v, nil
}

// detailVersion reads a stored detail's rules version (0 when absent).
func detailVersion(detail []byte) int {
	var d struct {
		RulesVersion int `json:"rules_version"`
	}
	_ = json.Unmarshal(detail, &d)
	return d.RulesVersion
}

// RecordLibraryVerdict implements Store. The write is conditional on no
// verdict of the current RulesVersion being stored, so two paths parsing the
// file at once keep the first, and an older version's verdict is replaced.
func (s *PGStore) RecordLibraryVerdict(ctx context.Context, userFileID string, flag bool, detail []byte) (Verdict, error) {
	if _, err := uuid.Parse(userFileID); err != nil {
		return Verdict{}, nil
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE user_files SET injection_flag = $2, injection_detail = $3::jsonb
		WHERE id = $1::uuid
		  AND (injection_detail IS NULL OR COALESCE((injection_detail->>'rules_version')::int, 0) <> $4::int)`,
		userFileID, flag, detail, RulesVersion); err != nil {
		return Verdict{}, fmt.Errorf("libscreen: record verdict: %w", err)
	}
	return s.LibraryVerdict(ctx, userFileID)
}
