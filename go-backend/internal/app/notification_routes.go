package app

import (
	"context"
	"net/http"
	"sync"

	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/safego"
)

// registerNotificationRoutes wires the notification feed: the caller's own
// entries, unread state, preferences and the live stream. It starts this
// process's notification Hub (one Redis subscription fanned out to the open
// streams) and returns the Service producers call plus a stop function that
// ends the hub and waits for it, for setupRoutes' cleanup.
func registerNotificationRoutes(ctx context.Context, rc *routeCtx) (*notifications.Service, func()) {
	store := notifications.NewStore(rc.infra.db.Main)
	pub := notifications.NewPublisher(rc.infra.rdb.Client)
	hub := notifications.NewHub(rc.infra.rdb.Client)

	hubCtx, hubCancel := context.WithCancel(ctx)
	var hubWg sync.WaitGroup
	hubWg.Add(1)
	safego.Go(func() {
		defer hubWg.Done()
		hub.Run(hubCtx)
	})

	// Idle streams end as soon as the server starts shutting down.
	rc.infra.onShutdown = append(rc.infra.onShutdown, hub.Drain)

	emailEnabled := rc.cfg.SMTP.Enabled()
	opts := notifications.EmailOptions{PublicURL: rc.cfg.SMTP.PublicURL, AppName: rc.cfg.AppName()}
	if m := notifications.NewSMTPMailer(rc.cfg.SMTP); m != nil {
		opts.Mailer = m
	}
	h := notifications.NewHandler(store, pub, hub, opts)
	authed := func(fn http.HandlerFunc) http.Handler { return rc.authMw.Authenticate(fn) }
	rc.mux.Handle("GET /api/notifications", authed(h.List))
	rc.mux.Handle("GET /api/notifications/unread-count", authed(h.UnreadCount))
	rc.mux.Handle("GET /api/notifications/stream", authed(h.Stream))
	rc.mux.Handle("POST /api/notifications/read-all", authed(h.ReadAll))
	rc.mux.Handle("POST /api/notifications/{id}/read", authed(h.MarkRead))
	rc.mux.Handle("POST /api/notifications/{id}/unread", authed(h.MarkUnread))
	rc.mux.Handle("DELETE /api/notifications/{id}", authed(h.Delete))
	rc.mux.Handle("GET /api/notifications/preferences", authed(h.GetPreferences))
	rc.mux.Handle("PUT /api/notifications/preferences", authed(h.PutPreferences))
	rc.mux.Handle("POST /api/notifications/email-verification", authed(h.SendVerification))
	rc.mux.Handle("POST /api/notifications/email-verification/confirm", authed(h.ConfirmVerification))

	svc := notifications.NewService(store, pub, rc.infra.asynqClient, emailEnabled)
	return svc, func() {
		hubCancel()
		hubWg.Wait()
	}
}
