package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/pgxutil"
)

type agentChatHistory struct{ store *PGStore }

type agentHistoryTurn struct {
	RunID, QuestionID, Question, Answer string
	StartedAt                           time.Time
	Status                              chatturn.Status
	Resume                              bool
}

type agentHistoryKey struct{}

type detachedAgentHistory struct {
	turn                  chatturn.Snapshot
	maxMessages, maxChars int
}

// Project uses a bounded transcript for detached execution. Inline execution
// and resume validation retain the events they already use.
func (h agentChatHistory) Project(ctx context.Context, req *session.GetRequest, stored []*session.Event) ([]*session.Event, error) {
	if req.AppName != agentChatApp {
		return stored, nil
	}
	if detached, ok := ctx.Value(agentHistoryKey{}).(detachedAgentHistory); ok {
		return h.projectDetached(ctx, req, stored, detached)
	}
	turns, err := h.turns(ctx, req)
	if err != nil || len(turns) == 0 {
		return stored, err
	}
	current, parent := adkbridge.SessionRun(ctx)
	raw := map[string]bool{current: true, parent: true}
	history := make([]*session.Event, 0, len(stored)+len(turns))
	for _, ev := range stored {
		if raw[adkbridge.EventRun(ev)] {
			history = append(history, ev)
		}
	}
	for _, turn := range turns {
		if raw[turn.RunID] {
			continue
		}
		if !turn.Resume {
			history = append(history, transcriptEvent(turn.QuestionID, "user", genai.RoleUser, turn.Question, turn.StartedAt))
		}
		if turn.Answer == "" {
			continue
		}
		switch turn.Status {
		case chatturn.Finished:
		case chatturn.Stopped:
			turn.Answer = stoppedHistoryMarker + turn.Answer
		default:
			continue
		}
		history = append(history, transcriptEvent(turn.RunID, "answer", genai.RoleModel, turn.Answer, turn.StartedAt))
	}
	return sortAgentHistory(req, history), nil
}

func (h agentChatHistory) projectDetached(ctx context.Context, req *session.GetRequest, stored []*session.Event, d detachedAgentHistory) ([]*session.Event, error) {
	_, parent := adkbridge.SessionRun(ctx)
	history := make([]*session.Event, 0, d.maxMessages)
	if d.maxMessages > 0 {
		prior, err := h.recentMessages(ctx, d, parent)
		if err != nil {
			return nil, err
		}
		for _, m := range prior {
			text := truncateRunes(promptHistoryContent(m), d.maxChars)
			if strings.TrimSpace(text) == "" {
				continue
			}
			if m.Role == "user" {
				history = append(history, transcriptEvent(m.ID, "user", genai.RoleUser, text, m.CreatedAt))
			} else {
				history = append(history, transcriptEvent(m.ID, "answer", genai.RoleModel, text, m.CreatedAt))
			}
		}
	}
	// The session store loaded the complete current and claimed invocations.
	return sortAgentHistory(req, append(history, stored...)), nil
}

func (h agentChatHistory) recentMessages(ctx context.Context, d detachedAgentHistory, parent string) ([]MessageRow, error) {
	rows, err := h.store.pool.Query(ctx, `SELECT m.id::text, m.role, left(m.content, $4), m.created_at, m.turn_status
		FROM messages m
		WHERE m.chat_id = $1 AND m.created_at <= $2 AND m.id <> $3
		  AND m.id IS DISTINCT FROM (SELECT t.answer_message_id FROM agent_runs r
			JOIN chat_turns t ON t.id = r.chat_turn_id WHERE r.id = NULLIF($5, '')::uuid)
		  AND m.role IN ('user', 'ai') AND btrim(m.content) <> ''
		  AND (m.role = 'user' OR m.turn_status IS NULL OR m.turn_status IN ('finished', 'stopped'))
		ORDER BY m.created_at DESC, m.id DESC LIMIT $6`, d.turn.ChatID, d.turn.StartedAt,
		d.turn.QuestionMessageID, d.maxChars, parent, d.maxMessages)
	if err != nil {
		return nil, fmt.Errorf("query recent agent history: %w", err)
	}
	prior, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (MessageRow, error) {
		var m MessageRow
		err := row.Scan(&m.ID, &m.Role, &m.Content, &m.CreatedAt, &m.TurnStatus)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("read recent agent history: %w", err)
	}
	slices.Reverse(prior)
	return prior, nil
}

func sortAgentHistory(req *session.GetRequest, history []*session.Event) []*session.Event {
	slices.SortStableFunc(history, func(a, b *session.Event) int { return a.Timestamp.Compare(b.Timestamp) })
	if !req.After.IsZero() {
		i := 0
		for i < len(history) && history[i].Timestamp.Before(req.After) {
			i++
		}
		history = history[i:]
	}
	if req.NumRecentEvents > 0 && len(history) > req.NumRecentEvents {
		history = history[len(history)-req.NumRecentEvents:]
	}
	return history
}

func (h agentChatHistory) turns(ctx context.Context, req *session.GetRequest) ([]agentHistoryTurn, error) {
	rows, err := h.store.pool.Query(ctx, `SELECT r.id::text, q.id::text, q.content, a.content, t.started_at, t.status,
		r.parent_run_id IS NOT NULL
		FROM agent_runs r JOIN chat_turns t ON t.id = r.chat_turn_id
		JOIN messages q ON q.id = t.question_message_id JOIN messages a ON a.id = t.answer_message_id
		WHERE r.app_name = $1 AND r.user_id = $2 AND r.thread_id = $3
		ORDER BY t.started_at, t.id`, req.AppName, req.UserID, req.SessionID)
	if err != nil {
		return nil, fmt.Errorf("query agent transcript: %w", err)
	}
	turns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[agentHistoryTurn])
	if err != nil {
		return nil, fmt.Errorf("read agent transcript: %w", err)
	}
	return turns, nil
}

func transcriptEvent(id, author string, role genai.Role, text string, at time.Time) *session.Event {
	ev := &session.Event{ID: id, Author: author, Timestamp: at}
	ev.Content = genai.NewContentFromText(text, role)
	return ev
}

// Independent threads retain committed ADK events, including tool pairs and
// compaction records. An interrupted or failed write cannot introduce an
// uncommitted assistant reply into future prompts.
type agentSessionHistory struct{ db pgxutil.Querier }

// Both the model and context accounting project one committed partial answer
// for a stopped run and hide uncommitted assistant events from failed runs.
const unfinishedAgentTurns = `SELECT r.id::text AS run_id,t.status,a.content,COALESCE(t.finished_at,a.created_at) AS at,a.id::text AS answer_id
	FROM agent_runs r JOIN chat_turns t ON t.id=r.chat_turn_id JOIN messages a ON a.id=t.answer_message_id
	WHERE r.app_name=$1 AND r.user_id=$2::text::uuid AND r.thread_id=$3 AND t.status NOT IN ('running','finished')
	UNION ALL
	SELECT b.run_id::text,a.turn_status,a.content,b.partial_at,a.id::text
	FROM (` + branchRunRecords + `) b JOIN messages a ON a.id=b.answer_id
	WHERE b.session_id=$3 AND b.partial_at IS NOT NULL AND a.chat_id=$3::text::uuid`

// A copied question without its answer has no run in the branch. Project its
// transcript until regeneration admits an answer and ADK supplies the live input.
const agentHistoryProjection = `SELECT run_id,answer_id AS id,'answer' AS author,content,at,
	status='stopped' AND content<>'' AS visible FROM (` + unfinishedAgentTurns + `) u
	UNION ALL
	SELECT '',q.id::text,'user',q.content,q.created_at,true
	FROM messages q WHERE q.chat_id=$3::text::uuid AND q.role='user'
		AND EXISTS (SELECT 1 FROM adk_sessions s WHERE s.app_name=$1 AND s.user_id=$2
			AND s.id=$3 AND s.state ? '` + branchRunsKey + `')
		AND NOT EXISTS (
			SELECT 1 FROM messages a WHERE a.chat_id=q.chat_id AND a.parent_message_id=q.id AND a.role='ai')`

func projectedTranscriptEvent(id, author, content string, at time.Time) *session.Event {
	if author == "user" {
		return transcriptEvent(id, author, genai.RoleUser, content, at)
	}
	return transcriptEvent(id, author, genai.RoleModel, stoppedHistoryMarker+content, at)
}

func (h agentSessionHistory) Project(ctx context.Context, req *session.GetRequest, stored []*session.Event) ([]*session.Event, error) {
	rows, err := h.db.Query(ctx, agentHistoryProjection, req.AppName, req.UserID, req.SessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	current, parent := adkbridge.SessionRun(ctx)
	unfinished := map[string]bool{}
	var projected []*session.Event
	for rows.Next() {
		var run, id, author, content string
		var visible bool
		var at time.Time
		if err := rows.Scan(&run, &id, &author, &content, &at, &visible); err != nil {
			return nil, err
		}
		if run != "" {
			if run == current || run == parent {
				continue
			}
			unfinished[run] = true
		}
		if visible {
			projected = append(projected, projectedTranscriptEvent(id, author, content, at))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(unfinished) == 0 && len(projected) == 0 {
		return stored, nil
	}
	stored = slices.DeleteFunc(stored, func(ev *session.Event) bool {
		return unfinished[adkbridge.EventRun(ev)] && ev.Actions.Compaction == nil && ev.Author != "user"
	})
	return sortAgentHistory(req, append(stored, projected...)), nil
}
