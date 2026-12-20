package kbpublication

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/notifications"
)

// NotReadyError refuses a proposal whose topic misses a checkup rule.
type NotReadyError struct{ Checkup *Checkup }

func (e *NotReadyError) Error() string { return "not every requirement is met" }

// refusePreview refuses a change made while previewing the topic as another role.
func refusePreview(a *kbaccess.KBAccessResult) error {
	if a != nil && a.PreviewRole != "" {
		return &httputil.PublicError{Status: http.StatusForbidden, Msg: "not available in a preview"}
	}
	return nil
}

// ProposeTopic is Propose without HTTP: it checks the input and the checkup
// rules, stores the proposal and tells the system admins. The caller must have
// established KB role admin and refused a role preview. A refusal is a
// *httputil.PublicError, a *NotReadyError or one of the store's errors.
func (h *Handler) ProposeTopic(ctx context.Context, in ProposeInput) (*Proposal, error) {
	if utf8.RuneCountInString(in.Note) > maxNote {
		return nil, &httputil.PublicError{Status: http.StatusBadRequest, Msg: fmt.Sprintf("note too long (max %d chars)", maxNote)}
	}
	in.NewCategory = strings.TrimSpace(in.NewCategory)
	if utf8.RuneCountInString(in.NewCategory) > maxCategory {
		return nil, &httputil.PublicError{Status: http.StatusBadRequest, Msg: fmt.Sprintf("category too long (max %d chars)", maxCategory)}
	}
	c, err := h.checker.Check(ctx, in.KBID, h.thresholds(ctx), in.NewCategory)
	if err != nil {
		return nil, err
	}
	if !c.Ready {
		return nil, &NotReadyError{Checkup: c}
	}
	id, err := h.store.Propose(ctx, in)
	if err != nil {
		return nil, err
	}
	if h.notify != nil {
		h.notify.NotifySystemAdmins(ctx, notifications.Event{
			Type: notifications.TypePublicationProposed, KBID: in.KBID, ActorID: in.ProposedBy,
			Data: map[string]any{"kbTitle": h.notify.KBTitle(ctx, in.KBID), "proposalId": id},
		}, in.ProposedBy)
	}
	p, err := h.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	p.Reviews = nil
	return p, nil
}
