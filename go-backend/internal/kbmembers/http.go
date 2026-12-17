// HTTP layer for the four-role KB permission model. The routes and their
// chains are registered in internal/app/routes.go:
//
//	GET    /api/kb/{id}/members                       kbAdminChain
//	PUT    /api/kb/{id}/members/{userId}               kbAdminChain
//	DELETE /api/kb/{id}/members/{userId}               kbAdminChain
//	POST   /api/kb/{id}/members/bulk                   kbAdminChain
//	DELETE /api/kb/{id}/members/pending/{username}     kbAdminChain
//	POST   /api/kb/{id}/transfer-owner                 kbViewChain + owner check here
//	POST   /api/kb/{id}/join                           kbViewChain
//	DELETE /api/kb/{id}/membership                     kbViewChain (leave, chats deleted)
//	POST   /api/kb/{id}/leave                          kbViewChain (leave, chats kept or deleted)
//	GET    /api/kb/{id}/membership/impact              kbViewChain
//
// The member list itself sits behind admin, not view: on a public KB every
// authenticated user resolves to view, and the membership roster is not
// theirs to read.
package kbmembers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/store"
)

// MaxBulkUsernames caps a single bulk-invite request to bound payload + DB
// work.
const MaxBulkUsernames = 500

// PendingInvite is one row of an unresolved invite for a username that has
// no account yet.
type PendingInvite struct {
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

// PendingInviteStore is the subset of pending-invite bookkeeping the members
// handler needs for usernames that don't have an account yet: BulkInvite
// parks them here instead of granting a role directly, ListMembers
// surfaces them alongside real members so the UI can show both in one
// fetch, and RevokePendingInvite withdraws one before it's ever applied.
// Backed today by internal/kb's PGStore (see the adapter wired in
// internal/app/routes.go), which already owns the pending_kb_invites table
// — there is no reason to duplicate that SQL in this package.
//
// Column note: migration 0064 already renamed pending_kb_invites.permission
// to .role (and widened its CHECK to allow 'admin'). The `role` parameter to
// UpsertPendingInvite below maps straight onto that column — the rename only
// touched the concrete store (internal/kb/store_pg.go) and its adapter in
// routes.go, not this interface, BulkInvite, or ListMembers.
type PendingInviteStore interface {
	GetUserIDByUsername(ctx context.Context, username string) (userID string, found bool, err error)
	UpsertPendingInvite(ctx context.Context, kbID, username, role, invitedBy string) error
	ListPendingInvites(ctx context.Context, kbID string) ([]PendingInvite, error)
	// RemovePendingInvite deletes a not-yet-applied invite by KB + username
	// (case-insensitive). Returns an error wrapping internal/store.ErrNotFound
	// (not this package's ErrNotFound) when no row was deleted — it comes
	// straight from internal/kb.PGStore's implementation, promoted unchanged
	// through the pendingInviteAdapter wired in internal/app/routes.go.
	RemovePendingInvite(ctx context.Context, kbID, username string) error
}

// Handler serves the member-management and ownership-transfer endpoints.
type Handler struct {
	store   Store
	pending PendingInviteStore
	mover   SnapshotMover // nil: a transfer leaves web snapshots where they are
	notify  ShareNotifier
}

// ShareNotifier is told about memberships someone else granted, changed or
// removed (notifications.Producers). Roles are kbaccess roles; "" = unknown.
type ShareNotifier interface {
	KBShared(ctx context.Context, kbID, userID, actorID, role string)
	KBRoleChanged(ctx context.Context, kbID, userID, actorID, from, to string)
	KBRemoved(ctx context.Context, kbID, userID, actorID, previousRole, title string)
	// KBTitle is the topic's name now ("" if unknown): read before a
	// removal, while the member may still see it.
	KBTitle(ctx context.Context, kbID string) string
}

// actorOf is the calling user's id ("" without one).
func actorOf(ctx context.Context) string {
	if u := auth.UserFromContext(ctx); u != nil {
		return u.ID
	}
	return ""
}

// SetNotifier makes the handler report new memberships. Without one it
// reports nothing.
func (h *Handler) SetNotifier(n ShareNotifier) { h.notify = n }

// shared reports a new membership when a notifier is set.
func (h *Handler) shared(ctx context.Context, kbID, userID, actorID, role string) {
	if h.notify != nil {
		h.notify.KBShared(ctx, kbID, userID, actorID, role)
	}
}

// SnapshotMover moves a topic's web snapshots from the previous owner's
// library to the new owner's after a transfer (Atlas#249).
// cascade.Deleter implements it.
type SnapshotMover interface {
	RehomeWebSnapshots(ctx context.Context, kbID, from, to string) (int, error)
}

// SetSnapshotMover wires the web snapshot move into TransferOwner.
func (h *Handler) SetSnapshotMover(m SnapshotMover) { h.mover = m }

// rehomeTimeout bounds the snapshot move after a transfer; it copies blobs.
const rehomeTimeout = 2 * time.Minute

// NewHandler creates a Handler backed by store for member rows and pending
// for not-yet-registered invitees.
func NewHandler(store Store, pending PendingInviteStore) *Handler {
	return &Handler{store: store, pending: pending}
}

// listMembersResponse is the GET /api/kb/{id}/members body: real members
// plus not-yet-applied pending invites, so the modal (Task 9) renders both
// from one fetch — mirrors the shape kb.SharingHandler.ListShares used.
type listMembersResponse struct {
	Members []Member        `json:"members"`
	Pending []PendingInvite `json:"pending"`
}

// ListMembers handles GET /api/kb/{id}/members.
func (h *Handler) ListMembers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kbID := r.PathValue("id")

	members, err := h.store.ListMembers(ctx, kbID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to list members: %w", err))
		return
	}
	pending, err := h.pending.ListPendingInvites(ctx, kbID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to list pending invites: %w", err))
		return
	}

	httputil.WriteJSONCtx(ctx, w, http.StatusOK, listMembersResponse{Members: members, Pending: pending})
}

type setRoleRequest struct {
	Role string `json:"role"`
}

// SetMemberRole handles PUT /api/kb/{id}/members/{userId}.
func (h *Handler) SetMemberRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var body setRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	// Checked before the store, so the caller gets a comprehensible message
	// instead of a generic conflict. Assignable rules out 'owner' and any
	// unknown value in one step.
	if !kbaccess.Assignable(body.Role) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			`role must be "view", "edit" or "admin" — ownership moves only via transfer`)
		return
	}

	var grantedBy string
	if u := auth.UserFromContext(ctx); u != nil {
		grantedBy = u.ID
	}

	kbID, userID := r.PathValue("id"), r.PathValue("userId")
	// Read before the write so a new membership ("shared with you") is told
	// apart from a role change ("your role changed"). A concurrent change
	// can at worst skip, repeat or misname that one notification. A
	// temporary member (a self-join or an expert review's access) is no
	// member here: the role set now is their first grant.
	prevRole, prevErr := h.store.PermanentRole(ctx, kbID, userID)
	err := h.store.SetRole(ctx, kbID, userID, body.Role, grantedBy)
	switch {
	case errors.Is(err, ErrOwnerImmutable):
		httputil.WriteErrorCtx(ctx, w, http.StatusConflict, "the owner's role cannot be changed")
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to set role: %w", err))
	default:
		switch {
		case errors.Is(prevErr, ErrNotFound):
			h.shared(ctx, kbID, userID, grantedBy, body.Role)
		case prevErr == nil && h.notify != nil:
			h.notify.KBRoleChanged(ctx, kbID, userID, grantedBy, prevRole, body.Role)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// RemoveMember handles DELETE /api/kb/{id}/members/{userId}. An admin
// removing their own row is allowed — that's a valid way for an admin to
// leave — and it goes through Store.RemoveMember exactly like removing
// anyone else, so (unlike DELETE /membership) it never touches the caller's
// chats: revocation is an administrative act and must never be destructive
// as a side effect of who happens to be logged in.
func (h *Handler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	kbID, userID := r.PathValue("id"), r.PathValue("userId")
	// The role before the removal: on a public topic the user keeps viewing,
	// and the notification names the change from this role.
	var prevRole, title string
	if h.notify != nil {
		prevRole, _ = h.store.GetRole(ctx, kbID, userID)
		title = h.notify.KBTitle(ctx, kbID)
	}
	err := h.store.RemoveMember(ctx, kbID, userID)
	switch {
	case errors.Is(err, ErrNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "member not found")
	case errors.Is(err, ErrOwnerImmutable):
		httputil.WriteErrorCtx(ctx, w, http.StatusConflict, "the owner cannot be removed")
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to remove member: %w", err))
	default:
		if h.notify != nil {
			h.notify.KBRemoved(ctx, kbID, userID, actorOf(ctx), prevRole, title)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// RevokePendingInvite handles DELETE /api/kb/{id}/members/pending/{username}
// — withdrawing an invite parked by BulkInvite (or the single-invite "add
// anyway" flow) for a username with no account yet, before it is ever
// applied. This is the four-role successor to the deprecated
// DELETE /api/kb/{id}/share/pending/{username} (kb.SharingHandler.RemovePendingShare,
// removed in Task 9 of the four-role KB permission model); it was missed in
// that task's route table and had no replacement for a short window.
func (h *Handler) RevokePendingInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	err := h.pending.RemovePendingInvite(ctx, r.PathValue("id"), r.PathValue("username"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "pending invite not found")
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to remove pending invite: %w", err))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

type transferOwnerRequest struct {
	UserID string `json:"userId"`
}

// TransferOwner handles POST /api/kb/{id}/transfer-owner. Registered on
// kbViewChain (see routes.go) rather than a role-gated chain, because
// RequireKBRole has no owner tier to gate on without also excluding
// superadmins — they resolve to RoleOwner via kbaccess.EffectiveRole and
// must be let through. The owner check happens here instead.
//
// The target must already be a member. Store.TransferOwner's
// INSERT ... ON CONFLICT DO UPDATE has no filtered WHERE, so it always
// affects a row (inserting one if the target had none) — meaning without
// this check, a mistyped or arbitrary user id would silently become the new
// owner instead of failing, and since the ex-owner is demoted to admin and
// only an owner may transfer, that would be a one-way trapdoor: the ex-owner
// could not undo it themselves. Checked here, in the handler, rather than by
// changing the store's contract — Task 7 delegates adminkboverview's
// TransferKBOwner to Store.TransferOwner directly and must find it
// unchanged.
func (h *Handler) TransferOwner(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	access := kbaccess.AccessFromContext(ctx)
	if access == nil || access.Role != kbaccess.RoleOwner {
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "only the owner may transfer ownership")
		return
	}

	// Eine oeffentliche KB hat seit Phase 2 keinen Owner (siehe
	// internal/kbvisibility.Publish). Es gibt also nichts zu uebertragen, und
	// ein Durchlassen wuerde eine Owner-Zeile anlegen, die Publish gerade
	// entfernt hat. Superadmins kommen ueber Regel 1 als RoleOwner bis
	// hierher, deshalb faengt die Rollenpruefung darueber diesen Fall nicht.
	if access.KB != nil && access.KB.IsGlobal {
		httputil.WriteErrorCtx(ctx, w, http.StatusConflict,
			"public knowledge bases have no owner — make it private first")
		return
	}

	var body transferOwnerRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.UserID == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}

	kbID := r.PathValue("id")
	targetRole, err := h.store.GetRole(ctx, kbID, body.UserID)
	switch {
	case errors.Is(err, ErrNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			"the new owner must already be a member of this knowledge base")
		return
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to check target membership: %w", err))
		return
	case targetRole == kbaccess.RoleOwner:
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "that user is already the owner")
		return
	}

	err = h.store.TransferOwner(ctx, kbID, body.UserID)
	switch {
	case errors.Is(err, ErrNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "target user not found")
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to transfer ownership: %w", err))
	default:
		// The new owner is told, and the old one, now admin, unless they did
		// it themselves (a superadmin may transfer someone else's topic).
		if h.notify != nil {
			actor := actorOf(ctx)
			h.notify.KBRoleChanged(ctx, kbID, body.UserID, actor, targetRole, kbaccess.RoleOwner)
			if access.KB != nil && access.KB.UserID != nil {
				h.notify.KBRoleChanged(ctx, kbID, *access.KB.UserID, actor, kbaccess.RoleOwner, kbaccess.RoleAdmin)
			}
		}
		h.rehomeWebSnapshots(ctx, access, kbID, body.UserID)
		w.WriteHeader(http.StatusNoContent)
	}
}

// JoinPublicKB handles POST /api/kb/{id}/join. The view chain rejects preview
// writes and supplies the usual missing and inaccessible topic responses.
func (h *Handler) JoinPublicKB(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	joined, err := h.store.JoinPublicKB(ctx, r.PathValue("id"), user.ID, user.Role)
	switch {
	case errors.Is(err, ErrNotJoinable):
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "only published public topics can be joined")
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to join: %w", err))
	default:
		httputil.WriteJSONCtx(ctx, w, http.StatusOK, joined)
	}
}

type leaveResponse struct {
	DeletedChats int `json:"deletedChats"`
}

// LeaveKB handles DELETE /api/kb/{id}/membership: the caller leaves and their
// chats in the KB are deleted with them, whatever the query says. It keeps the
// semantics previous images gave the route, so a client cannot read an older
// server's answer as "chats kept". Leaving with a choice is POST /leave.
func (h *Handler) LeaveKB(w http.ResponseWriter, r *http.Request) {
	h.leave(w, r, true)
}

type leaveRequest struct {
	DeleteChats *bool `json:"deleteChats"`
}

// Leave handles POST /api/kb/{id}/leave with {"deleteChats": bool}. The
// field is required: keeping the chats must be asked for, not inferred.
func (h *Handler) Leave(w http.ResponseWriter, r *http.Request) {
	var body leaveRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.DeleteChats == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, `body must be {"deleteChats": true|false}`)
		return
	}
	h.leave(w, r, *body.DeleteChats)
}

func (h *Handler) leave(w http.ResponseWriter, r *http.Request, deleteChats bool) {
	ctx := r.Context()

	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}

	deleted, err := h.store.LeaveKB(ctx, r.PathValue("id"), user.ID, deleteChats)
	switch {
	case errors.Is(err, ErrOwnerImmutable):
		httputil.WriteErrorCtx(ctx, w, http.StatusConflict,
			"the owner cannot leave — transfer ownership or delete the knowledge base")
	case errors.Is(err, ErrNotAMember):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not a member of this knowledge base")
	case errors.Is(err, ErrKeepChatsUnavailable):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, LeaveKeepUnavailableCode,
			"chats can only be kept on a topic you can still see after leaving")
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to leave: %w", err))
	default:
		httputil.WriteJSONCtx(ctx, w, http.StatusOK, leaveResponse{DeletedChats: deleted})
	}
}

// LeaveKeepUnavailableCode is the error code of POST /leave with
// {"deleteChats": false} when the caller has no role on the KB once the
// membership is gone (ErrKeepChatsUnavailable). Nothing was changed.
const LeaveKeepUnavailableCode = "kb_leave_keep_unavailable"

type membershipImpactResponse struct {
	ChatCount int `json:"chatCount"`
	// CanKeepChats: POST /leave may keep the chats — the caller still
	// resolves to a role on the KB without the membership (a published
	// public topic). False: only leaving with the chats deleted works.
	CanKeepChats bool `json:"canKeepChats"`
}

// MembershipImpact counts the chats offered for deletion in the leave dialog
// and says whether they may be kept (canKeepChats). Check membership first
// because implicit public viewers have nothing to leave.
func (h *Handler) MembershipImpact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}

	kbID := r.PathValue("id")
	if _, err := h.store.GetRole(ctx, kbID, user.ID); err != nil {
		if errors.Is(err, ErrNotFound) {
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not a member of this knowledge base")
			return
		}
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to check membership: %w", err))
		return
	}

	n, err := h.store.CountOwnChats(ctx, kbID, user.ID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to count chats: %w", err))
		return
	}
	// The answer LeaveKB gives for the same KB state: the ladder without
	// the member row (kbmembers.reachableWithoutMembership).
	canKeep := false
	if access := kbaccess.AccessFromContext(ctx); access != nil && access.KB != nil {
		canKeep = kbaccess.ReachableWithoutMembership(access.KB, user.Role)
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, membershipImpactResponse{ChatCount: n, CanKeepChats: canKeep})
}

// normalizeUsernames trims, lowercases, drops empties, and dedupes
// (preserving first-seen order).
func normalizeUsernames(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		u := strings.ToLower(strings.TrimSpace(raw))
		if u == "" {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

// bulkInviteRequest is the body for POST /api/kb/{id}/members/bulk.
type bulkInviteRequest struct {
	Usernames []string `json:"usernames"`
	Role      string   `json:"role"`
}

// BulkInviteResult is the per-username categorization returned to the UI.
type BulkInviteResult struct {
	Shared           []string `json:"shared"`
	Pending          []string `json:"pending"`
	AlreadyHadAccess []string `json:"alreadyHadAccess"`
}

// BulkInvite handles POST /api/kb/{id}/members/bulk — the canonical home of
// the bulk-invite loop. For each pasted username: a known user gets a
// permanent kb_members row via Store.AddMember (shared, or alreadyHadAccess
// if they already had a permanent role); an unknown username is parked in
// pending_kb_invites (pending), applied on their first OIDC login
// (internal/authhandler.ApplyPendingInvites).
//
// This used to also live, duplicated, on the deprecated kb.SharingHandler.
// BulkInvite (POST /api/kb/{id}/share/bulk), which Task 9 of the four-role
// KB permission model removed along with the rest of the /share* surface —
// this is now the only implementation of the loop.
func (h *Handler) BulkInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var body bulkInviteRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !kbaccess.Assignable(body.Role) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			`role must be "view", "edit" or "admin" — ownership moves only via transfer`)
		return
	}

	usernames := normalizeUsernames(body.Usernames)
	if len(usernames) == 0 {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "no usernames provided")
		return
	}
	if len(usernames) > MaxBulkUsernames {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			fmt.Sprintf("too many usernames (max %d)", MaxBulkUsernames))
		return
	}

	kbID := r.PathValue("id")
	var inviterID string
	if u := auth.UserFromContext(ctx); u != nil {
		inviterID = u.ID
	}

	result := BulkInviteResult{Shared: []string{}, Pending: []string{}, AlreadyHadAccess: []string{}}
	for _, username := range usernames {
		userID, found, err := h.pending.GetUserIDByUsername(ctx, username)
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to look up users: %w", err))
			return
		}
		if !found {
			if err := h.pending.UpsertPendingInvite(ctx, kbID, username, body.Role, inviterID); err != nil {
				httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to record pending invite: %w", err))
				return
			}
			result.Pending = append(result.Pending, username)
			continue
		}
		// Skip the inviter themselves — they already have access.
		if userID == inviterID {
			result.AlreadyHadAccess = append(result.AlreadyHadAccess, username)
			continue
		}
		// Only a permanent membership counts as access already had. A
		// temporary member (a self-join or an expert review's access) becomes
		// a permanent member with the chosen role and is told as a new share.
		granted, err := h.store.AddMember(ctx, kbID, userID, body.Role, inviterID)
		if err != nil {
			httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("failed to add member: %w", err))
			return
		}
		if !granted {
			result.AlreadyHadAccess = append(result.AlreadyHadAccess, username)
			continue
		}
		h.shared(ctx, kbID, userID, inviterID, body.Role)
		result.Shared = append(result.Shared, username)
	}

	httputil.WriteJSONCtx(ctx, w, http.StatusOK, result)
}

// rehomeWebSnapshots moves the topic's web snapshots from the previous owner
// (the KB's owner before the transfer) to the new one, in the background:
// it copies blobs, and the transfer has committed, so the response does not
// wait for it (a proxy timeout would report a transfer that succeeded as
// failed). A failed move is logged, and account deletion moves what is left
// before it deletes the library.
func (h *Handler) rehomeWebSnapshots(ctx context.Context, access *kbaccess.KBAccessResult, kbID, to string) {
	if h.mover == nil || access.KB == nil || access.KB.UserID == nil || *access.KB.UserID == "" {
		return
	}
	from := *access.KB.UserID
	runRehome(ctx, func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rehomeTimeout)
		defer cancel()
		if n, err := h.mover.RehomeWebSnapshots(rctx, kbID, from, to); err != nil {
			logctx.From(ctx).Warn("kbmembers: web snapshots not all moved after transfer", "kb_id", kbID, "moved", n, "error", err)
		}
	})
}

// runRehome starts the snapshot move; tests run it inline.
var runRehome = safego.GoCtx
