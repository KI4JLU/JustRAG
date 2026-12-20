//go:build integration

package kbpublication_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/kbpublication"
	"github.com/justrag/go-backend/internal/notifications"
)

// adminNotices counts the notices sent to the system admins.
type adminNotices struct{ events []notifications.Event }

func (*adminNotices) NotifyVisible(context.Context, string, string, notifications.Event, ...string) []string {
	return nil
}
func (*adminNotices) NotifyTopicAdmins(context.Context, string, notifications.Event, ...string) []string {
	return nil
}
func (a *adminNotices) NotifySystemAdmins(_ context.Context, ev notifications.Event, _ ...string) []string {
	a.events = append(a.events, ev)
	return nil
}
func (*adminNotices) KBTitle(context.Context, string) string { return "Topic" }

// Oracle: POST …/publication/proposal refuses a preview, a too long note and
// a topic that misses a rule without telling anyone; a ready topic is proposed
// once and the system admins are told; a second proposal is a conflict.
func TestProposeRoute(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	owner := insertUser(t, pool, "propose-owner")
	kb := insertTopic(t, pool, owner)
	notices := &adminNotices{}
	h := kbpublication.NewHandler(kbpublication.NewStore(pool),
		kbpublication.NewChecker(pool, kbfeedback.NewStore(pool)), nil, notices, nil)

	post := func(serve http.HandlerFunc, preview, body string, status int, want string) {
		t.Helper()
		rctx := kbaccess.WithAccess(ctx, &kbaccess.KBAccessResult{
			KB: &kbaccess.KnowledgeBase{ID: kb, UserID: &owner}, Role: kbaccess.RoleOwner, PreviewRole: preview,
		})
		rctx = auth.WithUser(rctx, &auth.Claims{ID: owner, Role: auth.RoleUser})
		rr := httptest.NewRecorder()
		serve(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(rctx))
		if rr.Code != status || !strings.Contains(rr.Body.String(), want) {
			t.Fatalf("%d %s, want %d with %s", rr.Code, rr.Body.String(), status, want)
		}
	}
	const ready = `{"note":"bitte","newCategory":"Neu"}`
	post(h.Propose, "view", `not json`, 403, "not available in a preview")
	post(h.Propose, "", `{"note":"`+strings.Repeat("x", 2001)+`"}`, 400, "note too long (max 2000 chars)")
	post(h.Propose, "", ready, 422, `"code":"publication_not_ready"`)
	if len(notices.events) != 0 {
		t.Fatalf("refused proposals were reported: %v", notices.events)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO files (kb_id, name, type, status) VALUES ($1::uuid, 'a.pdf', 'application/pdf', 'completed')`, kb); err != nil {
		t.Fatal(err)
	}
	for i := range kbfeedback.DefaultThresholds.MinRatings {
		rater := insertUser(t, pool, fmt.Sprintf("propose-rater-%d", i))
		if _, err := pool.Exec(ctx, `INSERT INTO kb_ratings (kb_id, user_id, stars) VALUES ($1::uuid, $2::uuid, 5)`, kb, rater); err != nil {
			t.Fatal(err)
		}
	}
	post(h.Propose, "", ready, 201, `"note":"bitte"`)
	if len(notices.events) != 1 || notices.events[0].ActorID != owner || notices.events[0].KBID != kb {
		t.Fatalf("notices = %+v", notices.events)
	}
	post(h.Propose, "", ready, 409, `"code":"publication_open_proposal"`)
	post(h.Withdraw, "view", "", 403, "not available in a preview")
	post(h.Withdraw, "", "", 204, "")
}
