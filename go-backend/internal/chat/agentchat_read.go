package chat

import (
	"net/http"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
)

// AgentChatAccess is the owner-visible send policy for an independent chat.
type AgentChatAccess struct {
	AgentName          string `json:"agentName"`
	CanSend            bool   `json:"canSend"`
	SendDisabledReason string `json:"sendDisabledReason,omitempty"`
}

func (row *ChatRow) setAgentAccess(def AgentDefinition, user *auth.Claims) {
	reason := ""
	switch {
	case !agentVisible(def, user):
		reason = "agent_unavailable"
	case row.agentPaused || def.MaxSteps != nil && row.agentSteps >= int64(*def.MaxSteps):
		reason = "step_limit_reached"
	}
	row.AgentChatAccess = &AgentChatAccess{AgentName: def.Name, CanSend: reason == "", SendDisabledReason: reason}
}

// Resolve each distinct agent once per response. Non-agent history does not
// need a settings lookup. All rows have already passed the route's read gate.
func (h *Handler) addAgentAccess(w http.ResponseWriter, r *http.Request, n int, at func(int) *ChatRow) bool {
	var defs map[string]AgentDefinition
	for i := range n {
		row := at(i)
		if row.AgentID == "" {
			continue
		}
		if defs == nil {
			if h.agentHistory == nil || !readBool(r.Context(), h.siteConfigReader, "agent_chat_enabled", false) {
				return true
			}
			defs = make(map[string]AgentDefinition)
		}
		def, loaded := defs[row.AgentID]
		if !loaded {
			var known bool
			var err error
			def, known, err = h.agentHistory.effectiveAgent(r.Context(), LookupAgent, row.AgentID)
			if err != nil {
				logctx.From(r.Context()).Error("chat.history: load agent", "error", err, "agent_id", row.AgentID)
				httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch chat")
				return false
			}
			if !known {
				def.Name = row.AgentID
			}
			defs[row.AgentID] = def
		}
		row.setAgentAccess(def, auth.UserFromContext(r.Context()))
	}
	if defs == nil {
		return true
	}
	if err := h.agentHistory.fillChatTopics(r.Context(), n, at); err != nil {
		logctx.From(r.Context()).Error("chat.history: load agent chat topics", "error", err)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch chat")
		return false
	}
	return true
}
