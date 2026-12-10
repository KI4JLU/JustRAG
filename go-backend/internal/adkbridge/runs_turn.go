package adkbridge

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// StartForTurn links an ADK run to its admission transaction. As on the
// inline path, a collision on a client-supplied run ID gets a fresh ID.
func (s *RunStore) StartForTurn(ctx context.Context, tx pgx.Tx, r Run, turnID, parentRunID string) (string, error) {
	for range 2 {
		tag, err := tx.Exec(ctx, `INSERT INTO agent_runs (id, thread_id, app_name, user_id, kb_id, status, chat_turn_id, parent_run_id)
			VALUES ($1,$2,$3,$4,$5,'running',$6,$7) ON CONFLICT (id) DO NOTHING`,
			r.ID, r.ThreadID, r.AppName, r.UserID, nullable(r.KBID), turnID, nullable(parentRunID))
		if err != nil {
			return "", fmt.Errorf("start detached agent run: %w", err)
		}
		if tag.RowsAffected() == 1 {
			return r.ID, nil
		}
		r.ID = uuid.NewString()
	}
	return "", fmt.Errorf("start detached agent run: could not allocate a unique run id")
}

// HasOpenTx reports whether a fresh admission would bypass an open pause.
func (s *RunStore) HasOpenTx(ctx context.Context, tx pgx.Tx, appName, userID, threadID string) (bool, error) {
	return hasOpenRun(ctx, tx, appName, userID, threadID)
}

// CompleteForTurn saves a completion or an interrupt inside the turn fence.
func (s *RunStore) CompleteForTurn(ctx context.Context, tx pgx.Tx, runID string, pending []OpenInterrupt) error {
	if len(pending) == 0 {
		return finishRun(ctx, tx, runID, RunCompleted, "")
	}
	body, err := json.Marshal(pending)
	if err != nil {
		return fmt.Errorf("encode agent interrupts: %w", err)
	}
	return s.interruptTx(ctx, tx, runID, body)
}
