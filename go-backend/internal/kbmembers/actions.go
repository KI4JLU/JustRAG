package kbmembers

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/store"
)

// The member changes without HTTP, shared by the routes and other callers.
// They check the input and report to the notifier, but not the caller's role:
// the caller must have established KB role admin (kbAdminChain on the routes).
// A refusal is a *httputil.PublicError.

// checkAssignable refuses 'owner' and any unknown role before the store is
// asked, so the caller gets a comprehensible message instead of a conflict.
func checkAssignable(role string) error {
	if kbaccess.Assignable(role) {
		return nil
	}
	return &httputil.PublicError{Status: http.StatusBadRequest,
		Msg: `role must be "view", "edit" or "admin" — ownership moves only via transfer`}
}

// ChangeRole gives userID the role on kbID, as a new member or a changed one.
func (h *Handler) ChangeRole(ctx context.Context, kbID, userID, role, actorID string) error {
	if err := checkAssignable(role); err != nil {
		return err
	}
	// Read before the write so a new membership ("shared with you") is told
	// apart from a role change ("your role changed"). A concurrent change
	// can at worst skip, repeat or misname that one notification. A
	// temporary member (a self-join or an expert review's access) is no
	// member here: the role set now is their first grant.
	prevRole, prevErr := h.store.PermanentRole(ctx, kbID, userID)
	err := h.store.SetRole(ctx, kbID, userID, role, actorID)
	switch {
	case errors.Is(err, ErrOwnerImmutable):
		return &httputil.PublicError{Status: http.StatusConflict, Msg: "the owner's role cannot be changed", Err: err}
	case err != nil:
		return fmt.Errorf("failed to set role: %w", err)
	}
	switch {
	case errors.Is(prevErr, ErrNotFound):
		h.shared(ctx, kbID, userID, actorID, role)
	case prevErr == nil && h.notify != nil:
		h.notify.KBRoleChanged(ctx, kbID, userID, actorID, prevRole, role)
	}
	return nil
}

// Remove takes userID off kbID. It never touches the user's chats, not even
// when an admin removes themselves.
func (h *Handler) Remove(ctx context.Context, kbID, userID, actorID string) error {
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
		return &httputil.PublicError{Status: http.StatusNotFound, Msg: "member not found", Err: err}
	case errors.Is(err, ErrOwnerImmutable):
		return &httputil.PublicError{Status: http.StatusConflict, Msg: "the owner cannot be removed", Err: err}
	case err != nil:
		return fmt.Errorf("failed to remove member: %w", err)
	}
	if h.notify != nil {
		h.notify.KBRemoved(ctx, kbID, userID, actorID, prevRole, title)
	}
	return nil
}

// RevokeInvite withdraws a pending invite before it is applied.
func (h *Handler) RevokeInvite(ctx context.Context, kbID, username string) error {
	err := h.pending.RemovePendingInvite(ctx, kbID, username)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &httputil.PublicError{Status: http.StatusNotFound, Msg: "pending invite not found", Err: err}
	case err != nil:
		return fmt.Errorf("failed to remove pending invite: %w", err)
	}
	return nil
}

// Invite adds each username with role: a known user becomes a permanent
// member (Shared, or AlreadyHadAccess), an unknown one is parked as a pending
// invite (Pending). An error stops the loop; the users before it stay added.
func (h *Handler) Invite(ctx context.Context, kbID string, usernames []string, role, actorID string) (BulkInviteResult, error) {
	result := BulkInviteResult{Shared: []string{}, Pending: []string{}, AlreadyHadAccess: []string{}}
	if err := checkAssignable(role); err != nil {
		return result, err
	}
	usernames = normalizeUsernames(usernames)
	if len(usernames) == 0 {
		return result, &httputil.PublicError{Status: http.StatusBadRequest, Msg: "no usernames provided"}
	}
	if len(usernames) > MaxBulkUsernames {
		return result, &httputil.PublicError{Status: http.StatusBadRequest,
			Msg: fmt.Sprintf("too many usernames (max %d)", MaxBulkUsernames)}
	}

	for _, username := range usernames {
		userID, found, err := h.pending.GetUserIDByUsername(ctx, username)
		if err != nil {
			return result, fmt.Errorf("failed to look up users: %w", err)
		}
		if !found {
			if err := h.pending.UpsertPendingInvite(ctx, kbID, username, role, actorID); err != nil {
				return result, fmt.Errorf("failed to record pending invite: %w", err)
			}
			result.Pending = append(result.Pending, username)
			continue
		}
		// Skip the inviter themselves — they already have access.
		if userID == actorID {
			result.AlreadyHadAccess = append(result.AlreadyHadAccess, username)
			continue
		}
		// Only a permanent membership counts as access already had. A
		// temporary member (a self-join or an expert review's access) becomes
		// a permanent member with the chosen role and is told as a new share.
		granted, err := h.store.AddMember(ctx, kbID, userID, role, actorID)
		if err != nil {
			return result, fmt.Errorf("failed to add member: %w", err)
		}
		if !granted {
			result.AlreadyHadAccess = append(result.AlreadyHadAccess, username)
			continue
		}
		h.shared(ctx, kbID, userID, actorID, role)
		result.Shared = append(result.Shared, username)
	}
	return result, nil
}
