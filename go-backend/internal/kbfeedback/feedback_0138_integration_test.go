//go:build integration

package kbfeedback_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
		// A rater without citation rights: the copy keeps the sources anyway.
		Rating: &rating, CopyChat: true, CitationsHidden: true,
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
		CitationsHidden bool
		Messages        []struct{ Content string }
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &copy) != nil {
		t.Fatalf("snapshot: %d %s", w.Code, w.Body)
	}
	if copy.Questions != 1 || copy.Answers != 1 || copy.Sources != 1 || copy.SettingsVersion != 1 || !copy.CitationsHidden ||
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

	// Read for all admins; unread again by hand.
	read := func(body string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
		r.SetPathValue("groupId", group)
		w := httptest.NewRecorder()
		h.TechRead(w, r)
		return w.Code
	}
	readAt := func() bool {
		t.Helper()
		var set bool
		if err := pool.QueryRow(ctx, `SELECT read_at IS NOT NULL FROM tech_report_groups WHERE id = $1`, group).Scan(&set); err != nil {
			t.Fatal(err)
		}
		return set
	}
	if readAt() || read(`{"read":true}`) != 204 || !readAt() || read(`{"read":false}`) != 204 || readAt() || read(`{}`) != 400 {
		t.Fatalf("marking the group read and unread failed")
	}
	read(`{"read":true}`)

	// „In Prüfung" tells the reporters once; back to „Neu" tells nobody.
	for _, status := range []string{"reviewing", "reviewing", "new"} {
		r = httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"status":"`+status+`"}`))
		r.SetPathValue("groupId", group)
		w = httptest.NewRecorder()
		h.TechPatch(w, r)
		if w.Code != 204 {
			t.Fatalf("set %s: %d %s", status, w.Code, w.Body)
		}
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
	for _, typ := range []notifications.Type{notifications.TypeTechReportReceived, notifications.TypeTechReportReviewing, notifications.TypeTechReportResolved} {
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

	// The section's dates: the last source update the reminder counts from,
	// and the publication once a proposal was accepted.
	freshness := func() map[string]any {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r = r.WithContext(kbaccess.WithAccess(r.Context(), &kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: f.kb}}))
		w := httptest.NewRecorder()
		kbfeedback.NewAdditionalHandler(kbfeedback.NewStore(pool), nil).UpdateInterval(w, r)
		var out map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("update interval: %d %s", w.Code, w.Body)
		}
		return out
	}
	got := freshness()
	var wantUpdated time.Time
	if err := pool.QueryRow(ctx, `SELECT progress_updated_at FROM files WHERE kb_id = $1`, f.kb).Scan(&wantUpdated); err != nil {
		t.Fatal(err)
	}
	if updated, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(got["lastUpdatedAt"])); !updated.Equal(wantUpdated) ||
		got["updateIntervalMonths"] != float64(2) || got["publishedAt"] != nil {
		t.Fatalf("freshness before publishing = %v, want lastUpdatedAt %v", got, wantUpdated)
	}
	exec(t, pool, `INSERT INTO kb_publication_proposals (kb_id, status, decided_at) VALUES ($1, 'declined', now() - interval '2 days'),
		($1, 'accepted', now() - interval '1 day')`, f.kb)
	accepted := freshness()["publishedAt"]
	if accepted == nil {
		t.Fatalf("freshness after an accepted proposal has no publishedAt")
	}
	// A later direct publish by a system admin (kbvisibility) is the newer date.
	exec(t, pool, `INSERT INTO admin_audit_logs (action, target_type, target_id, created_at)
		VALUES ('kb_publish', 'knowledge_base', $1, now()), ('kb_publish', 'knowledge_base', 'other', now() + interval '1 day')`, f.kb)
	if direct := freshness()["publishedAt"]; direct == nil || direct == accepted {
		t.Fatalf("publishedAt after a direct publish = %v, accepted proposal %v", direct, accepted)
	}
}

func feedbackChatID(t *testing.T, pool *pgxpool.Pool, messageID string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT chat_id FROM messages WHERE id = $1`, messageID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// A private topic nobody else is a member of has no interval by default and
// may clear it; once shared it counts as 6 months and the interval cannot be
// cleared, and the reminder only fires for a topic that has one.
func TestUpdateIntervalOptionalOnlyWhilePrivate(t *testing.T) {
	pool := testPool(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	exec(t, pool, `DELETE FROM kb_members WHERE kb_id = $1 AND role <> 'owner'`, f.kb)
	exec(t, pool, `INSERT INTO files (kb_id, name, type, status, created_at)
		VALUES ($1, 'old source', 'text', 'completed', now() - interval '2 years')`, f.kb)
	t.Cleanup(func() { exec(t, pool, `DELETE FROM files WHERE kb_id = $1`, f.kb) })
	call := func(method, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, "/", strings.NewReader(body))
		r = r.WithContext(kbaccess.WithAccess(r.Context(), &kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: f.kb}}))
		w := httptest.NewRecorder()
		kbfeedback.NewAdditionalHandler(kbfeedback.NewStore(pool), nil).UpdateInterval(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, got := call(http.MethodGet, ""); code != http.StatusOK || got["updateIntervalMonths"] != nil || got["updateIntervalRequired"] != false ||
		got["shared"] != false || got["userCount"] != float64(1) {
		t.Fatalf("private default = %d %v, want no interval, not required", code, got)
	}
	producers := notifications.NewProducers(pool, notifications.NewService(notifications.NewStore(pool), nil, nil, false))
	producers.SweepUpdateDue(ctx)
	var reminded bool
	if err := pool.QueryRow(ctx, `SELECT update_reminded_at IS NOT NULL FROM knowledge_bases WHERE id = $1`, f.kb).Scan(&reminded); err != nil || reminded {
		t.Fatalf("a topic without an interval was reminded (err=%v)", err)
	}
	if code, got := call(http.MethodPut, `{"updateIntervalMonths":3}`); code != http.StatusOK || got["updateIntervalMonths"] != float64(3) {
		t.Fatalf("set 3 = %d %v", code, got)
	}
	for _, body := range []string{`{}`, `{"updateIntervalMonth":null}`, `{"updateIntervalMonths":"3"}`} {
		if code, _ := call(http.MethodPut, body); code != http.StatusBadRequest {
			t.Fatalf("PUT %s = %d, want 400 (no reset)", body, code)
		}
	}
	if code, got := call(http.MethodGet, ""); code != http.StatusOK || got["updateIntervalMonths"] != float64(3) {
		t.Fatalf("after bad PUTs = %d %v, want 3 kept", code, got)
	}
	if code, got := call(http.MethodPut, `{"updateIntervalMonths":null}`); code != http.StatusOK || got["updateIntervalMonths"] != nil {
		t.Fatalf("clear while private = %d %v", code, got)
	}

	// An expert reviewer's temporary access shares nothing for the interval.
	var proposal, review string
	if err := pool.QueryRow(ctx, `INSERT INTO kb_publication_proposals (kb_id, proposed_by, status)
		VALUES ($1::uuid, $2::uuid, 'review_requested') RETURNING id::text`, f.kb, f.owner).Scan(&proposal); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { exec(t, pool, `DELETE FROM kb_publication_proposals WHERE id = $1`, proposal) })
	if err := pool.QueryRow(ctx, `INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
		VALUES ($1::uuid, $2::uuid, now() + interval '7 days', true) RETURNING id::text`, proposal, f.bob).Scan(&review); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
		VALUES ($1::uuid, $2::uuid, 'view', $3::uuid, now() + interval '7 days')`, f.kb, f.bob, review)
	if code, got := call(http.MethodGet, ""); code != http.StatusOK || got["updateIntervalMonths"] != nil || got["updateIntervalRequired"] != false ||
		got["shared"] != false || got["userCount"] != float64(1) {
		t.Fatalf("private with a reviewer = %d %v, want no interval, not required", code, got)
	}
	if code, got := call(http.MethodPut, `{"updateIntervalMonths":null}`); code != http.StatusOK || got["updateIntervalMonths"] != nil {
		t.Fatalf("clear with a reviewer = %d %v, want 200", code, got)
	}
	exec(t, pool, `DELETE FROM kb_members WHERE kb_id = $1 AND review_id IS NOT NULL`, f.kb)

	exec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'view')`, f.kb, f.alice)
	// A self-joined reader is a member and counts; a subscription row left
	// over from before 0142 does not (the table is no longer read).
	exec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, joined_public) VALUES ($1::uuid, $2::uuid, 'view', true)`, f.kb, f.bob)
	exec(t, pool, `INSERT INTO kb_subscriptions (kb_id, user_id, state) VALUES ($1, $2, 'subscribed'), ($1, $3, 'subscribed')`, f.kb, f.alice, f.admin)
	t.Cleanup(func() { exec(t, pool, `DELETE FROM kb_subscriptions WHERE kb_id = $1`, f.kb) })
	if code, got := call(http.MethodGet, ""); code != http.StatusOK || got["updateIntervalMonths"] != float64(notifications.DefaultUpdateIntervalMonths) || got["updateIntervalRequired"] != true ||
		got["shared"] != true || got["userCount"] != float64(3) {
		t.Fatalf("shared default = %d %v, want 6 months, required", code, got)
	}
	if code, _ := call(http.MethodPut, `{"updateIntervalMonths":null}`); code != http.StatusConflict {
		t.Fatalf("clear while shared = %d, want 409", code)
	}
	if code, _ := call(http.MethodPut, `{"updateIntervalMonths":0}`); code != http.StatusBadRequest {
		t.Fatalf("0 months = %d, want 400", code)
	}
	producers.SweepUpdateDue(ctx)
	if err := pool.QueryRow(ctx, `SELECT update_reminded_at IS NOT NULL FROM knowledge_bases WHERE id = $1`, f.kb).Scan(&reminded); err != nil || !reminded {
		t.Fatalf("a shared topic on the default interval was not reminded (err=%v)", err)
	}
}

// Oracle: the system admins who read a technical report need no role on the
// topic, so its copy shows the answer as the reporter saw it: without
// sources and [n] markers when the reporter could not see citations
// (citationsHidden), with them otherwise.
func TestTechnicalCopyRedactsHiddenCitations(t *testing.T) {
	pool := testPool(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	cs := chat.NewStore(pool)
	st := kbfeedback.NewStore(pool)
	h := kbfeedback.NewAdditionalHandler(st, nil)
	rating, reason := "negative", "technical"
	for _, hidden := range []bool{true, false} {
		var chatID string
		if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id, user_id) VALUES ($1, $2) RETURNING id`, f.kb, f.alice).Scan(&chatID); err != nil {
			t.Fatal(err)
		}
		a, err := cs.AddMessage(ctx, chat.AddMessageParams{
			ChatID: chatID, Role: "ai", Content: "Das Budget ist 420.000 € [1].",
			Sources: []chat.ChatSource{{
				Index: 1, FileID: "10000000-0000-4000-8000-000000000001",
				FileName: "budget.pdf", Pages: []int{3}, Content: "Frozen excerpt",
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		exec(t, pool, `UPDATE messages SET answer_diagnostics = jsonb_build_object('model', $2::text) WHERE id = $1`, a.ID, "redact-model-"+a.ID)
		if err := cs.UpdateMessageFeedback(ctx, a.ID, chatID, f.alice, chat.FeedbackInput{
			Rating: &rating, Reason: &reason, CopyChat: true, TechnicalKind: "other", CitationsHidden: hidden,
		}); err != nil {
			t.Fatal(err)
		}
		var group string
		if err := pool.QueryRow(ctx, `SELECT group_id FROM tech_reports WHERE message_id = $1`, a.ID).Scan(&group); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { exec(t, pool, `DELETE FROM tech_report_groups WHERE id = $1`, group) })
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.SetPathValue("groupId", group)
		r.SetPathValue("reportId", a.ID)
		w := httptest.NewRecorder()
		h.TechSnapshot(w, r)
		var copy struct {
			Sources         int
			CitationsHidden bool
			Messages        []struct{ Content string }
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &copy) != nil || len(copy.Messages) != 1 {
			t.Fatalf("hidden=%v: snapshot %d %s", hidden, w.Code, w.Body)
		}
		body := w.Body.String()
		redacted := copy.Sources == 0 && !strings.Contains(body, "Frozen excerpt") && !strings.Contains(copy.Messages[0].Content, "[1]")
		if copy.CitationsHidden != hidden || redacted != hidden || !strings.Contains(copy.Messages[0].Content, "420.000") {
			t.Fatalf("hidden=%v: technical copy = %s", hidden, body)
		}
	}
}

// Oracle: a PUT on a topic that does not exist is 404, also when it clears
// the interval (no update_interval_required conflict).
func TestUpdateIntervalMissingTopic(t *testing.T) {
	pool := testPool(t)
	for _, body := range []string{`{"updateIntervalMonths":null}`, `{"updateIntervalMonths":3}`} {
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
		r = r.WithContext(kbaccess.WithAccess(r.Context(), &kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "00000000-0000-4000-8000-00000000dead"}}))
		w := httptest.NewRecorder()
		kbfeedback.NewAdditionalHandler(kbfeedback.NewStore(pool), nil).UpdateInterval(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("PUT %s on a missing topic = %d %s, want 404", body, w.Code, w.Body)
		}
	}
}
