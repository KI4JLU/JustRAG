package chat

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
)

const protocolPreviewRunes = 512

type protocolEvent struct {
	position  int            // stable slot inside one stored event, independent of checkpoint timing
	ID        string         `json:"id"`
	Timestamp time.Time      `json:"timestamp"`
	Type      string         `json:"type"`
	Actor     string         `json:"actor"`
	Details   map[string]any `json:"details"`
}

type protocolPage struct {
	ChatID     string          `json:"chat_id"`
	Steps      map[string]int  `json:"steps"`
	Events     []protocolEvent `json:"events"`
	NextCursor *string         `json:"next_cursor"`
}

// The index locates an event within a stored ADK row (e.g. two parallel calls).
type protocolCursor struct {
	Chat   string
	Time   time.Time
	Source int
	ID     string
	Index  int
}

func (c protocolCursor) encode() string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func protocolPagination(r *http.Request, id string) (protocolCursor, int, bool) {
	q := r.URL.Query()
	var c protocolCursor
	limit := 50
	if q.Has("limit") {
		var err error
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return c, 0, false
		}
	}
	if q.Has("cursor") {
		token := q.Get("cursor")
		if len(token) > 2048 {
			return c, 0, false
		}
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || json.Unmarshal(raw, &c) != nil || c.Chat != id || c.Time.IsZero() {
			return c, 0, false
		}
		if c.ID == "" || len(c.ID) > 256 || strings.ContainsRune(c.ID, 0) || c.Index < 0 || c.Source < 0 || c.Source > 2 {
			return c, 0, false
		}
	}
	return c, limit, true
}

// AgentEvents serves the admin inspector on an owned, currently readable harness chat.
func (h *AgentChatHandler) AgentEvents(w http.ResponseWriter, r *http.Request) {
	if !h.agentSurfaceEnabled(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeAgentChatError(w, http.StatusNotFound, "thread_not_found")
		return
	}
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	chatID := id.String()
	cursor, limit, ok := protocolPagination(r, chatID)
	if !ok {
		writeAgentChatError(w, http.StatusBadRequest, "invalid_agent_pagination")
		return
	}
	page, err := h.d.Store.readProtocol(ctx, user.ID, chatID, cursor, limit)
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	// readProtocol selected the owner's chat. Check its current KB after taking
	// the snapshot: a concurrent first attachment must not grant zero-KB visibility.
	citations, visible := h.d.TurnReader.CheckChatCitations(ctx, w, user, chatID)
	if !visible {
		return
	}
	if !citations {
		for _, e := range page.Events {
			name, _ := e.Details["tool"].(string)
			if _, ok := e.Details["arguments"]; ok && (e.Type == subagentStepKind || isDelegation(name)) {
				delete(e.Details, "arguments")
				e.Details["redacted"] = true
			}
			if e.Type == "agent.tool_result" && !strings.HasPrefix(name, "memory_") && e.Details["status"] == "ok" {
				delete(e.Details, "preview")
				e.Details["redacted"] = true
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, page)
}

func eventDetail(kind string, details map[string]any) protocolEvent {
	return protocolEvent{Type: kind, Details: details}
}

// protocolRowsSQL selects only the compaction count from the stored action
// and its metadata. The summary text is not part of the admin event.
type protocolADKEvent struct {
	model.LLMResponse
	Author     string `json:"author"`
	Compaction *struct {
		Messages *int `json:"messages"`
	} `json:"compaction"`
}

func protocolModelDetails(ev *protocolADKEvent) map[string]any {
	details := map[string]any{}
	if ev.ModelVersion != "" {
		details["model"] = truncateRunes(ev.ModelVersion, 256)
	}
	if u := ev.UsageMetadata; u != nil {
		details["prompt_tokens"] = u.PromptTokenCount
		details["cached_tokens"] = u.CachedContentTokenCount
		details["completion_tokens"] = u.CandidatesTokenCount
	}
	return details
}

func protocolToolUse(fc *genai.FunctionCall) (protocolEvent, bool) {
	switch fc.Name {
	case workflow.WorkflowInputFunctionCallName:
		return protocolEvent{}, false
	case toolconfirmation.FunctionCallName:
		details := map[string]any{"interrupt_id": truncateRunes(fc.ID, 256)}
		if orig, err := toolconfirmation.OriginalCallFrom(fc); err == nil && orig != nil {
			if orig.Name == agui.UserQuestionTool {
				return questionAsked(fc, orig), true
			}
			if orig.Name == skillScriptTool {
				path, _ := orig.Args["path"].(string)
				details["path"] = truncateRunes(path, 240)
			}
			details["tool"] = truncateRunes(orig.Name, 256)
			details["call_id"] = truncateRunes(orig.ID, 256)
		}
		return eventDetail("agent.confirmation_requested", details), true
	default:
		shown := fc.Args
		if workspaceTool(fc.Name) {
			shown = workspaceArgs(fc.Name, fc.Args)
		}
		args, _ := json.Marshal(shown)
		details := map[string]any{
			"tool": truncateRunes(fc.Name, 256), "call_id": truncateRunes(fc.ID, 256),
			"arguments": truncateRunes(string(args), protocolPreviewRunes),
		}
		if fc.Name == skillScriptTool {
			path, _ := fc.Args["path"].(string)
			details["path"] = truncateRunes(path, 240)
		}
		return eventDetail("agent.tool_use", details), true
	}
}

func protocolToolResult(fr *genai.FunctionResponse) (protocolEvent, bool) {
	switch fr.Name {
	case workflow.WorkflowInputFunctionCallName:
		return protocolEvent{}, false
	case toolconfirmation.FunctionCallName:
		approved, ok := fr.Response["confirmed"].(bool)
		if !ok {
			return protocolEvent{}, false
		}
		if fr.Response["tool"] == agui.UserQuestionTool {
			return questionAnswered(fr, approved), true
		}
		scope := "once"
		if approved && fr.Response["scope"] == "chat" {
			scope = "chat"
		}
		details := map[string]any{"interrupt_id": truncateRunes(fr.ID, 256), "approved": approved, "scope": scope}
		if fr.Response["tool"] == skillScriptTool {
			details["tool"] = skillScriptTool
			details["path"] = fr.Response["path"]
		}
		return eventDetail("user.tool_confirmation", details), true
	}
	status := "ok"
	output, ok := fr.Response["result"].(string)
	if failure, exists := fr.Response["error"]; exists {
		// dispatchTool signals suspension with this ADK sentinel. Its confirmation
		// request follows as a separate event; the call has not produced a result.
		if failure == fmt.Sprintf("tool %q: %s", fr.Name, tool.ErrConfirmationRequired) {
			return protocolEvent{}, false
		}
		status = "error"
		output, ok = failure.(string)
	}
	if !ok {
		raw, _ := json.Marshal(fr.Response)
		output = string(raw)
	}
	preview := truncateRunes(output, protocolPreviewRunes)
	details := map[string]any{
		"tool": truncateRunes(fr.Name, 256), "call_id": truncateRunes(fr.ID, 256), "status": status,
		"size_bytes": len(output), "preview": preview, "truncated": len(preview) < len(output),
	}
	if fr.Name == skillScriptTool {
		details["path"] = fr.Response["path"]
	}
	if fileContentTool(fr.Name) && status == "ok" {
		// The output is file content, which the protocol does not repeat.
		delete(details, "preview")
		details["redacted"] = true
	}
	return eventDetail("agent.tool_result", details), true
}

func projectProtocol(ev *protocolADKEvent, autoApproved []string) []protocolEvent {
	if c := ev.Compaction; c != nil {
		details := protocolModelDetails(ev)
		if c.Messages != nil {
			details["summarized_messages"] = *c.Messages
		}
		return []protocolEvent{eventDetail(contextCompactionType, details)}
	}
	var out []protocolEvent
	if ev.ModelVersion != "" || ev.UsageMetadata != nil || ev.FinishReason != "" {
		out = append(out, eventDetail("span.model_request_end", protocolModelDetails(ev)))
	}
	if ev.Content == nil {
		return out
	}
	for i, p := range ev.Content.Parts {
		if p == nil || p.Thought {
			continue
		}
		var e protocolEvent
		var ok bool
		switch {
		case p.FunctionCall != nil:
			e, ok = protocolToolUse(p.FunctionCall)
		case p.FunctionResponse != nil:
			e, ok = protocolToolResult(p.FunctionResponse)
		case ev.Author == "user" && strings.TrimSpace(p.Text) != "":
			e = eventDetail("user.message", map[string]any{"preview": truncateRunes(p.Text, protocolPreviewRunes)})
			ok = true
		}
		if !ok {
			continue
		}
		e.position = 2*i + 1
		out = append(out, e)
		if fc := p.FunctionCall; fc != nil && slices.Contains(autoApproved, fc.ID) {
			approval := eventDetail("user.tool_confirmation", map[string]any{"tool": e.Details["tool"], "call_id": e.Details["call_id"], "approved": true, "automatic": true, "scope": "chat"})
			if path, ok := e.Details["path"]; ok {
				approval.Details["path"] = path
			}
			approval.position = e.position + 1
			out = append(out, approval)
		}
	}
	return out
}
