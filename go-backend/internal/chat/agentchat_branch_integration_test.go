//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/chatturn"
)

// ADK session owners are opaque strings and have no FK to the fixture user.
func cleanupBranchSessions(t *testing.T, f asyncChatFixture) {
	t.Helper()
	ctx := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		_, err := f.pool.Exec(ctx, `DELETE FROM adk_sessions WHERE app_name=$1 AND user_id=$2`, agentChatApp, f.userID)
		require.NoError(t, err)
	})
}

func branchAgentHTTP(t *testing.T, f *asyncAgentFixture, source, message string) BranchResult {
	t.Helper()
	input := map[string]any{}
	if message != "" {
		input["messageId"] = message
	}
	resp, wire := surfaceRequest(t, f.server, "/api/chats/"+source+"/branch", f.userID, input)
	require.Equal(t, http.StatusCreated, resp.StatusCode, wire)
	var branch BranchResult
	require.NoError(t, json.Unmarshal([]byte(wire), &branch))
	require.Equal(t, &source, branch.BranchedFromChatID)
	require.Equal(t, "atlas", branch.AgentID)
	require.Equal(t, "agent", branch.Type)
	return branch
}

// Compare the context snapshot and the bounded message projection of a real
// admitted turn. The bounded projection gets its live input from the run's ADK events.
func requireBranchQuestions(t *testing.T, f *asyncAgentFixture, chat, turnID string, want ...string) {
	t.Helper()
	ctx := t.Context()
	userInputs := func(events []*session.Event) []string {
		var inputs []string
		for _, e := range events {
			if e.Author == "user" {
				inputs = append(inputs, contentTextOf(e.Content))
			}
		}
		return inputs
	}
	snap, err := f.messages.contextSnapshot(ctx, adkbridge.Scope{UserID: f.userID, ChatID: chat})
	require.NoError(t, err)
	require.ElementsMatch(t, want, userInputs(snap.events))
	if turnID == "" {
		return
	}
	d := detachedAgentHistory{turn: chatturn.Snapshot{ChatID: chat}, maxMessages: 10, maxChars: 1000}
	var run string
	err = f.pool.QueryRow(ctx, `SELECT t.question_message_id::text,t.started_at,r.id::text FROM chat_turns t
		JOIN agent_runs r ON r.chat_turn_id=t.id WHERE t.id=$1 AND t.chat_id=$2`, turnID, chat).
		Scan(&d.turn.QuestionMessageID, &d.turn.StartedAt, &run)
	require.NoError(t, err)
	ctx = context.WithValue(adkbridge.WithSessionRun(ctx, run, ""), agentHistoryKey{}, d)
	sessions := adkbridge.NewPGSessionService(f.pool).WithHistory(agentChatHistory{f.messages})
	result, err := sessions.Get(ctx, &session.GetRequest{AppName: agentChatApp, UserID: f.userID, SessionID: chat})
	require.NoError(t, err)
	require.Equal(t, want, userInputs(slices.Collect(result.Session.Events().All())))
}

func TestAgentBranchSend(t *testing.T) {
	// Oracle: the HTTP sends and model inputs match the edited path. The
	// original answer never enters the regenerate prompt or the edited chat.
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		agentTextTurn("original answer"), agentTextTurn("regenerated answer"), agentTextTurn("continued"), agentTextTurn("edited"),
	}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	cleanupBranchSessions(t, f.asyncChatFixture)
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "original question"))
	require.Contains(t, wire, "RUN_FINISHED")
	original := resp.Header.Get("X-Chat-Id")
	messages := func(chat string) []MessageRow {
		t.Helper()
		rows, err := f.messages.GetChatMessages(t.Context(), chat)
		require.NoError(t, err)
		return rows
	}
	source := messages(original)
	require.Len(t, source, 2)
	branch := branchAgentHTTP(t, f, original, source[0].ID)
	require.Empty(t, branch.KbID)
	regenerate := map[string]any{"threadId": branch.ID, "forwardedProps": map[string]string{"regenerateOfMessageId": branch.CopiedMessageID}}
	// A question belonging to the source cannot be addressed in the branch.
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, map[string]any{"threadId": branch.ID, "forwardedProps": map[string]string{"regenerateOfMessageId": source[0].ID}})
	require.Equal(t, http.StatusNotFound, resp.StatusCode, wire)
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, regenerate)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "RUN_FINISHED")
	rows := messages(branch.ID)
	require.Len(t, rows, 2)
	require.Equal(t, branch.CopiedMessageID, rows[0].ID)
	require.Equal(t, "original question", rows[0].Content)
	require.Equal(t, &rows[0].ID, rows[1].ParentMessageID)
	require.Equal(t, "regenerated answer", rows[1].Content)
	requireBranchQuestions(t, f, branch.ID, resp.Header.Get("X-Chat-Turn-Id"), "original question")
	prompt, err := json.Marshal(client.reqs[1].Messages)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(prompt), "original question"), string(prompt))
	require.NotContains(t, string(prompt), "original answer")
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, regenerate)
	require.Equal(t, http.StatusConflict, resp.StatusCode, wire)
	require.Contains(t, wire, "message_anchor_changed")

	fork := branchAgentHTTP(t, f, original, source[1].ID)
	next := agentUserMsg(fork.ID, "follow up")
	next["forwardedProps"] = map[string]string{"parentId": fork.CopiedMessageID}
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, next)
	require.Contains(t, wire, "RUN_FINISHED")
	rows = messages(fork.ID)
	require.Len(t, rows, 4)
	require.Equal(t, &fork.CopiedMessageID, rows[2].ParentMessageID)
	prompt, err = json.Marshal(client.reqs[2].Messages)
	require.NoError(t, err)
	require.Contains(t, string(prompt), "original answer")

	empty := branchAgentHTTP(t, f, original, "")
	require.Empty(t, empty.CopiedMessageID)
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(empty.ID, "edited question"))
	require.Contains(t, wire, "RUN_FINISHED")
	rows = messages(empty.ID)
	require.Len(t, rows, 2)
	require.Nil(t, rows[0].ParentMessageID)
	require.Equal(t, "edited question", rows[0].Content)
	require.Len(t, messages(original), 2)
}

func TestAgentBranchQuestionFollowUp(t *testing.T) {
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		{{Done: true, Err: errors.New("failed first answer")}}, agentTextTurn("follow-up answer"), agentTextTurn("source answer"),
	}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	cleanupBranchSessions(t, f.asyncChatFixture)
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "first question"))
	require.Contains(t, wire, "RUN_ERROR")
	original := resp.Header.Get("X-Chat-Id")
	rows, err := f.messages.GetChatMessages(t.Context(), original)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Empty(t, rows[1].Content)
	branch := branchAgentHTTP(t, f, original, rows[0].ID)
	requireBranchQuestions(t, f, branch.ID, "", "first question")
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(branch.ID, "follow-up question"))
	require.Contains(t, wire, "RUN_FINISHED")
	prompt, err := json.Marshal(client.requests()[1].Messages)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(prompt), "first question"), string(prompt))
	require.Contains(t, string(prompt), "follow-up question")
	requireBranchQuestions(t, f, branch.ID, resp.Header.Get("X-Chat-Turn-Id"), "first question", "follow-up question")

	// A normal send on the source skips the empty failed answer. Branching
	// at the new answer must still include the earlier question on its path.
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(original, "second question"))
	require.Contains(t, wire, "RUN_FINISHED")
	rows, err = f.messages.GetChatMessages(t.Context(), original)
	require.NoError(t, err)
	require.Len(t, rows, 4)
	require.Equal(t, &rows[0].ID, rows[2].ParentMessageID)
	afterFailure := branchAgentHTTP(t, f, original, rows[3].ID)
	requireBranchQuestions(t, f, afterFailure.ID, "", "first question", "second question")
}

func TestAgentBranchCopiesSelectedHistory(t *testing.T) {
	// Oracle: qa -> paused/resumed sibling answers -> qb -> later answer.
	// Only the resumed answer and its question are on the chosen path. Both
	// approval runs belong to it; the later run and its summary do not.
	f := newAsyncChatFixture(t)
	cleanupBranchSessions(t, f)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	exec(`UPDATE chats SET type='agent',harness_agent_id='atlas',harness_steps=9,harness_paused_limit=9,
		harness_allowed_tools=ARRAY['code_exec'] WHERE id=$1`, f.chatID)
	exec(`INSERT INTO adk_sessions(app_name,user_id,id,update_time) VALUES ($1,$2,$3,now())`, agentChatApp, f.userID, f.chatID)
	add := func(role, text string, parent *string) string {
		t.Helper()
		row, err := f.messages.AddMessage(ctx, AddMessageParams{ChatID: f.chatID, Role: role, Content: text, ParentMessageID: parent})
		require.NoError(t, err)
		return row.ID
	}
	q := add("user", "qa", nil)
	a := add("ai", "paused", &q)
	r := add("ai", "resumed", &q)
	qb := add("user", "qb", &r)
	last := add("ai", "partial", &qb)
	base := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Minute)
	revision := 0
	run := func(question, answer string, parent *string, status string, at time.Time) string {
		t.Helper()
		revision++
		turn, id := uuid.NewString(), uuid.NewString()
		exec(`INSERT INTO chat_turns(id,user_id,chat_id,question_message_id,answer_message_id,client_request_id,kind,
			status,owner_token,started_at,deadline_at,lease_until,finished_at,completion_revision)
			VALUES ($1,$2,$3,$4,$5,$6,'agent',$7,gen_random_uuid(),now(),now(),now(),$8,$9)`,
			turn, f.userID, f.chatID, question, answer, id, status, at, revision)
		exec(`UPDATE messages SET turn_status=$2 WHERE id=$1`, answer, status)
		exec(`INSERT INTO agent_runs(id,thread_id,app_name,user_id,status,chat_turn_id,parent_run_id)
			VALUES ($1,$2,$3,$4,'completed',$5,$6)`, id, f.chatID, agentChatApp, f.userID, turn, parent)
		return id
	}
	paused := run(q, a, nil, "finished", base)
	resumed := run(q, r, &paused, "finished", base.Add(2*time.Second))
	later := run(qb, last, nil, "stopped", base.Add(5*time.Second))
	missedAt := base.Add(3 * time.Second)
	run(q, add("ai", "sibling partial", &q), nil, "stopped", missedAt)
	event := func(id, run string, second int, content *genai.Content, compaction *session.EventCompaction, prefix int) {
		t.Helper()
		ts := base.Add(time.Duration(second) * time.Second)
		e := session.Event{ID: id, Timestamp: ts, Author: "answer", InvocationID: run}
		e.CustomMetadata = map[string]any{"justrag.detachedRunId": run}
		e.Content = content
		e.Actions.Compaction = compaction
		if prefix != 0 {
			e.Actions.StateDelta = map[string]any{contextPrefixKey: [2]int{prefix, 0}}
		}
		exec(`INSERT INTO adk_events(app_name,user_id,session_id,id,ts,body) VALUES($1,$2,$3,$4,$5,$6)`, agentChatApp, f.userID, f.chatID, id, ts, e)
	}
	call := genai.NewContentFromFunctionCall("code_exec", map[string]any{"code": "print(1)"}, genai.RoleModel)
	event("call", paused, 0, call, nil, 11)
	event("result", resumed, 1, genai.NewContentFromFunctionResponse("code_exec", map[string]any{"result": "1"}, genai.RoleUser), nil, 0)
	event("reply", resumed, 2, genai.NewContentFromText("resumed", genai.RoleModel), nil, 22)
	event("later", later, 4, genai.NewContentFromText("uncommitted", genai.RoleModel), nil, 99)
	summary := func(id string, through int, holes ...session.EventRef) {
		event(id, later, 8, nil, &session.EventCompaction{StartTimestamp: base, EndTimestamp: base.Add(time.Duration(through) * time.Second),
			CompactedContent: genai.NewContentFromText(id, genai.RoleModel), ExcludedEvents: holes}, 0)
	}
	summary("kept", 1)
	hole := session.EventRef{Timestamp: missedAt}
	summary("through-partial", 5, hole)
	summary("includes-sibling", 5)
	summary("past-cut", 6, hole)
	// The topic set goes along as it is, a stopped topic included.
	exec(`INSERT INTO agent_chat_topics(chat_id,kb_id,added_by,stopped_at) VALUES($1,$2,'agent',now())`, f.chatID, f.kbID)
	branch, err := f.messages.BranchChat(ctx, f.chatID, r, f.userID)
	require.NoError(t, err)
	require.Equal(t, f.kbID, branch.KbID)
	var topicBy string
	var topicStopped bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT added_by, stopped_at IS NOT NULL FROM agent_chat_topics WHERE chat_id=$1 AND kb_id=$2`,
		branch.ID, f.kbID).Scan(&topicBy, &topicStopped))
	require.Equal(t, "agent", topicBy)
	require.True(t, topicStopped)
	require.Equal(t, []chatTopic{{KBID: f.kbID, AddedBy: "agent", Stopped: true}}, branch.Topics)
	require.Equal(t, "atlas", branch.AgentID)
	rows, err := f.messages.GetChatMessages(ctx, branch.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "qa", rows[0].Content)
	// The resumed answer carries the paused run's text, as the chat shows it.
	require.Equal(t, "paused\n\nresumed", rows[1].Content)
	require.Equal(t, &rows[0].ID, rows[1].ParentMessageID)
	var steps int
	var reset bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT harness_steps, harness_paused_limit IS NULL AND cardinality(harness_allowed_tools)=0
		FROM chats WHERE id=$1`, branch.ID).Scan(&steps, &reset))
	require.Equal(t, 9, steps)
	require.True(t, reset)
	checkEvents := func(chat, source string) {
		t.Helper()
		var ids []string
		var identical bool
		require.NoError(t, f.pool.QueryRow(ctx, `SELECT array_agg(b.id ORDER BY b.id),bool_and(b.ts=s.ts AND b.body=s.body)
			FROM adk_events b LEFT JOIN adk_events s ON s.session_id=$2 AND s.id=b.id
			WHERE b.session_id=$1`, chat, source).Scan(&ids, &identical))
		require.Equal(t, []string{"call", "kept", "reply", "result"}, ids)
		require.True(t, identical)
	}
	checkEvents(branch.ID, f.chatID)
	sc := adkbridge.Scope{UserID: f.userID, ChatID: branch.ID}
	snap, err := f.messages.contextSnapshot(ctx, sc)
	require.NoError(t, err)
	require.Equal(t, &[2]int{22, 0}, snap.prefix)
	require.Len(t, snap.cards, 1)
	require.Equal(t, "kept", snap.cards[0].ID)
	require.Equal(t, []contextTool{{Name: "code_exec", Count: 1}}, snap.tools)
	require.Len(t, snap.events, 1)
	require.Equal(t, "reply", snap.events[0].ID)
	view := buildContextView(snap, contextSettings{window: 4096}, "", true)
	require.Equal(t, 1, view.Messages)
	require.Zero(t, view.Calls)

	// A stopped answer has no ADK row for its committed partial text. Even
	// after two copies, project that text at its settlement time.
	full, err := f.messages.BranchChat(ctx, f.chatID, last, f.userID)
	require.NoError(t, err)
	// The next fork has no access to the original run-to-turn links.
	require.NoError(t, f.messages.DeleteChat(ctx, f.chatID))
	nested, err := f.messages.BranchChat(ctx, full.ID, full.CopiedMessageID, f.userID)
	require.NoError(t, err)
	snap, err = f.messages.contextSnapshot(ctx, adkbridge.Scope{UserID: f.userID, ChatID: nested.ID})
	require.NoError(t, err)
	require.Len(t, snap.cards, 2)
	require.Equal(t, "through-partial", snap.cards[1].ID)
	require.True(t, base.Add(5*time.Second).Equal(snap.cards[1].Through))
	require.Empty(t, snap.events)
	projected, err := (agentSessionHistory{f.pool}).Project(ctx, &session.GetRequest{
		AppName: agentChatApp, UserID: f.userID, SessionID: nested.ID,
	}, nil)
	require.NoError(t, err)
	require.Len(t, projected, 1)
	require.Equal(t, stoppedHistoryMarker+"partial", contentTextOf(projected[0].Content))
	require.True(t, base.Add(5*time.Second).Equal(projected[0].Timestamp))
	again, err := f.messages.BranchChat(ctx, branch.ID, branch.CopiedMessageID, f.userID)
	require.NoError(t, err)
	checkEvents(again.ID, branch.ID)
}

func TestAgentBranchBusy(t *testing.T) {
	// Oracle: either live-run status alone, or a running turn without a
	// run row, yields the documented conflict and creates zero branches.
	f := newAsyncAgentFixture(t, &asyncAgentProvider{})
	ctx := t.Context()
	_, err := f.pool.Exec(ctx, `UPDATE chats SET type='agent',harness_agent_id='atlas' WHERE id=$1`, f.chatID)
	require.NoError(t, err)
	id := uuid.NewString()
	_, err = f.pool.Exec(ctx, `INSERT INTO agent_runs(id,thread_id,app_name,user_id,status) VALUES($1,$2,$3,$4,'running')`,
		id, f.chatID, agentChatApp, f.userID)
	require.NoError(t, err)
	check := func() {
		t.Helper()
		resp, wire := surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/branch", f.userID, map[string]any{})
		require.Equal(t, http.StatusConflict, resp.StatusCode, wire)
		var failure struct{ Code string }
		require.NoError(t, json.Unmarshal([]byte(wire), &failure))
		require.Equal(t, "agent_branch_busy", failure.Code)
		require.Zero(t, f.count(t, `SELECT count(*) FROM chats WHERE branched_from_chat_id=$1`, f.chatID))
	}
	check()
	_, err = f.pool.Exec(ctx, `UPDATE agent_runs SET status='interrupted',expires_at=now()+interval '1 hour' WHERE id=$1`, id)
	require.NoError(t, err)
	check()
	_, err = f.pool.Exec(ctx, `UPDATE agent_runs SET expires_at=now()-interval '1 second' WHERE id=$1`, id)
	require.NoError(t, err)
	expired := branchAgentHTTP(t, f, f.chatID, "")
	require.NoError(t, f.messages.DeleteChat(ctx, expired.ID))
	q, err := f.messages.AddMessage(ctx, AddMessageParams{ChatID: f.chatID, Role: "user", Content: "q"})
	require.NoError(t, err)
	a, err := f.messages.AddMessage(ctx, AddMessageParams{ChatID: f.chatID, Role: "ai", Content: "", ParentMessageID: &q.ID})
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `INSERT INTO chat_turns(user_id,chat_id,question_message_id,answer_message_id,client_request_id,kind,
		owner_token,started_at,deadline_at,lease_until) VALUES ($1,$2,$3,$4,$5,'agent',gen_random_uuid(),now(),now(),now())`,
		f.userID, f.chatID, q.ID, a.ID, uuid.NewString())
	require.NoError(t, err)
	check()

	// Revocation also hides the source's activity from the owner.
	_, err = f.pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id=$1 AND user_id=$2`, f.kbID, f.userID)
	require.NoError(t, err)
	resp, wire := surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/branch", f.userID, map[string]any{})
	require.Equal(t, http.StatusForbidden, resp.StatusCode, wire)
}
