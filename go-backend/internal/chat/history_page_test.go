package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/justrag/go-backend/internal/auth"
)

func historyRequest(h *Handler, userID, query string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/api/chats?"+query, nil)
	r = r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: userID, Role: "user"}))
	w := httptest.NewRecorder()
	h.ListAllChats(w, r)
	return w
}

func TestListAllChatsInvalidPage(t *testing.T) {
	// A nil store proves a bad parameter is rejected before any query.
	h := NewHandler(nil, nil, nil)
	userID := uuid.NewString()
	token := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, q := range []string{
		"limit", "limit=-1", "limit=0", "limit=201", "limit=+5", "limit=007", "limit=%2B5", "limit=1.5", "limit=no", "limit=1&limit=2",
		"limit=%ZZ", "limit=1&section=%ZZ", "limit=1&sort=", "limit=1&sort=newest",
		"limit=1&kbId=", "limit=1&kbId=abc", "limit=1&kbId=X" + userID + "X",
		"limit=1&section=", "limit=1&section=other", "limit=1&section=discover&section=my-topics",
		"limit=1&since=", "limit=1&since=yesterday", "limit=1&since=2026-02-30T12:00:00Z",
		"limit=1&since=2026-01-01T1:00:00Z", "limit=1&since=2026-01-01T00:00:00%2B24:00",
		"limit=1&cursor=", "limit=1&cursor=*", "limit=1&cursor=" + token("activity"),
		"limit=1&cursor=" + token("activity|yesterday|"+userID),
		"limit=1&cursor=" + token("activity|2026-01-01T00:00:00Z|bad-id"),
		"limit=1&sort=created&cursor=" + token("activity|2026-01-01T00:00:00Z|"+userID),
	} {
		t.Run(q, func(t *testing.T) {
			if got := historyRequest(h, userID, q); got.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %s", got.Code, got.Body)
			}
		})
	}
}

type legacyHistoryStore struct {
	Store
	rows         []ChatListRow
	userID, role string
	limit        int
}

func (s *legacyHistoryStore) GetAllChats(_ context.Context, userID, role string, limit int) ([]ChatListRow, error) {
	s.userID, s.role, s.limit = userID, role, limit
	return s.rows, nil
}

func TestListAllChatsWithoutLimit(t *testing.T) {
	userID := uuid.NewString()
	rows := []ChatListRow{{ChatRow: ChatRow{ID: uuid.NewString(), UserID: userID}, KBRole: "view"}}
	for _, query := range []string{"", "sort=unknown&section=unknown&kbId=invalid&since=bad&cursor=bad", "cursor=%XX"} {
		s := &legacyHistoryStore{rows: rows}
		got := historyRequest(NewHandler(s, nil, nil), userID, query)
		var want bytes.Buffer
		if err := json.NewEncoder(&want).Encode(rows); err != nil {
			t.Fatal(err)
		}
		if s.userID != userID || s.role != "user" || s.limit != AllChatsLimit ||
			got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-cache" || got.Body.String() != want.String() {
			t.Fatalf("legacy response for %q: store %+v, status %d, body %s", query, s, got.Code, got.Body)
		}
	}
	got := historyRequest(NewHandler(&legacyHistoryStore{}, nil, nil), userID, "")
	if got.Body.String() != "[]\n" {
		t.Errorf("empty legacy response = %q", got.Body.String())
	}
}

func TestHistoryCursorRoundTrip(t *testing.T) {
	c := historyCursor{key: time.Date(2026, 12, 1, 21, 0, 3, 954321000, time.UTC), id: uuid.NewString()}
	for _, order := range []string{"activity", "created"} {
		got, err := decodeHistoryCursor(c.encode(order), order)
		if err != nil || *got != c {
			t.Fatalf("%s round trip = %v, %v; want %+v", order, got, err, c)
		}
	}
}
