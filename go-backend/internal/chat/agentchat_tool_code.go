package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
)

// agentToolCallSQL reads one tool call of an agent chat from its stored
// agent events: the call's tool and arguments, by call id.
const agentToolCallSQL = `
SELECT p.part #>> '{functionCall,name}', p.part #> '{functionCall,args}'
FROM adk_events e
CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(e.body #> '{content,parts}') = 'array'
	THEN e.body #> '{content,parts}' ELSE '[]'::jsonb END) p(part)
WHERE e.app_name = $1 AND e.session_id = $2
  AND e.user_id = (SELECT c.user_id::text FROM chats c WHERE c.id = $2::uuid)
  AND p.part #>> '{functionCall,id}' = $3
ORDER BY e.ts LIMIT 1`

// agentToolCall is a stored tool call's tool and arguments; found is false
// when the chat has no call with that id.
func (s *PGStore) agentToolCall(ctx context.Context, chatID, callID string) (tool string, args json.RawMessage, found bool, err error) {
	err = s.pool.QueryRow(ctx, agentToolCallSQL, agentChatApp, chatID, callID).Scan(&tool, &args)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, fmt.Errorf("agentchat: tool call: %w", err)
	}
	return tool, args, true, nil
}

// agentToolCode is what GET /api/chats/{id}/tool-calls/{callId}/code returns:
// the code a call ran (code_exec) or the script call it made
// (run_skill_script: path and arguments).
type agentToolCode struct {
	Tool string          `json:"tool"`
	Code string          `json:"code,omitempty"`
	Args json.RawMessage `json:"args,omitempty"`
}

// maxToolCallIDBytes bounds the call id a request may name.
const maxToolCallIDBytes = 256

// GetAgentToolCode serves the code of one finished code call of an agent
// chat, so its step can show it afterwards. The step list itself does not
// carry code (answerSteps): code can be large and the list loads with every
// chat. Readable as the messages are; a reader without seeCitations gets
// 404, as the approval card shows such a reader no arguments either.
func (h *Handler) GetAgentToolCode(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	parsed, err := uuid.Parse(r.PathValue("id"))
	callID := r.PathValue("callId")
	if err != nil || callID == "" || len(callID) > maxToolCallIDBytes {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "tool call not found")
		return
	}
	chat, access := h.readableChat(ctx, w, user, parsed.String())
	if chat == nil {
		return
	}
	if chat.AgentID == "" || h.agentHistory == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "tool call not found")
		return
	}
	if access != nil {
		ctx = kbaccess.WithAccess(ctx, access)
	}
	preview := ""
	if chat.PreviewRole != nil {
		preview = *chat.PreviewRole
	}
	if chat.KbID != "" && !h.citationsVisibleAs(ctx, chat.KbID, user, preview) ||
		chat.KbID == "" && !h.agentTopicCitationsVisible(ctx, chat.ID, user) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "tool call not found")
		return
	}
	tool, args, found, err := h.agentHistory.agentToolCall(ctx, chat.ID, callID)
	if err != nil {
		logctx.From(ctx).Error("chat.tool_code: load tool call", "error", err, "chat_id", chat.ID)
		httputil.WriteErrorCtx(ctx, w, http.StatusInternalServerError, "failed to load the tool call")
		return
	}
	if !found || !codeTool(tool) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "tool call not found")
		return
	}
	out := agentToolCode{Tool: tool}
	if tool == "code_exec" {
		var a struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(args, &a)
		out.Code = a.Code
	} else {
		out.Args = args
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, out)
}
