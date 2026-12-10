//go:build integration

package kbfeedback_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/notifications"
)

func TestFrozenFeedbackSurvivesChatAndMembershipDeletion(t *testing.T) {
	pool := testPool(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	exec(t, pool, `INSERT INTO kb_settings_versions (kb_id, number, snapshot, created_at)
		VALUES ($1, 1, '{}', now() - interval '1 minute')`, f.kb)
	var chatID string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id, user_id) VALUES ($1, $2) RETURNING id`, f.kb, f.alice).Scan(&chatID); err != nil {
		t.Fatal(err)
	}
	cs := chat.NewStore(pool)
	question, err := cs.AddMessage(ctx, chat.AddMessageParams{ChatID: chatID, Role: "user", Content: "Wie viel Budget?"})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := cs.AddMessage(ctx, chat.AddMessageParams{
		ChatID: chatID, Role: "ai", Content: "420.000 €", ParentMessageID: &question.ID,
		Sources: []chat.ChatSource{{
			Index: 1, FileID: "10000000-0000-4000-8000-000000000001",
			FileName: "budget.pdf", Pages: []int{3}, Content: "Frozen excerpt",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := answer.ID
	exec(t, pool, `INSERT INTO kb_settings_versions (kb_id, number, snapshot, created_at)
		VALUES ($1, 2, '{}', now() + interval '1 minute')`, f.kb)
	// The message's answer-time version also survives history pruning.
	exec(t, pool, `DELETE FROM kb_settings_versions WHERE kb_id = $1 AND number = 1`, f.kb)
	exec(t, pool, `INSERT INTO messages (chat_id, role, content, parent_message_id, created_at)
		VALUES ($1, 'user', 'After the rated answer', $2, now() + interval '2 minute')`, chatID, id)

	rating := "negative"
	if err := cs.UpdateMessageFeedback(ctx, id, chatID, f.alice, chat.FeedbackInput{
		Rating: &rating, CopyChat: true,
	}); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `UPDATE messages SET content = 'edited answer' WHERE id = $1`, id)
	exec(t, pool, `DELETE FROM kb_members WHERE kb_id = $1 AND user_id = $2`, f.kb, f.alice)
	exec(t, pool, `DELETE FROM chats WHERE id = $1`, chatID)

	st := kbfeedback.NewStore(pool)
	detail, err := st.Detail(ctx, f.kb, "a:"+id)
	if err != nil || len(detail.Snapshot) == 0 || !detail.Open || detail.ReporterName != nil {
		t.Fatalf("copied detail = %+v, %v", detail, err)
	}
	if detail.Answer == nil || *detail.Answer != "420.000 €" {
		t.Fatalf("copied answer changed: %+v", detail)
	}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.SetPathValue("itemId", "a:"+id)
	r = r.WithContext(kbaccess.WithAccess(r.Context(), &kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: f.kb}}))
	w := httptest.NewRecorder()
	kbfeedback.NewAdditionalHandler(st, nil).TopicSnapshot(w, r)
	var copy struct {
		Questions       int
		Answers         int
		Sources         int
		SettingsVersion int
		Messages        []struct{ Content string }
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &copy) != nil {
		t.Fatalf("snapshot: %d %s", w.Code, w.Body)
	}
	if copy.Questions != 1 || copy.Answers != 1 || copy.Sources != 1 || copy.SettingsVersion != 1 ||
		len(copy.Messages) != 2 || copy.Messages[1].Content != "420.000 €" || !strings.Contains(w.Body.String(), "Frozen excerpt") {
		t.Fatalf("unexpected frozen transcript: %s", w.Body)
	}
	if strings.Contains(w.Body.String(), f.alice) || strings.Contains(w.Body.String(), chatID) {
		t.Fatalf("the copy exposes a reporter or chat ID: %s", w.Body)
	}

	result, err := st.Resolve(ctx, f.kb, f.owner, kbfeedback.ResolveInput{ItemIDs: []string{"a:" + id}, Action: "no_change", Notify: true})
	if err != nil || result.Resolved != 1 || len(result.Givers) != 1 || result.Givers[0] != f.alice {
		t.Fatalf("resolve detached copy: %+v %v", result, err)
	}
}

func TestTechnicalGroupingAndNotifications(t *testing.T) {
	pool := testPool(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	id := answer(t, pool, f.kb, f.alice, "", "", "", false, false, "")
	chatID := feedbackChatID(t, pool, id)
	var personalChat, personalAnswer string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (user_id, type) VALUES ($1, 'library') RETURNING id`, f.bob).Scan(&personalChat); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { exec(t, pool, `DELETE FROM chats WHERE id = $1`, personalChat) })
	if err := pool.QueryRow(ctx, `INSERT INTO messages (chat_id, role, content) VALUES ($1,'ai','Personal answer') RETURNING id`, personalChat).Scan(&personalAnswer); err != nil {
		t.Fatal(err)
	}

	rating, reason, comment := "negative", "technical", "wrong language"
	model := "integration-model-" + id
	exec(t, pool, `UPDATE messages SET answer_diagnostics = jsonb_build_object('model', $3::text, 'durationMs', 123, 'errorCode', 'test_code')
		WHERE id IN ($1, $2)`, id, personalAnswer, model)
	exec(t, pool, `UPDATE users SET first_name = 'Bob', last_name = 'Named' WHERE id = $1`, f.bob)
	cs := chat.NewStore(pool)
	for _, input := range []struct {
		id, chat, user string
		named          bool
	}{
		{id, chatID, f.alice, false},
		{personalAnswer, personalChat, f.bob, true},
		{id, chatID, f.alice, false},
	} {
		if err := cs.UpdateMessageFeedback(ctx, input.id, input.chat, input.user, chat.FeedbackInput{
			Rating: &rating, Reason: &reason, Comment: &comment, CopyChat: true, TechnicalKind: "language", Named: input.named,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var group string
	if err := pool.QueryRow(ctx, `SELECT group_id FROM tech_reports WHERE message_id = $1`, id).Scan(&group); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM tech_report_groups WHERE id = $1`, group)
		exec(t, pool, `DELETE FROM kb_feedback_snapshots WHERE message_id = $1`, personalAnswer)
	})
	st := kbfeedback.NewStore(pool)
	items, _, err := st.ListItems(ctx, f.kb, kbfeedback.ListQuery{State: kbfeedback.StateAll})
	if err != nil || len(items) != 0 {
		t.Fatalf("technical report leaked into topic items: %+v %v", items, err)
	}
	sum, err := st.Summary(ctx, f.kb, kbfeedback.Thresholds{RatingMaxAgeDays: 365, MaxOpenDays: 14})
	if err != nil || sum.Answers.Negative != 0 || sum.Open != 0 || sum.Overdue != 0 {
		t.Fatalf("technical report leaked into publication counts: %+v %v", sum, err)
	}
	h := kbfeedback.NewAdditionalHandler(st, nil)
	list := httptest.NewRecorder()
	h.ListTech(list, httptest.NewRequest(http.MethodGet, "/?model="+model, nil))
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"count":2`) {
		t.Fatalf("group list: %d %s", list.Code, list.Body)
	}

	exec(t, pool, `DELETE FROM chats WHERE id = $1`, chatID)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.SetPathValue("groupId", group)
	w := httptest.NewRecorder()
	h.TechDetail(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Bob Named") || strings.Contains(w.Body.String(), f.alice) {
		t.Fatalf("group details: %d %s", w.Code, w.Body)
	}
	r.SetPathValue("reportId", id)
	w = httptest.NewRecorder()
	h.TechSnapshot(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "420.000") {
		t.Fatalf("technical transcript: %d %s", w.Code, w.Body)
	}

	for range 2 {
		r = httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"status":"resolved","note":"Fixed","issueUrl":"https://example.test/1"}`))
		r.SetPathValue("groupId", group)
		w = httptest.NewRecorder()
		h.TechPatch(w, r)
		if w.Code != 204 {
			t.Fatalf("resolve report group: %d %s", w.Code, w.Body)
		}
	}
	for _, typ := range []notifications.Type{notifications.TypeTechReportReceived, notifications.TypeTechReportResolved} {
		for _, user := range []string{f.alice, f.bob} {
			var count int
			err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE type = $1 AND user_id = $2`, typ, user).Scan(&count)
			if err != nil || count != 1 {
				t.Fatalf("%s for %s: %d %v", typ, user, count, err)
			}
		}
	}
}

func TestFreshnessSendsOncePerIngestionPeriod(t *testing.T) {
	pool := testPool(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	exec(t, pool, `UPDATE knowledge_bases SET update_interval_months = 2 WHERE id = $1`, f.kb)
	exec(t, pool, `INSERT INTO files (kb_id, name, type, status, created_at)
		VALUES ($1, 'older source', 'text', 'completed', now() - interval '4 months')`, f.kb)
	t.Cleanup(func() { exec(t, pool, `DELETE FROM files WHERE kb_id = $1`, f.kb) })
	producers := notifications.NewProducers(pool, notifications.NewService(notifications.NewStore(pool), nil, nil, false))
	check := func(want int) {
		t.Helper()
		var count int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kb_id = $1 AND type = 'kb_update_due'
			AND user_id = ANY($2::uuid[])`, f.kb, []string{f.owner, f.admin}).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("freshness notices = %d, want %d, err=%v", count, want, err)
		}
	}
	producers.SweepUpdateDue(ctx)
	producers.SweepUpdateDue(ctx)
	check(2)
	exec(t, pool, `UPDATE files SET progress_updated_at = now() - interval '3 months' WHERE kb_id = $1`, f.kb)
	producers.SweepUpdateDue(ctx)
	check(4)
}

func feedbackChatID(t *testing.T, pool *pgxpool.Pool, messageID string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT chat_id FROM messages WHERE id = $1`, messageID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
