package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/stretchr/testify/require"
)

func TestAgentDiscoveryAndAdmissionGate(t *testing.T) {
	for _, tc := range []struct {
		name, flag, id string
		status         int
		body           string
	}{
		{"default off", "", "atlas", 404, "not_found"},
		{"unknown agent", "true", "other", 404, "not_found"},
		{"malformed resource", "true", "atlas", 400, "invalid_kb_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewAgentChatHandler(AgentChatDeps{SiteConfig: mapSiteConfig{"agent_chat_enabled": tc.flag, "chat_agent_chat_enabled": "true"}})
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"forwardedProps":{"kbId":["a","b"]}}`))
			req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "owner"}))
			req.SetPathValue("agentId", tc.id)
			w := httptest.NewRecorder()
			h.SendAgent(w, req)
			require.Equal(t, tc.status, w.Code)
			require.Contains(t, w.Body.String(), tc.body)
			w = httptest.NewRecorder()
			h.ListAgents(w, req)
			var catalog []map[string]string
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &catalog))
			if tc.flag == "" {
				require.JSONEq(t, "[]", w.Body.String())
				return
			}
			require.Len(t, catalog, 1)
			require.Len(t, catalog[0], 3)
			require.Equal(t, "atlas", catalog[0]["id"])
			require.Equal(t, "Atlas Agent", catalog[0]["name"])
			require.NotEmpty(t, catalog[0]["description"])
		})
	}
}
