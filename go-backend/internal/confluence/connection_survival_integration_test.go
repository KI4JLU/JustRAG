//go:build integration

// Sources outlive their connection (Atlas#289, migration 0130). Requires a
// live main Postgres with 0130 applied; skipped when DB_* env is unset (see
// published_at_integration_test.go for the env note).

package confluence_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/confluence"
)

func seedUser(t *testing.T, pool *pgxpool.Pool, label string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash) VALUES ($1, 'x') RETURNING id::text`,
		fmt.Sprintf("confluence-survival-%s-%d", label, time.Now().UnixNano())).Scan(&id); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id) }) //nolint:errcheck
	return id
}

func seedKB(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, visibility) VALUES ('confluence-survival', 'public')
		RETURNING id::text`).Scan(&id); err != nil {
		t.Fatalf("seed kb: %v", err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, id) }) //nolint:errcheck
	return id
}

// seedSourceWithFile creates user → connection → source (through the store, so
// owner_user_id is set the way production sets it) → one page file.
func seedSourceWithFile(t *testing.T, store *confluence.PGStore, kbID, userID string) (conn *confluence.ConfluenceConnectionRow, source *confluence.ConfluenceSourceRow) {
	t.Helper()
	ctx := context.Background()
	conn, err := store.CreateConfluenceConnection(ctx, userID, "enc", nil)
	if err != nil {
		t.Fatalf("CreateConfluenceConnection: %v", err)
	}
	source, err = store.CreateConfluenceSource(ctx, kbID, conn.ID, "ENG", nil, nil, false, "manual")
	if err != nil {
		t.Fatalf("CreateConfluenceSource: %v", err)
	}
	if _, err := store.CreateConfluenceFile(ctx, confluence.CreateConfluenceFileData{
		KbID: kbID, Name: "page.md", Type: "text/markdown", Size: 4, Origin: "confluence",
		StoragePath: "confluence/survival.md", ConfluenceSourceID: source.ID, ConfluencePageID: "p1",
	}); err != nil {
		t.Fatalf("CreateConfluenceFile: %v", err)
	}
	return conn, source
}

func sourceByID(t *testing.T, store *confluence.PGStore, id string) *confluence.ConfluenceSourceRow {
	t.Helper()
	s, err := store.GetConfluenceSourceByID(context.Background(), id)
	if err != nil || s == nil {
		t.Fatalf("source %s: %v (nil=%v)", id, err, s == nil)
	}
	return s
}

func fileCount(t *testing.T, store *confluence.PGStore, sourceID string) int {
	t.Helper()
	files, err := store.GetFilesByConfluenceSourceID(context.Background(), sourceID)
	if err != nil {
		t.Fatalf("files of %s: %v", sourceID, err)
	}
	return len(files)
}

// Mutation: restore ON DELETE CASCADE on connection_id (or delete sources in
// DeleteConfluenceConnection) → the source and its file vanish and this fails.
func TestRemovingConnectionKeepsSourcesAndFiles(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	store := confluence.NewStore(pool)
	kbID, userID := seedKB(t, pool), seedUser(t, pool, "owner")
	conn, source := seedSourceWithFile(t, store, kbID, userID)

	if got := sourceByID(t, store, source.ID); got.Issue != nil {
		t.Fatalf("issue = %q before removal, want none", *got.Issue)
	}

	if err := store.DeleteConfluenceConnection(ctx, conn.ID); err != nil {
		t.Fatalf("DeleteConfluenceConnection: %v", err)
	}

	got := sourceByID(t, store, source.ID)
	if got.ConnectionID != nil {
		t.Errorf("connectionId = %q, want nil after removal", *got.ConnectionID)
	}
	if got.Issue == nil || *got.Issue != confluence.IssueConnectionMissing {
		t.Errorf("issue = %v, want %q", got.Issue, confluence.IssueConnectionMissing)
	}
	if n := fileCount(t, store, source.ID); n != 1 {
		t.Errorf("files = %d, want 1: removing the credential must keep the content", n)
	}
	listed, err := store.ListConfluenceSources(ctx, kbID)
	if err != nil || len(listed) != 1 || listed[0].Issue == nil {
		t.Errorf("list = %+v (err %v), want the orphan flagged", listed, err)
	}
}

func TestNewConnectionReattachesOwnersOrphansOnly(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	store := confluence.NewStore(pool)
	kbID := seedKB(t, pool)
	owner, other := seedUser(t, pool, "owner"), seedUser(t, pool, "other")

	ownerConn, ownerSource := seedSourceWithFile(t, store, kbID, owner)
	otherConn, otherSource := seedSourceWithFile(t, store, kbID, other)
	_, pausedSource := func() (*confluence.ConfluenceConnectionRow, *confluence.ConfluenceSourceRow) {
		s, err := store.CreateConfluenceSource(ctx, kbID, ownerConn.ID, "OPS", nil, nil, false, "manual")
		if err != nil {
			t.Fatalf("second source: %v", err)
		}
		return ownerConn, s
	}()

	// Sources that failed on the missing credential, and one the admin paused.
	errStatus, msg, failures, paused := "error", "confluence connection missing", 3, "paused"
	if _, err := store.UpdateConfluenceSource(ctx, ownerSource.ID, confluence.ConfluenceSourceUpdate{
		Status: &errStatus, ErrorMessage: &msg, ConsecutiveFailures: &failures,
	}); err != nil {
		t.Fatalf("mark error: %v", err)
	}
	if _, err := store.UpdateConfluenceSource(ctx, pausedSource.ID, confluence.ConfluenceSourceUpdate{Status: &paused}); err != nil {
		t.Fatalf("mark paused: %v", err)
	}

	for _, id := range []string{ownerConn.ID, otherConn.ID} {
		if err := store.DeleteConfluenceConnection(ctx, id); err != nil {
			t.Fatalf("DeleteConfluenceConnection: %v", err)
		}
	}

	newConn, err := store.CreateConfluenceConnection(ctx, owner, "enc2", nil)
	if err != nil {
		t.Fatalf("CreateConfluenceConnection: %v", err)
	}

	got := sourceByID(t, store, ownerSource.ID)
	if got.ConnectionID == nil || *got.ConnectionID != newConn.ID {
		t.Fatalf("connectionId = %v, want the new connection %s", got.ConnectionID, newConn.ID)
	}
	if got.Status != "active" || got.ErrorMessage != nil || got.ConsecutiveFailures != 0 || got.Issue != nil {
		t.Errorf("re-attached source = status %q msg %v failures %d issue %v, want a clean active source",
			got.Status, got.ErrorMessage, got.ConsecutiveFailures, got.Issue)
	}
	if n := fileCount(t, store, ownerSource.ID); n != 1 {
		t.Errorf("files = %d, want 1", n)
	}
	if p := sourceByID(t, store, pausedSource.ID); p.ConnectionID == nil || p.Status != "paused" {
		t.Errorf("paused source = conn %v status %q, want re-attached but still paused", p.ConnectionID, p.Status)
	}
	if o := sourceByID(t, store, otherSource.ID); o.ConnectionID != nil {
		t.Errorf("another user's source got connection %q from a stranger's token", *o.ConnectionID)
	}
}

func TestDeletingUserKeepsTheirSources(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	store := confluence.NewStore(pool)
	kbID := seedKB(t, pool)
	userID := seedUser(t, pool, "leaver")
	_, source := seedSourceWithFile(t, store, kbID, userID)

	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, userID); err != nil {
		t.Fatalf("delete user: %v", err)
	}

	got := sourceByID(t, store, source.ID)
	if got.ConnectionID != nil || got.Issue == nil {
		t.Errorf("source = conn %v issue %v, want an orphan reporting an issue", got.ConnectionID, got.Issue)
	}
	if n := fileCount(t, store, source.ID); n != 1 {
		t.Errorf("files = %d, want 1: deleting an account must not delete its sources' content", n)
	}
}

func TestInactiveConnectionIsReportedOnItsSources(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	store := confluence.NewStore(pool)
	kbID, userID := seedKB(t, pool), seedUser(t, pool, "owner")
	conn, source := seedSourceWithFile(t, store, kbID, userID)

	bad, good := "error", "active"
	if _, err := store.UpdateConfluenceConnection(ctx, conn.ID, confluence.ConfluenceConnectionUpdate{Status: &bad}); err != nil {
		t.Fatalf("flag connection: %v", err)
	}
	if got := sourceByID(t, store, source.ID); got.Issue == nil || *got.Issue != confluence.IssueConnectionError {
		t.Errorf("issue = %v, want %q", got.Issue, confluence.IssueConnectionError)
	}

	if _, err := store.UpdateConfluenceConnection(ctx, conn.ID, confluence.ConfluenceConnectionUpdate{Status: &good}); err != nil {
		t.Fatalf("heal connection: %v", err)
	}
	if got := sourceByID(t, store, source.ID); got.Issue != nil {
		t.Errorf("issue = %q after the connection healed, want none", *got.Issue)
	}
}

// A source reads by the name the user gave it, else its root page, else its
// space's name, else the space key; clearing a name falls back one step.
func TestSourceTitleFollowsTheNameLadder(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	store := confluence.NewStore(pool)
	kbID, userID := seedKB(t, pool), seedUser(t, pool, "owner")
	_, source := seedSourceWithFile(t, store, kbID, userID)

	set := func(u confluence.ConfluenceSourceUpdate) string {
		t.Helper()
		got, err := store.UpdateConfluenceSource(ctx, source.ID, u)
		if err != nil {
			t.Fatalf("UpdateConfluenceSource: %v", err)
		}
		return got.Title
	}
	str := func(s string) *string { return &s }

	if got := sourceByID(t, store, source.ID).Title; got != "ENG" {
		t.Fatalf("title with no names = %q, want the space key", got)
	}
	if got := set(confluence.ConfluenceSourceUpdate{SpaceName: str("Engineering")}); got != "Engineering" {
		t.Errorf("title with a space name = %q", got)
	}
	if got := set(confluence.ConfluenceSourceUpdate{RootPageTitle: str("Handbuch")}); got != "Handbuch" {
		t.Errorf("title with a root page = %q", got)
	}
	if got := set(confluence.ConfluenceSourceUpdate{DisplayName: str("Mein Name")}); got != "Mein Name" {
		t.Errorf("title with a display name = %q", got)
	}
	if got := set(confluence.ConfluenceSourceUpdate{DisplayName: str("")}); got != "Handbuch" {
		t.Errorf("title after clearing the display name = %q, want the root page", got)
	}
	// A blank stored name must not shadow the next one.
	if _, err := pool.Exec(ctx, `UPDATE confluence_sources SET display_name = '', root_page_title = '' WHERE id = $1::uuid`, source.ID); err != nil {
		t.Fatal(err)
	}
	if got := sourceByID(t, store, source.ID).Title; got != "Engineering" {
		t.Errorf("title with blank names = %q, want the space name", got)
	}
}

// Renewing or verifying the token of a flagged connection clears the error its
// sources showed for it. A paused source stays paused, "pages removed" stays
// true until a sync, and verifying a healthy connection touches nothing.
func TestHealedConnectionClearsItsSourcesErrors(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	store := confluence.NewStore(pool)
	bad, good := "error", "active"

	for name, tc := range map[string]struct {
		connStatus, status, message, want string
		wantFailures                      int
	}{
		"credential error":    {bad, "error", "confluence connection unusable", "active", 0},
		"paused":              {bad, "paused", "boom", "paused", 4},
		"lost access":         {bad, "error", "scope_inaccessible", "error", 4},
		"connection was fine": {good, "error", "confluence returned status 503", "error", 4},
	} {
		t.Run(name, func(t *testing.T) {
			conn, source := seedSourceWithFile(t, store, seedKB(t, pool), seedUser(t, pool, "owner"))
			failures := 4
			if _, err := store.UpdateConfluenceConnection(ctx, conn.ID, confluence.ConfluenceConnectionUpdate{Status: &tc.connStatus}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.UpdateConfluenceSource(ctx, source.ID, confluence.ConfluenceSourceUpdate{
				Status: &tc.status, ErrorMessage: &tc.message, ConsecutiveFailures: &failures,
			}); err != nil {
				t.Fatal(err)
			}

			if _, err := store.UpdateConfluenceConnection(ctx, conn.ID, confluence.ConfluenceConnectionUpdate{Status: &good}); err != nil {
				t.Fatalf("heal connection: %v", err)
			}
			got := sourceByID(t, store, source.ID)
			if got.Status != tc.want || got.ConsecutiveFailures != tc.wantFailures {
				t.Errorf("source = %s with %d failures, want %s with %d", got.Status, got.ConsecutiveFailures, tc.want, tc.wantFailures)
			}
		})
	}
}
