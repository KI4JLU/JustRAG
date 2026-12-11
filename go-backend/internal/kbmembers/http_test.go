package kbmembers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbmembers"
	"github.com/justrag/go-backend/internal/store"
)

// mockStore is a test double for kbmembers.Store.
type mockStore struct {
	deleteChats bool
	members     []kbmembers.Member

	// role/roleErr back GetRole when roles is nil — the single-user tests
	// (TransferOwner target lookup, MembershipImpact) only ever look up one
	// userID per test and don't need per-user differentiation.
	role    string
	roleErr error
	// roles, when non-nil, backs GetRole per userID instead: present ->
	// (role, nil), absent -> ("", ErrNotFound). Needed by the bulk-invite
	// tests, which look up several different users' existing membership in
	// one request.
	roles map[string]string
	// temporary marks users in roles whose row is temporary — a self-join
	// or an expert review's access (PermanentRole reports none, AddMember
	// converts it).
	temporary map[string]bool

	setRoleErr   error
	setRoleCall  bool
	setRoleCalls []string // userIDs SetRole was called with, in order

	removeErr  error
	removeCall bool

	transferErr  error
	transferCall bool

	leaveDeleted int
	leaveErr     error

	countChats int
	countErr   error

	addErr   error
	addCalls []string // userIDs AddMember wrote for, in order
}

// AddMember writes for a user with no row or a temporary one, as the store's
// ON CONFLICT ... WHERE kbaccess.TemporaryMemberSQL does.
func (m *mockStore) AddMember(_ context.Context, _, userID, _, _ string) (bool, error) {
	if m.addErr != nil {
		return false, m.addErr
	}
	if _, member := m.roles[userID]; member && !m.temporary[userID] {
		return false, nil
	}
	m.addCalls = append(m.addCalls, userID)
	return true, nil
}

func (m *mockStore) ListMembers(context.Context, string) ([]kbmembers.Member, error) {
	return m.members, nil
}

func (m *mockStore) GetRole(_ context.Context, _ string, userID string) (string, error) {
	if m.roles != nil {
		if r, ok := m.roles[userID]; ok {
			return r, nil
		}
		return "", kbmembers.ErrNotFound
	}
	return m.role, m.roleErr
}

// PermanentRole is GetRole minus the users in temporary (a self-join or an
// expert review's access, which PermanentRole does not count).
func (m *mockStore) PermanentRole(ctx context.Context, kbID, userID string) (string, error) {
	if m.temporary[userID] {
		return "", kbmembers.ErrNotFound
	}
	return m.GetRole(ctx, kbID, userID)
}

func (m *mockStore) SetRole(_ context.Context, _ string, userID string, _ string, _ string) error {
	m.setRoleCall = true
	m.setRoleCalls = append(m.setRoleCalls, userID)
	return m.setRoleErr
}

func (m *mockStore) RemoveMember(context.Context, string, string) error {
	m.removeCall = true
	return m.removeErr
}

func (m *mockStore) TransferOwner(context.Context, string, string) error {
	m.transferCall = true
	return m.transferErr
}

func (m *mockStore) JoinPublicKB(context.Context, string, string, string) (kbmembers.JoinedKB, error) {
	return kbmembers.JoinedKB{KBID: "kb-1", KBName: "Topic", Role: "view"}, nil
}

func (m *mockStore) LeaveKB(_ context.Context, _, _ string, deleteChats bool) (int, error) {
	m.deleteChats = deleteChats
	return m.leaveDeleted, m.leaveErr
}

func (m *mockStore) CountOwnChats(context.Context, string, string) (int, error) {
	return m.countChats, m.countErr
}

var _ kbmembers.Store = (*mockStore)(nil)

// mockPending is a test double for kbmembers.PendingInviteStore.
type mockPending struct {
	knownUsers map[string]string // lower(username) -> userID
	upserted   []string          // usernames sent to UpsertPendingInvite, in order

	removed   []string // usernames sent to RemovePendingInvite, in order
	removeErr error
}

func (m *mockPending) GetUserIDByUsername(_ context.Context, username string) (string, bool, error) {
	id, ok := m.knownUsers[strings.ToLower(username)]
	return id, ok, nil
}
func (m *mockPending) UpsertPendingInvite(_ context.Context, _, username, _, _ string) error {
	m.upserted = append(m.upserted, strings.ToLower(username))
	return nil
}
func (m *mockPending) ListPendingInvites(context.Context, string) ([]kbmembers.PendingInvite, error) {
	return nil, nil
}
func (m *mockPending) RemovePendingInvite(_ context.Context, _, username string) error {
	m.removed = append(m.removed, strings.ToLower(username))
	return m.removeErr
}

var _ kbmembers.PendingInviteStore = (*mockPending)(nil)

// adminContext injects a KBAccessResult resolved to role and a Claims user
// with the given id.
func adminContext(ctx context.Context, kbID, role, userID string) context.Context {
	access := &kbaccess.KBAccessResult{
		KB:      &kbaccess.KnowledgeBase{ID: kbID},
		Role:    role,
		IsOwner: role == kbaccess.RoleOwner,
	}
	ctx = kbaccess.WithAccess(ctx, access)
	ctx = auth.WithUser(ctx, &auth.Claims{ID: userID, Role: "user"})
	return ctx
}

func TestSetMemberRole_RejectsOwner(t *testing.T) {
	store := &mockStore{}
	handler := kbmembers.NewHandler(store, &mockPending{})

	body := `{"role":"owner"}`
	req := httptest.NewRequest(http.MethodPut, "/api/kb/kb-1/members/user-2", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req.SetPathValue("userId", "user-2")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))

	rr := httptest.NewRecorder()
	handler.SetMemberRole(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.setRoleCall {
		t.Errorf("SetRole should not have been called")
	}
}

func TestSetMemberRole_RejectsUnknownRole(t *testing.T) {
	store := &mockStore{}
	handler := kbmembers.NewHandler(store, &mockPending{})

	body := `{"role":"editor"}`
	req := httptest.NewRequest(http.MethodPut, "/api/kb/kb-1/members/user-2", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req.SetPathValue("userId", "user-2")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))

	rr := httptest.NewRecorder()
	handler.SetMemberRole(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.setRoleCall {
		t.Errorf("SetRole should not have been called")
	}
}

func TestRemoveMember_OwnerImmutable(t *testing.T) {
	store := &mockStore{removeErr: kbmembers.ErrOwnerImmutable}
	handler := kbmembers.NewHandler(store, &mockPending{})

	req := httptest.NewRequest(http.MethodDelete, "/api/kb/kb-1/members/user-2", nil)
	req.SetPathValue("id", "kb-1")
	req.SetPathValue("userId", "user-2")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))

	rr := httptest.NewRecorder()
	handler.RemoveMember(rr, req)

	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rr.Code, rr.Body.String())
	}
}

// TestRemoveMember_Self_Allowed: an admin removing themselves via
// DELETE /members/{ownId} is allowed — it's a leave. Chats survive because
// the path goes through RemoveMember, not LeaveKB.
func TestRemoveMember_Self_Allowed(t *testing.T) {
	store := &mockStore{}
	handler := kbmembers.NewHandler(store, &mockPending{})

	req := httptest.NewRequest(http.MethodDelete, "/api/kb/kb-1/members/admin-1", nil)
	req.SetPathValue("id", "kb-1")
	req.SetPathValue("userId", "admin-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))

	rr := httptest.NewRecorder()
	handler.RemoveMember(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rr.Code, rr.Body.String())
	}
	if !store.removeCall {
		t.Errorf("expected RemoveMember to be called")
	}
}

// TestRevokePendingInvite_NotFound covers the 404 mapping for
// DELETE /api/kb/{id}/members/pending/{username}. The underlying store
// (internal/kb.PGStore, promoted through pendingInviteAdapter in
// routes.go) wraps internal/store.ErrNotFound, not kbmembers.ErrNotFound —
// this test pins that the handler checks the right sentinel.
func TestRevokePendingInvite_NotFound(t *testing.T) {
	pending := &mockPending{removeErr: fmt.Errorf("pending_invite kb=kb-1 user=nobody: %w", store.ErrNotFound)}
	handler := kbmembers.NewHandler(&mockStore{}, pending)

	req := httptest.NewRequest(http.MethodDelete, "/api/kb/kb-1/members/pending/nobody", nil)
	req.SetPathValue("id", "kb-1")
	req.SetPathValue("username", "nobody")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))

	rr := httptest.NewRecorder()
	handler.RevokePendingInvite(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rr.Code, rr.Body.String())
	}
}

// TestRevokePendingInvite_Success covers the happy path: 204 and the right
// username reaches the store. The handler itself passes PathValue("username")
// through verbatim — case-insensitive matching happens in the underlying
// SQL's LOWER(...) (internal/kb/store_pg.go). The lowercasing asserted below
// is mockPending's own strings.ToLower, standing in for that SQL behavior,
// not something the handler does.
func TestRevokePendingInvite_Success(t *testing.T) {
	pending := &mockPending{}
	handler := kbmembers.NewHandler(&mockStore{}, pending)

	req := httptest.NewRequest(http.MethodDelete, "/api/kb/kb-1/members/pending/Carol", nil)
	req.SetPathValue("id", "kb-1")
	req.SetPathValue("username", "Carol")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))

	rr := httptest.NewRecorder()
	handler.RevokePendingInvite(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rr.Code, rr.Body.String())
	}
	if len(pending.removed) != 1 || pending.removed[0] != "carol" {
		t.Fatalf("expected RemovePendingInvite to be called with 'carol', got %v", pending.removed)
	}
}

func TestTransferOwner_NonOwnerForbidden(t *testing.T) {
	store := &mockStore{}
	handler := kbmembers.NewHandler(store, &mockPending{})

	body := `{"userId":"user-2"}`
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))

	rr := httptest.NewRecorder()
	handler.TransferOwner(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rr.Code, rr.Body.String())
	}
}

// Eine oeffentliche KB hat keinen Owner. Ein Superadmin loest zwar ueber Regel
// 1 zu RoleOwner auf und kaeme durch die Rollenpruefung — der Transfer wuerde
// dann eine Owner-Zeile auf einer oeffentlichen KB anlegen und damit die
// Nachbedingung von kbvisibility.Publish verletzen.
func TestTransferOwnerOnPublicKBReturns409(t *testing.T) {
	h := kbmembers.NewHandler(&mockStore{}, &mockPending{})

	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner",
		strings.NewReader(`{"userId":"user-2"}`))
	req.SetPathValue("id", "kb-1")
	ctx := kbaccess.WithAccess(req.Context(), &kbaccess.KBAccessResult{
		KB:      &kbaccess.KnowledgeBase{ID: "kb-1", IsGlobal: true, IsPublished: true},
		Role:    kbaccess.RoleOwner,
		IsOwner: true,
	})
	rec := httptest.NewRecorder()
	h.TransferOwner(rec, req.WithContext(ctx))

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body: %s)", rec.Code, rec.Body)
	}
}

func TestLeaveKB_OwnerForbidden(t *testing.T) {
	store := &mockStore{leaveErr: kbmembers.ErrOwnerImmutable}
	handler := kbmembers.NewHandler(store, &mockPending{})

	req := httptest.NewRequest(http.MethodDelete, "/api/kb/kb-1/membership", nil)
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.LeaveKB(rr, req)

	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rr.Code, rr.Body.String())
	}
	var got struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Error == "" {
		t.Fatalf("expected a hint about transferring or deleting, got empty error")
	}
}

func TestLeaveKB_ReturnsDeletedChatCount(t *testing.T) {
	store := &mockStore{leaveDeleted: 3}
	handler := kbmembers.NewHandler(store, &mockPending{})

	req := httptest.NewRequest(http.MethodDelete, "/api/kb/kb-1/membership?deleteChats=true", nil)
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleEdit, "user-2"))

	rr := httptest.NewRecorder()
	handler.LeaveKB(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var got struct {
		DeletedChats int `json:"deletedChats"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !store.deleteChats {
		t.Fatal("deleteChats flag did not reach the store")
	}
	if got.DeletedChats != 3 {
		t.Errorf("deletedChats = %d, want 3", got.DeletedChats)
	}
}

// TestMembershipImpact_NonMember: a caller with no kb_members row (e.g. a
// plain viewer on a published global KB, resolved to 'view' by kbViewChain
// without ever having a membership row) must get 404, not a chat count for a
// membership that doesn't exist. DELETE /membership returns the same 404.
func TestMembershipImpact_NonMember(t *testing.T) {
	store := &mockStore{roleErr: kbmembers.ErrNotFound, countChats: 7}
	handler := kbmembers.NewHandler(store, &mockPending{})

	req := httptest.NewRequest(http.MethodGet, "/api/kb/kb-1/membership/impact", nil)
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleView, "viewer-1"))

	rr := httptest.NewRecorder()
	handler.MembershipImpact(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestMembershipImpact_Member(t *testing.T) {
	store := &mockStore{role: kbaccess.RoleEdit, countChats: 5}
	handler := kbmembers.NewHandler(store, &mockPending{})

	req := httptest.NewRequest(http.MethodGet, "/api/kb/kb-1/membership/impact", nil)
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleEdit, "user-2"))

	rr := httptest.NewRecorder()
	handler.MembershipImpact(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var got struct {
		ChatCount int `json:"chatCount"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ChatCount != 5 {
		t.Errorf("chatCount = %d, want 5", got.ChatCount)
	}
}

// TestTransferOwner_TargetNotMember: the target user id has no kb_members
// row. Without this check, Store.TransferOwner's unconditional
// INSERT ... ON CONFLICT DO UPDATE would silently hand ownership to an
// arbitrary id — and since the ex-owner is demoted to admin and only an
// owner may transfer, that would be a one-way trapdoor.
func TestTransferOwner_TargetNotMember(t *testing.T) {
	store := &mockStore{roleErr: kbmembers.ErrNotFound}
	handler := kbmembers.NewHandler(store, &mockPending{})

	body := `{"userId":"stranger-1"}`
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.TransferOwner(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.transferCall {
		t.Errorf("TransferOwner should not have been called for a non-member target")
	}
}

// TestTransferOwner_TargetAlreadyOwner: GetRole reports the target already
// holds 'owner' (shouldn't happen given the single-owner invariant, but the
// handler must not blindly re-run the transfer if it does).
func TestTransferOwner_TargetAlreadyOwner(t *testing.T) {
	store := &mockStore{role: kbaccess.RoleOwner}
	handler := kbmembers.NewHandler(store, &mockPending{})

	body := `{"userId":"owner-1"}`
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.TransferOwner(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.transferCall {
		t.Errorf("TransferOwner should not have been called when the target is already owner")
	}
}

func TestTransferOwner_Success(t *testing.T) {
	store := &mockStore{role: kbaccess.RoleEdit}
	handler := kbmembers.NewHandler(store, &mockPending{})

	body := `{"userId":"user-2"}`
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.TransferOwner(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rr.Code, rr.Body.String())
	}
	if !store.transferCall {
		t.Errorf("expected TransferOwner to be called for an existing member")
	}
}

// The following BulkInvite tests were ported (not moved — see the doc
// comment on Handler.BulkInvite) from the now-deleted kb/http_sharing_test.go's
// TestBulkInvite_Categorizes / _SkipsInviter / _TooMany / _BadPermission,
// before Task 9 of the four-role KB permission model removed that deprecated
// surface (kb.SharingHandler.BulkInvite) entirely. Without this copy, this
// loop's coverage would have gone with it.

func TestBulkInvite_Categorizes(t *testing.T) {
	store := &mockStore{roles: map[string]string{"user-bob": kbaccess.RoleView}} // bob already a member
	pending := &mockPending{knownUsers: map[string]string{"alice": "user-alice", "bob": "user-bob"}}
	handler := kbmembers.NewHandler(store, pending)

	// alice -> shared, bob -> alreadyHadAccess, carol -> pending, ALICE dup ignored
	body := `{"usernames":["alice","bob","carol","ALICE"],"role":"view"}`
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/members/bulk", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.BulkInvite(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var got kbmembers.BulkInviteResult
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Shared) != 1 || got.Shared[0] != "alice" {
		t.Errorf("shared = %v, want [alice]", got.Shared)
	}
	if len(got.AlreadyHadAccess) != 1 || got.AlreadyHadAccess[0] != "bob" {
		t.Errorf("alreadyHadAccess = %v, want [bob]", got.AlreadyHadAccess)
	}
	if len(got.Pending) != 1 || got.Pending[0] != "carol" {
		t.Errorf("pending = %v, want [carol]", got.Pending)
	}
	if len(pending.upserted) != 1 || pending.upserted[0] != "carol" {
		t.Errorf("upserted pending = %v, want [carol]", pending.upserted)
	}
	if len(store.addCalls) != 1 || store.addCalls[0] != "user-alice" {
		t.Errorf("AddMember writes = %v, want [user-alice]", store.addCalls)
	}
}

// Oracle: BulkInvite's doc and kbaccess.TemporaryMemberSQL — only a
// permanent membership is access already had. A self-joined reader and an
// expert reviewer (both temporary: PermanentRole reports none) get the chosen
// role through AddMember, listed and told as a new share; a granted member
// stays as they are (alreadyHadAccess).
func TestBulkInvite_TemporaryMembersGetPermanentGrant(t *testing.T) {
	store := &mockStore{
		roles: map[string]string{
			"id-joined": kbaccess.RoleView, "id-rev": kbaccess.RoleView, "id-granted": kbaccess.RoleView,
		},
		temporary: map[string]bool{"id-joined": true, "id-rev": true},
	}
	pending := &mockPending{knownUsers: map[string]string{"joined": "id-joined", "rev": "id-rev", "granted": "id-granted"}}
	handler := kbmembers.NewHandler(store, pending)
	n := &recordingNotifier{}
	handler.SetNotifier(n)

	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/members/bulk",
		bytes.NewBufferString(`{"usernames":["joined","rev","granted"],"role":"edit"}`))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))
	rr := httptest.NewRecorder()
	handler.BulkInvite(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var got kbmembers.BulkInviteResult
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !slices.Equal(got.Shared, []string{"joined", "rev"}) || !slices.Equal(got.AlreadyHadAccess, []string{"granted"}) {
		t.Errorf("result = %+v, want shared [joined rev], alreadyHadAccess [granted]", got)
	}
	if !slices.Equal(store.addCalls, []string{"id-joined", "id-rev"}) || store.setRoleCall {
		t.Errorf("AddMember writes = %v, SetRole = %v; want the two temporary members only", store.addCalls, store.setRoleCall)
	}
	if !slices.Equal(n.calls, []string{"kb-1/id-joined/owner-1/edit", "kb-1/id-rev/owner-1/edit"}) || len(n.changed) != 0 {
		t.Errorf("notifications shared %v changed %v, want two shares", n.calls, n.changed)
	}
}

func TestBulkInvite_SkipsInviter(t *testing.T) {
	// adminContext sets the current user to id "owner-1". A pasted username
	// that resolves to owner-1 must be skipped (folded into alreadyHadAccess),
	// never re-granted a role.
	store := &mockStore{roles: map[string]string{}}
	pending := &mockPending{knownUsers: map[string]string{"me": "owner-1"}}
	handler := kbmembers.NewHandler(store, pending)

	body := `{"usernames":["me"],"role":"view"}`
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/members/bulk", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.BulkInvite(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	if len(store.addCalls) != 0 || store.setRoleCall {
		t.Errorf("inviter should not be re-granted a role, got AddMember for %v", store.addCalls)
	}
	var got kbmembers.BulkInviteResult
	if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.AlreadyHadAccess) != 1 || got.AlreadyHadAccess[0] != "me" {
		t.Errorf("alreadyHadAccess = %v, want [me]", got.AlreadyHadAccess)
	}
}

func TestBulkInvite_TooMany(t *testing.T) {
	names := make([]string, kbmembers.MaxBulkUsernames+1)
	for i := range names {
		names[i] = "u" + strconv.Itoa(i)
	}
	payload, _ := json.Marshal(map[string]any{"usernames": names, "role": "view"})
	store := &mockStore{roles: map[string]string{}}
	handler := kbmembers.NewHandler(store, &mockPending{knownUsers: map[string]string{}})

	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/members/bulk", bytes.NewReader(payload))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.BulkInvite(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >%d usernames, got %d", kbmembers.MaxBulkUsernames, rr.Code)
	}
}

func TestBulkInvite_RejectsOwnerRole(t *testing.T) {
	store := &mockStore{roles: map[string]string{}}
	handler := kbmembers.NewHandler(store, &mockPending{knownUsers: map[string]string{}})

	body := `{"usernames":["alice"],"role":"owner"}`
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/members/bulk", bytes.NewBufferString(body))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))

	rr := httptest.NewRecorder()
	handler.BulkInvite(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if len(store.setRoleCalls) != 0 {
		t.Errorf("SetRole should not have been called")
	}
}

// recordingNotifier records KBShared, KBRoleChanged and KBRemoved calls.
type recordingNotifier struct{ calls, changed, removed []string }

func (r *recordingNotifier) KBRoleChanged(_ context.Context, kbID, userID, actorID, from, to string) {
	r.changed = append(r.changed, kbID+"/"+userID+"/"+actorID+"/"+from+">"+to)
}

func (r *recordingNotifier) KBShared(_ context.Context, kbID, userID, actorID, role string) {
	r.calls = append(r.calls, kbID+"/"+userID+"/"+actorID+"/"+role)
}

func (r *recordingNotifier) KBRemoved(_ context.Context, kbID, userID, actorID, previousRole, title string) {
	r.removed = append(r.removed, kbID+"/"+userID+"/"+actorID+"/"+previousRole+"/"+title)
}

// KBTitle stands for the topic's name at the time of the call.
func (r *recordingNotifier) KBTitle(context.Context, string) string { return "Topic" }

// Oracle: a removal that went through is reported with the acting admin;
// a refused one (owner, unknown member) is not. Whether the user still sees
// the topic is the producer's decision, not the handler's.
func TestRemoveNotifications(t *testing.T) {
	del := func(removeErr error) *recordingNotifier {
		n := &recordingNotifier{}
		h := kbmembers.NewHandler(&mockStore{role: kbaccess.RoleEdit, removeErr: removeErr}, &mockPending{})
		h.SetNotifier(n)
		req := httptest.NewRequest(http.MethodDelete, "/api/kb/kb-1/members/user-2", nil)
		req.SetPathValue("id", "kb-1")
		req.SetPathValue("userId", "user-2")
		req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))
		h.RemoveMember(httptest.NewRecorder(), req)
		return n
	}
	if n := del(nil); len(n.removed) != 1 || n.removed[0] != "kb-1/user-2/admin-1/edit/Topic" {
		t.Fatalf("removal calls = %v", n.removed)
	}
	for _, err := range []error{kbmembers.ErrOwnerImmutable, kbmembers.ErrNotFound} {
		if n := del(err); len(n.removed) != 0 {
			t.Fatalf("refused removal (%v) reported: %v", err, n.removed)
		}
	}
}

// Oracle: a transfer tells the new owner (role → owner) and the old owner
// (owner → admin); the producer drops the change of whoever made it.
func TestTransferOwnerNotifications(t *testing.T) {
	n := &recordingNotifier{}
	h := kbmembers.NewHandler(&mockStore{role: kbaccess.RoleAdmin}, &mockPending{})
	h.SetNotifier(n)
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner", bytes.NewBufferString(`{"userId":"user-2"}`))
	req.SetPathValue("id", "kb-1")
	ctx := adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "super-1")
	owner := "owner-1"
	kbaccess.AccessFromContext(ctx).KB.UserID = &owner
	rr := httptest.NewRecorder()
	h.TransferOwner(rr, req.WithContext(ctx))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("transfer: %d %s", rr.Code, rr.Body.String())
	}
	want := []string{"kb-1/user-2/super-1/admin>owner", "kb-1/owner-1/super-1/owner>admin"}
	if strings.Join(n.changed, ",") != strings.Join(want, ",") {
		t.Fatalf("changes = %v, want %v", n.changed, want)
	}
}

// Oracle: a new membership is "shared with you", a role change of an
// existing member is "your role changed" (from → to); a refused write and a
// pending invite report nothing.
func TestShareNotifications(t *testing.T) {
	put := func(store *mockStore, n *recordingNotifier, role string) int {
		h := kbmembers.NewHandler(store, &mockPending{})
		h.SetNotifier(n)
		req := httptest.NewRequest(http.MethodPut, "/api/kb/kb-1/members/user-2", bytes.NewBufferString(`{"role":"`+role+`"}`))
		req.SetPathValue("id", "kb-1")
		req.SetPathValue("userId", "user-2")
		req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleAdmin, "admin-1"))
		rr := httptest.NewRecorder()
		h.SetMemberRole(rr, req)
		return rr.Code
	}
	n := &recordingNotifier{}
	if code := put(&mockStore{roleErr: kbmembers.ErrNotFound}, n, "edit"); code != http.StatusNoContent {
		t.Fatalf("new member: %d", code)
	}
	if len(n.calls) != 1 || n.calls[0] != "kb-1/user-2/admin-1/edit" {
		t.Fatalf("new member calls = %v", n.calls)
	}
	n = &recordingNotifier{}
	put(&mockStore{role: kbaccess.RoleView}, n, "edit")
	if len(n.calls) != 0 || len(n.changed) != 1 || n.changed[0] != "kb-1/user-2/admin-1/view>edit" {
		t.Fatalf("role change: shared %v, changed %v", n.calls, n.changed)
	}
	// A temporary member (a self-join or an expert review's access) given a
	// role is a new member: shared, not a role change.
	n = &recordingNotifier{}
	put(&mockStore{role: kbaccess.RoleView, temporary: map[string]bool{"user-2": true}}, n, "edit")
	if len(n.calls) != 1 || n.calls[0] != "kb-1/user-2/admin-1/edit" || len(n.changed) != 0 {
		t.Fatalf("temporary member: shared %v, changed %v", n.calls, n.changed)
	}
	n = &recordingNotifier{}
	put(&mockStore{roleErr: kbmembers.ErrNotFound, setRoleErr: kbmembers.ErrOwnerImmutable}, n, "edit")
	put(&mockStore{role: kbaccess.RoleView, setRoleErr: kbmembers.ErrOwnerImmutable}, n, "edit")
	if len(n.calls) != 0 || len(n.changed) != 0 {
		t.Fatalf("refused write reported: %v %v", n.calls, n.changed)
	}

	// Ownership transfer: the new owner is told, from their previous role.
	n = &recordingNotifier{}
	th := kbmembers.NewHandler(&mockStore{role: kbaccess.RoleAdmin}, &mockPending{})
	th.SetNotifier(n)
	treq := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner", bytes.NewBufferString(`{"userId":"user-2"}`))
	treq.SetPathValue("id", "kb-1")
	treq = treq.WithContext(adminContext(treq.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))
	trr := httptest.NewRecorder()
	th.TransferOwner(trr, treq)
	if trr.Code != http.StatusNoContent || len(n.changed) != 1 || n.changed[0] != "kb-1/user-2/owner-1/admin>owner" {
		t.Fatalf("transfer: %d, changed %v", trr.Code, n.changed)
	}

	store := &mockStore{roles: map[string]string{"user-bob": kbaccess.RoleView}}
	pending := &mockPending{knownUsers: map[string]string{"alice": "user-alice", "bob": "user-bob"}}
	h := kbmembers.NewHandler(store, pending)
	n = &recordingNotifier{}
	h.SetNotifier(n)
	req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/members/bulk",
		bytes.NewBufferString(`{"usernames":["alice","bob","carol"],"role":"view"}`))
	req.SetPathValue("id", "kb-1")
	req = req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleOwner, "owner-1"))
	h.BulkInvite(httptest.NewRecorder(), req)
	if len(n.calls) != 1 || n.calls[0] != "kb-1/user-alice/owner-1/view" {
		t.Fatalf("bulk invite calls = %v, want only alice", n.calls)
	}
}

type recordingMover struct{ calls [][3]string }

func (m *recordingMover) RehomeWebSnapshots(_ context.Context, kbID, from, to string) (int, error) {
	m.calls = append(m.calls, [3]string{kbID, from, to})
	return 0, nil
}

// Oracle: Atlas#249 — after a transfer the topic's web snapshots move from
// the owner before the transfer (the KB's owner) to the new owner; a failed
// transfer moves nothing.
func TestTransferOwner_MovesWebSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want [][3]string
	}{
		{"moved after success", nil, [][3]string{{"kb-1", "owner-1", "user-2"}}},
		{"nothing on failure", kbmembers.ErrNotFound, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer kbmembers.RunRehomeInline()()
			mover := &recordingMover{}
			h := kbmembers.NewHandler(&mockStore{role: kbaccess.RoleEdit, transferErr: tc.err}, &mockPending{})
			h.SetSnapshotMover(mover)

			req := httptest.NewRequest(http.MethodPost, "/api/kb/kb-1/transfer-owner", strings.NewReader(`{"userId":"user-2"}`))
			req.SetPathValue("id", "kb-1")
			owner := "owner-1"
			ctx := kbaccess.WithAccess(req.Context(), &kbaccess.KBAccessResult{
				KB:   &kbaccess.KnowledgeBase{ID: "kb-1", UserID: &owner},
				Role: kbaccess.RoleOwner, IsOwner: true,
			})
			h.TransferOwner(httptest.NewRecorder(), req.WithContext(ctx))

			if !reflect.DeepEqual(mover.calls, tc.want) {
				t.Fatalf("moves = %v, want %v", mover.calls, tc.want)
			}
		})
	}
}

func leaveRequest(t *testing.T, method, target string, body string) *http.Request {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.SetPathValue("id", "kb-1")
	return req.WithContext(adminContext(req.Context(), "kb-1", kbaccess.RoleView, "user-2"))
}

// Oracle: the route's contract in API.md — DELETE /membership keeps the
// semantics it always had (chats are deleted, a deleteChats=false query is
// ignored), so a client choosing to keep its chats must use POST /leave.
func TestLeaveKB_DeleteAlwaysDeletesChats(t *testing.T) {
	store := &mockStore{}
	rr := httptest.NewRecorder()
	kbmembers.NewHandler(store, &mockPending{}).LeaveKB(rr, leaveRequest(t, http.MethodDelete, "/api/kb/kb-1/membership?deleteChats=false", ""))
	if rr.Code != http.StatusOK || !store.deleteChats {
		t.Fatalf("got %d, deleteChats=%v; want 200 and chats deleted", rr.Code, store.deleteChats)
	}
}

// Oracle: POST /leave passes the body's explicit choice to the store and
// refuses a request without it, before any side effect.
func TestLeave_ExplicitChoice(t *testing.T) {
	for _, tc := range []struct {
		body       string
		wantCode   int
		wantDelete bool
		wantCalled bool
	}{
		{`{"deleteChats":false}`, http.StatusOK, false, true},
		{`{"deleteChats":true}`, http.StatusOK, true, true},
		{`{}`, http.StatusBadRequest, false, false},
		{``, http.StatusBadRequest, false, false},
		{`{"deleteChats":"no"}`, http.StatusBadRequest, false, false},
	} {
		store := &mockStore{}
		called := false
		rr := httptest.NewRecorder()
		h := kbmembers.NewHandler(&leaveSpy{mockStore: store, called: &called}, &mockPending{})
		h.Leave(rr, leaveRequest(t, http.MethodPost, "/api/kb/kb-1/leave", tc.body))
		if rr.Code != tc.wantCode || called != tc.wantCalled || store.deleteChats != tc.wantDelete {
			t.Errorf("body %q: got %d called=%v deleteChats=%v, want %d called=%v deleteChats=%v",
				tc.body, rr.Code, called, store.deleteChats, tc.wantCode, tc.wantCalled, tc.wantDelete)
		}
	}
}

type leaveSpy struct {
	*mockStore
	called *bool
}

func (s *leaveSpy) LeaveKB(ctx context.Context, kbID, userID string, deleteChats bool) (int, error) {
	*s.called = true
	return s.mockStore.LeaveKB(ctx, kbID, userID, deleteChats)
}

// Oracle: API.md, POST /leave — a keep-leave the store refuses
// (ErrKeepChatsUnavailable) is 409 with code kb_leave_keep_unavailable.
func TestLeave_KeepUnavailableIsConflict(t *testing.T) {
	store := &mockStore{leaveErr: kbmembers.ErrKeepChatsUnavailable}
	rr := httptest.NewRecorder()
	kbmembers.NewHandler(store, &mockPending{}).Leave(rr, leaveRequest(t, http.MethodPost, "/api/kb/kb-1/leave", `{"deleteChats":false}`))
	var body struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(rr.Body).Decode(&body)
	if rr.Code != http.StatusConflict || body.Code != kbmembers.LeaveKeepUnavailableCode {
		t.Fatalf("got %d code %q, want 409 %s", rr.Code, body.Code, kbmembers.LeaveKeepUnavailableCode)
	}
}

// Oracle: API.md, GET /membership/impact — canKeepChats is true exactly when
// the caller still resolves to a role without the membership: a published
// public topic, or any topic for a superadmin; not a private or staged one.
func TestMembershipImpact_CanKeepChats(t *testing.T) {
	for _, tc := range []struct {
		name              string
		global, published bool
		sysRole           string
		want              bool
	}{
		{"published public", true, true, auth.RoleUser, true},
		{"staged public", true, false, auth.RoleUser, false},
		{"private", false, true, auth.RoleUser, false},
		{"private, superadmin", false, true, auth.RoleSuperAdmin, true},
	} {
		store := &mockStore{role: kbaccess.RoleView}
		req := httptest.NewRequest(http.MethodGet, "/api/kb/kb-1/membership/impact", nil)
		req.SetPathValue("id", "kb-1")
		ctx := kbaccess.WithAccess(req.Context(), &kbaccess.KBAccessResult{
			KB:   &kbaccess.KnowledgeBase{ID: "kb-1", IsGlobal: tc.global, IsPublished: tc.published},
			Role: kbaccess.RoleView,
		})
		ctx = auth.WithUser(ctx, &auth.Claims{ID: "user-2", Role: tc.sysRole})
		rr := httptest.NewRecorder()
		kbmembers.NewHandler(store, &mockPending{}).MembershipImpact(rr, req.WithContext(ctx))
		var got struct {
			CanKeepChats bool `json:"canKeepChats"`
		}
		if err := json.NewDecoder(rr.Body).Decode(&got); err != nil || rr.Code != http.StatusOK {
			t.Fatalf("%s: %d %v", tc.name, rr.Code, err)
		}
		if got.CanKeepChats != tc.want {
			t.Errorf("%s: canKeepChats = %v, want %v", tc.name, got.CanKeepChats, tc.want)
		}
	}
}
