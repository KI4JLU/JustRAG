package app

import (
	"context"
	"encoding/json"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/adminkboverview"
	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/kbpublication"
)

// registerPublicationRoutes wires the group feedback on a topic
// (internal/kbfeedback) and the way a private topic becomes public
// (internal/kbpublication). It sets rc.feedbackHandler, whose hook the chat
// routes install on the answer feedback endpoint.
func registerPublicationRoutes(rc *routeCtx) {
	feedbackStore := kbfeedback.NewStore(rc.infra.db.Main)
	fh := kbfeedback.NewHandler(feedbackStore, rc.chatStore, rc.notify)
	rc.feedbackHandler = fh

	extra := kbfeedback.NewAdditionalHandler(feedbackStore, rc.notify.PublishCreated)
	rc.mux.Handle("GET /api/kb/{id}/feedback/items/{itemId}/snapshot", rc.kbAdminChain(extra.TopicSnapshot))
	rc.mux.Handle("GET /api/kb/{id}/update-interval", rc.kbAdminChain(extra.UpdateInterval))
	rc.mux.Handle("PUT /api/kb/{id}/update-interval", rc.kbAdminChain(extra.UpdateInterval))

	rc.mux.Handle("GET /api/admin/tech-reports", rc.adminChain(extra.ListTech))
	rc.mux.Handle("GET /api/admin/tech-reports/count", rc.adminChain(extra.TechCount))
	rc.mux.Handle("GET /api/admin/tech-reports/{groupId}", rc.adminChain(extra.TechDetail))
	rc.mux.Handle("PATCH /api/admin/tech-reports/{groupId}", rc.adminChain(extra.TechPatch))
	rc.mux.Handle("PUT /api/admin/tech-reports/{groupId}/read", rc.adminChain(extra.TechRead))
	rc.mux.Handle("GET /api/admin/tech-reports/{groupId}/reports/{reportId}/snapshot", rc.adminChain(extra.TechSnapshot))

	// The rating is the caller's own: kbViewChain, so a previewed request
	// may read it but not write (only kbUseChain admits preview writes).
	rc.mux.Handle("GET /api/kb/{id}/rating", rc.kbViewChain(fh.GetRating))
	rc.mux.Handle("PUT /api/kb/{id}/rating", rc.kbViewChain(fh.PutRating))
	rc.mux.Handle("DELETE /api/kb/{id}/rating", rc.kbViewChain(fh.DeleteRating))
	// Working through the feedback is a KB admin's job.
	rc.mux.Handle("POST /api/kb/{id}/rating/remind", rc.kbAdminChain(fh.RemindRaters))
	rc.mux.Handle("GET /api/kb/{id}/feedback/summary", rc.kbAdminChain(fh.Summary))
	rc.mux.Handle("GET /api/kb/{id}/feedback/items", rc.kbAdminChain(fh.ListItems))
	rc.mux.Handle("GET /api/kb/{id}/feedback/items/{itemId}", rc.kbAdminChain(fh.Detail))
	rc.mux.Handle("POST /api/kb/{id}/feedback/resolve", rc.kbAdminChain(fh.Resolve))

	ph := newPublicationHandler(rc, feedbackStore)
	// Owner side: the owner and KB admins propose and withdraw.
	rc.mux.Handle("GET /api/kb/{id}/publication", rc.kbAdminChain(ph.Get))
	rc.mux.Handle("POST /api/kb/{id}/publication/proposal", rc.kbAdminChain(ph.Propose))
	rc.mux.Handle("POST /api/kb/{id}/publication/proposal/withdraw", rc.kbAdminChain(ph.Withdraw))
	// Reviewer side: the review request gave the reviewer the view role.
	rc.mux.Handle("GET /api/kb/{id}/publication/review", rc.kbViewChain(ph.MyReview))
	rc.mux.Handle("POST /api/kb/{id}/publication/review", rc.kbViewChain(ph.SubmitReview))
	// Admin side: publishing gives every user view access — a system
	// decision, as for POST /api/admin/kb/{id}/publish.
	rc.mux.Handle("GET /api/admin/publication-proposals", rc.adminChain(ph.AdminList))
	rc.mux.Handle("GET /api/admin/publication-proposals/count", rc.adminChain(ph.AdminCount))
	rc.mux.Handle("GET /api/admin/publication-proposals/{pid}", rc.adminChain(ph.AdminGet))
	rc.mux.Handle("POST /api/admin/publication-proposals/{pid}/claim", rc.adminChain(ph.AdminClaim))
	rc.mux.Handle("POST /api/admin/publication-proposals/{pid}/accept", rc.adminChain(ph.AdminAccept))
	rc.mux.Handle("POST /api/admin/publication-proposals/{pid}/decline", rc.adminChain(ph.AdminDecline))
	rc.mux.Handle("POST /api/admin/publication-proposals/{pid}/reviews", rc.adminChain(ph.AdminRequestReviews))
	rc.mux.Handle("POST /api/admin/publication-proposals/{pid}/reviews/{rid}/remind", rc.adminChain(ph.AdminRemind))
	rc.mux.Handle("GET /api/admin/global-kbs/checkup", rc.adminChain(ph.GlobalChecks))
}

// newPublicationHandler builds the publication handler; the worker builds
// one too for the review deadline sweep.
func newPublicationHandler(rc *routeCtx, feedbackStore kbfeedback.Store) *kbpublication.Handler {
	ph := kbpublication.NewHandler(
		kbpublication.NewStore(rc.infra.db.Main),
		kbpublication.NewChecker(rc.infra.db.Main, feedbackStore),
		rc.chatStore, rc.notify, adminkboverview.NewStore(rc.infra.db.Main))
	ph.SetScreeningEnqueuer(func(ctx context.Context, kbID string) error {
		payload, err := json.Marshal(jobs.KBScreeningPayload{KbID: kbID})
		if err != nil {
			return err
		}
		_, err = rc.infra.asynqClient.EnqueueContext(ctx,
			asynq.NewTask(jobs.TypeKBScreening, payload),
			asynq.Queue(jobs.QueueBatch),
			asynq.Timeout(jobs.TimeoutFor(jobs.TypeKBScreening)),
			asynq.MaxRetry(1),
		)
		return err
	})
	return ph
}

// feedbackHookOption hands answer feedback to the topic's owners
// (kbfeedback), when the publication routes are wired.
func feedbackHookOption(rc *routeCtx) chat.HandlerOption {
	return chat.WithFeedbackHook(func(ctx context.Context, ev chat.FeedbackEvent) {
		if ev.Technical {
			rc.notify.PublishCreated(ctx, ev.Receipt)
			return
		}
		if rc.feedbackHandler != nil {
			rc.feedbackHandler.OnAnswerFeedback(ctx, ev.KBID, ev.UserID, ev.Rating, ev.Preview)
		}
	})
}
