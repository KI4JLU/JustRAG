package chat

import (
	"context"
	"fmt"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/jackc/pgx/v5"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"
)

// ToolApprovalDecision identifies the live tool call within its original run.
type ToolApprovalDecision struct {
	RunID       string `json:"runId"`
	ToolCallID  string `json:"toolCallId"`
	Tool        string `json:"tool"`
	InterruptID string `json:"interruptId,omitempty"`
	Approved    bool   `json:"approved"`
	Scope       string `json:"scope"`
	Automatic   bool   `json:"automatic"`
}

// Only called after validation. The translated response accounts for cancellation
// even if the request payload also contained approved:true.
func claimedToolDecisions(entries []types.ResumeEntry, msg *genai.Content) map[string]string {
	decisions := make(map[string]string, len(entries))
	for i, entry := range entries {
		resp := msg.Parts[i].FunctionResponse
		if resp.Name != toolconfirmation.FunctionCallName {
			continue
		}
		outcome := "denied"
		if resp.Response["confirmed"] == true {
			outcome = "once"
			if payload, ok := entry.Payload.(map[string]any); ok && payload["scope"] == "chat" {
				outcome = "chat"
			}
		}
		decisions[entry.InterruptID] = outcome
	}
	return decisions
}

// WithAgentHistory connects owner-visible independent agent history to chat reads.
func WithAgentHistory(store *PGStore) HandlerOption {
	return func(h *Handler) { h.agentHistory = store }
}

// getToolApprovals reads the resume checkpoints and raw ADK event log. The
// question survives successive pauses, even when none produced an answer.
func (s *PGStore) getToolApprovals(ctx context.Context, userID, chatID string) (map[string][]ToolApprovalDecision, error) {
	const sql = `WITH turns AS (
		SELECT question_message_id, started_at, agent_state->>'runId' AS run_id,
		       agent_state->>'parentRunId' AS parent_id, agent_state->'toolDecisions' AS decisions,
		       agent_state->'autoApprovedToolCallIds' AS auto_ids
		FROM chat_turns WHERE user_id=$1::text::uuid AND chat_id=$2::text::uuid AND kind='agent'
	), parts AS (
		SELECT t.run_id, t.auto_ids, t.decisions, t.question_message_id, e.ts, e.id, p.pos,
		       p.part #>> '{functionCall,id}' AS call_id, p.part #>> '{functionCall,name}' AS tool,
		       p.part #>> '{functionResponse,id}' AS response_id, p.part #>> '{functionResponse,name}' AS response_tool,
		       p.part #> '{functionResponse,response,confirmed}' AS confirmed,
		       p.part #>> '{functionResponse,response,scope}' AS scope, e.body->>'author' AS author
		FROM adk_events e JOIN turns t ON t.run_id=e.body->'customMetadata'->>'justrag.detachedRunId'
		CROSS JOIN LATERAL jsonb_array_elements(e.body->'content'->'parts') WITH ORDINALITY p(part,pos)
		WHERE e.app_name=$3 AND e.user_id=$1 AND e.session_id=$2
		  AND (t.auto_ids IS NOT NULL OR (t.parent_id <> '' AND t.decisions IS NULL))
	), manual AS (
		SELECT t.question_message_id, t.parent_id, t.started_at, pending, p.pos,
		       COALESCE(t.decisions->>(pending->>'id'), CASE
		           WHEN legacy.confirmed = 'false' THEN 'denied'
		           WHEN legacy.confirmed = 'true' THEN
		               COALESCE(NULLIF(legacy.scope,''), 'once') END) AS outcome
		FROM turns t JOIN agent_runs parent ON parent.id::text=t.parent_id
		    AND parent.app_name=$3 AND parent.user_id=$1::text::uuid AND parent.thread_id=$2
		CROSS JOIN LATERAL jsonb_array_elements(parent.open_interrupts) WITH ORDINALITY p(pending,pos)
		LEFT JOIN parts legacy ON t.decisions IS NULL AND legacy.run_id=t.run_id AND legacy.author='user'
		    AND legacy.response_tool=$4 AND legacy.response_id=pending->>'id'
		WHERE pending->>'reason'='tool_approval'
	), decisions AS (
		SELECT question_message_id, parent_id AS run_id, pending->>'toolCallId' AS call_id,
		       pending->>'tool' AS tool, pending->>'id' AS interrupt_id,
		       outcome <> 'denied' AS approved, CASE WHEN outcome='chat' THEN 'chat' ELSE 'once' END AS scope,
		       false AS automatic, started_at AS ts, parent_id AS id, pos
		FROM manual WHERE outcome IN ('once','chat','denied')
		UNION ALL
		SELECT question_message_id, run_id, call_id, tool, '', true, 'chat', true, ts, id, pos
		FROM parts WHERE auto_ids ? call_id
	)
	SELECT question_message_id, run_id, call_id, tool, interrupt_id, approved, scope, automatic FROM (
	    SELECT * FROM decisions WHERE octet_length(call_id) BETWEEN 1 AND 1024
	        AND octet_length(tool) BETWEEN 1 AND 1024 AND octet_length(interrupt_id) <= 1024
	    ORDER BY ts DESC, id DESC, pos DESC LIMIT 256
	) recent ORDER BY ts, id, pos`
	rows, err := s.pool.Query(ctx, sql, userID, chatID, agentChatApp, toolconfirmation.FunctionCallName)
	if err != nil {
		return nil, fmt.Errorf("read tool approvals: %w", err)
	}
	out := make(map[string][]ToolApprovalDecision)
	var q string
	var d ToolApprovalDecision
	_, err = pgx.ForEachRow(rows, []any{&q, &d.RunID, &d.ToolCallID, &d.Tool, &d.InterruptID, &d.Approved, &d.Scope, &d.Automatic}, func() error {
		out[q] = append(out[q], d)
		return nil
	})
	return out, err
}
