//go:build integration

package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
)

func TestOwnerAgentHistoryWhenUnavailable(t *testing.T) {
	ctx := t.Context()
	base := conflictTestPool(t)
	topicChat := seedChat(t, base, uuid.NewString())
	kb, owner := chatOwner(t, base, topicChat)
	ensureOwner(t, base, kb, owner)
	other := agentChatUser(t, base)
	// Shadow both global settings on the fixture's single connection.
	cfg := base.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE harness_agent_settings (LIKE public.harness_agent_settings INCLUDING ALL);
		CREATE TEMP TABLE site_configs(key text PRIMARY KEY, value text NOT NULL);
		INSERT INTO site_configs VALUES ('agent_chat_enabled','true');
		INSERT INTO harness_agent_settings VALUES ('atlas','Display name','private settings',4,'off')`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE chats SET harness_agent_id='atlas',type='agent' WHERE id=$1`, topicChat)
	require.NoError(t, err)
	var unbound string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO chats(user_id,title,type,harness_agent_id)
		VALUES($1,'Unbound','agent','atlas') RETURNING id`, owner).Scan(&unbound))
	store := NewStore(pool)
	kbStore := kbaccess.NewStore(pool)
	h := NewHandler(store, nil, nil, WithKBAccess(kbStore), WithAgentHistory(store), WithSiteConfigReader(store))
	a := NewAgentChatHandler(AgentChatDeps{Store: store, SiteConfig: store})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/chats", h.ListAllChats)
	mux.HandleFunc("GET /api/chats/{id}", h.GetChat)
	mux.HandleFunc("GET /api/chats/{id}/messages", h.GetMessages)
	mux.Handle("GET /api/kb/{id}/chats", kbaccess.NewMiddleware(kbStore).RequireKBUse()(http.HandlerFunc(h.ListChats)))
	mux.HandleFunc("GET /api/agents", a.ListAgents)
	mux.HandleFunc("GET /api/agents/{agentId}/chats", a.ListAgentChats)
	mux.HandleFunc("POST /api/agents/{agentId}/agui/chat", a.SendAgent)
	call := func(method, path, user, role, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req.WithContext(auth.WithUser(ctx, &auth.Claims{ID: user, Role: role})))
		require.Equal(t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
		require.NotContains(t, w.Body.String(), "private settings")
		require.NotContains(t, w.Body.String(), `"model"`)
		return w.Body.String()
	}
	detail := "/api/chats/" + unbound
	const list = "/api/agents/atlas/chats"
	for _, availability := range []string{"off", "admins"} {
		_, err = pool.Exec(ctx, `UPDATE harness_agent_settings SET availability=$1`, availability)
		require.NoError(t, err)
		for _, path := range []string{detail, "/api/chats/" + topicChat, list, "/api/chats", "/api/chats?limit=20", "/api/kb/" + kb + "/chats"} {
			wire := call("GET", path, owner, "user", "", 200)
			require.Contains(t, wire, `"canSend":false`, path)
			require.Contains(t, wire, `"sendDisabledReason":"agent_unavailable"`, path)
			require.Contains(t, wire, `"agentName":"Display name"`, path)
			require.Contains(t, wire, `"agentId":"atlas"`, path)
			if path == list || path == "/api/chats" || path == "/api/chats?limit=20" {
				require.Contains(t, wire, unbound)
				require.Contains(t, wire, topicChat)
			}
		}
		require.NotContains(t, call("GET", "/api/chats?limit=20&section=my-topics", owner, "user", "", 200), unbound)
		require.NotContains(t, call("GET", "/api/chats?limit=20&kbId="+kb, owner, "user", "", 200), unbound)
		require.JSONEq(t, "[]", call("GET", "/api/agents", owner, "user", "", 200))
		call("POST", agentRoute, owner, "user", `{"threadId":"`+unbound+`","messages":[]}`, 404)
		call("POST", agentRoute, owner, "user", `{"threadId":"`+unbound+`","resume":[{"interruptId":"old"}]}`, 404)
	}
	require.Contains(t, call("GET", detail, owner, "admin", "", 200), `"canSend":true`)
	require.Contains(t, call("GET", list, owner, "admin", "", 200), `"canSend":true`)
	_, err = pool.Exec(ctx, `UPDATE chats SET harness_steps=4 WHERE id=$1`, unbound)
	require.NoError(t, err)
	require.Contains(t, call("GET", detail, owner, "admin", "", 200), `"sendDisabledReason":"step_limit_reached"`)
	call("GET", detail, other, "admin", "", 404)
	require.JSONEq(t, "[]", call("GET", list, other, "admin", "", 200))
	call("GET", "/api/agents/unknown/chats", owner, "user", "", 404)
	_, err = pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id=$1 AND user_id=$2`, kb, owner)
	require.NoError(t, err)
	call("GET", "/api/chats/"+topicChat, owner, "user", "", 403)
	for _, path := range []string{list, "/api/chats", "/api/chats?limit=20"} {
		require.NotContains(t, call("GET", path, owner, "user", "", 200), topicChat)
	}
	_, err = pool.Exec(ctx, `UPDATE site_configs SET value='false' WHERE key='agent_chat_enabled'`)
	require.NoError(t, err)
	store.siteConfigCache.Store(nil)
	call("GET", list, owner, "user", "", 404)
	require.JSONEq(t, "[]", call("GET", "/api/agents", owner, "admin", "", 200))
	require.NotContains(t, call("GET", "/api/chats?limit=20", owner, "user", "", 200), unbound)
	var old map[string]any
	require.NoError(t, json.Unmarshal([]byte(call("GET", detail, owner, "user", "", 200)), &old))
	require.Equal(t, "atlas", old["agentId"])
	for _, field := range []string{"agentName", "canSend", "sendDisabledReason"} {
		require.NotContains(t, old, field)
	}
	require.JSONEq(t, "[]", call("GET", detail+"/messages", owner, "user", "", 200))
}
