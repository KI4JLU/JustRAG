//go:build integration

package kbcatalog_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbcatalog"
	"github.com/justrag/go-backend/internal/kbstartpage"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("kbcatalog tests require DB_* env (main Postgres)")
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func insertUser(t *testing.T, pool *pgxpool.Pool, username string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash, role)
		VALUES ($1, 'x-not-a-real-hash', 'user') RETURNING id::text`, username).Scan(&id); err != nil {
		t.Fatalf("insert user %s: %v", username, err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id) }) //nolint:errcheck
	return id
}

func insertKB(t *testing.T, pool *pgxpool.Pool, name, description, visibility string, published bool) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, description, visibility, is_published)
		VALUES ($1, $2, $3, $4) RETURNING id::text`,
		name, description, visibility, published).Scan(&id); err != nil {
		t.Fatalf("insert kb %s: %v", name, err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, id) }) //nolint:errcheck
	return id
}

func insertCategory(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO kb_categories (name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatalf("insert category %s: %v", name, err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM kb_categories WHERE id = $1::uuid`, id) }) //nolint:errcheck
	return id
}

// catalogOf is the first catalog page for an ordinary user.
func catalogOf(ctx context.Context, store *kbcatalog.PGStore, userID, query string, categoryIDs []string) ([]kbcatalog.CatalogEntry, error) {
	entries, _, err := store.Catalog(ctx, kbcatalog.Params{UserID: userID, SysRole: "user", Query: query, CategoryIDs: categoryIDs})
	return entries, err
}

// byID indexes a catalog result so assertions read as "this KB, that field".
func byID(entries []kbcatalog.CatalogEntry) map[string]kbcatalog.CatalogEntry {
	m := make(map[string]kbcatalog.CatalogEntry, len(entries))
	for _, e := range entries {
		m[e.ID] = e
	}
	return m
}

// insertMember gives the user a kb_members row on the KB.
func insertMember(t *testing.T, pool *pgxpool.Pool, kbID, userID, role string) {
	t.Helper()
	mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role)
	                   VALUES ($1::uuid, $2::uuid, $3)`, kbID, userID, role)
}

// TestCatalog_ListsOnlyPublishedPublicKBs pins the WHERE clause: the catalog is
// the discovery surface for KBs that are live, so a private KB and a public one
// still staged (is_published = false, the state kbvisibility.Publish leaves
// behind) must both stay out of it — for a caller with no membership on them.
func TestCatalog_ListsOnlyPublishedPublicKBs(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	user := insertUser(t, pool, "kbcatalog-cat-user-1")
	published := insertKB(t, pool, "kbcatalog-cat-published", "", "public", true)
	staged := insertKB(t, pool, "kbcatalog-cat-staged", "", "public", false)
	private := insertKB(t, pool, "kbcatalog-cat-private", "", "private", true)

	entries, err := catalogOf(ctx, store, user, "kbcatalog-cat-", nil)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	got := byID(entries)
	if _, ok := got[published]; !ok {
		t.Error("a published public KB must appear in the catalog")
	}
	if _, ok := got[staged]; ok {
		t.Error("an unpublished public KB must not appear in the catalog")
	}
	if _, ok := got[private]; ok {
		t.Error("a private KB must not appear in the catalog")
	}
}

func TestCatalog_TextFilter(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	user := insertUser(t, pool, "kbcatalog-filter-user")
	byName := insertKB(t, pool, "kbcatalog-filter-Zeppelin", "nothing special", "public", true)
	byDesc := insertKB(t, pool, "kbcatalog-filter-other", "all about Zeppelin flight", "public", true)
	neither := insertKB(t, pool, "kbcatalog-filter-third", "unrelated", "public", true)

	hits, err := catalogOf(ctx, store, user, "zeppelin", nil)
	if err != nil {
		t.Fatalf("Catalog(zeppelin): %v", err)
	}
	got := byID(hits)
	if _, ok := got[byName]; !ok {
		t.Error("the name match is missing")
	}
	if _, ok := got[byDesc]; !ok {
		t.Error("the description match is missing")
	}
	if _, ok := got[neither]; ok {
		t.Error("a non-matching KB leaked through the text filter")
	}

	all, err := catalogOf(ctx, store, user, "", nil)
	if err != nil {
		t.Fatalf("Catalog(empty): %v", err)
	}
	unfiltered := byID(all)
	for _, id := range []string{byName, byDesc, neither} {
		if _, ok := unfiltered[id]; !ok {
			t.Errorf("an empty query must filter nothing, but KB %s is missing", id)
		}
	}
}

// Oracle: the search is a literal substring match — % and _ in the query
// match only themselves (pgxutil.EscapeLike), not any text.
func TestCatalog_TextFilterIsLiteral(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	user := insertUser(t, pool, "kbcatalog-literal-user")
	percent := insertKB(t, pool, "kbcatalog-literal-100%", "", "public", true)
	other := insertKB(t, pool, "kbcatalog-literal-1000", "", "public", true)
	for _, tc := range []struct {
		query     string
		wantOther bool
	}{{"literal-100%", false}, {"literal-1_0", false}, {"literal-100", true}} {
		hits, err := catalogOf(ctx, store, user, tc.query, nil)
		if err != nil {
			t.Fatalf("Catalog(%q): %v", tc.query, err)
		}
		got := byID(hits)
		if _, ok := got[other]; ok != tc.wantOther {
			t.Errorf("Catalog(%q): 1000 listed = %v, want %v", tc.query, ok, tc.wantOther)
		}
		if _, ok := got[percent]; !ok && tc.query != "literal-1_0" {
			t.Errorf("Catalog(%q): the 100%% topic is missing", tc.query)
		}
	}
}

// TestCatalog_CategoryFilterAndIDs covers the []string -> uuid[] bind, the
// cardinality escape hatch, and the array_agg -> []string scan on the way back.
func TestCatalog_CategoryFilterAndIDs(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	user := insertUser(t, pool, "kbcatalog-cats-user")
	catA := insertCategory(t, pool, "kbcatalog-cat-A")
	catB := insertCategory(t, pool, "kbcatalog-cat-B")

	taggedKB := insertKB(t, pool, "kbcatalog-cats-tagged", "", "public", true)
	mustExec(t, pool, `INSERT INTO kb_category_links (kb_id, category_id) VALUES ($1::uuid, $2::uuid)`, taggedKB, catA)
	mustExec(t, pool, `INSERT INTO kb_category_links (kb_id, category_id) VALUES ($1::uuid, $2::uuid)`, taggedKB, catB)

	untaggedKB := insertKB(t, pool, "kbcatalog-cats-untagged", "", "public", true)

	// Kein Kategorienfilter: beide KBs kommen zurueck, und die getaggte traegt
	// ihre beiden Kategorie-IDs als echtes []string.
	all, err := catalogOf(ctx, store, user, "kbcatalog-cats-", nil)
	if err != nil {
		t.Fatalf("Catalog(no categories): %v", err)
	}
	got := byID(all)
	if len(got) != 2 {
		t.Fatalf("an empty category list must filter nothing, got %d entries", len(got))
	}
	tagged := got[taggedKB]
	if len(tagged.CategoryIDs) != 2 {
		t.Fatalf("categoryIds = %v, want the two linked categories", tagged.CategoryIDs)
	}
	seen := map[string]bool{}
	for _, id := range tagged.CategoryIDs {
		seen[id] = true
	}
	if !seen[catA] || !seen[catB] {
		t.Fatalf("categoryIds = %v, want %s and %s", tagged.CategoryIDs, catA, catB)
	}
	// COALESCE muss das leere Array liefern, nicht NULL — sonst scheitert der Scan.
	if untagged := got[untaggedKB]; untagged.CategoryIDs == nil || len(untagged.CategoryIDs) != 0 {
		t.Fatalf("an unlinked KB must yield an empty (not nil) categoryIds, got %#v", untagged.CategoryIDs)
	}

	// Mit Filter: nur die getaggte KB.
	filtered, err := catalogOf(ctx, store, user, "kbcatalog-cats-", []string{catA})
	if err != nil {
		t.Fatalf("Catalog(catA): %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != taggedKB {
		t.Fatalf("category filter returned %+v, want only %s", filtered, taggedKB)
	}
}

func TestCatalog_StagedKBIsVisibleToItsMembers(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	member := insertUser(t, pool, "kbcatalog-staged-member")
	stranger := insertUser(t, pool, "kbcatalog-staged-stranger")
	staged := insertKB(t, pool, "kbcatalog-staged-kb", "", "public", false)
	insertMember(t, pool, staged, member, "admin")

	forMember, err := catalogOf(ctx, store, member, "kbcatalog-staged-", nil)
	if err != nil {
		t.Fatalf("Catalog(member): %v", err)
	}
	entry, ok := byID(forMember)[staged]
	if !ok {
		t.Fatal("a staged public KB must appear in its own member's catalog")
	}
	if !entry.Joined || entry.MyRole == nil || *entry.MyRole != "admin" {
		t.Errorf("member row = %+v, want joined admin", entry)
	}

	forStranger, err := catalogOf(ctx, store, stranger, "kbcatalog-staged-", nil)
	if err != nil {
		t.Fatalf("Catalog(stranger): %v", err)
	}
	if _, ok := byID(forStranger)[staged]; ok {
		t.Error("a staged public KB must stay out of a non-member's catalog")
	}
}

func TestCatalog_HeaderTextIsSearchedNotDisplayed(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	user := insertUser(t, pool, "kbcatalog-header-user")
	headerOnly := insertKB(t, pool, "kbcatalog-header-one", "", "public", true)
	mustExec(t, pool, `UPDATE knowledge_bases SET header_text = $2 WHERE id = $1::uuid`,
		headerOnly, "alles zum Thema Luftschiff")
	// description gewinnt, wenn beide gesetzt sind.
	both := insertKB(t, pool, "kbcatalog-header-two", "aus der Beschreibung", "public", true)
	mustExec(t, pool, `UPDATE knowledge_bases SET header_text = $2 WHERE id = $1::uuid`,
		both, "aus dem Kopftext")

	hits, err := catalogOf(ctx, store, user, "luftschiff", nil)
	if err != nil {
		t.Fatalf("Catalog(luftschiff): %v", err)
	}
	entry, ok := byID(hits)[headerOnly]
	if !ok {
		t.Fatal("a header_text match is missing from the search results")
	}
	// The card shows the start page's description only, never the legacy header text.
	if entry.Description != nil {
		t.Errorf("description = %q, want null (header_text is not shown)", *entry.Description)
	}

	all, err := catalogOf(ctx, store, user, "kbcatalog-header-", nil)
	if err != nil {
		t.Fatalf("Catalog(all): %v", err)
	}
	if d := byID(all)[both].Description; d == nil || *d != "aus der Beschreibung" {
		t.Errorf("description = %v, want the explicit description to win over header_text", d)
	}
}

// TestCatalog_UserFilterColumnsArePerCaller pins the two per-user topic
// filter columns (migration 0086) the catalog query now joins in.
//
// Oracle: the fixture rows this test writes by hand before the query runs —
// it knows who starred and tagged the KB because it inserted those rows. The
// second, untouched user is the load-bearing half: a query that lost its
// user_id predicate would still look right for the first one.
func TestCatalog_MembershipAndFiltersArePerCaller(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	starrer := insertUser(t, pool, "kbcatalog-uf-starrer")
	bystander := insertUser(t, pool, "kbcatalog-uf-bystander")
	kbID := insertKB(t, pool, "kbcatalog-uf-kb", "", "public", true)

	insertMember(t, pool, kbID, starrer, "view")

	var catID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO kb_user_categories (user_id, name) VALUES ($1::uuid, 'kbcatalog-uf-cat')
		RETURNING id::text`, starrer).Scan(&catID); err != nil {
		t.Fatalf("insert kb_user_categories: %v", err)
	}
	mustExec(t, pool, `INSERT INTO kb_favorites (user_id, kb_id) VALUES ($1::uuid, $2::uuid)`,
		starrer, kbID)
	mustExec(t, pool, `INSERT INTO kb_user_category_links (user_id, category_id, kb_id)
	                   VALUES ($1::uuid, $2::uuid, $3::uuid)`, starrer, catID, kbID)

	mine, err := catalogOf(ctx, store, starrer, "kbcatalog-uf-", nil)
	if err != nil {
		t.Fatalf("Catalog(starrer): %v", err)
	}
	entry, ok := byID(mine)[kbID]
	if !ok {
		t.Fatalf("KB %s missing from the catalog", kbID)
	}
	if !entry.Joined || entry.MyRole == nil || *entry.MyRole != "view" {
		t.Errorf("member row = %+v, want joined viewer", entry)
	}
	if !entry.IsFavorite {
		t.Error("isFavorite = false for the user who starred it, want true")
	}
	if len(entry.UserCategoryIDs) != 1 || entry.UserCategoryIDs[0] != catID {
		t.Errorf("userCategoryIds = %v, want [%s]", entry.UserCategoryIDs, catID)
	}

	theirs, err := catalogOf(ctx, store, bystander, "kbcatalog-uf-", nil)
	if err != nil {
		t.Fatalf("Catalog(bystander): %v", err)
	}
	other, ok := byID(theirs)[kbID]
	if !ok {
		t.Fatalf("KB %s missing from the bystander's catalog", kbID)
	}
	if other.Joined || other.MyRole != nil {
		t.Errorf("bystander row = %+v, want no membership", other)
	}
	if other.IsFavorite {
		t.Error("isFavorite = true for a user who never starred it")
	}
	if len(other.UserCategoryIDs) != 0 {
		t.Errorf("userCategoryIds = %v, want empty — those are another user's categories", other.UserCategoryIDs)
	}
	// The SQL's COALESCE(..., ARRAY[]::text[]) is what keeps this non-nil:
	// pgx scans a NULL array into a nil slice without error (it does not fail
	// the scan), and CatalogEntry is serialised as scanned, so without the
	// COALESCE the JSON would read null instead of [].
	if other.UserCategoryIDs == nil {
		t.Error("userCategoryIds is nil, want an empty slice")
	}
}

// TestCatalog_CardFields pins what the Entdecken card shows: the start page's
// colours (the default ones without a start page, none when it chose none),
// the file count and when content was last ingested.
func TestCatalog_CardFields(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	user := insertUser(t, pool, "kbcatalog-card-user")
	plain := insertKB(t, pool, "kbcatalog-card-plain", "", "public", true)
	berry := insertKB(t, pool, "kbcatalog-card-berry", "", "public", true)
	none := insertKB(t, pool, "kbcatalog-card-none", "", "public", true)
	mustExec(t, pool, `UPDATE knowledge_bases SET start_page = '{"colors":{"from":"#EE4589","to":"#B46EF7"}}' WHERE id = $1::uuid`, berry)
	mustExec(t, pool, `UPDATE knowledge_bases SET start_page = '{"colors":null}' WHERE id = $1::uuid`, none)
	mustExec(t, pool, `INSERT INTO files (kb_id, name, type, status, storage_path, origin)
	                   VALUES ($1::uuid, 'a.md', 'text/markdown', 'completed', 'p/a.md', 'upload'),
	                          ($1::uuid, 'b.md', 'text/markdown', 'processing', 'p/b.md', 'upload')`, berry)

	entries, err := catalogOf(ctx, store, user, "kbcatalog-card-", nil)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	got := byID(entries)
	if c := got[plain].Colors; c == nil || *c != *kbstartpage.DefaultColors() {
		t.Errorf("colors without a start page = %v, want the default", c)
	}
	if c := got[berry].Colors; c == nil || c.From != "#EE4589" || c.To != "#B46EF7" {
		t.Errorf("colors = %v, want #EE4589 → #B46EF7", c)
	}
	if got[none].Colors != nil {
		t.Errorf("colors of a start page without colours = %v, want nil", got[none].Colors)
	}
	if got[berry].FileCount != 2 || got[plain].FileCount != 0 {
		t.Errorf("fileCount = %d / %d, want 2 / 0", got[berry].FileCount, got[plain].FileCount)
	}
	if got[berry].LastIngestedAt == nil || got[plain].LastIngestedAt != nil {
		t.Errorf("lastIngestedAt = %v / %v, want set / nil", got[berry].LastIngestedAt, got[plain].LastIngestedAt)
	}
}

// TestCatalog_CreatorAndAdmins pins who the card names: the creator by
// display name (username when there is no name, nil when unset) and every
// admin, but no viewer or editor; the member count includes every role.
func TestCatalog_CreatorAndAdmins(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	caller := insertUser(t, pool, "kbcatalog-people-caller")
	creator := insertUser(t, pool, "kbcatalog-people-creator")
	mustExec(t, pool, `UPDATE users SET first_name = 'Ada', last_name = 'Lovelace' WHERE id = $1::uuid`, creator)
	second := insertUser(t, pool, "kbcatalog-people-admin")
	editor := insertUser(t, pool, "kbcatalog-people-editor")

	kb := insertKB(t, pool, "kbcatalog-people-kb", "", "public", true)
	mustExec(t, pool, `UPDATE knowledge_bases SET created_by = $2::uuid WHERE id = $1::uuid`, kb, creator)
	insertMember(t, pool, kb, creator, "admin")
	insertMember(t, pool, kb, second, "admin")
	insertMember(t, pool, kb, editor, "edit")
	unknown := insertKB(t, pool, "kbcatalog-people-unknown", "", "public", true)

	entries, err := catalogOf(ctx, store, caller, "kbcatalog-people-", nil)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	got := byID(entries)
	if c := got[kb].CreatedBy; c == nil || *c != "Ada Lovelace" {
		t.Errorf("createdBy = %v, want Ada Lovelace", c)
	}
	if a := got[kb].Admins; len(a) != 2 || a[0] != "Ada Lovelace" || a[1] != "kbcatalog-people-admin" {
		t.Errorf("admins = %v, want [Ada Lovelace kbcatalog-people-admin]", a)
	}
	if n := got[kb].MemberCount; n != 3 {
		t.Errorf("memberCount = %d, want 3 (every member, any role)", n)
	}
	if e := got[unknown]; e.CreatedBy != nil || e.Admins == nil || len(e.Admins) != 0 {
		t.Errorf("unknown = createdBy %v admins %#v, want nil and an empty list", e.CreatedBy, e.Admins)
	}
}

// Oracle: the fixture — the caller joined 3 of 5 matching topics. The joined
// filter runs before LIMIT/OFFSET, so its pages hold only joined topics and
// together all three, and the total counts the filtered list; without the
// filter the same page size would be filled with unjoined topics first.
func TestCatalog_JoinedFilterPaginatesFilteredList(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)
	user := insertUser(t, pool, "kbcatalog-page-user")
	var joined []string
	for i, name := range []string{"a", "b", "c", "d", "e"} {
		id := insertKB(t, pool, "kbcatalog-page-"+name, "", "public", true)
		if i >= 2 {
			insertMember(t, pool, id, user, "view")
			joined = append(joined, id)
		}
	}
	var got []string
	for offset := 0; offset < 4; offset += 2 {
		page, total, err := store.Catalog(ctx, kbcatalog.Params{UserID: user, SysRole: "user", Query: "kbcatalog-page-", JoinedOnly: true, Limit: 2, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		if total != 3 {
			t.Errorf("offset %d: total = %d, want 3", offset, total)
		}
		for _, e := range page {
			if !e.Joined {
				t.Errorf("offset %d: unjoined %s in the joined filter", offset, e.Name)
			}
			got = append(got, e.ID)
		}
	}
	if !slices.Equal(got, joined) {
		t.Errorf("joined pages = %v, want %v", got, joined)
	}
	if _, total, err := store.Catalog(ctx, kbcatalog.Params{UserID: user, SysRole: "user", Query: "kbcatalog-page-", Limit: 2}); err != nil || total != 5 {
		t.Errorf("unfiltered total = %d (%v), want 5", total, err)
	}
}

// Oracle: kbaccess's use rule (RequireKBUse) — a published topic opens for
// its members only, whatever the system role: a system admin or superadmin
// without a row joins like everyone else, and opens it once their view row
// (the one a join writes) is there.
func TestCatalog_CanOpenFollowsUseRule(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)
	user := insertUser(t, pool, "kbcatalog-open-user")
	member := insertUser(t, pool, "kbcatalog-open-member")
	kbID := insertKB(t, pool, "kbcatalog-open-kb", "", "public", true)
	insertMember(t, pool, kbID, member, "view")
	for _, tc := range []struct {
		user, sysRole string
		want          bool
	}{
		{user, "user", false}, {member, "user", true},
		{user, "admin", false}, {user, "superadmin", false},
		{member, "admin", true}, {member, "superadmin", true},
	} {
		page, _, err := store.Catalog(ctx, kbcatalog.Params{UserID: tc.user, SysRole: tc.sysRole, Query: "kbcatalog-open-"})
		if err != nil {
			t.Fatal(err)
		}
		if e, ok := byID(page)[kbID]; !ok || e.CanOpen != tc.want {
			t.Errorf("%s/%s: canOpen = %v (listed %v), want %v", tc.user, tc.sysRole, e.CanOpen, ok, tc.want)
		}
	}
}

// Oracle: kbaccess.ActiveMemberSQL — an expert review's access that has
// expired is no membership: it neither shows a staged topic nor counts as
// joined, opens nothing and is not counted among the members. An active one
// is a view membership like any other.
func TestCatalog_ExpiredReviewGrantIsNoMembership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)

	user := insertUser(t, pool, "kbcatalog-review-user")
	other := insertUser(t, pool, "kbcatalog-review-other")
	staged := insertKB(t, pool, "kbcatalog-review-staged", "", "public", false)
	live := insertKB(t, pool, "kbcatalog-review-live", "", "public", true)
	grant := func(kbID, userID, expires string) {
		var proposal, review string
		if err := pool.QueryRow(ctx, `
			INSERT INTO kb_publication_proposals (kb_id) VALUES ($1::uuid)
			ON CONFLICT DO NOTHING RETURNING id::text`, kbID).Scan(&proposal); err != nil {
			if err := pool.QueryRow(ctx, `SELECT id::text FROM kb_publication_proposals WHERE kb_id = $1::uuid`, kbID).Scan(&proposal); err != nil {
				t.Fatalf("proposal: %v", err)
			}
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
			VALUES ($1::uuid, $2::uuid, now() + $3::interval, true) RETURNING id::text`,
			proposal, userID, expires).Scan(&review); err != nil {
			t.Fatalf("review: %v", err)
		}
		mustExec(t, pool, `
			INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
			VALUES ($1::uuid, $2::uuid, 'view', $3::uuid, now() + $4::interval)`, kbID, userID, review, expires)
	}
	grant(staged, user, "-1 minute")
	grant(live, user, "-1 minute")
	grant(live, other, "1 day")

	entries, err := catalogOf(ctx, store, user, "kbcatalog-review-", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := byID(entries)
	if _, ok := got[staged]; ok {
		t.Error("an expired review grant showed a staged topic")
	}
	e, ok := got[live]
	if !ok {
		t.Fatal("published topic missing")
	}
	if e.Joined || e.MyRole != nil || e.CanOpen || e.MemberCount != 1 {
		t.Errorf("live entry = joined %v role %v canOpen %v members %d, want not joined, no role, closed, 1 member",
			e.Joined, e.MyRole, e.CanOpen, e.MemberCount)
	}

	forOther, err := catalogOf(ctx, store, other, "kbcatalog-review-", nil)
	if err != nil {
		t.Fatal(err)
	}
	if o := byID(forOther)[live]; !o.Joined || !o.CanOpen {
		t.Errorf("active review grant: joined %v canOpen %v, want both", o.Joined, o.CanOpen)
	}
}

// Oracle: the fixture — five matching topics, each with as many files as its
// position (a=1 … e=5) and an admin named after it. Paged two at a time,
// every page holds the next topics in name order with their own card
// metadata, the total is the whole filtered list on every page, and the page
// past the end is empty: the metadata is joined to the page's rows, never
// shifted or aggregated across the result set.
func TestCatalog_PagesCarryTheirOwnMetadata(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbcatalog.NewStore(pool)
	caller := insertUser(t, pool, "kbcatalog-paging-caller")
	names := []string{"a", "b", "c", "d", "e"}
	ids := make([]string, len(names))
	for i, name := range names {
		ids[i] = insertKB(t, pool, "kbcatalog-paging-"+name, "", "public", true)
		insertMember(t, pool, ids[i], insertUser(t, pool, "kbcatalog-paging-admin-"+name), "admin")
		for n := range i + 1 {
			mustExec(t, pool, `INSERT INTO files (kb_id, name, type, status, storage_path, origin)
			                   VALUES ($1::uuid, $2, 'text/markdown', 'completed', $3, 'upload')`,
				ids[i], fmt.Sprintf("%s-%d.md", name, n), fmt.Sprintf("p/%s-%d.md", name, n))
		}
	}

	var got []string
	for offset := 0; offset <= 6; offset += 2 {
		page, total, err := store.Catalog(ctx, kbcatalog.Params{UserID: caller, SysRole: "user", Query: "kbcatalog-paging-", Limit: 2, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		wantLen := min(2, max(0, len(names)-offset))
		if len(page) != wantLen {
			t.Fatalf("offset %d: %d rows, want %d", offset, len(page), wantLen)
		}
		if len(page) > 0 && total != len(names) {
			t.Errorf("offset %d: total = %d, want %d", offset, total, len(names))
		}
		for j, e := range page {
			i := offset + j
			if e.ID != ids[i] || e.FileCount != i+1 || len(e.Admins) != 1 || e.Admins[0] != "kbcatalog-paging-admin-"+names[i] || e.MemberCount != 1 {
				t.Errorf("offset %d row %d = %s files %d admins %v members %d, want %s files %d admin %s members 1",
					offset, j, e.Name, e.FileCount, e.Admins, e.MemberCount, names[i], i+1, names[i])
			}
			got = append(got, e.ID)
		}
	}
	if !slices.Equal(got, ids) {
		t.Errorf("pages = %v, want %v", got, ids)
	}
}
