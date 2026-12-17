//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/auth"
)

func TestAdminAgentSettings(t *testing.T) {
	ctx := t.Context()
	pool := agentChatPool(t)
	// Shadow the singleton settings and audit tables for this fixture.
	_, err := pool.Exec(ctx, `CREATE TABLE harness_agent_settings (LIKE public.harness_agent_settings INCLUDING ALL);
        CREATE TABLE admin_audit_logs (LIKE public.admin_audit_logs INCLUDING ALL)`)
	require.NoError(t, err)
	h := NewAgentChatHandler(AgentChatDeps{Store: NewStore(pool), SiteConfig: mapReader{"agent_chat_enabled": "true"}, modelFor: func(context.Context, string) (*adkbridge.Model, error) {
		return adkbridge.NewModel(nil, "private-model"), nil
	}})
	var mw auth.Middleware
	mux := http.NewServeMux()
	mux.Handle("GET /api/admin/agents", mw.RequireRole(auth.RoleAdmin)(http.HandlerFunc(h.AdminAgents)))
	mux.Handle("PUT /api/admin/agents/{agentId}", mw.RequireRole(auth.RoleAdmin)(http.HandlerFunc(h.UpdateAgent)))
	mux.HandleFunc("GET /api/agents", h.ListAgents)
	mux.HandleFunc("POST /api/agents/{agentId}/agui/chat", h.SendAgent)
	userID := agentChatUser(t, pool)
	call := func(method, path, role, body string, want int) string {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(auth.WithUser(ctx, &auth.Claims{ID: userID, Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
		return w.Body.String()
	}
	const admin = "/api/admin/agents"
	const public = "/api/agents"
	// Admin gating and input validation precede any mutation.
	call("GET", admin, "user", "", 403)
	call("PUT", admin+"/atlas", "user", "{}", 403)
	call("PUT", admin+"/atlas", "admin", "{}", 400)
	call("PUT", admin+"/unknown", "admin", "{}", 404)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM harness_agent_settings`).Scan(&count))
	require.Zero(t, count)
	const body = `{"name":" Ätlas ","description":"Für Admins","max_steps":17,"availability":"admins"}`
	call("PUT", admin+"/atlas", "admin", body, 200)
	def, ok, err := h.effectiveAgent(ctx, "atlas")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 17, *def.MaxSteps)
	require.Equal(t, "Ätlas", def.Name)
	var rows []adminAgent
	require.NoError(t, json.Unmarshal([]byte(call("GET", admin, "superadmin", "", 200)), &rows))
	require.Len(t, rows, 1)
	require.Equal(t, "private-model", rows[0].Model)
	require.Equal(t, "Atlas Agent", rows[0].Defaults.Name)
	require.Nil(t, rows[0].Defaults.MaxSteps)
	require.True(t, rows[0].KBToolsAvailable)
	require.False(t, rows[0].CodeExecAvailable)
	require.Equal(t, def.Tools, rows[0].Tools)
	require.Equal(t, settingsOf(def), rows[0].Settings)
	require.JSONEq(t, "[]", call("GET", public, "user", "", 200))
	for _, role := range []string{"admin", "superadmin"} {
		require.JSONEq(t, `[{"id":"atlas","name":"Ätlas","description":"Für Admins"}]`, call("GET", public, role, "", 200))
	}
	require.Equal(t, call("POST", public+"/atlas/agui/chat", "user", "{}", 404), call("POST", public+"/other/agui/chat", "user", "{}", 404))
	req := httptest.NewRequest("POST", "/", nil)
	req = req.WithContext(auth.WithUser(ctx, &auth.Claims{ID: userID, Role: "admin"}))
	req.SetPathValue("agentId", "atlas")
	_, effective := h.availableAgent(httptest.NewRecorder(), req)
	require.Equal(t, 17, *effective.MaxSteps)
	// Tool levels and web options: saved, validated, kept when a body
	// leaves them out, and reported per tool with the reason it cannot run.
	require.Equal(t, ToolAskChat, rows[0].Settings.Tools["web_search"])
	call("PUT", admin+"/atlas", "admin", `{"name":"Ätlas","description":"Für Admins","max_steps":17,"availability":"admins",
		"tools":{"web_search":"allow","code_exec":"block"},"web":{"search_max_uses":3,"allowed_domains":["uni-giessen.de"],"location":{"city":"Gießen","country":"de"}}}`, 200)
	call("PUT", admin+"/atlas", "admin", `{"name":"Ätlas","description":"","max_steps":17,"availability":"admins","tools":{"sql_query":"allow"}}`, 400)
	call("PUT", admin+"/atlas", "admin", `{"name":"Ätlas","description":"","max_steps":17,"availability":"admins","web":{"allowed_domains":["a.de"],"blocked_domains":["b.de"]}}`, 400)
	call("PUT", admin+"/atlas", "admin", body, 200)
	def, _, err = h.effectiveAgent(ctx, "atlas")
	require.NoError(t, err)
	require.Equal(t, ToolAllow, def.ToolLevel("web_search"))
	require.Equal(t, ToolBlock, def.ToolLevel("code_exec"))
	require.Equal(t, ToolAllow, def.ToolLevel("kb_search"))
	require.Equal(t, 3, def.Web.SearchMaxUses)
	require.Equal(t, defaultWebFetchMaxUses, def.Web.FetchMaxUses)
	require.Equal(t, WebLocation{City: "Gießen", Country: "DE"}, def.Web.Location)
	require.NoError(t, json.Unmarshal([]byte(call("GET", admin, "admin", "", 200)), &rows))
	status := map[string]AgentToolStatus{}
	for _, s := range rows[0].ToolStatus {
		status[s.Name] = s
	}
	require.Len(t, status, len(def.Tools))
	require.Equal(t, AgentToolStatus{Name: "kb_search", Group: toolGroupRead, Level: ToolAllow, Default: ToolAllow, Available: true, Condition: toolConditionTopic}, status["kb_search"])
	require.Equal(t, AgentToolStatus{Name: "code_exec", Group: toolGroupAct, Level: ToolBlock, Default: ToolAskChat, Reason: toolReasonBlocked}, status["code_exec"])
	require.Equal(t, toolReasonNotWired, status["web_search"].Reason, "no web client wired")
	require.False(t, rows[0].CodeExecAvailable)
	// Stored values of the wrong shape fail closed instead of failing the
	// read: web tools off, every tool blocked until an admin saves again.
	_, err = pool.Exec(ctx, `UPDATE harness_agent_settings SET web_options='{"search_max_uses":"x"}', tool_levels='"bad"' WHERE agent_id='atlas'`)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(call("GET", admin, "admin", "", 200)), &rows))
	require.True(t, rows[0].WebInvalid)
	for _, s := range rows[0].ToolStatus {
		require.Equal(t, ToolBlock, s.Level, s.Name)
	}
	call("PUT", admin+"/atlas", "superadmin", `{"name":"Updated","description":"","max_steps":null,"availability":"off"}`, 200)
	require.JSONEq(t, "[]", call("GET", public, "superadmin", "", 200))
	call("POST", public+"/atlas/agui/chat", "admin", "{}", 404)
	var auditCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_logs WHERE operator_id=$1 AND target_id='atlas' AND action='agent_settings.update'`, userID).Scan(&auditCount))
	require.Equal(t, 4, auditCount)
}
