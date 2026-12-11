package kbfeedback

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
)

// ratingStore serves GetRating with a fixed chat count and records puts.
type ratingStore struct {
	Store
	chats  int
	joinIn bool
	puts   int
}

func (s *ratingStore) GetRating(context.Context, string, string, int) (*MyRating, error) {
	return &MyRating{ChatCount: s.chats, Counts: true, JoinRequired: s.joinIn}, nil
}

func (s *ratingStore) RateIfAllowed(context.Context, string, string, int, *string) (bool, error) {
	if s.chats == 0 || s.joinIn {
		return false, nil
	}
	s.puts++
	return true, nil
}

// Oracle: a rating needs an own chat in the topic; without one it is
// refused with rating_requires_use and nothing is stored.
func TestPutRatingRequiresUse(t *testing.T) {
	for _, tc := range []struct {
		chats    int
		wantCode int
	}{{0, http.StatusForbidden}, {1, http.StatusOK}} {
		store := &ratingStore{chats: tc.chats}
		h := NewHandler(store, nil, nil)
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"stars":4}`))
		ctx := auth.WithUser(r.Context(), &auth.Claims{ID: "u1"})
		ctx = kbaccess.WithAccess(ctx, &kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1"}, Role: kbaccess.RoleView})
		w := httptest.NewRecorder()
		h.PutRating(w, r.WithContext(ctx))
		if w.Code != tc.wantCode {
			t.Fatalf("chats=%d: status %d %s", tc.chats, w.Code, w.Body)
		}
		if tc.chats == 0 && (store.puts != 0 || !strings.Contains(w.Body.String(), RatingRequiresUseCode)) {
			t.Fatalf("chats=0: puts=%d body=%s", store.puts, w.Body)
		}
		if tc.chats == 1 && store.puts != 1 {
			t.Fatalf("chats=1: puts=%d", store.puts)
		}
	}
}

// Oracle: kbaccess.RequiresJoin — on a published public topic only a member
// rates it, even with chats from before they left it.
func TestPutRatingRequiresJoin(t *testing.T) {
	store := &ratingStore{chats: 4, joinIn: true}
	h := NewHandler(store, nil, nil)
	r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"stars":4}`))
	ctx := auth.WithUser(r.Context(), &auth.Claims{ID: "u1"})
	ctx = kbaccess.WithAccess(ctx, &kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1"}, Role: kbaccess.RoleView})
	w := httptest.NewRecorder()
	h.PutRating(w, r.WithContext(ctx))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), kbaccess.JoinRequiredCode) || store.puts != 0 {
		t.Fatalf("status %d %s, puts=%d", w.Code, w.Body, store.puts)
	}
}
