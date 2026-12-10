package kbpublication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/notifications"
)

// Length limits, in characters.
const (
	maxNote       = 2000
	maxCategory   = 100
	maxReason     = 2000
	maxComment    = 2000
	maxReviewNote = 1000
	maxReviewers  = 10
	// listPage / listPageMax: the admins' queue is paged, open and decided
	// alike (?limit=, ?cursor=).
	listPage    = 50
	listPageMax = 100
)

// dueSoon is how long before the deadline a reviewer is reminded.
const dueSoon = 48 * time.Hour

// Notifier is the part of notifications.Producers the package uses.
type Notifier interface {
	NotifyVisible(ctx context.Context, kbID, minRole string, ev notifications.Event, userIDs ...string) []string
	NotifyTopicAdmins(ctx context.Context, kbID string, ev notifications.Event, skip ...string) []string
	NotifySystemAdmins(ctx context.Context, ev notifications.Event, skip ...string) []string
	KBTitle(ctx context.Context, kbID string) string
}

// AuditLogger records operator actions (as in internal/kbvisibility).
type AuditLogger interface {
	LogAuditAction(ctx context.Context, operatorID, action, targetType, targetID string, diff any) error
}

// Handler serves the publication routes.
type Handler struct {
	store   *Store
	checker *Checker
	cfg     kbfeedback.SiteConfigReader
	notify  Notifier
	audit   AuditLogger
	// enqueueScreening screens the topic's never-screened library files
	// after it went public (kbvisibility.Handler.SetScreeningEnqueuer).
	enqueueScreening func(ctx context.Context, kbID string) error
}

// NewHandler creates a Handler. cfg, notify and audit may be nil.
func NewHandler(store *Store, checker *Checker, cfg kbfeedback.SiteConfigReader, notify Notifier, audit AuditLogger) *Handler {
	return &Handler{store: store, checker: checker, cfg: cfg, notify: notify, audit: audit}
}

// SetScreeningEnqueuer installs the hook an accept calls after publishing.
func (h *Handler) SetScreeningEnqueuer(fn func(ctx context.Context, kbID string) error) {
	h.enqueueScreening = fn
}

func (h *Handler) thresholds(ctx context.Context) kbfeedback.Thresholds {
	return kbfeedback.ReadThresholds(ctx, h.cfg)
}

func routeKB(r *http.Request) string {
	if a := kbaccess.AccessFromContext(r.Context()); a != nil && a.KB != nil {
		return a.KB.ID
	}
	return ""
}

func pathUUID(r *http.Request, name string) (string, bool) {
	u, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return "", false
	}
	return u.String(), true
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// writeStoreError maps the package's errors to responses.
func writeStoreError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not found")
	case errors.Is(err, ErrNotPrivate):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "publication_not_private", "the topic is already public")
	case errors.Is(err, ErrOpenProposal):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "publication_open_proposal", "the topic already has an open proposal")
	case errors.Is(err, ErrNotOpen):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "publication_not_open", "the proposal is already decided or withdrawn")
	case errors.Is(err, ErrReviewClosed):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "publication_review_closed", "the review has ended")
	default:
		httputil.WriteInternalErrorCtx(ctx, w, err)
	}
}

// ownerView is the owner's section.
type ownerView struct {
	Visibility  string    `json:"visibility"`
	IsPublished bool      `json:"isPublished"`
	Checkup     *Checkup  `json:"checkup"`
	Proposal    *Proposal `json:"proposal"`
	CanPropose  bool      `json:"canPropose"`
}

func isOpen(status string) bool {
	for _, s := range openStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// Get handles GET /api/kb/{id}/publication (kbAdminChain): the checkup,
// the newest proposal (reviewers anonymous) and whether to offer
// "Zur Veröffentlichung vorschlagen".
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kbID := routeKB(r)
	if kbID == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	topic, err := h.store.Topic(ctx, kbID)
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	p, err := h.store.Latest(ctx, kbID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	newCategory := ""
	if p != nil && isOpen(p.Status) && p.Category != nil {
		newCategory = *p.Category
	}
	c, err := h.checker.Check(ctx, kbID, h.thresholds(ctx), newCategory)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	open := p != nil && isOpen(p.Status)
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, ownerView{
		Visibility: topic.Visibility, IsPublished: topic.IsPublished, Checkup: c, Proposal: p,
		CanPropose: topic.Visibility == "private" && !open && c.Ready,
	})
}

type proposeRequest struct {
	Note        string `json:"note"`
	NewCategory string `json:"newCategory"`
}

// Propose handles POST /api/kb/{id}/publication/proposal (kbAdminChain):
// the owner or a KB admin proposes the topic. Every checkup rule must be met
// (a typed new category satisfies the category rule).
func (h *Handler) Propose(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	kbID := routeKB(r)
	if user == nil || kbID == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	if a := kbaccess.AccessFromContext(ctx); a != nil && a.PreviewRole != "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "not available in a preview")
		return
	}
	var body proposeRequest
	if err := decode(r, &body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	if utf8.RuneCountInString(body.Note) > maxNote {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("note too long (max %d chars)", maxNote))
		return
	}
	body.NewCategory = strings.TrimSpace(body.NewCategory)
	if utf8.RuneCountInString(body.NewCategory) > maxCategory {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("category too long (max %d chars)", maxCategory))
		return
	}
	c, err := h.checker.Check(ctx, kbID, h.thresholds(ctx), body.NewCategory)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if !c.Ready {
		httputil.WriteJSONCtx(ctx, w, http.StatusUnprocessableEntity, map[string]any{
			"error": "not every requirement is met", "code": "publication_not_ready", "checkup": c,
		})
		return
	}
	id, err := h.store.Propose(ctx, ProposeInput{
		KBID: kbID, ProposedBy: user.ID, Note: body.Note, NewCategory: body.NewCategory,
	})
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	if h.notify != nil {
		h.notify.NotifySystemAdmins(ctx, notifications.Event{
			Type: notifications.TypePublicationProposed, KBID: kbID, ActorID: user.ID,
			Data: map[string]any{"kbTitle": h.notify.KBTitle(ctx, kbID), "proposalId": id},
		}, user.ID)
	}
	p, err := h.store.Get(ctx, id)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	p.Reviews = nil
	httputil.WriteJSONCtx(ctx, w, http.StatusCreated, p)
}

// Withdraw handles POST /api/kb/{id}/publication/proposal/withdraw
// (kbAdminChain).
func (h *Handler) Withdraw(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kbID := routeKB(r)
	if kbID == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	if a := kbaccess.AccessFromContext(ctx); a != nil && a.PreviewRole != "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "not available in a preview")
		return
	}
	if _, err := h.store.Withdraw(ctx, kbID); err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MyReview handles GET /api/kb/{id}/publication/review (kbViewChain): the
// caller's open expert review of the topic, 404 when there is none.
func (h *Handler) MyReview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	kbID := routeKB(r)
	if user == nil || kbID == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	v, err := h.store.OpenReview(ctx, kbID, user.ID)
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, v)
}

type submitReviewRequest struct {
	Recommendation string `json:"recommendation"`
	Comment        string `json:"comment"`
}

// SubmitReview handles POST /api/kb/{id}/publication/review (kbViewChain):
// the reviewer's recommendation. It ends their review and the view access
// the request gave them.
func (h *Handler) SubmitReview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	kbID := routeKB(r)
	if user == nil || kbID == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "knowledge base not found")
		return
	}
	var body submitReviewRequest
	if err := decode(r, &body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !recommendations[body.Recommendation] {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "unknown recommendation")
		return
	}
	if body.Recommendation == "not_recommend" && strings.TrimSpace(body.Comment) == "" {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "publication_reason_required",
			"a reason is required when not recommending")
		return
	}
	if utf8.RuneCountInString(body.Comment) > maxComment {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("comment too long (max %d chars)", maxComment))
		return
	}
	proposalID, err := h.store.SubmitReview(ctx, kbID, user.ID, body.Recommendation, body.Comment)
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	if h.notify != nil {
		h.notify.NotifySystemAdmins(ctx, notifications.Event{
			Type: notifications.TypePublicationRecommendation, KBID: kbID, ActorID: user.ID,
			Data: map[string]any{
				"kbTitle": h.notify.KBTitle(ctx, kbID), "proposalId": proposalID,
				"recommendation": body.Recommendation,
			},
		}, user.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// adminListItem is a row of the admins' queue.
type adminListItem struct {
	*Proposal
	Checkup CheckupSummary `json:"checkup"`
}

// CheckupSummary is a checkup as a list row shows it (Checker.Summaries).
type CheckupSummary struct {
	Met    int                      `json:"met"`
	Total  int                      `json:"total"`
	Ready  bool                     `json:"ready"`
	Rating kbfeedback.RatingSummary `json:"rating"`
	Failed []string                 `json:"failed"`
}

// AdminList handles GET /api/admin/publication-proposals?state=open|decided&limit=&cursor=
// (adminChain): one page of the queue, newest first, and the cursor of the
// next page (nextCursor, absent on the last one). Open rows carry their
// live checkup summary, computed for the whole page at once
// (Checker.Summaries); the full checkup is the detail's (AdminGet).
func (h *Handler) AdminList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "decided" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "state must be open or decided")
		return
	}
	limit := listPage
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > listPageMax {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", listPageMax))
			return
		}
		limit = n
	}
	var before *notifications.Cursor
	if v := q.Get("cursor"); v != "" {
		c, err := notifications.DecodeCursor(v)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid cursor")
			return
		}
		before = c
	}
	list, next, err := h.store.List(ctx, state == "open", limit, before)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	var open []SummaryInput
	for _, p := range list {
		if isOpen(p.Status) {
			in := SummaryInput{KBID: p.KBID}
			if p.Category != nil {
				in.NewCategory = *p.Category
			}
			open = append(open, in)
		}
	}
	sums, err := h.checker.Summaries(ctx, open, h.thresholds(ctx))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	out := make([]adminListItem, 0, len(list))
	for _, p := range list {
		item := adminListItem{Proposal: p, Checkup: CheckupSummary{Failed: []string{}}}
		if sum, ok := sums[p.KBID]; ok && isOpen(p.Status) {
			item.Checkup = sum
		}
		out = append(out, item)
	}
	resp := map[string]any{"items": out}
	if next != nil {
		resp["nextCursor"] = next.Encode()
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, resp)
}

// AdminCount handles GET /api/admin/publication-proposals/count (adminChain):
// the number of open proposals for the badge.
func (h *Handler) AdminCount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	n, err := h.store.CountOpen(ctx)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]int{"open": n})
}

// AdminGet handles GET /api/admin/publication-proposals/{pid} (adminChain):
// the proposal with its reviews and the topic's live checkup.
func (h *Handler) AdminGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathUUID(r, "pid")
	if !ok {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not found")
		return
	}
	p, err := h.store.Get(ctx, id)
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	nc := ""
	if p.Category != nil && isOpen(p.Status) {
		nc = *p.Category
	}
	c, err := h.checker.Check(ctx, p.KBID, h.thresholds(ctx), nc)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{"proposal": p, "checkup": c})
}

// AdminClaim handles POST /api/admin/publication-proposals/{pid}/claim
// (adminChain): the admin who opens a submitted proposal takes it.
func (h *Handler) AdminClaim(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id, ok := pathUUID(r, "pid")
	if !ok || user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not found")
		return
	}
	if err := h.store.Claim(ctx, id, user.ID); err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AdminAccept handles POST /api/admin/publication-proposals/{pid}/accept
// (adminChain): publish the topic in one step.
func (h *Handler) AdminAccept(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id, ok := pathUUID(r, "pid")
	if !ok || user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not found")
		return
	}
	d, err := h.store.Accept(ctx, id, user.ID)
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	h.log(ctx, user.ID, "kb_publication_accept", d.KBID, map[string]string{"proposalId": id})
	if h.enqueueScreening != nil {
		if err := h.enqueueScreening(ctx, d.KBID); err != nil {
			logctx.From(ctx).Warn("publication accept: enqueue screening failed", "kb_id", d.KBID, "error", err)
		}
	}
	h.notifyDecision(ctx, d, user.ID, notifications.TypePublicationAccepted, nil)
	w.WriteHeader(http.StatusNoContent)
}

type declineRequest struct {
	Reason string `json:"reason"`
}

// AdminDecline handles POST /api/admin/publication-proposals/{pid}/decline
// (adminChain): a reason is required; the owner sees it.
func (h *Handler) AdminDecline(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id, ok := pathUUID(r, "pid")
	if !ok || user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not found")
		return
	}
	var body declineRequest
	if err := decode(r, &body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "publication_reason_required", "a reason is required")
		return
	}
	if utf8.RuneCountInString(reason) > maxReason {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("reason too long (max %d chars)", maxReason))
		return
	}
	d, err := h.store.Decline(ctx, id, user.ID, reason)
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	h.log(ctx, user.ID, "kb_publication_decline", d.KBID, map[string]string{"proposalId": id})
	h.notifyDecision(ctx, d, user.ID, notifications.TypePublicationDeclined, map[string]any{"reason": reason})
	w.WriteHeader(http.StatusNoContent)
}

// notifyDecision tells the proposer and the topic's KB admins (not the
// deciding admin).
func (h *Handler) notifyDecision(ctx context.Context, d *Decided, actor string, t notifications.Type, extra map[string]any) {
	if h.notify == nil {
		return
	}
	data := map[string]any{"kbTitle": h.notify.KBTitle(ctx, d.KBID)}
	for k, v := range extra {
		data[k] = v
	}
	ev := notifications.Event{Type: t, KBID: d.KBID, Data: data}
	told := h.notify.NotifyTopicAdmins(ctx, d.KBID, ev, actor)
	if d.ProposedBy != nil && *d.ProposedBy != actor {
		for _, id := range told {
			if id == *d.ProposedBy {
				return
			}
		}
		h.notify.NotifyVisible(ctx, d.KBID, kbaccess.RoleView, ev, *d.ProposedBy)
	}
}

type requestReviewsRequest struct {
	UserIDs []string `json:"userIds"`
	DueDays int      `json:"dueDays"`
	Note    string   `json:"note"`
}

// AdminRequestReviews handles POST /api/admin/publication-proposals/{pid}/reviews
// (adminChain): ask up to ten people for an expert review. Each gets view
// access until they submit, the deadline passes or the proposal is decided.
func (h *Handler) AdminRequestReviews(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id, ok := pathUUID(r, "pid")
	if !ok || user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not found")
		return
	}
	var body requestReviewsRequest
	if err := decode(r, &body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(body.UserIDs) == 0 || len(body.UserIDs) > maxReviewers {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("userIds must hold 1 to %d users", maxReviewers))
		return
	}
	reviewers := make([]string, 0, len(body.UserIDs))
	seen := map[string]bool{}
	for _, raw := range body.UserIDs {
		u, err := uuid.Parse(raw)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "userIds must be user ids")
			return
		}
		if !seen[u.String()] {
			seen[u.String()] = true
			reviewers = append(reviewers, u.String())
		}
	}
	days := body.DueDays
	if days == 0 {
		days = h.thresholds(ctx).ReviewDays
	}
	if days < kbfeedback.ReviewDaysLo || days > kbfeedback.ReviewDaysHi {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest,
			fmt.Sprintf("dueDays must be between %d and %d", kbfeedback.ReviewDaysLo, kbfeedback.ReviewDaysHi))
		return
	}
	if utf8.RuneCountInString(body.Note) > maxReviewNote {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, fmt.Sprintf("note too long (max %d chars)", maxReviewNote))
		return
	}
	due := endOfDay(time.Now().AddDate(0, 0, days))
	kbID, created, alreadyAsked, err := h.store.RequestReviews(ctx, RequestInput{
		ProposalID: id, RequestedBy: user.ID, ReviewerIDs: reviewers, DueAt: due, Note: body.Note,
	})
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	h.log(ctx, user.ID, "kb_publication_request_reviews", kbID, map[string]any{"proposalId": id, "reviewers": reviewers})
	if h.notify != nil && len(created) > 0 {
		data := map[string]any{
			"kbTitle": h.notify.KBTitle(ctx, kbID), "proposalId": id, "dueAt": due.Format(time.RFC3339),
		}
		if n := strings.TrimSpace(body.Note); n != "" {
			data["note"] = n
		}
		ids := make([]string, 0, len(created))
		for _, c := range created {
			ids = append(ids, c.ReviewerID)
		}
		h.notify.NotifyVisible(ctx, kbID, kbaccess.RoleView, notifications.Event{
			Type: notifications.TypePublicationReviewRequest, KBID: kbID, ActorID: user.ID, Data: data,
		}, ids...)
	}
	// alreadyAsked: reviewers who already have a review on this proposal
	// (open, submitted or ended); they were not asked again.
	if alreadyAsked == nil {
		alreadyAsked = []string{}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]any{"requested": len(created), "alreadyAsked": alreadyAsked})
}

// endOfDay is the last second of t's day in Europe/Berlin, the deadline a
// reviewer reads as „bis 17.12.“.
func endOfDay(t time.Time) time.Time {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		loc = time.UTC
	}
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 23, 59, 59, 0, loc)
}

// AdminRemind handles POST /api/admin/publication-proposals/{pid}/reviews/{rid}/remind
// (adminChain): remind a reviewer who has not submitted yet.
func (h *Handler) AdminRemind(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pid, ok1 := pathUUID(r, "pid")
	rid, ok2 := pathUUID(r, "rid")
	if !ok1 || !ok2 {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "not found")
		return
	}
	kbID, reviewer, due, err := h.store.ReviewForRemind(ctx, pid, rid)
	if err != nil {
		writeStoreError(ctx, w, err)
		return
	}
	h.remindReviewer(ctx, kbID, pid, reviewer, due)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) remindReviewer(ctx context.Context, kbID, proposalID, reviewer string, due time.Time) {
	if h.notify == nil {
		return
	}
	h.notify.NotifyVisible(ctx, kbID, kbaccess.RoleView, notifications.Event{
		Type: notifications.TypePublicationReviewDue, KBID: kbID,
		Data: map[string]any{
			"kbTitle": h.notify.KBTitle(ctx, kbID), "proposalId": proposalID, "dueAt": due.Format(time.RFC3339),
		},
	}, reviewer)
}

// GlobalChecks handles GET /api/admin/global-kbs/checkup (adminChain): the
// checkup summary of every public topic, so the list of global topics shows
// which no longer meet the rules. Computed for all of them at once
// (Checker.Summaries); the source stats are the detail's.
func (h *Handler) GlobalChecks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ids, err := h.store.PublicTopics(ctx)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	topics := make([]SummaryInput, 0, len(ids))
	for _, id := range ids {
		topics = append(topics, SummaryInput{KBID: id})
	}
	out, err := h.checker.Summaries(ctx, topics, h.thresholds(ctx))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, out)
}

// Sweep ends the expert reviews past their deadline and reminds the
// reviewers whose deadline is two days away. The worker's maintenance loop
// calls it hourly.
func (h *Handler) Sweep(ctx context.Context) {
	res, err := h.store.Sweep(ctx, dueSoon)
	if err != nil {
		logctx.From(ctx).Warn("publication.sweep_failed", "error", err)
	}
	if res == nil {
		return
	}
	for _, d := range res.DueSoon {
		h.remindReviewer(ctx, d.KBID, d.ProposalID, d.ReviewerID, d.DueAt)
	}
	if res.Ended > 0 {
		logctx.From(ctx).Info("publication.reviews_ended", "count", res.Ended)
	}
}

func (h *Handler) log(ctx context.Context, operator, action, kbID string, diff any) {
	if h.audit == nil {
		return
	}
	if err := h.audit.LogAuditAction(ctx, operator, action, "knowledge_base", kbID, diff); err != nil {
		logctx.From(ctx).Warn("publication: audit log failed", "action", action, "kb_id", kbID, "error", err)
	}
}
