package chat

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
)

var errAgentKBMismatch = errors.New("agent thread already bound to another knowledge base")

// ListAgents serves authenticated surface discovery, including when disabled.
func (h *AgentChatHandler) ListAgents(w http.ResponseWriter, r *http.Request) {
	agents := []AgentDefinition{}
	if readBool(r.Context(), h.d.SiteConfig, "agent_chat_enabled", false) {
		user := auth.UserFromContext(r.Context())
		for _, d := range AgentDefinitions() {
			def, ok, err := h.effectiveAgent(r.Context(), d.ID)
			if err != nil {
				writeAsyncAgentError(r.Context(), w, err)
				return
			}
			if ok && agentVisible(def, user) {
				agents = append(agents, def)
			}
		}
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, agents)
}

func (h *AgentChatHandler) historyAgent(w http.ResponseWriter, r *http.Request) (*auth.Claims, *AgentDefinition) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeAgentChatError(w, http.StatusUnauthorized, "unauthenticated")
		return nil, nil
	}
	if !h.agentSurfaceEnabled(w, r) {
		return nil, nil
	}
	def, ok, err := h.effectiveAgent(r.Context(), r.PathValue("agentId"))
	if err != nil {
		writeAsyncAgentError(r.Context(), w, err)
		return nil, nil
	}
	if ok {
		return user, &def
	}
	writeAgentChatError(w, http.StatusNotFound, "not_found")
	return nil, nil
}

func (h *AgentChatHandler) availableAgent(w http.ResponseWriter, r *http.Request) (*auth.Claims, *AgentDefinition) {
	user, def := h.historyAgent(w, r)
	if def != nil && !agentVisible(*def, user) {
		writeAgentChatError(w, http.StatusNotFound, "not_found")
		return nil, nil
	}
	return user, def
}

// ListAgentChats is the owner's history for one agent, including zero-KB threads.
func (h *AgentChatHandler) ListAgentChats(w http.ResponseWriter, r *http.Request) {
	user, def := h.historyAgent(w, r)
	if def == nil {
		return
	}
	chats, err := h.d.Store.GetAgentChats(r.Context(), user.ID, def.ID)
	if err != nil {
		writeAsyncAgentError(r.Context(), w, err)
		return
	}
	for i := range chats {
		chats[i].setAgentAccess(*def, user)
	}
	if err := h.d.Store.fillChatTopics(r.Context(), len(chats), func(i int) *ChatRow { return &chats[i] }); err != nil {
		writeAsyncAgentError(r.Context(), w, err)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, chats)
}

// SendAgent admits an independent agent turn. Resource selection never comes
// from model tool arguments, session state, or the owner of the selected KB.
// The chat holds no topic of its own: the topics the request adds go into the
// chat's set (Atlas#357), each one the user may search now.
func (h *AgentChatHandler) SendAgent(w http.ResponseWriter, r *http.Request) {
	user, def := h.availableAgent(w, r)
	if def == nil {
		return
	}
	if r.Header.Get(kbaccess.PreviewRoleHeader) != "" {
		writeAgentChatError(w, http.StatusConflict, "not_available_in_preview")
		return
	}
	_, in, ok := readAgentInput(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	topics, err := h.requestedTopics(ctx, user.ID, def.ID, &in)
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	reader, searcher := h.forKB(ctx, "")
	props := agentChatPropsOf(&in)
	if err := props.readMessageAnchor(&in); err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	props.agent, props.addTopics = def, topics
	h.sendAsyncAgentChat(w, r.WithContext(ctx), nil, reader, searcher, in, props)
}

// requestedTopics are the topics a new question adds to its chat
// (forwardedProps.topicIds, or the older single kbId), each one the user may
// search now. It also checks the thread: one of the user's chats with agentID.
// A resume adds none.
func (h *AgentChatHandler) requestedTopics(ctx context.Context, userID, agentID string, in *types.RunAgentInput) ([]string, error) {
	if in.ThreadID != "" {
		id, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, agui.ErrThreadNotFound
		}
		in.ThreadID = id.String()
		if _, err := agentThreadKB(ctx, h.d.Store.pool, userID, agentID, in.ThreadID); err != nil {
			return nil, err
		}
	}
	props, _ := in.ForwardedProps.(map[string]any)
	var raw []any
	if v, ok := props["topicIds"]; ok {
		list, ok := v.([]any)
		if !ok {
			return nil, &agui.InputError{Status: http.StatusBadRequest, Code: "invalid_kb_id"}
		}
		raw = list
	}
	if v, ok := props["kbId"]; ok {
		raw = append(raw, v)
	}
	if len(raw) == 0 || len(in.Resume) > 0 {
		return nil, nil
	}
	if len(raw) > maxChatTopics {
		return nil, errTooManyChatTopics
	}
	var ids []string
	for _, v := range raw {
		s, _ := v.(string)
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, &agui.InputError{Status: http.StatusBadRequest, Code: "invalid_kb_id"}
		}
		if !slices.Contains(ids, id.String()) {
			ids = append(ids, id.String())
		}
	}
	for _, id := range ids {
		if err := h.topicSearchable(ctx, userID, id); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// topicSearchable refuses a topic the user may not add to an agent chat now:
// 404 kb_not_found when they cannot open it, 403 topic_join_required for a
// public topic they have not joined, 409 topic_unavailable for a withdrawn one.
func (h *AgentChatHandler) topicSearchable(ctx context.Context, userID, kbID string) error {
	visible, state, err := h.d.Store.agentKBAccess(ctx, userID, kbID)
	switch {
	case err != nil:
		return err
	case !visible:
		return &agui.InputError{Status: http.StatusNotFound, Code: "kb_not_found"}
	case state == topicNotJoined:
		return &agui.InputError{Status: http.StatusForbidden, Code: "topic_join_required"}
	case state == topicWithdrawn:
		return &agui.InputError{Status: http.StatusConflict, Code: "topic_unavailable"}
	}
	return nil
}

func (p *agentChatProps) readMessageAnchor(in *types.RunAgentInput) error {
	fp, _ := in.ForwardedProps.(map[string]any)
	for key, dst := range map[string]*string{"parentId": &p.parentID, "regenerateOfMessageId": &p.regenerateID, "retryOfMessageId": &p.retryID} {
		value, ok := fp[key]
		if !ok {
			continue
		}
		raw, _ := value.(string)
		id, err := uuid.Parse(raw)
		if err != nil || in.ThreadID == "" || len(in.Resume) != 0 {
			return &agui.InputError{Status: http.StatusBadRequest, Code: "invalid_message_anchor"}
		}
		*dst = id.String()
	}
	if p.retryID != "" && (p.parentID != "" || p.regenerateID != "" || len(in.Messages) != 0 || fp["attachmentIds"] != nil) {
		return &agui.InputError{Status: http.StatusBadRequest, Code: "invalid_message_anchor"}
	}
	if p.regenerateID != "" && (p.parentID != "" || len(in.Messages) != 0 || fp["attachmentIds"] != nil) {
		return &agui.InputError{Status: http.StatusBadRequest, Code: "invalid_message_anchor"}
	}
	return nil
}
