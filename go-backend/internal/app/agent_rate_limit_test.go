package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/redisclient"
)

func TestAgentRateLimits(t *testing.T) {
	chains := routeChains(t)
	require.Equal(t, "AgentGenerateChain", chains["POST /api/chats/{id}/context/compact"])
	require.Equal(t, "agentChatChain", chains["POST /api/agents/{agentId}/agui/chat"])
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	rdb := &redisclient.Client{Client: client}
	rc := &routeCtx{authMw: auth.NewMiddleware(searchTestSecret, auth.NewBlacklist(rdb.NewBlacklistAdapter(), false)), infra: &serverInfra{rdb: rdb}}
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	chat, generate := rc.agentChatChain(ok), rc.AgentGenerateChain(ok)
	call := func(handler http.Handler, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.RemoteAddr = "192.0.2.1:1234"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	alice := mintJWT(t, searchTestSecret, "alice", auth.RoleUser)
	bob := mintJWT(t, searchTestSecret, "bob", auth.RoleUser)
	require.Equal(t, http.StatusUnauthorized, call(chat, "").Code)
	require.Equal(t, http.StatusUnauthorized, call(generate, "").Code)
	require.Empty(t, mr.Keys())
	for range 20 {
		require.Equal(t, http.StatusNoContent, call(chat, alice).Code)
	}
	assertLimited(t, call(chat, alice))
	require.Equal(t, http.StatusNoContent, call(chat, bob).Code)
	for range 10 {
		require.Equal(t, http.StatusNoContent, call(generate, alice).Code)
	}
	assertLimited(t, call(generate, alice))
	require.Equal(t, http.StatusNoContent, call(generate, bob).Code)
	require.ElementsMatch(t, []string{"rl:agent_chat:user:alice", "rl:agent_chat:user:bob", "rl:agent_generate:user:alice", "rl:agent_generate:user:bob"}, mr.Keys())
}

func TestPluginWebhookAcceptsAnonymousRequestsWithinIPLimit(t *testing.T) {
	require.Equal(t, "pluginWebhookChain", routeChains(t)["POST /api/webhooks/agent-plugins/{id}"])
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	rc := &routeCtx{infra: &serverInfra{rdb: &redisclient.Client{Client: client}}}
	handler := rc.pluginWebhookChain(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	call := func(addr string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for range 60 {
		require.Equal(t, http.StatusAccepted, call("192.0.2.1:1234").Code)
	}
	limited := call("192.0.2.1:5678")
	require.Equal(t, http.StatusTooManyRequests, limited.Code)
	require.NotEmpty(t, limited.Header().Get("Retry-After"))
	require.Equal(t, http.StatusAccepted, call("192.0.2.2:1234").Code)
}
