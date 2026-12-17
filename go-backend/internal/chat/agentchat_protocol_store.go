package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agui"
)

// Model identity on new responses, and the final provider metadata on older rows,
// distinguish model requests from synthetic ADK tool and workflow events.
const protocolCompactionFilter = `body @> '{"actions":{"compaction":{}}}'::jsonb`
const protocolModelMetadata = "(body ? 'modelVersion' OR body ? 'usageMetadata' OR body ? 'finishReason')"
const protocolModelFilter = protocolModelMetadata + " AND NOT (" + protocolCompactionFilter + ")"
const protocolActor = "COALESCE(NULLIF(left(body->'customMetadata'->>'harness_agent_id', 100), ''), $4::text)"

func (s *PGStore) readProtocol(ctx context.Context, user, chat string, cursor protocolCursor, limit int) (protocolPage, error) {
	page := protocolPage{ChatID: chat, Events: []protocolEvent{}, Steps: map[string]int{}}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var agentID string
		var reservedSteps *int
		err := tx.QueryRow(ctx, `SELECT harness_agent_id, (to_jsonb(c)->>'harness_steps')::bigint
            FROM chats c WHERE user_id=$1 AND id=$2 AND type='agent' AND harness_agent_id IS NOT NULL`,
			user, chat).Scan(&agentID, &reservedSteps)
		if errors.Is(err, pgx.ErrNoRows) {
			return agui.ErrThreadNotFound
		}
		if err != nil {
			return err
		}
		page.Steps[agentID] = 0
		rows, err := tx.Query(ctx, `SELECT `+protocolActor+`, count(*) FROM adk_events
            WHERE app_name=$1 AND user_id=$2 AND session_id=$3 AND `+protocolModelFilter+` GROUP BY 1`, agentChatApp, user, chat, agentID)
		if err != nil {
			return err
		}
		var actor string
		var count int
		_, err = pgx.ForEachRow(rows, []any{&actor, &count}, func() error {
			page.Steps[actor] = count
			return nil
		})
		if err != nil {
			return err
		}
		// The enforcement counter includes reserved calls that failed before a final
		// model response. Older threads may only have their completed responses.
		if reservedSteps != nil {
			page.Steps[agentID] = max(*reservedSteps, page.Steps[agentID])
		}
		rows, err = tx.Query(ctx, `SELECT actor,steps FROM harness_plugin_steps WHERE chat_id=$1`, chat)
		if err != nil {
			return err
		}
		_, err = pgx.ForEachRow(rows, []any{&actor, &count}, func() error { page.Steps[actor] = count; return nil })
		if err != nil {
			return err
		}
		return readProtocolRows(ctx, tx, user, agentID, &page, cursor, limit)
	})
	return page, err
}

type protocolRow struct {
	Time         time.Time
	Source       int
	ID           string
	Actor        string
	Body         json.RawMessage
	AutoApproved []string
}

const protocolRowsSQL = `SELECT ts,source,id,actor,detail,call_ids FROM (
    SELECT ts,0 AS source,id,` + protocolActor + ` AS actor,
        jsonb_build_object('content',body->'content','author',body->'author',
            'modelVersion',body->'modelVersion','usageMetadata',body->'usageMetadata',
            'finishReason',body->'finishReason',
            'compaction',CASE WHEN ` + protocolCompactionFilter + ` THEN
                jsonb_build_object('messages',body #> '{customMetadata,justrag.contextCounts,messages}') END) AS detail, grants.call_ids
    FROM adk_events
    LEFT JOIN (SELECT agent_state->>'runId' AS run_id, agent_state->'autoApprovedToolCallIds' AS call_ids
        FROM chat_turns WHERE user_id=$2::text::uuid AND chat_id=$3::text::uuid AND agent_state ? 'autoApprovedToolCallIds'
    ) grants ON grants.run_id=body->'customMetadata'->>'justrag.detachedRunId'
    WHERE app_name=$1 AND user_id=$2 AND session_id=$3
        AND (ts,0,id) >= ($5,$6,$7)
        AND (body ? 'content' OR ` + protocolModelMetadata + ` OR ` + protocolCompactionFilter + `)
    UNION ALL
    SELECT finished_at,1,id::text,$4,
        jsonb_strip_nulls(jsonb_build_object('status',status,'reason',reason,
            'requires_action',COALESCE(jsonb_array_length(agent_state->'interrupts'),0)>0)), NULL::jsonb
    FROM chat_turns WHERE user_id=$2::text::uuid AND chat_id=$3::text::uuid AND kind='agent'
        AND finished_at IS NOT NULL AND (finished_at,1,id::text) >= ($5,$6,$7)
    UNION ALL
    SELECT ts,2,id::text,actor,jsonb_build_object('type',kind,'details',details),NULL::jsonb
    FROM harness_plugin_events WHERE chat_id=$3::text::uuid AND kind NOT IN ('` + toolResultKind + `','` + subagentWorkKind + `') AND (ts,2,id::text) >= ($5,$6,$7)
) events ORDER BY ts,source,id LIMIT 32`

func readProtocolRows(ctx context.Context, tx pgx.Tx, user, agentID string, page *protocolPage, cursor protocolCursor, limit int) error {
	// At most one batch of durable rows is held. Resume at the same row if
	// the previous page ended in the middle of its calls or results.
	var lastEmitted protocolCursor
	for {
		rows, err := tx.Query(ctx, protocolRowsSQL, agentChatApp, user, page.ChatID, agentID, cursor.Time, cursor.Source, cursor.ID)
		if err != nil {
			return err
		}
		var row protocolRow
		n := 0
		for rows.Next() {
			if err := rows.Scan(&row.Time, &row.Source, &row.ID, &row.Actor, &row.Body, &row.AutoApproved); err != nil {
				rows.Close()
				return err
			}
			n++
			events, err := row.project()
			if err != nil {
				rows.Close()
				return err
			}
			for _, e := range events {
				i := e.position
				if cursor.Time.Equal(row.Time) && cursor.Source == row.Source && cursor.ID == row.ID && i <= cursor.Index {
					continue
				}
				if len(page.Events) == limit {
					token := lastEmitted.encode()
					page.NextCursor = &token
					rows.Close()
					return nil
				}
				e.Actor, e.Timestamp = row.Actor, row.Time.UTC()
				e.ID = strconv.Itoa(row.Source) + "/" + row.ID + "/" + strconv.Itoa(i)
				page.Events = append(page.Events, e)
				lastEmitted = protocolCursor{Chat: page.ChatID, Time: e.Timestamp, Source: row.Source, ID: row.ID, Index: i}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if n < 32 {
			return nil
		}
		// The next batch includes its anchor. Skip all of that row's events.
		cursor = protocolCursor{Time: row.Time, Source: row.Source, ID: row.ID, Index: math.MaxInt}
	}
}

func (r protocolRow) project() ([]protocolEvent, error) {
	if r.Source == 2 {
		var e protocolEvent
		if err := json.Unmarshal(r.Body, &e); err != nil {
			return nil, err
		}
		if e.Type == subagentStepKind {
			e.Details = projectSubagentStep(e.Details)
		}
		return []protocolEvent{e}, nil
	}
	if r.Source != 0 {
		var details map[string]any
		if err := json.Unmarshal(r.Body, &details); err != nil {
			return nil, err
		}
		return []protocolEvent{eventDetail("session.turn_end", details)}, nil
	}
	var ev protocolADKEvent
	if err := json.Unmarshal(r.Body, &ev); err != nil {
		return nil, fmt.Errorf("read ADK event: %w", err)
	}
	return projectProtocol(&ev, r.AutoApproved), nil
}
