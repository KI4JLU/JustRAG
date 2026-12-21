package chat

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

var errAgentBranchBusy = errors.New("agent chat has a running turn or open approval")

func checkAgentBranchIdle(ctx context.Context, tx pgx.Tx, chatID, userID string) error {
	var busy bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM chat_turns WHERE chat_id=$1::uuid AND status='running')
		OR EXISTS (SELECT 1 FROM agent_runs WHERE thread_id=$1::uuid::text AND user_id=$2 AND app_name=$3
			AND (status='running' OR (status='interrupted' AND expires_at > now())))`, chatID, userID, agentChatApp).Scan(&busy)
	if err != nil {
		return fmt.Errorf("check agent branch activity: %w", err)
	}
	if busy {
		return errAgentBranchBusy
	}
	return nil
}

// Copied events keep their original run IDs. This session-local index links
// them to the new answer IDs, even if an ancestor chat is deleted. A partial
// answer also keeps its settlement time for the committed-history projection.
const branchRunsKey = "justrag.branchRuns"
const branchRunRecords = `SELECT s.id AS session_id,b.* FROM adk_sessions s
	CROSS JOIN LATERAL jsonb_to_recordset(s.state->'` + branchRunsKey + `')
		AS b(run_id uuid, answer_id uuid, partial_at timestamptz)
	WHERE s.app_name=$1 AND s.user_id=$2`

func copyAgentSession(ctx context.Context, tx pgx.Tx, userID, source, dest string, oldIDs, newIDs []string) error {
	// Each ancestor of a resumed run belongs to the resumed answer, even
	// when its own (paused) answer is a sibling outside the message path.
	_, err := tx.Exec(ctx, `WITH RECURSIVE path(old_id,new_id) AS (
			SELECT * FROM unnest($5::uuid[], $6::uuid[])
		), runs(run_id,parent_run_id,answer_id,partial_at) AS (
			SELECT r.id,r.parent_run_id,p.new_id,
				CASE WHEN t.status IN ('stopped','failed') THEN t.finished_at END
			FROM agent_runs r JOIN chat_turns t ON t.id=r.chat_turn_id JOIN path p ON p.old_id=t.answer_message_id
			WHERE r.app_name=$1 AND r.user_id=$2::text::uuid AND r.thread_id=$3 AND t.chat_id=$3::text::uuid
			UNION
			SELECT r.id,r.parent_run_id,c.answer_id,NULL::timestamptz
			FROM runs c JOIN agent_runs r ON r.id=c.parent_run_id
			WHERE r.app_name=$1 AND r.user_id=$2::text::uuid AND r.thread_id=$3
		), copied AS (
			SELECT run_id,answer_id,partial_at FROM runs
			UNION ALL
			SELECT b.run_id,p.new_id,b.partial_at FROM (`+branchRunRecords+`) b JOIN path p ON p.old_id=b.answer_id WHERE b.session_id=$3
		)
		INSERT INTO adk_sessions (app_name,user_id,id,update_time,state)
		SELECT $1,$2,$4,now(),jsonb_build_object($7::text,COALESCE(jsonb_agg(jsonb_strip_nulls(to_jsonb(copied))),'[]'))
		FROM copied`, agentChatApp, userID, source, dest, oldIDs, newIDs, branchRunsKey)
	if err != nil {
		return fmt.Errorf("create branch session: %w", err)
	}

	if len(oldIDs) == 0 {
		return nil
	}

	_, err = tx.Exec(ctx, `WITH selected_runs AS (SELECT * FROM (`+branchRunRecords+`) b WHERE b.session_id=$4),
		raw AS (
			SELECT e.id,e.ts,e.body,EXISTS (SELECT 1 FROM selected_runs r
				WHERE r.run_id::text=e.body #>> '{customMetadata,justrag.detachedRunId}') AS selected
			FROM adk_events e WHERE e.app_name=$1 AND e.user_id=$2 AND e.session_id=$3
				AND e.body #> '{actions,compaction}' IS NULL
		), coverage AS (
			SELECT ts,body->>'invocationId' AS invocation,selected,body->'content' IS NOT NULL AS has_content FROM raw
			UNION ALL
			SELECT at,''::text,id::uuid = ANY($5::uuid[]),true FROM (`+agentHistoryProjection+`) p WHERE visible
		), summaries AS (
			SELECT e.*,e.body #> '{actions,compaction}' AS c
			FROM adk_events e WHERE e.app_name=$1 AND e.user_id=$2 AND e.session_id=$3
				AND e.body #> '{actions,compaction,compactedContent}' IS NOT NULL
		)
		INSERT INTO adk_events (app_name,user_id,session_id,id,ts,body)
		SELECT $1,$2,$4,id,ts,body FROM raw WHERE selected
		UNION ALL
		SELECT $1,$2,$4,id,ts,body FROM summaries
		WHERE (c->>'endTimestamp')::timestamptz <= (SELECT max(ts) FROM coverage WHERE selected)
			AND NOT EXISTS (SELECT 1 FROM coverage WHERE NOT selected AND has_content
				AND ts BETWEEN (c->>'startTimestamp')::timestamptz AND (c->>'endTimestamp')::timestamptz
				AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(c->'excludedEvents') hole
					WHERE (hole->>'timestamp')::timestamptz=coverage.ts AND hole->>'invocationId'=coverage.invocation))`,
		agentChatApp, userID, source, dest, oldIDs)
	if err != nil {
		return fmt.Errorf("copy branch events: %w", err)
	}

	// Cards can be discovered from the copied records. Only the latest
	// copied prompt measurement belongs in the new context ring.
	_, err = tx.Exec(ctx, `UPDATE adk_sessions s SET state=s.state || jsonb_build_object($4::text,p.sizes)
		FROM (SELECT body->'actions'->'stateDelta'->$4 AS sizes FROM adk_events
			WHERE app_name=$1 AND user_id=$2 AND session_id=$3 AND (body->'actions'->'stateDelta') ? $4
			ORDER BY ts DESC,id DESC LIMIT 1) p
		WHERE s.app_name=$1 AND s.user_id=$2 AND s.id=$3`, agentChatApp, userID, dest, contextPrefixKey)
	if err != nil {
		return fmt.Errorf("restore branch context prefix: %w", err)
	}
	return nil
}
