package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/redisclient"
)

// rowVersions stands in for users.session_version.
type rowVersions struct {
	mu   sync.Mutex
	rows map[string]int64
	err  error
}

func (r *rowVersions) SessionVersion(_ context.Context, id string) (int64, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return 0, false, r.err
	}
	v, ok := r.rows[id]
	return v, ok, nil
}

func (r *rowVersions) bump(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows[id]++
}

// sessionEnv is one server process: a middleware with its own generation
// cache, over a Redis and a users table it may share with other processes.
type sessionEnv struct {
	mr   *miniredis.Miniredis
	rows *rowVersions
	bl   *auth.Blacklist
	mw   *auth.Middleware
}

func newSessionEnv(t *testing.T) *sessionEnv {
	t.Helper()
	mr := miniredis.RunT(t)
	return newProcess(t, mr, &rowVersions{rows: map[string]int64{"u1": 0}})
}

// newProcess is another server process on the same Redis and table.
func newProcess(t *testing.T, mr *miniredis.Miniredis, rows *rowVersions) *sessionEnv {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	bl := auth.NewBlacklist((&redisclient.Client{Client: rdb}).NewBlacklistAdapter(), false)
	bl.SetSessionVersions(auth.NewSessionVersions(rows))
	return &sessionEnv{mr: mr, rows: rows, bl: bl, mw: auth.NewMiddleware(testSecret, bl)}
}

// token signs a token for u1 issued at iat; sv < 0 leaves the generation out
// (a token from before generations existed).
func (e *sessionEnv) token(t *testing.T, sv int64, iat time.Time) string {
	t.Helper()
	c := auth.Claims{
		ID: "u1", Username: "alice", Role: "user", JTI: "jti-" + strconv.FormatInt(iat.UnixNano(), 10) + strconv.FormatInt(sv, 10),
		IssuedAt: iat.Unix(), ExpiresAt: iat.Add(time.Hour).Unix(),
	}
	if sv >= 0 {
		c.SessionVersion, c.HasSessionVersion = sv, true
	}
	return makeToken(t, testSecret, c)
}

func (e *sessionEnv) status(tok string) int {
	h := e.mw.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// revoke is a committed change in this process: generation raised, then the
// cutoff written.
func (e *sessionEnv) revoke(t *testing.T) {
	t.Helper()
	e.rows.bump("u1")
	if err := e.bl.RevokeUserTokens(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
}

// setCutoff writes u1's cutoff by hand (Unix ms).
func (e *sessionEnv) setCutoff(t *testing.T, ms int64) {
	t.Helper()
	if err := e.mr.Set("user:tokens:invalidated:u1", strconv.FormatInt(ms, 10)); err != nil {
		t.Fatal(err)
	}
}

// TestSession_GenerationDecides. Oracle: a token is valid exactly while the
// generation it carries is the user's current one.
func TestSession_GenerationDecides(t *testing.T) {
	e := newSessionEnv(t)
	now := time.Now()
	if got := e.status(e.token(t, 0, now)); got != http.StatusOK {
		t.Fatalf("current generation: %d, want 200", got)
	}
	e.revoke(t)
	if got := e.status(e.token(t, 0, now)); got != http.StatusUnauthorized {
		t.Errorf("older generation: %d, want 401", got)
	}
	if got := e.status(e.token(t, 1, time.Now())); got != http.StatusOK {
		t.Errorf("new generation: %d, want 200", got)
	}
}

// TestSession_WarmReplicaAcceptsNewToken. Oracle: a cached generation never
// refuses a token on its own — process A cached generation 0, the change ran
// on B and B's cutoff is lost, yet the token of a login after the change is
// accepted by A on its first request. The old token passing on A until the
// re-read is the accepted window (SessionVersions.Matches); once A has read
// the row it is refused.
func TestSession_WarmReplicaAcceptsNewToken(t *testing.T) {
	a := newSessionEnv(t)
	b := newProcess(t, a.mr, a.rows)
	old := a.token(t, 0, time.Now())
	if got := a.status(old); got != http.StatusOK {
		t.Fatalf("warm-up: %d, want 200", got)
	}
	b.revoke(t)
	a.mr.Del("user:tokens:invalidated:u1")
	if got := a.status(old); got != http.StatusOK {
		t.Fatalf("accepted window (stale cache, cutoff lost): %d, want 200", got)
	}
	if got := a.status(a.token(t, 1, time.Now())); got != http.StatusOK {
		t.Errorf("new token on the warm replica: %d, want 200", got)
	}
	if got := a.status(old); got != http.StatusUnauthorized {
		t.Errorf("old token after the re-read: %d, want 401", got)
	}
}

// TestSession_OldWriterCutoff is a revocation by a server that does not raise
// generations yet (rolling upgrade): only the cutoff is written. Oracle: a
// token with a generation issued in an earlier second than the cutoff is
// refused; one issued in the cutoff's own second passes, since the
// generation still matches.
func TestSession_OldWriterCutoff(t *testing.T) {
	e := newSessionEnv(t)
	sec := time.Now().Truncate(time.Second)
	e.setCutoff(t, sec.UnixMilli()+500)
	if got := e.status(e.token(t, 0, sec.Add(-2*time.Second))); got != http.StatusUnauthorized {
		t.Errorf("token from an earlier second: %d, want 401", got)
	}
	if got := e.status(e.token(t, 0, sec)); got != http.StatusOK {
		t.Errorf("token from the cutoff's second: %d, want 200", got)
	}
}

// TestSession_IssuedAfterCutoffUnderOldGeneration is the in-flight issuance
// gap: a login that read the row before the change signs its token after
// the cutoff. Oracle: the generation, which the token carries from the read,
// is the old one — refused, although its iat is after the cutoff.
func TestSession_IssuedAfterCutoffUnderOldGeneration(t *testing.T) {
	e := newSessionEnv(t)
	e.revoke(t)
	late := time.Now().Add(2 * time.Second)
	if got := e.status(e.token(t, 0, late)); got != http.StatusUnauthorized {
		t.Errorf("old generation signed after the cutoff: %d, want 401", got)
	}
}

// TestSession_SameSecondLogin is the second-vs-millisecond gap. Oracle: a
// token issued under the new generation is valid on its first request even
// when its whole-second iat lies before the millisecond cutoff.
func TestSession_SameSecondLogin(t *testing.T) {
	e := newSessionEnv(t)
	e.rows.bump("u1")
	iat := time.Now().Truncate(time.Second)
	e.setCutoff(t, iat.UnixMilli()+900) // revoked 900 ms into the second the token was issued in
	if got := e.status(e.token(t, 1, iat)); got != http.StatusOK {
		t.Errorf("new-generation token from the cutoff's second: %d, want 200", got)
	}
	if got := e.status(e.token(t, 0, iat)); got != http.StatusUnauthorized {
		t.Errorf("old-generation token from the cutoff's second: %d, want 401", got)
	}
}

// TestSession_CutoffLossRevivesNothing is the eviction / outage gap. Oracle:
// the revoked token stays refused when the cutoff key is gone and when Redis
// is unreachable — the users table decides, read by a process that has
// nothing cached.
func TestSession_CutoffLossRevivesNothing(t *testing.T) {
	e := newSessionEnv(t)
	old := e.token(t, 0, time.Now())
	e.revoke(t)
	e.mr.Del("user:tokens:invalidated:u1")
	fresh := newProcess(t, e.mr, e.rows)
	if got := fresh.status(old); got != http.StatusUnauthorized {
		t.Errorf("after eviction: %d, want 401", got)
	}
	e.mr.Close()
	down := newProcess(t, miniredis.RunT(t), e.rows)
	down.mr.Close()
	if got := down.status(old); got != http.StatusUnauthorized {
		t.Errorf("with Redis down: %d, want 401", got)
	}
}

// TestSession_OtherProcessRevocation. Oracle: a process that cached the old
// generation refuses the old token on the next request after another
// process's revocation wrote its cutoff — it does not wait for its cache to
// expire.
func TestSession_OtherProcessRevocation(t *testing.T) {
	a := newSessionEnv(t)
	b := newProcess(t, a.mr, a.rows)
	old := a.token(t, 0, time.Now())
	if got := a.status(old); got != http.StatusOK {
		t.Fatalf("before: %d, want 200", got)
	}
	b.revoke(t)
	if got := a.status(old); got != http.StatusUnauthorized {
		t.Errorf("process A after B's revocation: %d, want 401", got)
	}
	if got := a.status(a.token(t, 1, time.Now())); got != http.StatusOK {
		t.Errorf("process A, new generation: %d, want 200", got)
	}
}

// TestSession_DeletedUser. Oracle: a user without a row holds no session.
func TestSession_DeletedUser(t *testing.T) {
	e := newSessionEnv(t)
	tok := e.token(t, 0, time.Now())
	e.rows.mu.Lock()
	delete(e.rows.rows, "u1")
	e.rows.mu.Unlock()
	if err := e.bl.RevokeUserTokens(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
	if got := e.status(tok); got != http.StatusUnauthorized {
		t.Errorf("deleted user: %d, want 401", got)
	}
}

// TestSession_ReadFailureFailsClosed. Oracle: an unknown generation never
// admits a token — Authenticate answers 503 (not 401: the session may be
// fine), OptionalAuth serves the request anonymously.
func TestSession_ReadFailureFailsClosed(t *testing.T) {
	e := newSessionEnv(t)
	e.rows.err = errors.New("db down")
	tok := e.token(t, 0, time.Now())
	if got := e.status(tok); got != http.StatusServiceUnavailable {
		t.Errorf("Authenticate: %d, want 503", got)
	}
	var user *auth.Claims
	h := e.mw.OptionalAuth(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { user = auth.UserFromContext(r.Context()) }))
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	h.ServeHTTP(httptest.NewRecorder(), req)
	if user != nil {
		t.Error("OptionalAuth attached a user whose generation is unknown")
	}
}

// TestSession_TokenWithoutGeneration. Oracle: a token from before
// generations existed counts as generation 0 and keeps the cutoff rule — it
// passes while the user is at 0 and no later cutoff exists, and is refused
// by either.
func TestSession_TokenWithoutGeneration(t *testing.T) {
	e := newSessionEnv(t)
	now := time.Now()
	if got := e.status(e.token(t, -1, now)); got != http.StatusOK {
		t.Fatalf("generation 0, no cutoff: %d, want 200", got)
	}
	e.setCutoff(t, now.Add(time.Second).UnixMilli())
	if got := e.status(e.token(t, -1, now)); got != http.StatusUnauthorized {
		t.Errorf("issued before a cutoff: %d, want 401", got)
	}
	e.mr.Del("user:tokens:invalidated:u1")
	e.rows.bump("u1")
	e.bl.SessionVersions().Forget("u1")
	if got := e.status(e.token(t, -1, now)); got != http.StatusUnauthorized {
		t.Errorf("user past generation 0, cutoff gone: %d, want 401", got)
	}
}

// TestSession_GenerationAwareCutoffNeverRefusesCurrentToken: a revocation
// whose commit and cutoff write straddle a second boundary — a login read
// the new generation and signed in the earlier second, the marked cutoff
// landed in the next one. Oracle: a cutoff written with the generation
// marker never refuses a token whose generation is current; the same
// cutoff without the marker (legacy writer) does.
func TestSession_GenerationAwareCutoffNeverRefusesCurrentToken(t *testing.T) {
	e := newSessionEnv(t)
	e.rows.bump("u1")
	sec := time.Now().Truncate(time.Second)
	tok := e.token(t, 1, sec)
	cutoff := strconv.FormatInt(sec.UnixMilli()+1500, 10)
	if err := e.mr.Set("user:tokens:invalidated:gen:u1", cutoff); err != nil {
		t.Fatal(err)
	}
	if err := e.mr.Set("user:tokens:invalidated:u1", cutoff); err != nil {
		t.Fatal(err)
	}
	if got := e.status(tok); got != http.StatusOK {
		t.Errorf("marked cutoff in a later second, current generation: %d, want 200", got)
	}
	e.mr.Del("user:tokens:invalidated:gen:u1")
	if got := e.status(tok); got != http.StatusUnauthorized {
		t.Errorf("same cutoff unmarked (legacy): %d, want 401", got)
	}
}

// TestSession_RevokeWritesMarkedCutoff. Oracle: RevokeUserTokens writes the
// marker with the cutoff's value, so its own cutoff is generation-aware.
func TestSession_RevokeWritesMarkedCutoff(t *testing.T) {
	e := newSessionEnv(t)
	e.revoke(t)
	cutoff, _ := e.mr.Get("user:tokens:invalidated:u1")
	marker, _ := e.mr.Get("user:tokens:invalidated:gen:u1")
	if cutoff == "" || marker != cutoff {
		t.Errorf("cutoff %q, marker %q; want the same value", cutoff, marker)
	}
}

// TestRevalidateSession_OutageIsNotDenial. Oracle: with Redis or the users
// table down the check still fails closed, but only an ended session carries
// ErrSessionDenied.
func TestRevalidateSession_OutageIsNotDenial(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	rows := &rowVersions{rows: map[string]int64{"u1": 0}}
	bl := auth.NewBlacklist((&redisclient.Client{Client: rdb}).NewBlacklistAdapter(), true)
	bl.SetSessionVersions(auth.NewSessionVersions(rows))
	mw := auth.NewMiddleware(testSecret, bl)
	now := time.Now()
	claims := &auth.Claims{ID: "u1", JTI: "jti", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix(), HasSessionVersion: true}
	check := func(name string, wantErr, denied bool) {
		t.Helper()
		err := mw.RevalidateSession(t.Context(), claims)
		if (err != nil) != wantErr || errors.Is(err, auth.ErrSessionDenied) != denied {
			t.Errorf("%s: err = %v, want error %v, denied %v", name, err, wantErr, denied)
		}
	}
	check("valid", false, false)
	mr.SetError("LOADING")
	check("redis down", true, false)
	mr.SetError("")
	rows.mu.Lock()
	rows.err = errors.New("db down")
	rows.mu.Unlock()
	check("database down", true, false)
	rows.mu.Lock()
	rows.err = nil
	rows.mu.Unlock()
	bl.Add(t.Context(), "jti", now.Add(time.Hour))
	check("logged out", true, true)
}
