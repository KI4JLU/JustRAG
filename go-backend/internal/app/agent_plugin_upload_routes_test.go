package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/redisclient"
)

// Oracle: the chain answers 401/403 before the limiter counts, and the budget
// is per admin, not per address.
func TestPluginUploadChain(t *testing.T) {
	chains := routeChains(t)
	require.Equal(t, "pluginUploadChain", chains["POST /api/admin/agent-plugins/upload"])
	require.Equal(t, "pluginUploadChain", chains["POST /api/admin/agent-plugins/{id}/upload"])
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	rc := &routeCtx{authMw: auth.NewMiddleware(searchTestSecret, auth.NewBlacklist((&redisclient.Client{Client: client}).NewBlacklistAdapter(), false)),
		infra: &serverInfra{rdb: &redisclient.Client{Client: client}}}
	handler := rc.pluginUploadChain(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	call := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.RemoteAddr = "192.0.2.1:1234"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusUnauthorized, call("").Code)
	require.Equal(t, http.StatusForbidden, call(mintJWT(t, searchTestSecret, "user", auth.RoleUser)).Code)
	require.Empty(t, mr.Keys())
	alice := mintJWT(t, searchTestSecret, "alice", auth.RoleAdmin)
	for range 10 {
		require.Equal(t, http.StatusCreated, call(alice).Code)
	}
	assertLimited(t, call(alice))
	require.Equal(t, http.StatusCreated, call(mintJWT(t, searchTestSecret, "bob", auth.RoleSuperAdmin)).Code)
}

// Oracle: the global 1 MiB cap must not cut a zip the handler accepts (8 MiB),
// and must still apply to every sibling plugin route.
func TestPluginUploadSkipsGlobalBodyCap(t *testing.T) {
	cases := map[string]bool{
		"POST /api/admin/agent-plugins/upload":             true,
		"POST /api/admin/agent-plugins/abc/upload":         true,
		"GET /api/admin/agent-plugins/abc/upload":          false,
		"POST /api/admin/agent-plugins":                    false,
		"POST /api/admin/agent-plugins/abc/sync":           false,
		"POST /api/admin/agent-plugins/abc/upload/x":       false,
		"POST /api/admin/agent-plugins//upload":            false,
		"PUT /api/admin/agent-plugins/abc":                 false,
		"POST /api/admin/agent-plugins/upload/extra":       false,
		"POST /api/admin/agent-plugins/abc/activate":       false,
		"POST /api/webhooks/agent-plugins/abc":             false,
		"POST /api/admin/agent-plugins/abc/webhook-secret": false,
	}
	body := strings.Repeat("x", 2<<20)
	for route, exempt := range cases {
		method, path, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		require.Equal(t, exempt, isUploadExempt(r), route)
		var read int
		handler := globalBodyCap(1 << 20)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n, _ := io.Copy(io.Discard, r.Body)
			read = int(n)
		}))
		handler.ServeHTTP(httptest.NewRecorder(), r)
		require.Equal(t, exempt, read == len(body), route)
	}
}
