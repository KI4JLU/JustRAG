package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/adk/v2/workflow"

	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/chatturn"
)

// answerStepsSQL lists what an agent answer did, in order: the skills it
// loaded and what its sub-agents did (harness_plugin_events), and the parts of its ADK events that think,
// speak, call a tool or carry a tool's result. The window starts at the turn's question:
// the last user message before the answer row ($2), or the chat's last one
// while no answer row exists. It ends at the next question, if there is one.
const answerStepsSQL = `
WITH q AS (
	SELECT max(m.created_at) AS since,
		(SELECT min(n.created_at) FROM messages n
		 WHERE n.chat_id = $1::uuid AND n.role = 'user' AND $2::uuid IS NOT NULL
		   AND n.created_at > (SELECT a.created_at FROM messages a WHERE a.id = $2::uuid)) AS until
	FROM messages m
	WHERE m.chat_id = $1::uuid AND m.role = 'user'
	  AND ($2::uuid IS NULL OR m.created_at <= (SELECT a.created_at FROM messages a WHERE a.id = $2::uuid))
)
SELECT kind, payload FROM (
	SELECT 'skill' AS kind, e.ts, e.id::text AS id, 0::bigint AS pos, to_jsonb(e.details->>'skill') AS payload
	FROM harness_plugin_events e CROSS JOIN q
	WHERE e.chat_id = $1::uuid AND e.kind = 'agent.skill_load'
	  AND e.actor = (SELECT c.harness_agent_id FROM chats c WHERE c.id = $1::uuid)
	  AND COALESCE(e.details->>'resource', '') = '' AND e.ts >= q.since AND (q.until IS NULL OR e.ts < q.until)
	UNION ALL
	SELECT e.kind, e.ts, e.id::text, 0::bigint, e.details
	FROM harness_plugin_events e CROSS JOIN q
	WHERE e.chat_id = $1::uuid AND e.kind IN ('` + subagentStepKind + `', '` + subagentEndKind + `')
	  AND e.ts >= q.since AND (q.until IS NULL OR e.ts < q.until)
	UNION ALL
	SELECT 'part', e.ts, e.id, p.pos, p.part
	FROM adk_events e CROSS JOIN q
	CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(e.body #> '{content,parts}') = 'array'
		THEN e.body #> '{content,parts}' ELSE '[]'::jsonb END) WITH ORDINALITY p(part, pos)
	WHERE e.app_name = $3 AND e.session_id = $1::text
	  AND e.user_id = (SELECT c.user_id::text FROM chats c WHERE c.id = $1::uuid)
	  AND e.ts >= q.since AND (q.until IS NULL OR e.ts < q.until) AND (p.part ? 'functionCall' OR p.part ? 'functionResponse'
	       OR (jsonb_typeof(p.part -> 'thought') = 'boolean' AND (p.part ->> 'thought')::boolean AND p.part ? 'text')
	       OR (p.part ? 'text' AND e.body #>> '{content,role}' = 'model' AND NOT e.body ? 'output'))
) steps ORDER BY ts, id, pos`

// answerSteps lists the steps of the answer about to be stored: one step per
// loaded skill, one reasoning step with its text per stretch of thinking,
// one note with the text written before a tool call, and one agent_tool_call step per tool call, with the call's
// outcome as an agent_tool_call_result or agent_tool_call_failed event after
// it (the step list folds the two into one row). A call carries its id so
// the step list can show the call's approval on its row.
func answerSteps(ctx context.Context, db skillStepQuery, chatID string, answerID *string) ([]TrajectoryEvent, error) {
	rows, err := db.Query(ctx, answerStepsSQL, chatID, answerID, agentChatApp)
	if err != nil {
		return nil, fmt.Errorf("agentchat: answer steps: %w", err)
	}
	var b answerStepBuilder
	var kind string
	var payload json.RawMessage
	_, err = pgx.ForEachRow(rows, []any{&kind, &payload}, func() error {
		b.add(kind, payload)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("agentchat: answer steps: %w", err)
	}
	return b.finish(), nil
}

type answerStepBuilder struct {
	steps   []TrajectoryEvent
	skills  map[string]bool
	calls   map[string]bool
	settled map[string]bool
	// said is the text since the last tool call: a note once another call
	// follows, the answer otherwise.
	said strings.Builder
	// thinking counts the runes of thinking text kept so far.
	thinking int
	// inputs maps a dead end's open question (its interrupt id) to its route.
	inputs map[string]string
	// ends are the early ends of sub-agent calls (addSubagent).
	ends []TrajectoryEvent
}

// AgentNoteStage is the trajectory stage of a progress message: text the
// agent wrote before a tool call (agui.InterimTextEvent). Text holds it,
// ToolCallID names the call that followed.
const AgentNoteStage = "agent_note"

// note turns the text said before a call into a step, where the stream's
// InterimTextEvent puts it too.
func (b *answerStepBuilder) note(tool, callID string) {
	switch tool {
	case toolconfirmation.FunctionCallName, workflow.WorkflowInputFunctionCallName, agui.TodoWriteTool:
		return
	}
	if text := strings.TrimSpace(b.said.String()); text != "" {
		b.steps = append(b.steps, TrajectoryEvent{Stage: AgentNoteStage, Text: text, ToolCallID: callID})
	}
	b.said.Reset()
}

// lastNote is the index of the last note in steps, -1 without one.
func lastNote(steps []TrajectoryEvent) int {
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Stage == AgentNoteStage {
			return i
		}
	}
	return -1
}

// answerOrLastNote is the answer of a turn that ended and its steps. Without
// text after the last tool call the last note is the answer and no step, so
// no answer stays empty.
func answerOrLastNote(text string, steps []TrajectoryEvent) (string, []TrajectoryEvent) {
	i := lastNote(steps)
	if said := strings.TrimSpace(text); i < 0 || said != "" && said != steps[i].Text {
		return text, steps
	}
	return steps[i].Text, slices.Delete(slices.Clone(steps), i, i+1)
}

// AgentInputDecision is the decision step of a dead end the user answered:
// Reason is the route (no_evidence, no_files), Query the action chosen
// ("web"), empty when the user cancelled.
const AgentInputDecision = "agent_input"

// input records the user's answer to a dead end's question once.
func (b *answerStepBuilder) input(id string, response map[string]any) {
	reason, ok := b.inputs[id]
	if !ok {
		return
	}
	delete(b.inputs, id)
	payload, _ := response["payload"].(map[string]any)
	action := ""
	if cancelled, _ := payload["cancelled"].(bool); !cancelled {
		action, _ = payload["actionId"].(string)
	}
	b.steps = append(b.steps, TrajectoryEvent{Stage: "decision", Decision: AgentInputDecision, Reason: reason, Query: truncatePreview(action, 64)})
}

func (b *answerStepBuilder) add(kind string, payload json.RawMessage) {
	if kind == subagentStepKind || kind == subagentEndKind {
		b.addSubagent(kind, payload)
		return
	}
	if kind == "skill" {
		var name *string
		if json.Unmarshal(payload, &name) != nil || name == nil || *name == "" || b.skills[*name] {
			return
		}
		if b.skills == nil {
			b.skills = map[string]bool{}
		}
		b.skills[*name] = true
		b.steps = append(b.steps, TrajectoryEvent{Stage: AgentSkillLoadStage, Step: len(b.skills), Query: *name})
		return
	}
	var part struct {
		Thought      bool   `json:"thought"`
		Text         string `json:"text"`
		FunctionCall *struct {
			ID   string         `json:"id"`
			Name string         `json:"name"`
			Args map[string]any `json:"args"`
		} `json:"functionCall"`
		FunctionResponse *struct {
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Response map[string]any `json:"response"`
		} `json:"functionResponse"`
	}
	if json.Unmarshal(payload, &part) != nil {
		return
	}
	if part.FunctionCall != nil {
		b.note(part.FunctionCall.Name, part.FunctionCall.ID)
	}
	switch {
	case part.Thought:
		b.think(part.Text)
	case part.Text != "":
		if b.said.Len() > 0 {
			b.said.WriteString("\n\n")
		}
		b.said.WriteString(part.Text)
	case part.FunctionCall != nil && part.FunctionCall.Name == workflow.WorkflowInputFunctionCallName:
		// A dead end asks the user how to go on; the answer is its step (input).
		payload, _ := part.FunctionCall.Args["payload"].(map[string]any)
		if reason, _ := payload["reason"].(string); reason != "" && part.FunctionCall.ID != "" {
			if b.inputs == nil {
				b.inputs = map[string]string{}
			}
			b.inputs[part.FunctionCall.ID] = reason
		}
	case part.FunctionResponse != nil && part.FunctionResponse.Name == workflow.WorkflowInputFunctionCallName:
		b.input(part.FunctionResponse.ID, part.FunctionResponse.Response)
	case part.FunctionCall != nil:
		fc := part.FunctionCall
		// A paused call is called again after its approval: one row per call id.
		if !stepTool(fc.Name) || fc.ID == "" || b.calls[fc.ID] {
			return
		}
		if b.calls == nil {
			b.calls = map[string]bool{}
		}
		b.calls[fc.ID] = true
		step := TrajectoryEvent{Stage: "decision", Decision: "agent_tool_call", Reason: fc.Name, ToolCallID: fc.ID}
		// Code stays with the approval it was asked under; the step list names the tool only.
		// A task list is the step's list, not an argument preview.
		if fc.Name == todoWriteToolName {
			step.Todos = todoArgs(fc.Args)
		} else if workspaceTool(fc.Name) {
			_, step.Query = workspaceStepArg(fc.Name, fc.Args)
		} else if fc.Name == agui.UserQuestionTool {
			step.Questions = questionTexts(fc.Args)
		} else if fc.Name == recommendTopicToolName {
			step.Topics, _ = searchTopicIDs(stringArgs(fc.Args["topicIds"]))
		} else if fc.Name == sendFileToolName {
			step.Query = truncatePreview(strings.Join(sendFilePaths(fc.Args), ", "), 200)
		} else if fc.Name == agentToolName {
			// The short description; the prompt can be long.
			if v, ok := fc.Args["description"].(string); ok {
				step.Query = truncatePreview(strings.TrimSpace(v), 200)
			}
		} else if !codeTool(fc.Name) {
			raw, _ := json.Marshal(fc.Args)
			step.Query = toolQueryArg(string(raw))
			if fc.Name == "kb_search" {
				// An agent's search names the topics it searched (Atlas#357); a topic chat's has none.
				step.Topics, _ = searchTopicIDs(stringArgs(fc.Args["topicIds"]))
			}
			// An address, a file path or a file pattern, in the live list's order (toolSteps.ts).
			for _, key := range []string{"url", "file_path", "pattern"} {
				if v, ok := fc.Args[key].(string); ok && step.Query == "" && strings.TrimSpace(v) != "" {
					step.Query = truncatePreview(strings.TrimSpace(v), 200)
				}
			}
			if step.Query == "" && len(fc.Args) > 0 {
				step.Args = previewArgs(string(raw))
			}
		}
		b.steps = append(b.steps, step)
	case part.FunctionResponse != nil:
		fr := part.FunctionResponse
		if !stepTool(fr.Name) || !b.calls[fr.ID] || b.settled[fr.ID] {
			return
		}
		decision := "agent_tool_call_result"
		if failure, ok := fr.Response["error"]; ok {
			// The suspension sentinel: the call waits for its approval, it has no result yet.
			if failure == fmt.Sprintf("tool %q: %s", fr.Name, tool.ErrConfirmationRequired) {
				return
			}
			decision = "agent_tool_call_failed"
		}
		if b.settled == nil {
			b.settled = map[string]bool{}
		}
		b.settled[fr.ID] = true
		step := TrajectoryEvent{Stage: "decision", Decision: decision, Reason: fr.Name, ToolCallID: fr.ID}
		if fr.Name == agui.UserQuestionTool {
			step.Answers = questionAnswers(fr.Response)
		}
		b.steps = append(b.steps, step)
	}
}

// maxThinkingRunes bounds the thinking stored with one answer, over all its
// reasoning steps; the rest is cut with an ellipsis.
const maxThinkingRunes = 32000

// think adds thinking text: to the reasoning step it continues, or as a new
// one after a tool call or skill. Past the bound a new stretch is still
// marked, with "…" for its text, as the topic chat's recorder does it
// (trajectoryRecorder.think) and the live step list (withThinking).
func (b *answerStepBuilder) think(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if b.thinking >= maxThinkingRunes {
		if last := len(b.steps) - 1; last < 0 || b.steps[last].Stage != trajectoryStageReasoning {
			b.steps = append(b.steps, TrajectoryEvent{Stage: trajectoryStageReasoning, Text: "…"})
		}
		return
	}
	if n := utf8.RuneCountInString(text); b.thinking+n > maxThinkingRunes {
		text = string([]rune(text)[:maxThinkingRunes-b.thinking]) + "…"
		b.thinking = maxThinkingRunes
	} else {
		b.thinking += n
	}
	if last := len(b.steps) - 1; last >= 0 && b.steps[last].Stage == trajectoryStageReasoning {
		b.steps[last].Text += text
		return
	}
	b.steps = append(b.steps, TrajectoryEvent{Stage: trajectoryStageReasoning, Text: text})
}

// stepTool reports whether a call is a step of its own: not the framework's
// confirmation and workflow calls, and not load_skill, whose skill is its own
// step (agent_skill_load).
func stepTool(name string) bool {
	switch name {
	case "", toolconfirmation.FunctionCallName, workflow.WorkflowInputFunctionCallName, "load_skill":
		return false
	}
	return true
}

// codeTool reports whether a call runs code; its arguments are the code.
func codeTool(name string) bool {
	return name == "code_exec" || name == skillScriptTool
}

// unsettledWorkedSQL is, per answer ($1) whose turn ended without the answer
// being written, how long the turn worked — from its start (or its dequeue)
// to its end — plus the time its paused runs worked (pausedWorkedSQL's rule).
// One row per answer whose turn has ended; one statement for all of them.
const unsettledWorkedSQL = `
SELECT cur.id::text,
	(EXTRACT(EPOCH FROM t.finished_at - COALESCE(t.dequeued_at, t.started_at)) * 1000)::bigint,
	COALESCE((
		SELECT (e->>'duration_ms')::bigint
		FROM messages a
		CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(a.trajectory) = 'array' THEN a.trajectory ELSE '[]'::jsonb END) e
		WHERE a.chat_id = cur.chat_id AND a.role = 'ai' AND a.id <> cur.id
		  AND a.parent_message_id IS NOT DISTINCT FROM cur.parent_message_id AND a.created_at < cur.created_at
		  AND e->>'stage' = '` + AgentWorkedStage + `'
		ORDER BY a.created_at DESC LIMIT 1), 0)::bigint + COALESCE((t.agent_code_resume->>'WorkedMs')::bigint, 0)
FROM messages cur
JOIN LATERAL (SELECT t.finished_at, t.dequeued_at, t.started_at, t.agent_code_resume FROM chat_turns t
	WHERE t.answer_message_id = cur.id AND t.finished_at IS NOT NULL
	ORDER BY t.finished_at DESC LIMIT 1) t ON true
WHERE cur.id = ANY($1::uuid[])`

// fillUnsettledSteps gives the agent answers that carry no stored steps —
// one still running, one stopped or failed before its answer was written —
// the steps their agent events show, so a reload shows what the live log
// showed. An ended one also gets its agent_worked step (one statement for
// all of them). Nothing is written.
func (s *PGStore) fillUnsettledSteps(ctx context.Context, chatID string, messages []MessageRow) error {
	var ended []string
	for i := range messages {
		m := &messages[i]
		if m.Role != "ai" || m.TurnStatus == nil || *m.TurnStatus == string(chatturn.Finished) || len(m.Trajectory) > 0 {
			continue
		}
		steps, err := answerSteps(ctx, s.pool, chatID, &m.ID)
		if err != nil {
			return err
		}
		if steps, err = savedReplies(ctx, s.pool, m.ID, steps); err != nil {
			return err
		}
		m.Trajectory = steps
		// The saved text of a running turn is its last message until more text comes.
		if i := lastNote(steps); *m.TurnStatus == string(chatturn.Running) && i >= 0 && strings.TrimSpace(m.Content) == steps[i].Text {
			m.Content = ""
		}
		if *m.TurnStatus != string(chatturn.Running) {
			m.Content, m.Trajectory = answerOrLastNote(m.Content, steps)
			ended = append(ended, m.ID)
		}
	}
	if len(ended) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, unsettledWorkedSQL, ended)
	if err != nil {
		return fmt.Errorf("agentchat: unsettled work time: %w", err)
	}
	worked := map[string]int64{}
	var id string
	var ms, prior int64
	if _, err := pgx.ForEachRow(rows, []any{&id, &ms, &prior}, func() error {
		worked[id] = max(ms, 1) + prior
		return nil
	}); err != nil {
		return fmt.Errorf("agentchat: unsettled work time: %w", err)
	}
	for i := range messages {
		if d, ok := worked[messages[i].ID]; ok {
			messages[i].Trajectory = append(messages[i].Trajectory, TrajectoryEvent{Stage: AgentWorkedStage, DurationMs: d})
		}
	}
	return nil
}
