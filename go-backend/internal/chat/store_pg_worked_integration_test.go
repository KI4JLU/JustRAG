//go:build integration

package chat

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// An agent answer stored before the agent_worked step existed reads back with
// the step, timed from its finished turn; a stored step is left alone.
// Oracle: finished_at - started_at of the seeded turn (7 s).
func TestGetChatMessagesBackfillsWorkedStep(t *testing.T) {
	f := newAsyncChatFixture(t)
	ctx := t.Context()
	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	revision := 0
	seed := func(trajectory any, kind string) string {
		revision++
		var question, answer string
		require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO messages (chat_id, role, content) VALUES ($1,'user','q') RETURNING id::text`, f.chatID).Scan(&question))
		require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO messages (chat_id, parent_message_id, role, content, trajectory) VALUES ($1,$2,'ai','a',$3) RETURNING id::text`,
			f.chatID, question, trajectory).Scan(&answer))
		_, err := f.pool.Exec(ctx, `INSERT INTO chat_turns (user_id, chat_id, question_message_id, answer_message_id, client_request_id, kind, status,
				owner_token, started_at, deadline_at, lease_until, finished_at, completion_revision)
			VALUES ($1,$2,$3,$4,$5,$6,'finished',gen_random_uuid(),$7,$7,$7,$8,$9)`,
			f.userID, f.chatID, question, answer, uuid.NewString(), kind, start, start.Add(7*time.Second), revision)
		require.NoError(t, err)
		return answer
	}
	old := seed(nil, "agent")
	stored := seed(json.RawMessage(`[{"stage":"agent_worked","duration_ms":123}]`), "agent")
	topic := seed(nil, "rag")

	msgs, err := f.messages.GetChatMessages(ctx, f.chatID)
	require.NoError(t, err)
	worked := map[string][]int64{}
	for _, m := range msgs {
		for _, s := range m.Trajectory {
			if s.Stage == AgentWorkedStage {
				worked[m.ID] = append(worked[m.ID], s.DurationMs)
			}
		}
	}
	require.Equal(t, []int64{7000}, worked[old])
	require.Equal(t, []int64{123}, worked[stored])
	require.Empty(t, worked[topic])
}
