package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/pgxutil"
)

const contextCardIndex = "justrag.contextCardIndex"
const contextCardPrefix = "justrag.contextCard."

func (s *PGStore) contextSnapshot(ctx context.Context, sc adkbridge.Scope) (contextSnapshot, error) {
	var snap contextSnapshot
	// A turn may append another summary between the catalog and tail reads.
	err := pgxutil.WithTxOptions(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var ids []string
		var indexed bool
		err := tx.QueryRow(ctx, `SELECT state->$4::text, state ? $5, ARRAY(
				SELECT substr(k, length($6::text)+1) FROM jsonb_object_keys(state) k WHERE starts_with(k, $6)
			) FROM adk_sessions WHERE app_name=$1 AND user_id=$2 AND id=$3`,
			agentChatApp, sc.UserID, sc.ChatID, contextPrefixKey, contextCardIndex, contextCardPrefix).Scan(&snap.prefix, &indexed, &ids)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := snap.loadCards(ctx, tx, sc, indexed, ids); err != nil {
			return err
		}
		if err := snap.loadActiveEvents(ctx, tx, sc); err != nil {
			return err
		}
		return snap.loadToolUse(ctx, tx, sc)
	})
	return snap, err
}

func (s *contextSnapshot) loadCards(ctx context.Context, tx pgx.Tx, sc adkbridge.Scope, indexed bool, ids []string) error {
	args := []any{agentChatApp, sc.UserID, sc.ChatID}
	// Older sessions can discover their cards from the records themselves.
	where := "body #> '{actions,compaction,compactedContent}' IS NOT NULL"
	if indexed {
		where = "id = ANY($4::text[])"
		args = append(args, ids)
	}
	rows, err := tx.Query(ctx, `
		SELECT id, ts, branch, scope, c->'compactedContent', (c->>'endTimestamp')::timestamptz, counts,
			CASE WHEN row_number() OVER (PARTITION BY branch, scope ORDER BY ts DESC, id DESC) = 1
				THEN c - 'compactedContent' END
		FROM (
			SELECT id, ts, COALESCE(body->>'branch','') AS branch, COALESCE(body->>'isolationScope','') AS scope,
				body #> '{actions,compaction}' AS c, COALESCE(body #> '{customMetadata,justrag.contextCounts}','{}') AS counts
			FROM adk_events WHERE app_name=$1 AND user_id=$2 AND session_id=$3 AND `+where+`
		) cards ORDER BY ts, id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	s.latest = map[[2]string]*session.EventCompaction{}
	for rows.Next() {
		var card contextCard
		var key [2]string
		var content genai.Content
		var latest *session.EventCompaction
		if err := rows.Scan(&card.ID, &card.At, &key[0], &key[1], &content, &card.Through, &card.Counts, &latest); err != nil {
			return err
		}
		card.Summary = contentTextOf(&content)
		s.cards = append(s.cards, card)
		if latest != nil {
			latest.CompactedContent = &content
			s.latest[key] = latest
		}
	}
	return rows.Err()
}

// ADK lists holes (including other scopes and open calls) by invocation
// and timestamp. Use the timestamp index first, then match the invocation
// so a covered tool result at the same instant never enters the snapshot.
func uncoveredEvents(timestamp, invocation string, r *session.EventCompaction, args *[]any) string {
	times := make([]time.Time, 0, len(r.ExcludedEvents))
	invocations := make([]string, 0, len(r.ExcludedEvents))
	for _, ref := range r.ExcludedEvents {
		times = append(times, ref.Timestamp)
		invocations = append(invocations, ref.InvocationID)
	}
	n := len(*args) + 1
	*args = append(*args, r.StartTimestamp, r.EndTimestamp, times, invocations)
	holes := fmt.Sprintf("%s = ANY($%d::timestamptz[]) AND (%s, %s) IN (SELECT * FROM unnest($%d::timestamptz[], $%d::text[]))",
		timestamp, n+2, timestamp, invocation, n+2, n+3)
	return fmt.Sprintf(" AND (%s < $%d OR %s > $%d OR (%s))", timestamp, n, timestamp, n+1, holes)
}

// loadToolUse counts the tool calls of the whole thread, summarized history
// included, in the order the tools were first called. Calls, not responses: a
// call that waits for approval answers twice. ADK's own calls (the approval
// request) are no tool of the agent. Only names leave the database.
func (s *contextSnapshot) loadToolUse(ctx context.Context, tx pgx.Tx, sc adkbridge.Scope) error {
	rows, err := tx.Query(ctx, `
		SELECT p #>> '{functionCall,name}', count(*)
		FROM adk_events e
		CROSS JOIN LATERAL jsonb_array_elements(e.body #> '{content,parts}') p
		WHERE e.app_name=$1 AND e.user_id=$2 AND e.session_id=$3
			AND jsonb_typeof(e.body #> '{content,parts}') = 'array'
			AND p #>> '{functionCall,name}' <> '' AND NOT starts_with(p #>> '{functionCall,name}', 'adk_')
		GROUP BY 1 ORDER BY min(e.ts), 1`, agentChatApp, sc.UserID, sc.ChatID)
	if err != nil {
		return err
	}
	s.tools, err = pgx.CollectRows(rows, pgx.RowToStructByPos[contextTool])
	return err
}

func (s *contextSnapshot) loadActiveEvents(ctx context.Context, tx pgx.Tx, sc adkbridge.Scope) error {
	args := []any{agentChatApp, sc.UserID, sc.ChatID}
	q := `SELECT e.body FROM adk_events e WHERE e.app_name=$1 AND e.user_id=$2 AND e.session_id=$3`
	for _, r := range s.latest {
		q += uncoveredEvents("e.ts", "e.body->>'invocationId'", r, &args)
	}
	// Match the committed-history projection used by the independent runner.
	q += ` AND e.body->'content' IS NOT NULL AND e.body #> '{actions,compaction}' IS NULL
		AND (e.body->>'author'='user' OR NOT EXISTS (
			SELECT 1 FROM agent_runs r JOIN chat_turns t ON t.id=r.chat_turn_id
			WHERE r.app_name=$1 AND r.user_id=$2::text::uuid AND r.thread_id=$3
				AND r.id::text=(e.body #>> '{customMetadata,justrag.detachedRunId}') AND t.status NOT IN ('running','finished')
		))`
	rows, err := tx.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	s.events, err = pgx.CollectRows(rows, pgx.RowTo[*session.Event])
	if err != nil {
		return err
	}
	// A stopped turn contributes its committed partial answer, which has no
	// ADK event row and belongs to the default branch and isolation scope.
	args = args[:3]
	q = `SELECT a.id::text, a.content, COALESCE(t.finished_at,a.created_at)
		FROM agent_runs r JOIN chat_turns t ON t.id=r.chat_turn_id JOIN messages a ON a.id=t.answer_message_id
		WHERE r.app_name=$1 AND r.user_id=$2 AND r.thread_id=$3 AND t.status='stopped' AND a.content<>''`
	if r := s.latest[[2]string{}]; r != nil {
		q += uncoveredEvents("COALESCE(t.finished_at,a.created_at)", "''::text", r, &args)
	}
	rows, err = tx.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, answer string
		var at time.Time
		if err := rows.Scan(&id, &answer, &at); err != nil {
			return err
		}
		s.events = append(s.events, transcriptEvent(id, "answer", genai.RoleModel, stoppedHistoryMarker+answer, at))
	}
	return rows.Err()
}
