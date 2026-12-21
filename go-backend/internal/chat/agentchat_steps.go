package chat

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/chatturn"
)

var errAgentStepLimit = errors.New("agent chat step limit reached")

type agentSteps struct {
	actor string
	store *PGStore
	turn  chatturn.Snapshot
	limit *int
	// call, when set, is the limit of one sub-agent call instead of limit.
	call *callSteps
}

func checkAgentSteps(ctx context.Context, db agentChatQuery, chatID string, limit *int) error {
	var paused bool
	if err := db.QueryRow(ctx, `SELECT harness_paused_limit IS NOT NULL OR COALESCE(harness_steps >= $2::integer, false)
        FROM chats WHERE id=$1`, chatID, limit).Scan(&paused); err != nil {
		return err
	}
	if paused {
		return errAgentStepLimit
	}
	return nil
}

// Reserve before calling the provider, so retries, disconnects and errors still
// count. Record the final step on its turn in the same statement for recovery.
func (s *agentSteps) reserve(ctx context.Context) (bool, error) {
	if s.call != nil {
		return s.call.reserve(ctx, *s)
	}
	var last bool
	if s.actor != "" {
		err := s.store.pool.QueryRow(ctx, `INSERT INTO harness_plugin_steps AS p(chat_id,actor,steps)
   SELECT t.chat_id,$3,1 FROM chat_turns t WHERE t.id=$2 AND t.chat_id=$1 AND t.status='running'
     AND t.cancel_requested_at IS NULL AND t.deadline_at>clock_timestamp() AND t.lease_until>clock_timestamp()
   ON CONFLICT(chat_id,actor) DO UPDATE SET steps=p.steps+1 WHERE $4::integer IS NULL OR p.steps<$4
   RETURNING COALESCE(steps >= $4,false)`, s.turn.ChatID, s.turn.ID, s.actor, s.limit).Scan(&last)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, errAgentStepLimit
		}
		return last, err
	}
	err := s.store.pool.QueryRow(ctx, `WITH step AS (
        UPDATE chats c SET harness_steps=harness_steps+1,
            harness_paused_limit=CASE WHEN harness_steps+1 >= $3 THEN $3 END
        WHERE c.id=$1 AND c.harness_paused_limit IS NULL AND ($3::integer IS NULL OR c.harness_steps < $3)
            AND EXISTS (SELECT 1 FROM chat_turns t WHERE t.id=$2 AND t.chat_id=c.id AND t.status='running'
                AND t.cancel_requested_at IS NULL AND t.deadline_at > clock_timestamp() AND t.lease_until > clock_timestamp())
        RETURNING harness_paused_limit
    ), pause AS (UPDATE chat_turns t SET agent_step_limit=step.harness_paused_limit FROM step
        WHERE t.id=$2 AND step.harness_paused_limit IS NOT NULL)
    SELECT harness_paused_limit IS NOT NULL FROM step`, s.turn.ChatID, s.turn.ID, s.limit).Scan(&last)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, errAgentStepLimit
	}
	return last, err
}

type stepModel struct {
	model.LLM
	steps *agentSteps
}

func (m *stepModel) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		last, err := m.steps.reserve(ctx)
		if err != nil {
			yield(nil, fmt.Errorf("reserve agent model step: %w", err))
			return
		}
		if last && req.Config != nil {
			req.Config.Tools = nil
			req.Config.ToolConfig = nil
		}
		for response, err := range m.LLM.GenerateContent(ctx, req, stream) {
			// Some models emit undeclared tools. The final step may finish its
			// answer but cannot open an approval or trigger another model call.
			if last && response != nil && response.Content != nil {
				response.Content.Parts = slices.DeleteFunc(response.Content.Parts, func(p *genai.Part) bool { return p != nil && p.FunctionCall != nil })
			}
			// Only the framework asks for a confirmation or an input. A model that
			// writes such a call itself would pause the turn on a request ADK does
			// not know, which nobody can answer.
			if response != nil && response.Content != nil {
				response.Content.Parts = slices.DeleteFunc(response.Content.Parts, func(p *genai.Part) bool {
					return p != nil && p.FunctionCall != nil && (p.FunctionCall.Name == toolconfirmation.FunctionCallName || p.FunctionCall.Name == workflow.WorkflowInputFunctionCallName)
				})
			}
			if !yield(response, err) {
				return
			}
		}
	}
}
