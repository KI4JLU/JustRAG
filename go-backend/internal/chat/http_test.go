package chat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/kbaccess"
	apperrors "github.com/justrag/go-backend/internal/store"
)

// ---------------------------------------------------------------------------
// Mock store
// ---------------------------------------------------------------------------

var _ chat.Store = (*mockStore)(nil)

type mockStore struct {
	chats    []chat.ChatRow
	chat     *chat.ChatRow
	messages []chat.MessageRow
	err      error

	// args of the most recent UpdateChatTitle call; renameErr is returned
	renamedID, renamedBy, renamedTo string
	renameErr                       error

	// args of the most recent BranchChat call; branchErr is returned
	branchedChat, branchedMsg, branchedBy string
	branchErr                             error
	branchCalled                          bool

	// captured args from the most recent UpdateMessageFeedback call
	lastChatID    string
	lastUserID    string
	lastFeedback  *string
	lastComment   *string
	lastReason    *string
	lastShared    bool
	lastInput     chat.FeedbackInput
	feedbackCalls int
}

func (m *mockStore) GetChats(_ context.Context, _, _ string) ([]chat.ChatRow, error) {
	return m.chats, m.err
}

func (m *mockStore) GetChatByID(_ context.Context, id string) (*chat.ChatRow, error) {
	m.lastChatID = id
	return m.chat, m.err
}

func (m *mockStore) CreateChat(_ context.Context, _, _, _ string) (*chat.ChatRow, error) {
	return m.chat, m.err
}

func (m *mockStore) DeleteChat(_ context.Context, _ string) error {
	return m.err
}

func (m *mockStore) GetChatMessages(_ context.Context, _ string) ([]chat.MessageRow, error) {
	return m.messages, m.err
}

func (m *mockStore) GetMessageAncestors(_ context.Context, _, _ string) ([]chat.MessageRow, error) {
	return m.messages, m.err
}

func (m *mockStore) AddMessage(_ context.Context, _ chat.AddMessageParams) (*chat.MessageRow, error) {
	if len(m.messages) == 0 {
		return nil, m.err
	}
	return &m.messages[0], m.err
}

func (m *mockStore) UpdateMessageFeedback(_ context.Context, _, _, userID string, in chat.FeedbackInput) error {
	m.lastUserID = userID
	m.lastFeedback = in.Rating
	m.lastComment = in.Comment
	m.lastReason = in.Reason
	m.lastShared = in.Shared
	m.lastInput = in
	m.feedbackCalls++
	return m.err
}

func (m *mockStore) UpdateMessageVerification(_ context.Context, _ string, _ *chat.MessageVerification) error {
	return m.err
}

func (m *mockStore) UpdateMessageContent(_ context.Context, _ string, _ string) error {
	return m.err
}

func (m *mockStore) UpdateMessageTraceID(_ context.Context, _ string, _ string) error {
	return m.err
}

func (m *mockStore) UpdateMessageTrajectory(_ context.Context, _ string, _ []chat.TrajectoryEvent) error {
	return m.err
}

func (m *mockStore) GetKBSystemPrompt(_ context.Context, _ string) (*string, error) {
	return nil, nil
}

func (m *mockStore) GetChatSystemPrompt(_ context.Context, _, _ string) (*string, error) {
	return nil, nil
}

func (m *mockStore) ChatRoleRequiresReasoning(_ context.Context, _, _ string) (bool, error) {
	return false, nil
}

func (m *mockStore) KBHasRole(_ context.Context, _, _ string) (bool, error) {
	return false, nil
}

func (m *mockStore) CreateChatWithRole(_ context.Context, _, _, _, _, _ string) (*chat.ChatRow, error) {
	return m.chat, m.err
}

func (m *mockStore) UpdateChatTitle(_ context.Context, chatID, userID, title string) error {
	m.renamedID, m.renamedBy, m.renamedTo = chatID, userID, title
	return m.renameErr
}

func (m *mockStore) BranchChat(_ context.Context, chatID, messageID, userID string) (*chat.BranchResult, error) {
	m.branchCalled = true
	m.branchedChat, m.branchedMsg, m.branchedBy = chatID, messageID, userID
	if m.branchErr != nil {
		return nil, m.branchErr
	}
	origin := chatID
	return &chat.BranchResult{ChatRow: chat.ChatRow{ID: "chat-new", UserID: userID, BranchedFromChatID: &origin}, CopiedMessageID: "copy-1"}, nil
}

func (m *mockStore) StarterContext(_ context.Context, _ string, _ int) (chat.StarterSource, error) {
	return chat.StarterSource{}, m.err
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func makeChat(id, kbID, userID string) chat.ChatRow {
	return chat.ChatRow{
		ID:        id,
		KbID:      kbID,
		UserID:    userID,
		Title:     "Test Chat",
		Type:      "rag",
		CreatedAt: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func makeMessage(id, chatID string) chat.MessageRow {
	return chat.MessageRow{
		ID:        id,
		ChatID:    chatID,
		Role:      "user",
		Content:   "Hello",
		CreatedAt: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func newRequest(method, path string, body any) *http.Request {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	return httptest.NewRequest(method, path, &buf)
}

// withUser injects auth.Claims into the request context.
func withUser(r *http.Request, claims *auth.Claims) *http.Request {
	ctx := auth.WithUser(r.Context(), claims)
	return r.WithContext(ctx)
}

// withKBAccess injects a KBAccessResult into the request context.
func withKBAccess(r *http.Request, kbID string) *http.Request {
	access := &kbaccess.KBAccessResult{
		KB:   &kbaccess.KnowledgeBase{ID: kbID},
		Role: kbaccess.RoleView,
	}
	return r.WithContext(kbaccess.WithAccess(r.Context(), access))
}

func testUser() *auth.Claims {
	return &auth.Claims{ID: "user-1", Username: "alice", Role: "user"}
}

func otherUser() *auth.Claims {
	return &auth.Claims{ID: "user-2", Username: "bob", Role: "user"}
}

// ---------------------------------------------------------------------------
// Tests: ListChats
// ---------------------------------------------------------------------------

func TestListChats_OK(t *testing.T) {
	row := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chats: []chat.ChatRow{row}}
	h := chat.NewHandler(store, nil, nil)

	req := withUser(newRequest(http.MethodGet, "/api/kb/kb-1/chats", nil), testUser())
	req = withKBAccess(req, "kb-1")
	rr := httptest.NewRecorder()
	h.ListChats(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	var got []chat.ChatRow
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 chat, got %d", len(got))
	}
	if got[0].ID != "chat-1" {
		t.Errorf("expected id=chat-1, got %s", got[0].ID)
	}
	if rr.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("expected Cache-Control: no-cache header")
	}
}

// ---------------------------------------------------------------------------
// Tests: GetMessages
// ---------------------------------------------------------------------------

func TestGetMessages_OwnLibraryChat_OK(t *testing.T) {
	// Oracle: a library chat with a NULL KB remains readable by its owner.
	chatRow := makeChat("chat-1", "", "user-1")
	msg := makeMessage("msg-1", "chat-1")
	store := &mockStore{
		chat:     &chatRow,
		messages: []chat.MessageRow{msg},
	}
	h := chat.NewHandler(store, nil, nil)

	req := withUser(newRequest(http.MethodGet, "/api/chats/chat-1/messages", nil), testUser())
	rr := httptest.NewRecorder()
	h.GetMessages(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	var got []chat.MessageRow
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 message, got %d", len(got))
	}
	if got[0].ID != "msg-1" {
		t.Errorf("expected id=msg-1, got %s", got[0].ID)
	}
	if rr.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("expected Cache-Control: no-cache header")
	}
}

func TestGetMessages_OtherUserChat_404(t *testing.T) {
	// Chat belongs to user-1, but caller is user-2.
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	req := withUser(newRequest(http.MethodGet, "/api/chats/chat-1/messages", nil), otherUser())
	rr := httptest.NewRecorder()
	h.GetMessages(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

// ---------------------------------------------------------------------------
// Tests: GetChat
// ---------------------------------------------------------------------------

func getChatRequest(id string, user *auth.Claims) *http.Request {
	req := withUser(newRequest(http.MethodGet, "/api/chats/"+id, nil), user)
	req.SetPathValue("id", id)
	return req
}

// Oracle: the stored row — the caller gets it back as is (topic), looked up
// by the canonical form of the path id.
func TestGetChat_OwnChat_OK(t *testing.T) {
	chatRow := makeChat(renameChatIDCanonical, "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	rr := httptest.NewRecorder()
	h.GetChat(rr, getChatRequest(renameChatID, testUser()))

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.lastChatID != renameChatIDCanonical {
		t.Errorf("store looked up %q, want %q", store.lastChatID, renameChatIDCanonical)
	}
	var got chat.ChatRow
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.ID != renameChatIDCanonical || got.KbID != "kb-1" {
		t.Errorf("got %+v, want the stored row", got)
	}
	if rr.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("expected Cache-Control: no-cache header")
	}
}

// Oracle: the messages route's rule — another user's chat, a missing one and
// a malformed id are indistinguishable 404s.
func TestGetChat_NotFound(t *testing.T) {
	own := makeChat(renameChatIDCanonical, "kb-1", "user-1")
	cases := []struct {
		name string
		id   string
		chat *chat.ChatRow
		user *auth.Claims
	}{
		{"another user's chat", renameChatID, &own, otherUser()},
		{"missing chat", renameChatID, nil, testUser()},
		{"malformed id", "not-a-uuid", &own, testUser()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := chat.NewHandler(&mockStore{chat: tc.chat}, nil, nil)
			rr := httptest.NewRecorder()
			h.GetChat(rr, getChatRequest(tc.id, tc.user))
			if rr.Code != http.StatusNotFound {
				t.Fatalf("expected 404, got %d", rr.Code)
			}
		})
	}
}

// Oracle: a store failure is the server's fault, not a missing chat.
func TestGetChat_StoreError_500(t *testing.T) {
	h := chat.NewHandler(&mockStore{err: errors.New("db down")}, nil, nil)
	rr := httptest.NewRecorder()
	h.GetChat(rr, getChatRequest(renameChatID, testUser()))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rr.Code)
	}
}

// ---------------------------------------------------------------------------
// Tests: DeleteChat
// ---------------------------------------------------------------------------

func TestDeleteChat_OK(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	req := withUser(newRequest(http.MethodDelete, "/api/chats/chat-1", nil), testUser())
	rr := httptest.NewRecorder()
	h.DeleteChat(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rr.Code)
	}
}

func TestDeleteChat_OtherUser_404(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	req := withUser(newRequest(http.MethodDelete, "/api/chats/chat-1", nil), otherUser())
	rr := httptest.NewRecorder()
	h.DeleteChat(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

// ---------------------------------------------------------------------------
// Tests: RenameChat
// ---------------------------------------------------------------------------

// renameChatID is a valid chat id in a non-canonical spelling (upper case):
// the handler must pass on uuid.Parse's canonical lower-case form.
const (
	renameChatID          = "6F9619FF-8B86-D011-B42D-00C04FC964FF"
	renameChatIDCanonical = "6f9619ff-8b86-d011-b42d-00c04fc964ff"
)

func renameRequest(id string, title string, user *auth.Claims) *http.Request {
	req := withUser(newRequest(http.MethodPatch, "/api/chats/"+id, map[string]string{"title": title}), user)
	req.SetPathValue("id", id)
	return req
}

// Oracle: the request's own inputs — the store must receive the trimmed title,
// the caller's user id and the canonical form of the path id.
func TestRenameChat_OK(t *testing.T) {
	store := &mockStore{}
	h := chat.NewHandler(store, nil, nil)

	rr := httptest.NewRecorder()
	h.RenameChat(rr, renameRequest(renameChatID, "  Budget 2027 ", testUser()))

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.renamedTo != "Budget 2027" || store.renamedBy != "user-1" || store.renamedID != renameChatIDCanonical {
		t.Fatalf("store got (%q, %q, %q), want (%q, user-1, Budget 2027)", store.renamedID, store.renamedBy, store.renamedTo, renameChatIDCanonical)
	}
}

// Oracle: the maintainer's rule — a malformed path id is a 404 and never
// reaches the store (the raw value would make Postgres fail with a 500).
func TestRenameChat_MalformedID_404(t *testing.T) {
	store := &mockStore{}
	h := chat.NewHandler(store, nil, nil)
	for _, id := range []string{"chat-1", "urn:uuid:", ""} {
		rr := httptest.NewRecorder()
		h.RenameChat(rr, renameRequest(id, "x", testUser()))
		if rr.Code != http.StatusNotFound || store.renamedTo != "" {
			t.Fatalf("id %q: got %d (store saw %q), want 404 and no store call", id, rr.Code, store.renamedTo)
		}
	}
}

// Oracle: the length limit counts characters. 200 "ä" are 400 bytes and must
// pass; 201 characters must not.
func TestRenameChat_TitleLengthCountsRunes(t *testing.T) {
	for _, tc := range []struct {
		title string
		want  int
	}{
		{strings.Repeat("ä", 200), http.StatusNoContent},
		{strings.Repeat("ä", 201), http.StatusBadRequest},
		{"   ", http.StatusBadRequest},
	} {
		store := &mockStore{}
		h := chat.NewHandler(store, nil, nil)
		rr := httptest.NewRecorder()
		h.RenameChat(rr, renameRequest(renameChatID, tc.title, testUser()))
		if rr.Code != tc.want {
			t.Fatalf("title of %d runes: got %d, want %d", len([]rune(tc.title)), rr.Code, tc.want)
		}
		if tc.want != http.StatusNoContent && store.renamedTo != "" {
			t.Fatalf("rejected title reached the store: %q", store.renamedTo)
		}
	}
}

// Oracle: a chat title is one line — whitespace runs (incl. line breaks)
// collapse to one space; any other control character is refused.
func TestRenameChat_TitleIsOneLine(t *testing.T) {
	for _, tc := range []struct {
		title     string
		wantCode  int
		wantStore string
	}{
		{"Budget\n\t2027\u2028plan", http.StatusNoContent, "Budget 2027 plan"},
		{"Budget\x00 2027", http.StatusBadRequest, ""},
		{"Budget\u200b\x07", http.StatusBadRequest, ""},
	} {
		store := &mockStore{}
		h := chat.NewHandler(store, nil, nil)
		rr := httptest.NewRecorder()
		h.RenameChat(rr, renameRequest(renameChatID, tc.title, testUser()))
		if rr.Code != tc.wantCode || store.renamedTo != tc.wantStore {
			t.Fatalf("title %q: got %d / store %q, want %d / %q", tc.title, rr.Code, store.renamedTo, tc.wantCode, tc.wantStore)
		}
	}
}

// Oracle: the store contract — store.ErrNotFound (not the owner, or no such
// chat) is a 404; any other error a 500.
func TestRenameChat_StoreErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{fmt.Errorf("chat x: %w", apperrors.ErrNotFound), http.StatusNotFound},
		{errors.New("connection reset"), http.StatusInternalServerError},
	} {
		store := &mockStore{renameErr: tc.err}
		h := chat.NewHandler(store, nil, nil)
		rr := httptest.NewRecorder()
		h.RenameChat(rr, renameRequest(renameChatID, "x", otherUser()))
		if rr.Code != tc.want {
			t.Fatalf("store error %v: got %d, want %d", tc.err, rr.Code, tc.want)
		}
	}
}

// Oracle: kbaccess.StagedReadOnly — a self-joined reader's chat on a staged
// topic keeps its title (403 kb_not_published_readonly, store untouched);
// an explicit viewer, the same reader once the topic is published, a system
// admin and a chat started in a preview rename as before.
func TestRenameChat_StagedSelfJoinReadOnly(t *testing.T) {
	staged := &kbaccess.KnowledgeBase{ID: "kb-1", IsGlobal: true}
	preview := "view"
	for _, tc := range []struct {
		name       string
		kb         *kbaccess.KnowledgeBase
		selfJoined bool
		sysRole    string
		preview    *string
		want       int
	}{
		{"self-joined reader, staged", staged, true, "user", nil, http.StatusForbidden},
		{"explicit viewer, staged", staged, false, "user", nil, http.StatusNoContent},
		{"self-joined reader, published", publicKB(), true, "user", nil, http.StatusNoContent},
		{"self-joined reader promoted to admin", staged, true, "admin", nil, http.StatusNoContent},
		{"preview chat", staged, true, "user", &preview, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &mockStore{chat: &chat.ChatRow{ID: renameChatIDCanonical, KbID: "kb-1", UserID: "user-1", PreviewRole: tc.preview}}
			h := chat.NewHandler(store, nil, nil,
				chat.WithKBAccess(branchKBAccess{kb: tc.kb, role: "view", selfJoined: tc.selfJoined}))
			user := testUser()
			user.Role = tc.sysRole
			rr := httptest.NewRecorder()
			h.RenameChat(rr, renameRequest(renameChatID, "Neu", user))
			if rr.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", rr.Code, tc.want, rr.Body)
			}
			if tc.want == http.StatusForbidden {
				if !strings.Contains(rr.Body.String(), kbaccess.NotPublishedReadOnlyCode) || store.renamedTo != "" {
					t.Fatalf("body %s, store saw %q: want the read-only code and no store call", rr.Body, store.renamedTo)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Tests: SubmitFeedback
// ---------------------------------------------------------------------------

func submitFeedback(h *chat.Handler, rr *httptest.ResponseRecorder, req *http.Request) {
	req.SetPathValue("chatId", "a6000000-0000-4000-8000-000000000001")
	req.SetPathValue("messageId", "a6000000-0000-4000-8000-000000000002")
	h.SubmitFeedback(rr, req)
}

func TestSubmitFeedback_OK(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	positive := "positive"
	body := map[string]any{"feedback": positive}
	req := withUser(newRequest(http.MethodPost, "/api/kb/kb-1/chats/chat-1/messages/msg-1/feedback", body), testUser())
	req = withKBAccess(req, "kb-1")
	rr := httptest.NewRecorder()
	submitFeedback(h, rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	var got map[string]bool
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !got["success"] {
		t.Errorf("expected success=true")
	}
}

func TestSubmitFeedback_NullFeedback_OK(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	body := map[string]any{"feedback": nil}
	req := withUser(newRequest(http.MethodPost, "/api/kb/kb-1/chats/chat-1/messages/msg-1/feedback", body), testUser())
	req = withKBAccess(req, "kb-1")
	rr := httptest.NewRecorder()
	submitFeedback(h, rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
}

func TestSubmitFeedback_WithComment_OK(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	body := map[string]any{
		"feedback": "positive",
		"comment":  "Exactly what I needed",
	}
	req := withUser(newRequest(http.MethodPost, "/api/kb/kb-1/chats/chat-1/messages/msg-1/feedback", body), testUser())
	req = withKBAccess(req, "kb-1")
	rr := httptest.NewRecorder()
	submitFeedback(h, rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rr.Code, rr.Body.String())
	}
	if store.lastComment == nil || *store.lastComment != "Exactly what I needed" {
		t.Errorf("store did not receive comment; got %v", store.lastComment)
	}
}

func TestSubmitFeedback_CommentTooLong_400(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	long := strings.Repeat("a", 2001)
	body := map[string]any{"feedback": "positive", "comment": long}
	req := withUser(newRequest(http.MethodPost, "/api/kb/kb-1/chats/chat-1/messages/msg-1/feedback", body), testUser())
	req = withKBAccess(req, "kb-1")
	rr := httptest.NewRecorder()
	submitFeedback(h, rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rr.Code, rr.Body.String())
	}
}

func TestSubmitFeedback_ClearWithComment_400(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	h := chat.NewHandler(store, nil, nil)

	body := map[string]any{"feedback": nil, "comment": "should not be allowed"}
	req := withUser(newRequest(http.MethodPost, "/api/kb/kb-1/chats/chat-1/messages/msg-1/feedback", body), testUser())
	req = withKBAccess(req, "kb-1")
	rr := httptest.NewRecorder()
	submitFeedback(h, rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rr.Code, rr.Body.String())
	}
}

func branchRequest(id string, body any, user *auth.Claims) *http.Request {
	req := withUser(newRequest(http.MethodPost, "/api/chats/"+id+"/branch", body), user)
	req.SetPathValue("id", id)
	return req
}

const branchMessageID = "0f9ad1c4-5b1e-4b6c-9a51-6b8e1c7f2d10"

// Oracle: the request's own inputs — the store gets the canonical chat id, the
// message id and the caller; the response is the new chat, with its origin.
func TestBranchChat_OK(t *testing.T) {
	store := &mockStore{chat: branchParent(nil)}
	h := chat.NewHandler(store, nil, nil, chat.WithKBAccess(branchKBAccess{kb: publicKB(), role: "view"}))
	rr := httptest.NewRecorder()
	h.BranchChat(rr, branchRequest(renameChatID, map[string]string{"messageId": branchMessageID}, testUser()))

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.branchedChat != renameChatIDCanonical || store.branchedMsg != branchMessageID || store.branchedBy != "user-1" {
		t.Fatalf("store got (%q, %q, %q)", store.branchedChat, store.branchedMsg, store.branchedBy)
	}
	var got chat.BranchResult
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || got.ID != "chat-new" || got.BranchedFromChatID == nil || got.CopiedMessageID != "copy-1" {
		t.Fatalf("body = %s (%v), want the new chat with branchedFromChatId and copiedMessageId", rr.Body.String(), err)
	}
}

// Oracle: the request — no messageId is the empty branch (editing the first
// question), passed on as an empty message id, not refused.
func TestBranchChat_EmptyBranch(t *testing.T) {
	store := &mockStore{chat: branchParent(nil)}
	h := chat.NewHandler(store, nil, nil, chat.WithKBAccess(branchKBAccess{kb: publicKB(), role: "view"}))
	rr := httptest.NewRecorder()
	h.BranchChat(rr, branchRequest(renameChatID, map[string]string{}, testUser()))
	if rr.Code != http.StatusCreated || !store.branchCalled || store.branchedMsg != "" {
		t.Fatalf("got %d (store called %v with %q), want 201 and an empty message id", rr.Code, store.branchCalled, store.branchedMsg)
	}
}

// Oracle: the maintainer's rule — validate before the store: a malformed
// path id is a 404, a missing or malformed messageId a 400, and neither
// reaches the store.
func TestBranchChat_RejectsBeforeStore(t *testing.T) {
	for _, tc := range []struct {
		id   string
		body any
		want int
	}{
		{"chat-1", map[string]string{"messageId": branchMessageID}, http.StatusNotFound},
		{renameChatID, map[string]string{"messageId": "msg-1"}, http.StatusBadRequest},
		{renameChatID, "not an object", http.StatusBadRequest},
	} {
		store := &mockStore{}
		h := chat.NewHandler(store, nil, nil)
		rr := httptest.NewRecorder()
		h.BranchChat(rr, branchRequest(tc.id, tc.body, testUser()))
		if rr.Code != tc.want || store.branchCalled {
			t.Fatalf("id %q body %v: got %d (store saw %q), want %d and no store call", tc.id, tc.body, rr.Code, store.branchedChat, tc.want)
		}
	}
}

// Oracle: store.ErrNotFound (not the caller's chat, message elsewhere) is a 404.
func TestBranchChat_NotFound(t *testing.T) {
	h := chat.NewHandler(&mockStore{chat: branchParent(nil), branchErr: fmt.Errorf("x: %w", apperrors.ErrNotFound)}, nil, nil,
		chat.WithKBAccess(branchKBAccess{kb: publicKB(), role: "view"}))
	rr := httptest.NewRecorder()
	h.BranchChat(rr, branchRequest(renameChatID, map[string]string{"messageId": branchMessageID}, testUser()))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("got %d, want 404", rr.Code)
	}
}

// branchKBAccess is a kbaccess.KBStore over one KB and the caller's row on it.
type branchKBAccess struct {
	kb         *kbaccess.KnowledgeBase
	role       string
	selfJoined bool
}

func (s branchKBAccess) IsSelfJoined(context.Context, string, string) (bool, error) {
	return s.selfJoined, nil
}

func (s branchKBAccess) GetKBByID(_ context.Context, id string) (*kbaccess.KnowledgeBase, error) {
	if s.kb == nil || s.kb.ID != id {
		return nil, nil
	}
	return s.kb, nil
}

func (s branchKBAccess) GetKBRole(context.Context, string, string) (string, error) {
	return s.role, nil
}

func publicKB() *kbaccess.KnowledgeBase {
	return &kbaccess.KnowledgeBase{ID: "kb-1", IsGlobal: true, IsPublished: true}
}

// branchParent is the caller's chat in kb-1, started in preview (nil: none).
func branchParent(preview *string) *chat.ChatRow {
	return &chat.ChatRow{ID: renameChatIDCanonical, KbID: "kb-1", UserID: "user-1", PreviewRole: preview}
}

// Oracle: the use rule of the KB chat routes (kbaccess.RequireKBUse) applied
// to the parent's KB — after leaving, a retained chat cannot be branched: a
// published public topic answers kb_join_required, a private one a plain
// 403; a self-joined reader of a staged topic kb_not_published_readonly
// (kbaccess.StagedReadOnly) — a system admin without a row as well, who
// joins like everyone else; a member, an explicit viewer of a staged topic,
// a joined system admin, a system admin on a staged topic and a preview chat
// of an admin may branch, but a preview is no membership: a system admin
// who never joined a published public topic gets kb_join_required;
// someone else's chat is a 404. None of the refusals reaches the store.
func TestBranchChat_EnforcesUseRule(t *testing.T) {
	preview := "view"
	private := &kbaccess.KnowledgeBase{ID: "kb-1"}
	staged := &kbaccess.KnowledgeBase{ID: "kb-1", IsGlobal: true}
	for _, tc := range []struct {
		name     string
		parent   *chat.ChatRow
		access   chat.HandlerOption
		user     *auth.Claims
		want     int
		wantCode string
	}{
		{"left public topic", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: publicKB()}), testUser(), http.StatusForbidden, "kb_join_required"},
		{"left private topic", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: private}), testUser(), http.StatusForbidden, ""},
		{"deleted topic", branchParent(nil), chat.WithKBAccess(branchKBAccess{}), testUser(), http.StatusForbidden, ""},
		{"no access store", branchParent(nil), nil, testUser(), http.StatusForbidden, ""},
		{"preview by a viewer", branchParent(&preview), chat.WithKBAccess(branchKBAccess{kb: private, role: "view"}), testUser(), http.StatusForbidden, ""},
		{"someone else's chat", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: publicKB(), role: "view"}), otherUser(), http.StatusNotFound, ""},
		{"member", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: private, role: "view"}), testUser(), http.StatusCreated, ""},
		{"system admin who left", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: publicKB()}), &auth.Claims{ID: "user-1", Role: auth.RoleAdmin}, http.StatusForbidden, "kb_join_required"},
		{"joined system admin", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: publicKB(), role: "view", selfJoined: true}), &auth.Claims{ID: "user-1", Role: auth.RoleAdmin}, http.StatusCreated, ""},
		{"system admin on a staged topic", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: staged}), &auth.Claims{ID: "user-1", Role: auth.RoleAdmin}, http.StatusCreated, ""},
		{"preview by an admin", branchParent(&preview), chat.WithKBAccess(branchKBAccess{kb: private, role: "admin"}), testUser(), http.StatusCreated, ""},
		{"preview by a system admin who never joined", branchParent(&preview), chat.WithKBAccess(branchKBAccess{kb: publicKB()}), &auth.Claims{ID: "user-1", Role: auth.RoleAdmin}, http.StatusForbidden, "kb_join_required"},
		{"preview by a KB admin of a public topic", branchParent(&preview), chat.WithKBAccess(branchKBAccess{kb: publicKB(), role: "admin"}), testUser(), http.StatusCreated, ""},
		{"self-joined reader of a staged topic", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: staged, role: "view", selfJoined: true}), testUser(), http.StatusForbidden, "kb_not_published_readonly"},
		{"explicit viewer of a staged topic", branchParent(nil), chat.WithKBAccess(branchKBAccess{kb: staged, role: "view"}), testUser(), http.StatusCreated, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &mockStore{chat: tc.parent}
			var opts []chat.HandlerOption
			if tc.access != nil {
				opts = append(opts, tc.access)
			}
			h := chat.NewHandler(store, nil, nil, opts...)
			rr := httptest.NewRecorder()
			h.BranchChat(rr, branchRequest(renameChatID, map[string]string{"messageId": branchMessageID}, tc.user))
			if rr.Code != tc.want || store.branchCalled != (tc.want == http.StatusCreated) {
				t.Fatalf("got %d (store called %v), want %d: %s", rr.Code, store.branchCalled, tc.want, rr.Body.String())
			}
			if tc.wantCode != "" && !strings.Contains(rr.Body.String(), tc.wantCode) {
				t.Fatalf("body %s, want code %s", rr.Body.String(), tc.wantCode)
			}
		})
	}
}

func (m *mockStore) GetChatHistoryPage(context.Context, string, string, chat.HistoryPageParams) ([]chat.ChatListRow, error) {
	return nil, nil
}
func (m *mockStore) GetAllChats(context.Context, string, string, int) ([]chat.ChatListRow, error) {
	return nil, nil
}

func (m *mockStore) SetChatPinned(context.Context, string, string, bool, *string) error { return nil }

func (m *mockStore) SetPinnedOrder(context.Context, string, *string, []string) error { return nil }

// Oracle: the feedback contract — a reason only on a negative feedback and
// only from chat.FeedbackReasons; the consent flag reaches the store.
func TestSubmitFeedback_Reason(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
		want int
	}{
		{"negative with reason", map[string]any{"feedback": "negative", "reason": "outdated", "shared": true}, http.StatusOK},
		{"positive with reason", map[string]any{"feedback": "positive", "reason": "outdated"}, http.StatusBadRequest},
		{"unknown reason", map[string]any{"feedback": "negative", "reason": "boring"}, http.StatusBadRequest},
		{"unknown rating", map[string]any{"feedback": "meh"}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chatRow := makeChat("chat-1", "kb-1", "user-1")
			store := &mockStore{chat: &chatRow}
			h := chat.NewHandler(store, nil, nil)
			req := withUser(newRequest(http.MethodPost, "/api/kb/kb-1/chats/chat-1/messages/msg-1/feedback", tc.body), testUser())
			req = withKBAccess(req, "kb-1")
			rr := httptest.NewRecorder()
			submitFeedback(h, rr, req)
			if rr.Code != tc.want {
				t.Fatalf("got %d, want %d (%s)", rr.Code, tc.want, rr.Body.String())
			}
			if tc.want == http.StatusOK && (store.lastReason == nil || *store.lastReason != "outdated" || !store.lastShared) {
				t.Errorf("store got reason %v shared %v", store.lastReason, store.lastShared)
			}
			if tc.want != http.StatusOK && store.feedbackCalls != 0 {
				t.Error("a refused feedback reached the store")
			}
		})
	}
}

// Oracle: the hook sees every stored feedback with its rating and whether
// the chat was a preview.
func TestSubmitFeedback_Hook(t *testing.T) {
	chatRow := makeChat("chat-1", "kb-1", "user-1")
	store := &mockStore{chat: &chatRow}
	var got []chat.FeedbackEvent
	h := chat.NewHandler(store, nil, nil, chat.WithFeedbackHook(func(_ context.Context, ev chat.FeedbackEvent) {
		got = append(got, ev)
	}))
	req := withUser(newRequest(http.MethodPost, "/api/kb/kb-1/chats/chat-1/messages/msg-1/feedback",
		map[string]any{"feedback": "negative"}), testUser())
	req = withKBAccess(req, "kb-1")
	rr := httptest.NewRecorder()
	submitFeedback(h, rr, req)
	if rr.Code != http.StatusOK || len(got) != 1 || got[0].Rating != "negative" || got[0].KBID != "kb-1" || got[0].Preview {
		t.Fatalf("code %d, hook events %+v", rr.Code, got)
	}
}

func TestSubmitFeedback_TechnicalOnLibraryChat(t *testing.T) {
	chatRow := makeChat("personal-chat", "", "user-1")
	store := &mockStore{chat: &chatRow}
	var ev chat.FeedbackEvent
	h := chat.NewHandler(store, nil, nil, chat.WithFeedbackHook(func(_ context.Context, event chat.FeedbackEvent) {
		ev = event
	}))
	r := withUser(newRequest(http.MethodPost, "/api/library/chats/chat/messages/answer/feedback",
		map[string]any{"feedback": "negative", "reason": "technical", "copyChat": false, "named": true}), testUser())
	w := httptest.NewRecorder()
	submitFeedback(h, w, r)
	if w.Code != http.StatusOK || !ev.Technical || !store.lastInput.CopyChat || !store.lastInput.Named || store.lastInput.TechnicalKind != "other" {
		t.Fatalf("response=%d event=%+v feedback=%+v", w.Code, ev, store.lastInput)
	}
}
