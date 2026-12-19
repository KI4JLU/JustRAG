package chatturn

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
)

const leaseDuration = 15 * time.Second

type placeholderStore interface {
	InsertTurnPlaceholder(ctx context.Context, tx pgx.Tx, chatID, questionID string) (string, error)
}

// Store persists admission, ownership and turn snapshots in PostgreSQL.
type Store struct {
	pool     *pgxpool.Pool
	messages placeholderStore
	hook     StateChangeHook
}

// NewStore uses the chat message writer for the transactional answer placeholder.
func NewStore(pool *pgxpool.Pool, messages placeholderStore, hook StateChangeHook) *Store {
	return &Store{pool: pool, messages: messages, hook: hook}
}

// Read lineage from the run row for checkpoints written before replay
// state carried it. New admissions store it alongside the cursor.
const agentReplayState = `(CASE WHEN t.agent_state IS NOT NULL AND NOT (t.agent_state ? 'parentRunId')
	THEN t.agent_state || jsonb_build_object('parentRunId', COALESCE(
		(SELECT a.parent_run_id::text FROM agent_runs a WHERE a.chat_turn_id = t.id), ''))
	ELSE t.agent_state END) || CASE WHEN t.agent_step_limit IS NOT NULL
    THEN jsonb_build_object('stepLimit', t.agent_step_limit) ELSE '{}'::jsonb END`

const snapshotColumns = `t.id::text, t.chat_id::text, t.question_message_id::text, t.answer_message_id::text,
	t.client_request_id, t.kind, t.status, COALESCE(t.reason, ''), t.started_at, t.deadline_at,
	t.cancel_requested_at, t.finished_at, t.completion_revision, t.checkpoint_cursor, m.content,
	COALESCE(t.post_response_until > statement_timestamp(), false), t.checkpoint_projected_content, ` + agentReplayState + `,
	` + approvalPendingSQL + `, t.queued`
const snapshotFrom = ` FROM chat_turns t JOIN messages m ON m.id = t.answer_message_id `

func scanSnapshot(row pgx.Row) (Snapshot, error) {
	var t Snapshot
	err := row.Scan(&t.ID, &t.ChatID, &t.QuestionMessageID, &t.AnswerMessageID, &t.ClientRequestID,
		&t.Kind, &t.Status, &t.Reason, &t.StartedAt, &t.DeadlineAt, &t.CancelRequestedAt,
		&t.FinishedAt, &t.CompletionRevision, &t.Cursor, &t.Content, &t.PostResponsePending, &t.projectedContent,
		&t.AGUI, &t.ApprovalPending, &t.Queued)
	return t, err
}

func (s *Store) admit(ctx context.Context, in Admission, maxConcurrent int, runtime time.Duration) (Snapshot, lease, error) {
	var turn Snapshot
	var owner lease
	err := pgxutil.WithTxOptions(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// Locks and the following reads are separate statements so a waiter
		// sees the admitting transaction's commit under READ COMMITTED.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('chat_turns:' || $1::uuid::text, 0))`, in.UserID); err != nil {
			return fmt.Errorf("lock turn admission: %w", err)
		}

		existing, err := findRetry(ctx, tx, in.UserID, in.ChatID, in.ClientRequestID)
		if err != nil || existing.ID != "" {
			turn = existing
			return err
		}

		if in.ChatID != "" {
			if err := lockChat(ctx, tx, in.UserID, in.ChatID); err != nil {
				return err
			}
		}
		queue, err := checkCapacity(ctx, tx, in.UserID, in.ChatID, maxConcurrent)
		if err != nil {
			return err
		}

		chatID := in.ChatID
		if chatID == "" {
			chatID, err = in.CreateChat(ctx, tx)
			if err != nil {
				return fmt.Errorf("create turn chat: %w", err)
			}
			if err := lockChat(ctx, tx, in.UserID, chatID); err != nil {
				return err
			}
		}
		questionID := in.RegenerateQuestionID
		if questionID == "" {
			questionID, err = in.InsertQuestion(ctx, tx, chatID)
			if err != nil {
				return fmt.Errorf("insert turn question: %w", err)
			}
		}
		if err := tx.QueryRow(ctx, `SELECT id::text FROM messages WHERE id = $1 AND chat_id = $2 AND role = 'user' FOR KEY SHARE`,
			questionID, chatID).Scan(&questionID); err != nil {
			return scopedError("find turn question", err)
		}
		answerID, err := s.messages.InsertTurnPlaceholder(ctx, tx, chatID, questionID)
		if err != nil {
			return fmt.Errorf("insert turn placeholder: %w", err)
		}
		owner.token = uuid.NewString()
		turn = Snapshot{
			ChatID: chatID, QuestionMessageID: questionID, AnswerMessageID: answerID,
			ClientRequestID: in.ClientRequestID, Kind: in.Kind, Status: Running, Queued: queue,
		}
		// A queued turn's start and deadline are reset when its slot frees.
		err = tx.QueryRow(ctx, `
			INSERT INTO chat_turns (user_id, chat_id, question_message_id, answer_message_id, client_request_id,
				kind, owner_token, started_at, deadline_at, lease_until, queued)
			VALUES ($1, $2, $3, $4, $5, $6, $7, statement_timestamp(),
				statement_timestamp() + $8::interval, statement_timestamp() + $9::interval, $10)
			RETURNING id::text, started_at, deadline_at`,
			in.UserID, chatID, questionID, answerID, in.ClientRequestID, in.Kind, owner.token,
			runtime, leaseDuration, queue).Scan(&turn.ID, &turn.StartedAt, &turn.DeadlineAt)
		if err != nil {
			return fmt.Errorf("insert chat turn: %w", err)
		}
		if in.RecordUsage != nil {
			if err := in.RecordUsage(ctx, tx); err != nil {
				return fmt.Errorf("record turn admission: %w", err)
			}
		}
		if in.StartAgent != nil {
			state, err := in.StartAgent(ctx, tx, turn)
			if err != nil {
				return fmt.Errorf("start agent run: %w", err)
			}
			turn.AGUI = &state
			if _, err := tx.Exec(ctx, `UPDATE chat_turns SET agent_state = $2 WHERE id = $1`, turn.ID, turn.AGUI); err != nil {
				return fmt.Errorf("save agent replay state: %w", err)
			}
		}
		owner.id = turn.ID
		return nil
	})
	if err != nil {
		return Snapshot{}, lease{}, err
	}
	if owner.id != "" {
		s.notify(ctx, StateChange{UserID: in.UserID, ChatID: turn.ChatID, TurnID: turn.ID, Status: turn.Status})
	}
	return turn, owner, nil
}

type turnQueries interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func findRetry(ctx context.Context, db turnQueries, userID, chatID, requestID string) (Snapshot, error) {
	turn, err := scanSnapshot(db.QueryRow(ctx, `SELECT `+snapshotColumns+snapshotFrom+
		`WHERE t.user_id = $1 AND t.client_request_id = $2`, userID, requestID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Snapshot{}, nil
	case err != nil:
		return Snapshot{}, fmt.Errorf("find duplicate turn: %w", err)
	case chatID != "" && turn.ChatID != chatID:
		return Snapshot{}, ErrNotFound
	default:
		return turn, nil
	}
}

// checkCapacity reports whether a new turn must queue. It queues behind any
// waiting turn even when a slot is free, so turns start in admission order.
func checkCapacity(ctx context.Context, db turnQueries, userID, chatID string, limit int) (bool, error) {
	var active, queued int
	var runningID *string
	err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT queued)::int, count(*) FILTER (WHERE queued)::int,
		max(id::text) FILTER (WHERE chat_id = NULLIF($2, '')::uuid)
		FROM chat_turns WHERE user_id = $1 AND status = 'running'`, userID, chatID).Scan(&active, &queued, &runningID)
	switch {
	case err != nil:
		return false, fmt.Errorf("check running chat turn capacity: %w", err)
	case runningID != nil:
		return false, &BusyError{TurnID: *runningID}
	case active < limit && queued == 0:
		return false, nil
	case queued >= MaxQueuedPerUser:
		return false, &LimitError{}
	default:
		return true, nil
	}
}

func (s *Store) preflight(ctx context.Context, userID, chatID, requestID string, limit int) (Snapshot, error) {
	turn, err := findRetry(ctx, s.pool, userID, chatID, requestID)
	if err != nil || turn.ID != "" || limit == 0 {
		return turn, err
	}
	if _, err := checkCapacity(ctx, s.pool, userID, chatID, limit); err != nil {
		var busy *BusyError
		var full *LimitError
		if errors.As(err, &busy) || errors.As(err, &full) {
			// A concurrent admission may have filled the slot with this
			// request key after our first read.
			turn, retryErr := findRetry(ctx, s.pool, userID, chatID, requestID)
			if retryErr != nil || turn.ID != "" {
				return turn, retryErr
			}
		}
		return Snapshot{}, err
	}
	return Snapshot{}, nil
}

type startResult struct {
	started, cancelled              bool
	startedAt, deadline, leaseUntil time.Time
}

// startQueued starts the owner's queued turn once a slot is free and no older
// turn of the user waits, and otherwise renews its lease. A pending cancel
// wins over the start. The user lock
// serializes it with admission, so a new turn cannot overtake the queue.
func (s *Store) startQueued(ctx context.Context, owner lease, userID string, limit int, runtime time.Duration) (startResult, error) {
	var res startResult
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('chat_turns:' || $1::uuid::text, 0))`, userID); err != nil {
			return fmt.Errorf("lock turn admission: %w", err)
		}
		if err := lockTurn(ctx, tx, owner); err != nil {
			return err
		}
		var queued, live bool
		var startedAt time.Time
		err := tx.QueryRow(ctx, `SELECT queued, cancel_requested_at IS NOT NULL, lease_until > clock_timestamp(),
			started_at, COALESCE(dequeued_at, started_at), deadline_at
			FROM chat_turns WHERE id = $1`, owner.id).Scan(&queued, &res.cancelled, &live, &startedAt, &res.startedAt, &res.deadline)
		switch {
		case err != nil:
			return fmt.Errorf("read queued turn: %w", err)
		case !live:
			return errLeaseLost
		case res.cancelled:
			return nil
		case !queued:
			// A retry after a start whose commit acknowledgement was lost:
			// renew the lease so the worker does not start on its last moments.
			res.started = true
			err := tx.QueryRow(ctx, `UPDATE chat_turns SET lease_until = clock_timestamp() + $2::interval WHERE id = $1
				RETURNING lease_until`, owner.id, leaseDuration).Scan(&res.leaseUntil)
			return fencedError("renew started turn", err)
		}
		var active, ahead int
		err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT queued)::int,
			count(*) FILTER (WHERE queued AND (started_at, id) < ($2, $3::uuid))::int
			FROM chat_turns WHERE user_id = $1 AND status = 'running'`, userID, startedAt, owner.id).Scan(&active, &ahead)
		if err != nil {
			return fmt.Errorf("check queued turn slot: %w", err)
		}
		if limit <= 0 || active >= limit || ahead > 0 {
			tag, err := tx.Exec(ctx, `UPDATE chat_turns SET lease_until = clock_timestamp() + $2::interval
				WHERE id = $1 AND lease_until > clock_timestamp()`, owner.id, leaseDuration)
			if err == nil && tag.RowsAffected() == 0 {
				return errLeaseLost
			}
			return fencedError("renew queued turn", err)
		}
		res.started = true
		err = tx.QueryRow(ctx, `UPDATE chat_turns SET queued = false, dequeued_at = statement_timestamp(),
			deadline_at = statement_timestamp() + $2::interval, lease_until = clock_timestamp() + $3::interval
			WHERE id = $1 AND lease_until > clock_timestamp()
			RETURNING dequeued_at, deadline_at, lease_until`, owner.id, runtime, leaseDuration).Scan(&res.startedAt, &res.deadline, &res.leaseUntil)
		return fencedError("start queued turn", err)
	})
	return res, err
}

func lockChat(ctx context.Context, tx pgx.Tx, userID, chatID string) error {
	var ownedID string
	err := tx.QueryRow(ctx, `SELECT id::text FROM chats WHERE id = $1 AND user_id = $2 FOR NO KEY UPDATE`, chatID, userID).Scan(&ownedID)
	return scopedError("lock owned chat", err)
}

func scopedError(op string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}

func lockTurn(ctx context.Context, tx pgx.Tx, owner lease) error {
	// Check the clock in the following mutation, after any lock wait.
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM chat_turns WHERE id = $1 AND owner_token = $2 AND status = 'running' FOR UPDATE`,
		owner.id, owner.token).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errLeaseLost
	}
	if err != nil {
		return fmt.Errorf("lock owned turn: %w", err)
	}
	return nil
}

func (s *Store) checkpoint(ctx context.Context, owner lease, p progress) (bool, error) {
	var cancelled bool
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockTurn(ctx, tx, owner); err != nil {
			return err
		}
		var answerID string
		err := tx.QueryRow(ctx, `UPDATE chat_turns
			SET checkpoint_cursor = $2, lease_until = clock_timestamp() + $3::interval, checkpoint_projected_content = $4, agent_state = $5
			WHERE id = $1 AND lease_until > clock_timestamp() AND checkpoint_cursor <= $2
			RETURNING answer_message_id::text, cancel_requested_at IS NOT NULL`,
			owner.id, p.cursor, leaseDuration, p.projected, p.agent).Scan(&answerID, &cancelled)
		if err := fencedError("checkpoint turn", err); err != nil {
			return err
		}
		return saveContent(ctx, tx, answerID, p.content)
	})
	return cancelled, err
}

const nextRevision = `GREATEST((SELECT completion_revision FROM chat_turns
	WHERE chat_id = t.chat_id AND completion_revision > 0 ORDER BY completion_revision DESC LIMIT 1),
	(SELECT turn_revision_floor FROM chats WHERE id = t.chat_id)) + 1`

// RemoveFailedTx removes a failed answer, its turn and its run, and reports
// whether it was there. The chat keeps the turn's completion revision, so the
// retry's is higher. The caller holds the chat's admission lock.
func RemoveFailedTx(ctx context.Context, tx pgx.Tx, chatID, answerID string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE chats c SET turn_revision_floor = GREATEST(c.turn_revision_floor, t.completion_revision)
		FROM chat_turns t WHERE c.id = $1 AND t.chat_id = c.id AND t.answer_message_id = $2 AND t.status = 'failed'
		  AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.parent_message_id = $2)`, chatID, answerID)
	if err != nil {
		return false, fmt.Errorf("keep failed turn's revision: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM messages WHERE id = $2 AND chat_id = $1`, chatID, answerID); err != nil {
		return false, fmt.Errorf("remove failed answer: %w", err)
	}
	return true, nil
}

// promote records the agent deadline before dispatch. The time work started
// (admission, or a queued turn's start) is the reference for both limits.
func (s *Store) promote(ctx context.Context, owner lease, runtime time.Duration) (time.Time, error) {
	var deadline time.Time
	err := s.pool.QueryRow(ctx, `UPDATE chat_turns SET
		kind = 'agent', deadline_at = COALESCE(dequeued_at, started_at) + $3::interval
		WHERE id = $1 AND owner_token = $2 AND status = 'running'
		  AND lease_until > clock_timestamp() AND deadline_at > clock_timestamp()
		RETURNING deadline_at`, owner.id, owner.token, runtime).Scan(&deadline)
	return deadline, fencedError("promote turn to agent", err)
}

func (s *Store) settle(ctx context.Context, owner lease, p progress, end ending) (Status, error) {
	change := StateChange{TurnID: owner.id}
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockTurn(ctx, tx, owner); err != nil {
			return err
		}
		var answerID string
		var reason *string
		err := tx.QueryRow(ctx, `UPDATE chat_turns t SET
			status = CASE WHEN cancel_requested_at IS NOT NULL THEN 'stopped'
			              WHEN $3 = 'finished' AND deadline_at <= statement_timestamp() THEN 'failed'
			              ELSE $3 END,
			reason = CASE WHEN cancel_requested_at IS NOT NULL THEN NULL
			              WHEN $3 = 'finished' AND deadline_at <= statement_timestamp() THEN 'timeout'
			              ELSE NULLIF($4, '') END,
			checkpoint_cursor = $2, finished_at = clock_timestamp(), completion_revision = `+nextRevision+`, queued = false,
			checkpoint_projected_content = $6,
			agent_state = CASE WHEN cancel_requested_at IS NULL AND $3 = 'finished' AND deadline_at > statement_timestamp()
				THEN $7::jsonb ELSE $7::jsonb - 'interrupts' END,
			post_response_until = CASE WHEN cancel_requested_at IS NULL AND $3 = 'finished'
				AND deadline_at > statement_timestamp() THEN $5::timestamptz END
			WHERE id = $1 AND lease_until > clock_timestamp() AND checkpoint_cursor <= $2
			RETURNING answer_message_id::text, reason, user_id::text, chat_id::text, status, completion_revision`,
			owner.id, p.cursor, end.status, end.reason, end.postUntil, p.projected, p.agent).
			Scan(&answerID, &reason, &change.UserID, &change.ChatID, &change.Status, &change.CompletionRevision)
		if err := fencedError("settle turn", err); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE messages SET turn_status = $2, turn_reason = $3 WHERE id = $1`, answerID, change.Status, reason); err != nil {
			return fmt.Errorf("mark settled answer: %w", err)
		}
		if change.Status == Stopped {
			// A stopped answer is not retried.
			if _, err := tx.Exec(ctx, `DELETE FROM harness_plugin_events WHERE chat_id = $1 AND kind = ANY($2)`, change.ChatID, savedWorkKinds); err != nil {
				return fmt.Errorf("drop stopped turn's saved work: %w", err)
			}
		}
		if change.Status == Finished && end.answer != nil {
			return end.answer(ctx, tx, answerID)
		}
		return saveContent(ctx, tx, answerID, p.content)
	})
	if err == nil {
		s.notify(ctx, change)
	}
	return change.Status, err
}

// finishPost updates the window, answer, projection and revision metadata
// together. A failed or interrupted write leaves the previous revision intact.
func (s *Store) finishPost(ctx context.Context, owner lease, p progress, write AnswerWriter) error {
	return pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var answerID string
		err := tx.QueryRow(ctx, `UPDATE chat_turns SET
			checkpoint_cursor = $3, post_response_until = NULL, checkpoint_projected_content = $4
			WHERE id = $1 AND owner_token = $2 AND status = 'finished'
			  AND post_response_until > clock_timestamp() AND checkpoint_cursor <= $3
			RETURNING answer_message_id::text`, owner.id, owner.token, p.cursor, p.projected).Scan(&answerID)
		if err := fencedError("finish turn post-response", err); err != nil {
			return err
		}
		if write != nil {
			if err := write(ctx, tx, answerID); err != nil {
				return fmt.Errorf("save post-response answer metadata: %w", err)
			}
		}
		return saveContent(ctx, tx, answerID, p.content)
	})
}

func fencedError(op string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errLeaseLost
	}
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}

func saveContent(ctx context.Context, tx pgx.Tx, answerID, content string) error {
	if _, err := tx.Exec(ctx, `UPDATE messages SET content = $2 WHERE id = $1 AND content IS DISTINCT FROM $2`, answerID, content); err != nil {
		return fmt.Errorf("save turn answer: %w", err)
	}
	return nil
}

// The kinds of harness_plugin_events rows in which a running agent turn saves
// its work, so that a retry can go on with it.
const (
	ToolResultKind   = "agent.tool_result"
	SubagentWorkKind = "agent.subagent_work"
)

var savedWorkKinds = []string{ToolResultKind, SubagentWorkKind}

func (s *Store) sweep(ctx context.Context) ([]StateChange, error) {
	// SKIP LOCKED lets all API replicas sweep without waiting on active
	// owners or each other. A pending cancel has the same precedence here
	// as it does when the owner settles.
	const sql = `WITH expired AS (
		SELECT id FROM chat_turns WHERE status = 'running' AND lease_until <= statement_timestamp()
		ORDER BY lease_until, id LIMIT 100 FOR UPDATE SKIP LOCKED
	), settled AS (UPDATE chat_turns t SET
		status = CASE WHEN cancel_requested_at IS NULL THEN 'failed' ELSE 'stopped' END,
		reason = CASE WHEN cancel_requested_at IS NULL THEN 'interrupted' END,
		finished_at = clock_timestamp(), completion_revision = ` + nextRevision + `, queued = false
	FROM expired WHERE t.id = expired.id
	RETURNING t.id, t.user_id, t.chat_id, t.answer_message_id, t.status, t.reason, t.completion_revision
	), dropped AS (DELETE FROM harness_plugin_events e USING settled s
		WHERE s.status = 'stopped' AND e.chat_id = s.chat_id AND e.kind = ANY($1)
	) UPDATE messages m SET turn_status = s.status, turn_reason = s.reason
	FROM settled s WHERE m.id = s.answer_message_id
	RETURNING s.user_id::text, s.chat_id::text, s.id::text, s.status, s.completion_revision`
	rows, err := s.pool.Query(ctx, sql, savedWorkKinds)
	if err != nil {
		return nil, fmt.Errorf("sweep expired chat turns: %w", err)
	}
	defer rows.Close()
	changes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[StateChange])
	if err != nil {
		return nil, fmt.Errorf("read swept chat turns: %w", err)
	}
	return changes, nil
}

func (s *Store) notify(ctx context.Context, change StateChange) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), redisTimeout)
	defer cancel()
	s.notifyChanges(ctx, []StateChange{change})
}

func (s *Store) notifyChanges(ctx context.Context, changes []StateChange) {
	if s.hook == nil || len(changes) == 0 || ctx.Err() != nil {
		return
	}
	defer func() {
		if failure := recover(); failure != nil {
			logctx.From(ctx).Error("chatturn: state change hook failed", "error", failure)
		}
	}()
	s.hook.StatesChanged(ctx, changes)
}

type cancelState struct {
	Status            Status     `json:"status"`
	CancelRequestedAt *time.Time `json:"cancelRequestedAt,omitempty"`
}

func (s *Store) cancel(ctx context.Context, userID, chatID, turnID string) (cancelState, error) {
	var state cancelState
	err := s.pool.QueryRow(ctx, `UPDATE chat_turns
		SET cancel_requested_at = CASE WHEN status = 'running'
			THEN COALESCE(cancel_requested_at, clock_timestamp()) ELSE cancel_requested_at END
		WHERE id = $1 AND chat_id = $2 AND user_id = $3
		RETURNING status, cancel_requested_at`, turnID, chatID, userID).Scan(&state.Status, &state.CancelRequestedAt)
	return state, scopedError("request turn cancellation", err)
}

// chatScope is what decides a reader's citation rights on a chat: its topic,
// or for an agent chat without one the topics of its topic set
// (agent_chat_topics, stopped ones included) and those its answers cite (a
// topic deleted since has no set row any more).
type chatScope struct {
	kbID, preview string
	topics        []string
}

func (s *Store) chat(ctx context.Context, userID, chatID string) (chatScope, error) {
	var scope chatScope
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(kb_id::text, ''), COALESCE(preview_role, ''),
		COALESCE((SELECT array_agg(DISTINCT k) FROM (
			SELECT t.kb_id::text FROM agent_chat_topics t WHERE t.chat_id = c.id
			UNION SELECT src->>'kbId' FROM messages m
			CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(m.sources) = 'array' THEN m.sources ELSE '[]'::jsonb END) src
			WHERE m.chat_id = c.id AND m.role = 'ai' AND COALESCE(src->>'kbId', '') <> '') AS topics(k)), '{}')
		FROM chats c WHERE c.id = $1 AND c.user_id = $2`, chatID, userID).Scan(&scope.kbID, &scope.preview, &scope.topics)
	return scope, scopedError("find owned chat", err)
}

func (s *Store) list(ctx context.Context, userID, chatID string) ([]Snapshot, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+snapshotColumns+snapshotFrom+
		`WHERE t.chat_id = $1 AND t.user_id = $2 ORDER BY t.started_at DESC, t.id DESC`, chatID, userID)
	if err != nil {
		return nil, fmt.Errorf("list chat turns: %w", err)
	}
	defer rows.Close()
	turns := make([]Snapshot, 0)
	for rows.Next() {
		turn, err := scanSnapshot(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat turn: %w", err)
		}
		turns = append(turns, turn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read chat turns: %w", err)
	}
	return turns, nil
}

func (s *Store) get(ctx context.Context, userID, chatID, turnID string) (Snapshot, error) {
	turn, err := scanSnapshot(s.pool.QueryRow(ctx, `SELECT `+snapshotColumns+snapshotFrom+
		`WHERE t.id = $1 AND t.chat_id = $2 AND t.user_id = $3`, turnID, chatID, userID))
	return turn, scopedError("find chat turn", err)
}

func (s *Store) state(ctx context.Context, userID, chatID, turnID string) (Snapshot, error) {
	// The stream needs only the committed cursor and terminal status. Large
	// answers are loaded on the snapshot endpoint, never on a stream poll.
	turn := Snapshot{ID: turnID, ChatID: chatID}
	err := s.pool.QueryRow(ctx, `SELECT status, COALESCE(reason, ''), checkpoint_cursor, completion_revision,
		COALESCE(post_response_until > statement_timestamp(), false), `+agentReplayState+`, answer_message_id::text, finished_at, queued
		FROM chat_turns t WHERE id = $1 AND chat_id = $2 AND user_id = $3`, turnID, chatID, userID).
		Scan(&turn.Status, &turn.Reason, &turn.Cursor, &turn.CompletionRevision, &turn.PostResponsePending, &turn.AGUI, &turn.AnswerMessageID, &turn.FinishedAt, &turn.Queued)
	return turn, scopedError("read turn stream state", err)
}
