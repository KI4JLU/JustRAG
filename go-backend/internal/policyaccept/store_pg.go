// Package policyaccept records which version of the usage policy (AI-use
// notice, terms of use, privacy policy) each user accepted.
//
// The version to accept is the global-only site_config key
// policy_acceptance_version; empty means no acceptance is asked for. The web
// app shows the notice until the signed-in user has accepted the current
// version. The backend stores acceptances and reports the state; it does not
// refuse other requests from users who have not accepted — API keys,
// /owui and MCP clients act for a key owner who never sees the notice.
package policyaccept

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store is the acceptance data layer. PGStore is its only implementation.
type Store interface {
	// Snapshot reads the stored VersionKey and ChangeNoteKey values and all
	// of userID's acceptances in one statement, so the three agree with each
	// other even while an admin saves a new version or the user accepts in
	// another tab.
	Snapshot(ctx context.Context, userID string) (Snapshot, error)
	// Accept records userID's acceptance of version and returns its time,
	// but only while version is the current VersionKey value; otherwise it
	// returns ErrVersionChanged and stores nothing. Idempotent: a repeat keeps
	// and returns the first acceptance time.
	Accept(ctx context.Context, userID, version string) (time.Time, error)
}

// Acceptance is one stored acceptance: the version and when it was accepted.
type Acceptance struct {
	Version    string
	AcceptedAt time.Time
}

// Snapshot is the raw state Store.Snapshot reads. Version and Note are the
// stored site_config values (nil when unset); Acceptances are newest first.
type Snapshot struct {
	Version     *string
	Note        *string
	Acceptances []Acceptance
}

// ErrVersionChanged is returned by Store.Accept when the version is not the
// current one (or the notice is off).
var ErrVersionChanged = errors.New("policyaccept: version is not the current one")

// PGStore is the Postgres-backed Store.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a PGStore over the main pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

var _ Store = (*PGStore)(nil)

// Snapshot implements Store. A user has one row per version they ever
// accepted, a handful at most, all found through the primary key's user_id
// prefix.
func (s *PGStore) Snapshot(ctx context.Context, userID string) (Snapshot, error) {
	var (
		snap     Snapshot
		versions []string
		times    []time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT value FROM site_configs WHERE key = $2),
			(SELECT value FROM site_configs WHERE key = $3),
			COALESCE(array_agg(policy_version ORDER BY accepted_at DESC, policy_version DESC), '{}'),
			COALESCE(array_agg(accepted_at ORDER BY accepted_at DESC, policy_version DESC), '{}')
		FROM user_policy_acceptances
		WHERE user_id = $1::uuid`, userID, VersionKey, ChangeNoteKey).
		Scan(&snap.Version, &snap.Note, &versions, &times)
	if err != nil {
		return Snapshot{}, fmt.Errorf("Snapshot: %w", err)
	}
	for i, v := range versions {
		snap.Acceptances = append(snap.Acceptances, Acceptance{Version: v, AcceptedAt: times[i]})
	}
	return snap, nil
}

// Accept implements Store. The current version is read in the same
// transaction as the insert, with a share lock on its site_configs row: an
// admin saving a new version (an upsert of that row) waits until the
// acceptance is committed, so no acceptance is recorded for a version that
// was replaced before it. The insert and the read-back are two statements:
// in one statement the read could not see a row a concurrent request
// committed after the statement's snapshot, and would return nothing.
func (s *PGStore) Accept(ctx context.Context, userID, version string) (time.Time, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("Accept: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit

	var raw *string
	err = tx.QueryRow(ctx, `SELECT value FROM site_configs WHERE key = $1 FOR SHARE`, VersionKey).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, fmt.Errorf("Accept: read %s: %w", VersionKey, err)
	}
	if current := normalizeVersion(raw); current == "" || current != version {
		return time.Time{}, ErrVersionChanged
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_policy_acceptances (user_id, policy_version)
		VALUES ($1::uuid, $2)
		ON CONFLICT (user_id, policy_version) DO NOTHING`, userID, version); err != nil {
		return time.Time{}, fmt.Errorf("Accept: insert: %w", err)
	}
	var at time.Time
	if err := tx.QueryRow(ctx, `
		SELECT accepted_at FROM user_policy_acceptances
		WHERE user_id = $1::uuid AND policy_version = $2`, userID, version).Scan(&at); err != nil {
		return time.Time{}, fmt.Errorf("Accept: read back: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, fmt.Errorf("Accept: commit: %w", err)
	}
	return at, nil
}
