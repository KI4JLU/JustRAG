//go:build integration

package authhandler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/redisclient"
	"github.com/justrag/go-backend/internal/users"
)

const genSecret = "session-generation-test-secret-32-chars-min"

// genProcess is one server process: login handler, users handler and auth
// middleware over the real users table, with its own generation cache, on a
// Redis it may share with other processes.
type genProcess struct {
	bl    *auth.Blacklist
	login *authhandler.Handler
	users *users.Handler
	mw    *auth.Middleware
}

func newGenProcess(t *testing.T, pool *pgxpool.Pool, redisAddr string) *genProcess {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr})
	t.Cleanup(func() { _ = rdb.Close() })
	bl := auth.NewBlacklist((&redisclient.Client{Client: rdb}).NewBlacklistAdapter(), false)
	bl.SetSessionVersions(auth.NewSessionVersions(users.NewStore(pool)))
	return &genProcess{
		bl:    bl,
		login: authhandler.NewHandler(authhandler.NewStore(pool), genSecret, bl),
		users: users.NewHandler(users.NewStore(pool), bl),
		mw:    auth.NewMiddleware(genSecret, bl),
	}
}

// genUser inserts a local user with password pw and returns id and username.
func genUser(t *testing.T, pool *pgxpool.Pool, pw string) (string, string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("gen-%d", time.Now().UnixNano())
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO users (username, password_hash, auth_method, role)
		VALUES ($1, $2, 'local', 'user') RETURNING id::text`, name, string(hash)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id)
	})
	return id, name
}

func (p *genProcess) doLogin(t *testing.T, username, pw string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "password": pw})
	rr := httptest.NewRecorder()
	p.login.Login(rr, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body)))
	if rr.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rr.Code, rr.Body)
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp.Token
}

// status is the middleware's answer to a request carrying tok.
func (p *genProcess) status(tok string) int {
	h := p.mw.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr.Code
}

// resetPassword is a superadmin's password reset through the users route.
func (p *genProcess) resetPassword(t *testing.T, id, pw string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"password": pw})
	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader(body))
	req.SetPathValue("id", id)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: uuid.NewString(), Role: auth.RoleSuperAdmin}))
	rr := httptest.NewRecorder()
	p.users.UpdateUser(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("reset password: %d %s", rr.Code, rr.Body)
	}
}

// signAt mints what a login that read row signs at iat.
func signAt(t *testing.T, row *users.UserRow, iat time.Time) string {
	t.Helper()
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"id": row.ID, "username": row.Username, "role": row.Role, "jti": uuid.NewString(),
		"iat": iat.Unix(), "exp": iat.Add(time.Hour).Unix(),
		auth.ClaimSessionVersion: row.SessionVersion,
	}).SignedString([]byte(genSecret))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func iatOf(t *testing.T, tok string) int64 {
	t.Helper()
	c, err := auth.ParseToken(tok, genSecret)
	if err != nil {
		t.Fatal(err)
	}
	return c.IssuedAt
}

// TestSessionGeneration_Interleavings_PG: a password change against every
// order a login can take around it. Oracle: the acceptance criteria — a
// token minted under the old generation is refused after the change however
// login and change interleave; a login right after the change works on its
// first request.
func TestSessionGeneration_Interleavings_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	mr := miniredis.RunT(t)
	p := newGenProcess(t, pool, mr.Addr())
	id, name := genUser(t, pool, "old-password-1")

	// Login completes before the change.
	before := p.doLogin(t, name, "old-password-1")
	if got := p.status(before); got != http.StatusOK {
		t.Fatalf("before the change: %d, want 200", got)
	}

	// Login read the row (old hash, old generation) before the change …
	staleRow, err := authhandler.NewStore(pool).GetUserByUsername(ctx, name)
	if err != nil || staleRow == nil {
		t.Fatalf("read row: %v", err)
	}

	p.resetPassword(t, id, "new-password-2")

	// … and signs only after the change and its cutoff.
	inFlight := signAt(t, staleRow, time.Now().Add(time.Second))

	if got := p.status(before); got != http.StatusUnauthorized {
		t.Errorf("token issued before the change: %d, want 401", got)
	}
	if got := p.status(inFlight); got != http.StatusUnauthorized {
		t.Errorf("token signed after the cutoff from a row read before the change: %d, want 401", got)
	}

	// A login right after the change, in the same second as the revocation:
	// pin the cutoff 999 ms into the token's second, which the old
	// iat-vs-cutoff rule refused.
	after := p.doLogin(t, name, "new-password-2")
	cutoff := iatOf(t, after)*1000 + 999
	if err := mr.Set("user:tokens:invalidated:"+id, fmt.Sprint(cutoff)); err != nil {
		t.Fatal(err)
	}
	if !p.bl.IsUserTokenInvalidated(ctx, id, iatOf(t, after)) {
		t.Fatal("setup: the cutoff does not lie after the token's iat")
	}
	if got := p.status(after); got != http.StatusOK {
		t.Errorf("first request after a login in the revocation's second: %d, want 200", got)
	}

	// A process that cached the old generation before the change refuses the
	// old token as soon as the cutoff is there (no cache TTL wait). The
	// hand-set cutoff above goes first: it lies in the future.
	mr.Del("user:tokens:invalidated:" + id)
	other := newGenProcess(t, pool, mr.Addr())
	fresh := other.doLogin(t, name, "new-password-2")
	if got := other.status(fresh); got != http.StatusOK {
		t.Fatalf("other process, current token: %d, want 200", got)
	}
	p.resetPassword(t, id, "new-password-3")
	if got := other.status(fresh); got != http.StatusUnauthorized {
		t.Errorf("other process after a change elsewhere: %d, want 401", got)
	}
}

// TestSessionGeneration_CutoffLoss_PG: the Redis cutoff is evicted, or Redis
// is down. Oracle: a revoked token stays revoked — the generation in the
// users table decides, read by a process with nothing cached.
func TestSessionGeneration_CutoffLoss_PG(t *testing.T) {
	pool := testPool(t)
	mr := miniredis.RunT(t)
	p := newGenProcess(t, pool, mr.Addr())
	id, name := genUser(t, pool, "old-password-1")
	old := p.doLogin(t, name, "old-password-1")
	p.resetPassword(t, id, "new-password-2")

	mr.Del("user:tokens:invalidated:" + id)
	if got := newGenProcess(t, pool, mr.Addr()).status(old); got != http.StatusUnauthorized {
		t.Errorf("cutoff evicted: %d, want 401", got)
	}

	dead := miniredis.RunT(t)
	addr := dead.Addr()
	dead.Close()
	if got := newGenProcess(t, pool, addr).status(old); got != http.StatusUnauthorized {
		t.Errorf("Redis down: %d, want 401", got)
	}
}

// TestSessionGeneration_RefusedChangeEndsNothing_PG: a password change whose
// guard no longer matches (the row changed after it was read) is rolled
// back as a whole. Oracle: the generation is unchanged, so the existing
// session stays valid even though the users route ran.
func TestSessionGeneration_RefusedChangeEndsNothing_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	mr := miniredis.RunT(t)
	p := newGenProcess(t, pool, mr.Addr())
	id, name := genUser(t, pool, "old-password-1")
	tok := p.doLogin(t, name, "old-password-1")

	newHash := "never-stored"
	row, err := users.NewStore(pool).UpdateUserGuarded(ctx, id, users.UserUpdate{PasswordHash: &newHash},
		users.UserGuard{PasswordHash: "stale-hash", Role: "user", AuthMethod: users.AuthMethodLocal})
	if err != nil || row != nil {
		t.Fatalf("guarded write = %v, %v; want nothing written", row, err)
	}
	if got := p.status(tok); got != http.StatusOK {
		t.Errorf("after a refused change: %d, want 200", got)
	}
}

// TestEndSessions_PG: the back-channel logout's write. Oracle: the column —
// raised by one; a missing user is no error.
func TestEndSessions_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	store := authhandler.NewStore(pool)
	id, _ := genUser(t, pool, "old-password-1")
	if err := store.EndSessions(ctx, id); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetUserByID(ctx, id)
	if err != nil || row == nil || row.SessionVersion != 1 {
		t.Fatalf("after EndSessions: %+v, %v; want generation 1", row, err)
	}
	if err := store.EndSessions(ctx, uuid.NewString()); err != nil {
		t.Errorf("missing user: %v, want nil", err)
	}
}

// TestSessionGeneration_WarmReplica_PG: process A cached the generation from
// before a change made on process B, and B's cutoff is lost. Oracle: the
// token of a login after the change is accepted by A on its first request —
// a cached generation never refuses a token without the row being read again.
func TestSessionGeneration_WarmReplica_PG(t *testing.T) {
	pool := testPool(t)
	mr := miniredis.RunT(t)
	a := newGenProcess(t, pool, mr.Addr())
	b := newGenProcess(t, pool, mr.Addr())
	id, name := genUser(t, pool, "old-password-1")
	if got := a.status(a.doLogin(t, name, "old-password-1")); got != http.StatusOK {
		t.Fatalf("warm-up on A: %d, want 200", got)
	}
	b.resetPassword(t, id, "new-password-2")
	mr.Del("user:tokens:invalidated:" + id)
	fresh := b.doLogin(t, name, "new-password-2")
	if got := a.status(fresh); got != http.StatusOK {
		t.Errorf("new token on the warm replica A: %d, want 200", got)
	}
}

// TestSessionGeneration_OldWriter_PG: during a rolling upgrade a server that
// does not raise generations yet ends the user's sessions without a row
// change (its OIDC back-channel logout writes only the cutoff). Oracle: a
// token issued in an earlier second than that unmarked cutoff is refused
// although its generation still matches; a login in the cutoff's own second
// is accepted on its first request.
func TestSessionGeneration_OldWriter_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	mr := miniredis.RunT(t)
	p := newGenProcess(t, pool, mr.Addr())
	id, name := genUser(t, pool, "old-password-1")
	row, err := authhandler.NewStore(pool).GetUserByID(ctx, id)
	if err != nil || row == nil {
		t.Fatalf("read row: %v", err)
	}
	older := signAt(t, row, time.Now().Add(-2*time.Second))
	if got := p.status(older); got != http.StatusOK {
		t.Fatalf("before the demotion: %d, want 200", got)
	}

	// The old server's logout: a cutoff without the generation marker.
	fresh := p.doLogin(t, name, "old-password-1")
	if err := mr.Set("user:tokens:invalidated:"+id, fmt.Sprint(iatOf(t, fresh)*1000+500)); err != nil {
		t.Fatal(err)
	}
	if got := p.status(older); got != http.StatusUnauthorized {
		t.Errorf("token from before the old server's cutoff: %d, want 401", got)
	}
	if got := p.status(fresh); got != http.StatusOK {
		t.Errorf("login in the cutoff's second: %d, want 200", got)
	}
}

// TestSessionGeneration_DisabledHoldsNoSession_PG: an account disabled by a
// raw UPDATE (as a server of the previous version writes it, no cutoff).
// Oracle: the trigger raises the generation and the generation read counts a
// disabled account as holding no session, so its token is refused by a
// process with nothing cached.
func TestSessionGeneration_DisabledHoldsNoSession_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	mr := miniredis.RunT(t)
	p := newGenProcess(t, pool, mr.Addr())
	id, name := genUser(t, pool, "old-password-1")
	tok := p.doLogin(t, name, "old-password-1")
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := newGenProcess(t, pool, mr.Addr()).status(tok); got != http.StatusUnauthorized {
		t.Errorf("disabled account: %d, want 401", got)
	}
}

// TestSessionGeneration_ReEnable_PG: process A cached "no session" while the
// account was disabled; it is enabled again and the user logs in. Oracle:
// the new token is accepted on its first request — a cached "no session"
// is read again before it refuses — while the token from before the disable
// stays refused.
func TestSessionGeneration_ReEnable_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	mr := miniredis.RunT(t)
	a := newGenProcess(t, pool, mr.Addr())
	id, name := genUser(t, pool, "old-password-1")
	old := a.doLogin(t, name, "old-password-1")
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := a.status(old); got != http.StatusUnauthorized {
		t.Fatalf("while disabled: %d, want 401", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled_at = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := a.status(a.doLogin(t, name, "old-password-1")); got != http.StatusOK {
		t.Errorf("first request after re-enable: %d, want 200", got)
	}
	if got := a.status(old); got != http.StatusUnauthorized {
		t.Errorf("token from before the disable: %d, want 401", got)
	}
}
