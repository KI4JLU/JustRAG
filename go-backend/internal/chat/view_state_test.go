package chat

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/store"
)

// fakeViewStateStore keeps one owner's states in memory; another user's chat
// is ErrNotFound, as the SQL's user_id match makes it.
type fakeViewStateStore struct {
	owner  string
	states map[string]ChatViewState
	merges int
}

func (f *fakeViewStateStore) Get(_ context.Context, chatID, userID string) (ChatViewState, error) {
	if userID != f.owner {
		return ChatViewState{}, fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
	}
	return f.states[chatID], nil
}

func (f *fakeViewStateStore) Merge(_ context.Context, chatID, userID string, state ChatViewState) (ChatViewState, error) {
	if userID != f.owner {
		return ChatViewState{}, fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
	}
	f.merges++
	cur := f.states[chatID]
	if state.Panel != nil {
		cur.Panel = state.Panel
	}
	if state.DetailsOpen != nil {
		cur.DetailsOpen = state.DetailsOpen
	}
	f.states[chatID] = cur
	return cur, nil
}

const viewStateChat = "11111111-1111-4111-8111-111111111111"

func viewStateRequest(method, chatID, userID, body string) *http.Request {
	r := httptest.NewRequest(method, "/api/chats/"+chatID+"/view-state", strings.NewReader(body))
	r.SetPathValue("id", chatID)
	return r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: userID, Role: "user"}))
}

// Oracle: the route's contract in view_state.go — parts merge, bad bodies are
// 400 before any write, another user's chat is 404.
func TestViewStateHandler(t *testing.T) {
	long := strings.Repeat("x", maxViewStateTabLen+1)
	manyTabs := `["` + strings.TrimSuffix(strings.Repeat(`a","`, maxViewStateTabs+1), `","`) + `"]`
	tests := []struct {
		name   string
		method string
		user   string
		chat   string
		body   string
		status int
		want   string
		writes int
	}{
		{name: "never written reads empty", method: http.MethodGet, user: "owner", chat: viewStateChat, status: 200, want: `{}`},
		{name: "panel is saved", method: http.MethodPut, user: "owner", chat: viewStateChat, status: 200, writes: 1,
			body: `{"panel":{"open":true,"maximized":false,"tabs":["citations","files"],"active":"files"}}`,
			want: `"tabs":["citations","files"]`},
		{name: "details only", method: http.MethodPut, user: "owner", chat: viewStateChat, status: 200, writes: 1,
			body: `{"detailsOpen":true}`, want: `"detailsOpen":true`},
		{name: "unknown field", method: http.MethodPut, user: "owner", chat: viewStateChat, status: 400, body: `{"width":3}`},
		{name: "too many tabs", method: http.MethodPut, user: "owner", chat: viewStateChat, status: 400,
			body: `{"panel":{"open":true,"maximized":false,"tabs":` + manyTabs + `,"active":null}}`},
		{name: "tab id too long", method: http.MethodPut, user: "owner", chat: viewStateChat, status: 400,
			body: `{"panel":{"open":true,"maximized":false,"tabs":["` + long + `"],"active":null}}`},
		{name: "empty tab id", method: http.MethodPut, user: "owner", chat: viewStateChat, status: 400,
			body: `{"panel":{"open":true,"maximized":false,"tabs":[],"active":""}}`},
		{name: "another user's chat", method: http.MethodPut, user: "stranger", chat: viewStateChat, status: 404, body: `{"detailsOpen":true}`},
		{name: "not a uuid", method: http.MethodGet, user: "owner", chat: "nope", status: 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeViewStateStore{owner: "owner", states: map[string]ChatViewState{}}
			h := NewViewStateHandler(fake)
			w := httptest.NewRecorder()
			r := viewStateRequest(tt.method, tt.chat, tt.user, tt.body)
			if tt.method == http.MethodGet {
				h.Get(w, r)
			} else {
				h.Put(w, r)
			}
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d (%s)", w.Code, tt.status, w.Body.String())
			}
			if tt.want != "" && !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("body = %s, want it to contain %s", w.Body.String(), tt.want)
			}
			if fake.merges != tt.writes {
				t.Errorf("writes = %d, want %d", fake.merges, tt.writes)
			}
		})
	}
}

// Oracle: Merge's documented semantics — a part left out keeps its stored value.
func TestViewStateMergeKeepsOtherPart(t *testing.T) {
	fake := &fakeViewStateStore{owner: "owner", states: map[string]ChatViewState{}}
	h := NewViewStateHandler(fake)
	h.Put(httptest.NewRecorder(), viewStateRequest(http.MethodPut, viewStateChat, "owner", `{"detailsOpen":true}`))
	w := httptest.NewRecorder()
	h.Put(w, viewStateRequest(http.MethodPut, viewStateChat, "owner", `{"panel":{"open":false,"maximized":false,"tabs":[],"active":null}}`))
	if !strings.Contains(w.Body.String(), `"detailsOpen":true`) {
		t.Fatalf("details lost: %s", w.Body.String())
	}
}

// Oracle: a panel without tabs is stored with an empty list, never null — the
// web app iterates the tabs it restores.
func TestViewStatePanelWithoutTabs(t *testing.T) {
	st := &fakeViewStateStore{owner: "u1", states: map[string]ChatViewState{}}
	h := NewViewStateHandler(st)
	w := httptest.NewRecorder()
	h.Put(w, viewStateRequest(http.MethodPut, viewStateChat, "u1", `{"panel":{}}`))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if p := st.states[viewStateChat].Panel; p == nil || p.Tabs == nil {
		t.Fatalf("panel tabs stored as null: %+v", p)
	}
	if !strings.Contains(w.Body.String(), `"tabs":[]`) {
		t.Fatalf("body %s", w.Body.String())
	}
}
