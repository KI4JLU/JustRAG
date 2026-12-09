package confluence

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hibiken/asynq"
)

// The credential half of the sync contract (Atlas#289): a source without a
// usable connection reports it and keeps its files; a source whose scope the
// user lost the right to read loses its files, but only when the token itself
// is still good.

const (
	credTestSecret   = "0123456789abcdef0123456789abcdef"
	credTestSourceID = "src-1"
	credTestConnID   = "conn-1"
)

// credStore is a ConfluenceStore with just enough behaviour for
// syncConfluenceSource's early paths. It embeds the no-op fake and overrides
// what the sync reads and writes.
type credStore struct {
	fakeConfluenceStore

	mu          sync.Mutex
	source      *ConfluenceSourceRow
	conn        *ConfluenceConnectionRow
	files       []ConfluenceFileRow
	baseURL     string
	sourceEdits []ConfluenceSourceUpdate
	connEdits   []ConfluenceConnectionUpdate
}

func (s *credStore) GetConfluenceSourceByID(context.Context, string) (*ConfluenceSourceRow, error) {
	c := *s.source
	return &c, nil
}
func (s *credStore) GetConfluenceConnectionByID(context.Context, string) (*ConfluenceConnectionRow, error) {
	if s.conn == nil {
		return nil, nil
	}
	c := *s.conn
	return &c, nil
}
func (s *credStore) UpdateConfluenceConnection(_ context.Context, _ string, u ConfluenceConnectionUpdate) (*ConfluenceConnectionRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connEdits = append(s.connEdits, u)
	return s.conn, nil
}
func (s *credStore) UpdateConfluenceSource(_ context.Context, _ string, u ConfluenceSourceUpdate) (*ConfluenceSourceRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sourceEdits = append(s.sourceEdits, u)
	return s.source, nil
}
func (s *credStore) GetFilesByConfluenceSourceID(context.Context, string) ([]ConfluenceFileRow, error) {
	return s.files, nil
}
func (s *credStore) GetSiteConfigValue(_ context.Context, key string) (*string, error) {
	if key == "confluence_base_url" {
		return &s.baseURL, nil
	}
	return nil, nil
}

// lastStatus / lastMessage report the final status and error text the sync
// wrote to the source ("" when it wrote none).
func (s *credStore) lastStatus() string {
	for i := len(s.sourceEdits) - 1; i >= 0; i-- {
		if s.sourceEdits[i].Status != nil {
			return *s.sourceEdits[i].Status
		}
	}
	return ""
}

// lastFailures is the failure counter the source ends up with.
func (s *credStore) lastFailures() int {
	for i := len(s.sourceEdits) - 1; i >= 0; i-- {
		if s.sourceEdits[i].ConsecutiveFailures != nil {
			return *s.sourceEdits[i].ConsecutiveFailures
		}
	}
	return s.source.ConsecutiveFailures
}
func (s *credStore) lastMessage() string {
	for i := len(s.sourceEdits) - 1; i >= 0; i-- {
		if s.sourceEdits[i].ErrorMessage != nil {
			return *s.sourceEdits[i].ErrorMessage
		}
	}
	return ""
}

// confluenceStub answers the three endpoints a sync touches before it imports
// anything: the token check, the root page and the space listing.
func confluenceStub(t *testing.T, userStatus, contentStatus int) *httptest.Server {
	t.Helper()
	return confluenceStubUser(t, userStatus, `{"type":"known","username":"alice"}`, contentStatus)
}

// confluenceStubUser is confluenceStub with the body of /user/current chosen.
func confluenceStubUser(t *testing.T, userStatus int, userBody string, contentStatus int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/user/current":
			w.WriteHeader(userStatus)
			_, _ = w.Write([]byte(userBody))
		case strings.HasPrefix(r.URL.Path, "/rest/api/content"):
			w.WriteHeader(contentStatus)
			_, _ = w.Write([]byte(`{"results":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newCredStore(t *testing.T, srv *httptest.Server, root *string) *credStore {
	t.Helper()
	enc, err := EncryptToken("pat", credTestSecret)
	if err != nil {
		t.Fatalf("EncryptToken: %v", err)
	}
	connID := credTestConnID
	return &credStore{
		baseURL: srv.URL,
		conn:    &ConfluenceConnectionRow{ID: connID, UserID: "u1", Token: enc, Status: "active"},
		source: &ConfluenceSourceRow{
			ID: credTestSourceID, KbID: "kb-1", ConnectionID: &connID, SpaceKey: "ENG",
			RootPageID: root, Status: "active", ConsecutiveFailures: 4,
		},
		files: []ConfluenceFileRow{{ID: "f1"}, {ID: "f2"}},
	}
}

func syncDeps(store *credStore) SyncDeps {
	return SyncDeps{Store: store, JWTSecret: credTestSecret, Storage: fakeStorage{}, ChunkService: fakeChunkDeleter{}}
}

type failingChunkDeleter struct{}

func (failingChunkDeleter) DeleteChunksByFileIDsAllDims(context.Context, []string) error {
	return errors.New("vector db down")
}

type recordingCache struct{ kbs []string }

func (c *recordingCache) InvalidateQueryCache(_ context.Context, kbID string) error {
	c.kbs = append(c.kbs, kbID)
	return nil
}

func TestSync_NoConnectionKeepsFilesAndReportsError(t *testing.T) {
	srv := confluenceStub(t, http.StatusUnauthorized, 200)
	root := "123"
	for name, mutate := range map[string]func(*credStore){
		"connection removed (NULL)": func(s *credStore) { s.source.ConnectionID = nil },
		"connection row gone":       func(s *credStore) { s.conn = nil },
		"flagged, still rejected":   func(s *credStore) { s.conn.Status = "error" },
	} {
		t.Run(name, func(t *testing.T) {
			store := newCredStore(t, srv, &root)
			mutate(store)

			err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

			if err == nil || !errors.Is(err, asynq.SkipRetry) {
				t.Fatalf("err = %v, want a failure that skips retries", err)
			}
			if len(store.deletedIDs) != 0 {
				t.Errorf("deleted %v: a missing credential must never delete files", store.deletedIDs)
			}
			if last := store.sourceEdits[len(store.sourceEdits)-1]; last.PageCount != nil {
				t.Errorf("page count reset to %d: the files are still there", *last.PageCount)
			}
			// ConsecutiveFailures was 4: a fifth credential failure must not pause.
			if got := store.lastStatus(); got != "error" {
				t.Errorf("status = %q, want error (a credential problem never auto-pauses)", got)
			}
			// Nor may it count: the next network error would pause the source.
			if got := store.lastFailures(); got != 4 {
				t.Errorf("consecutive failures = %d, want the 4 it had", got)
			}
		})
	}
}

func TestSync_RootPageGoneWithValidTokenDeletesFiles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{{"404", http.StatusNotFound}, {"403", http.StatusForbidden}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := confluenceStub(t, 200, tc.status)
			root := "123"
			store := newCredStore(t, srv, &root)

			err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

			if err == nil || !errors.Is(err, asynq.SkipRetry) {
				t.Fatalf("err = %v, want a failure that skips retries", err)
			}
			if want := []string{"f1", "f2"}; !reflect.DeepEqual(store.deletedIDs, want) {
				t.Errorf("deleted %v, want %v: access lost means the files go", store.deletedIDs, want)
			}
			if store.lastStatus() != "error" || store.lastMessage() != errMsgScopeInaccessible {
				t.Errorf("source = %q / %q, want error / %q", store.lastStatus(), store.lastMessage(), errMsgScopeInaccessible)
			}
			if len(store.connEdits) != 0 {
				t.Errorf("connection edited %v: the token is fine", store.connEdits)
			}
		})
	}
}

func TestSync_WholeSpaceGoneWithValidTokenDeletesFiles(t *testing.T) {
	srv := confluenceStub(t, 200, http.StatusNotFound)
	store := newCredStore(t, srv, nil) // no root page: the whole space

	if err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID); err == nil {
		t.Fatal("want an error")
	}
	if want := []string{"f1", "f2"}; !reflect.DeepEqual(store.deletedIDs, want) {
		t.Errorf("deleted %v, want %v", store.deletedIDs, want)
	}
}

// The guard that keeps this feature from becoming the original incident
// again: when the token itself is rejected, a 403 on the root page proves
// nothing about the page.
func TestSync_ForbiddenWithBrokenTokenKeepsFiles(t *testing.T) {
	srv := confluenceStub(t, http.StatusUnauthorized, http.StatusForbidden)
	root := "123"
	store := newCredStore(t, srv, &root)

	err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if err == nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a failure that skips retries", err)
	}
	if len(store.deletedIDs) != 0 {
		t.Errorf("deleted %v: a broken token must not delete files", store.deletedIDs)
	}
	if len(store.connEdits) != 1 || store.connEdits[0].Status == nil || *store.connEdits[0].Status != "error" {
		t.Errorf("connection edits = %+v, want one flip to error", store.connEdits)
	}
	if got := store.lastStatus(); got != "error" {
		t.Errorf("status = %q, want error (not paused after the fifth failure)", got)
	}
}

func TestSync_RejectedTokenFlagsConnectionAndKeepsFiles(t *testing.T) {
	srv := confluenceStub(t, 200, http.StatusUnauthorized)
	root := "123"
	store := newCredStore(t, srv, &root)

	err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if err == nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a failure that skips retries", err)
	}
	if len(store.deletedIDs) != 0 {
		t.Errorf("deleted %v on a 401", store.deletedIDs)
	}
	if len(store.connEdits) != 1 {
		t.Errorf("connection edits = %+v, want the connection flagged", store.connEdits)
	}
}

// Failures that are not about the credential keep their old behaviour: the
// fifth in a row pauses the source and the task is retried.
func TestSync_OtherFailuresStillPauseAfterFive(t *testing.T) {
	srv := confluenceStub(t, 200, http.StatusInternalServerError)
	root := "123"
	store := newCredStore(t, srv, &root)

	err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if err == nil || errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a retryable failure", err)
	}
	if got := store.lastStatus(); got != "paused" {
		t.Errorf("status = %q, want paused", got)
	}
	if len(store.deletedIDs) != 0 {
		t.Errorf("deleted %v on a 500", store.deletedIDs)
	}
}

// Confluence answers 200 for /user/current even when the token never reached
// it — as an anonymous user — while a private space then answers 404. That
// pair must not count as "the user lost access".
func TestSync_AnonymousAnswerKeepsFiles(t *testing.T) {
	srv := confluenceStubUser(t, 200, `{"type":"anonymous","displayName":"Anonymous"}`, http.StatusNotFound)
	root := "123"
	store := newCredStore(t, srv, &root)

	err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if err == nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a credential failure that skips retries", err)
	}
	if len(store.deletedIDs) != 0 {
		t.Errorf("deleted %v: an anonymous answer is not a working token", store.deletedIDs)
	}
	if len(store.connEdits) != 1 {
		t.Errorf("connection edits = %+v, want the connection flagged", store.connEdits)
	}
}

// A 404 whose token check then fails for a reason that proves nothing (the
// check timed out / 5xx) must neither delete nor flag the connection.
func TestSync_UnverifiableTokenKeepsFilesAndConnection(t *testing.T) {
	srv := confluenceStub(t, http.StatusBadGateway, http.StatusNotFound)
	root := "123"
	store := newCredStore(t, srv, &root)

	err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if err == nil || errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a retryable failure", err)
	}
	if len(store.deletedIDs) != 0 || len(store.connEdits) != 0 {
		t.Errorf("deleted %v, connection edits %v: an unanswered check proves nothing", store.deletedIDs, store.connEdits)
	}
}

// A root 404 together with a rejected token is a credential problem, not an
// ordinary failure that pauses the source.
func TestSync_NotFoundWithRejectedTokenIsCredentialProblem(t *testing.T) {
	srv := confluenceStub(t, http.StatusUnauthorized, http.StatusNotFound)
	root := "123"
	store := newCredStore(t, srv, &root)

	err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if err == nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a failure that skips retries", err)
	}
	if got := store.lastStatus(); got != "error" {
		t.Errorf("status = %q, want error (4 failures + this one must not pause)", got)
	}
	if len(store.connEdits) != 1 {
		t.Errorf("connection edits = %+v, want the connection flagged", store.connEdits)
	}
}

func TestSync_ScopeLossInvalidatesQueryCache(t *testing.T) {
	srv := confluenceStub(t, 200, http.StatusNotFound)
	root := "123"
	store := newCredStore(t, srv, &root)
	store.files = []ConfluenceFileRow{{ID: "f1", KbID: "kb-1"}, {ID: "f2", KbID: "kb-1"}}
	cache := &recordingCache{}
	deps := syncDeps(store)
	deps.QueryCache = cache

	_ = syncConfluenceSource(context.Background(), deps, credTestSourceID)

	if want := []string{"kb-1"}; !reflect.DeepEqual(cache.kbs, want) {
		t.Errorf("invalidated %v, want %v: deleted content must leave cached search results", cache.kbs, want)
	}
}

// A cleanup that fails is retried, not reported as done.
func TestSync_FailedCleanupIsNotReportedAsRemoved(t *testing.T) {
	srv := confluenceStub(t, 200, http.StatusNotFound)
	root := "123"
	store := newCredStore(t, srv, &root)
	deps := syncDeps(store)
	deps.ChunkService = failingChunkDeleter{}

	err := syncConfluenceSource(context.Background(), deps, credTestSourceID)

	if err == nil || errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a retryable failure", err)
	}
	if len(store.deletedIDs) != 0 {
		t.Errorf("rows %v dropped although the chunks could not be: a retry would lose their ids", store.deletedIDs)
	}
	if store.lastMessage() == errMsgScopeInaccessible {
		t.Errorf("source says %q although nothing was removed", errMsgScopeInaccessible)
	}
	// Four failures came before: this fifth one must not pause the source, or
	// the next run would skip it and the revoked pages would stay searchable.
	if got := store.lastStatus(); got != "error" {
		t.Errorf("status = %q, want error (a paused source is never retried)", got)
	}
	if last := store.sourceEdits[len(store.sourceEdits)-1]; last.PageCount != nil {
		t.Errorf("page count reset to %d: the files are still there", *last.PageCount)
	}
}

// Disconnect + reconnect while the sync runs: a verdict reached with the old
// token must not delete anything.
func TestSync_SupersededCredentialDoesNotDelete(t *testing.T) {
	srv := confluenceStub(t, 200, http.StatusNotFound)
	root := "123"
	store := newCredStore(t, srv, &root)
	swapped := &swapStore{credStore: store}

	err := syncConfluenceSource(context.Background(), syncDeps2(swapped), credTestSourceID)

	if err == nil || errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a retryable failure", err)
	}
	if len(store.deletedIDs) != 0 || len(store.sourceEdits) > 1 {
		t.Errorf("deleted %v, source edits %d: the new credential was never consulted", store.deletedIDs, len(store.sourceEdits))
	}
}

// swapStore hands out the connection once, then a different token: what a
// reconnect during the sync looks like.
type swapStore struct {
	*credStore
	reads int
	from  int // reads after the first `from` see the newer token (default 1)
}

func (s *swapStore) GetConfluenceConnectionByID(ctx context.Context, id string) (*ConfluenceConnectionRow, error) {
	c, err := s.credStore.GetConfluenceConnectionByID(ctx, id)
	if c != nil {
		s.reads++
		if s.reads > max(s.from, 1) {
			c.Token = "a-newer-token"
		}
	}
	return c, err
}

func syncDeps2(store ConfluenceStore) SyncDeps {
	return SyncDeps{Store: store, JWTSecret: credTestSecret, Storage: fakeStorage{}, ChunkService: fakeChunkDeleter{}}
}

func TestSync_UndecryptableTokenFlagsConnection(t *testing.T) {
	srv := confluenceStub(t, 200, 200)
	root := "123"
	store := newCredStore(t, srv, &root)
	store.conn.Token = "not-a-ciphertext"

	err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if err == nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want a failure that skips retries", err)
	}
	if len(store.connEdits) != 1 || store.connEdits[0].Status == nil || *store.connEdits[0].Status != "error" {
		t.Errorf("connection edits = %+v, want one flip to error so the source list reports it", store.connEdits)
	}
	if len(store.deletedIDs) != 0 {
		t.Errorf("deleted %v", store.deletedIDs)
	}
}

func pagedFiles() []ConfluenceFileRow {
	p1, p2 := "p1", "p2"
	return []ConfluenceFileRow{{ID: "f1", KbID: "kb-1", ConfluencePageID: &p1}, {ID: "f2", KbID: "kb-1", ConfluencePageID: &p2}}
}

// Pages missing from a successful listing are deleted — but only when the
// token behind that listing is proven. A proxy that drops the token gets a 200
// with the public pages only, and every private page would look "removed".
func TestSync_ListingWithoutProvenTokenDeletesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		userStatus int
		userBody   string
	}{
		"anonymous":    {200, `{"type":"anonymous"}`},
		"check failed": {http.StatusBadGateway, `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			srv := confluenceStubUser(t, tc.userStatus, tc.userBody, 200)
			store := newCredStore(t, srv, nil)
			store.files = pagedFiles()

			err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

			if err == nil {
				t.Fatal("want an error")
			}
			if len(store.deletedIDs) != 0 {
				t.Errorf("deleted %v on the word of an unproven listing", store.deletedIDs)
			}
		})
	}
}

// Control for the test above: with a proven token the same empty listing does
// remove the pages (a page deleted in Confluence goes from the KB).
func TestSync_ListingWithProvenTokenDeletesMissingPages(t *testing.T) {
	srv := confluenceStub(t, 200, 200)
	store := newCredStore(t, srv, nil)
	store.files = pagedFiles()

	_ = syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	got := append([]string(nil), store.deletedIDs...)
	sort.Strings(got)
	if want := []string{"f1", "f2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deleted %v, want %v", got, want)
	}
}

// A rejection reached with an old token must not disable the token the owner
// has just put in its place.
func TestSync_StaleRejectionDoesNotFlagRenewedConnection(t *testing.T) {
	srv := confluenceStub(t, http.StatusUnauthorized, http.StatusUnauthorized)
	root := "123"
	store := newCredStore(t, srv, &root)
	swapped := &swapStore{credStore: store, from: 1}

	_ = syncConfluenceSource(context.Background(), syncDeps2(swapped), credTestSourceID)

	if len(store.connEdits) != 0 {
		t.Errorf("connection edits %+v: the renewed token was never rejected", store.connEdits)
	}
}

// One rejected call flags the connection. When the token works again the next
// sync notices by itself: no owner has to press Verify after a proxy fault.
func TestSync_FlaggedConnectionHealsWhenTheTokenWorks(t *testing.T) {
	srv := confluenceStub(t, 200, 200)
	store := newCredStore(t, srv, nil)
	store.conn.Status = "error"
	store.files = nil

	if err := syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(store.connEdits) != 1 || store.connEdits[0].Status == nil || *store.connEdits[0].Status != "active" {
		t.Errorf("connection edits = %+v, want one flip back to active", store.connEdits)
	}
	if got := store.lastStatus(); got != "active" {
		t.Errorf("source status = %q, want active", got)
	}
}

// Lost access never pauses the source, so it must not count towards the pause.
func TestSync_ScopeLossDoesNotCountTowardsThePause(t *testing.T) {
	srv := confluenceStub(t, 200, http.StatusNotFound)
	store := newCredStore(t, srv, nil)

	_ = syncConfluenceSource(context.Background(), syncDeps(store), credTestSourceID)

	if got := store.lastMessage(); got != errMsgScopeInaccessible {
		t.Fatalf("message = %q, want %q", got, errMsgScopeInaccessible)
	}
	if got := store.lastFailures(); got != 4 {
		t.Errorf("consecutive failures = %d, want the 4 it had", got)
	}
}
