package notifications

import (
	"context"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/logctx"
)

// Enqueuer enqueues asynq tasks (an *asynq.Client).
type Enqueuer interface {
	EnqueueContext(ctx context.Context, task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// Service is what producers call. A nil *Service is a no-op, so a producer
// can hold one unset (tests, tools without Redis).
type Service struct {
	store *PGStore
	pub   *Publisher
	enq   Enqueuer
	// emailEnabled is false without SMTP: "email" then acts as "in_app".
	emailEnabled bool
}

// NewService creates a Service. enq may be nil (no e-mail).
func NewService(store *PGStore, pub *Publisher, enq Enqueuer, emailEnabled bool) *Service {
	return &Service{store: store, pub: pub, enq: enq, emailEnabled: emailEnabled && enq != nil}
}

// Notify creates ev for the recipients (deduplicated; empty ids dropped),
// publishes each new or updated entry to its user's streams and enqueues an
// e-mail for each new entry whose recipient chose e-mail. Failures are
// logged, never returned: a notification must not fail the action that
// caused it. It returns the recipients who got (or had updated) an entry —
// not disabled accounts or those whose delivery for the type is off. The e-mail is best effort: it is enqueued after the entry is
// committed, so a crash in between loses the mail, never the entry.
func (s *Service) Notify(ctx context.Context, ev Event, recipients ...string) []string {
	if s == nil || s.store == nil {
		return nil
	}
	log := logctx.From(ctx)
	if !ev.Type.Valid() {
		log.Error("notifications.unknown_type", "type", string(ev.Type))
		return nil
	}
	ids := uniqueIDs(recipients)
	if len(ids) == 0 {
		return nil
	}
	created, err := s.store.Create(ctx, ev, ids)
	if err != nil {
		log.Warn("notifications.create_failed", "type", string(ev.Type), "error", err)
		return nil
	}
	return s.publishCreated(ctx, created)
}

func (s *Service) publishCreated(ctx context.Context, created []Created) []string {
	if s == nil {
		return nil
	}
	got := make([]string, 0, len(created))
	for _, c := range created {
		got = append(got, c.UserID)
		s.pub.Created(ctx, c.UserID, c.ID)
		if c.Inserted && c.Delivery == DeliveryEmail {
			s.enqueueEmail(ctx, c.ID)
		}
	}
	return got
}

// DropUnreadForKB deletes userID's unread entries about topic kbID and,
// when there were any, tells the user's streams to reload. Logged, never
// returned, like Notify.
func (s *Service) DropUnreadForKB(ctx context.Context, userID, kbID string) {
	if s == nil || s.store == nil {
		return
	}
	n, err := s.store.DeleteUnreadForKB(ctx, userID, kbID)
	if err != nil {
		logctx.From(ctx).Warn("notifications.drop_unread_failed", "kb_id", kbID, "error", err)
		return
	}
	if n > 0 {
		s.pub.Changed(ctx, userID)
	}
}

// Broadcast writes one entry of type t for every enabled user — once per key — and
// tells every open stream. Logged, never returned, like Notify.
func (s *Service) Broadcast(ctx context.Context, key string, t Type, data map[string]any) {
	if s == nil || s.store == nil {
		return
	}
	log := logctx.From(ctx)
	res, err := s.store.Broadcast(ctx, key, t, data)
	if err != nil {
		log.Warn("notifications.broadcast_failed", "type", string(t), "error", err)
		return
	}
	if res.BroadcastID == "" {
		return // already broadcast
	}
	log.Info("notifications.broadcast", "type", string(t), "recipients", res.Recipients)
	s.pub.BroadcastCreated(ctx, res.BroadcastID)
	for _, id := range res.EmailNotificationIDs {
		s.enqueueEmail(ctx, id)
	}
}

func (s *Service) enqueueEmail(ctx context.Context, notificationID string) {
	if !s.emailEnabled {
		return
	}
	task, err := newEmailTask(notificationID)
	if err == nil {
		_, err = s.enq.EnqueueContext(ctx, task)
	}
	if err != nil {
		logctx.From(ctx).Warn("notifications.email_enqueue_failed", "notification_id", notificationID, "error", err)
	}
}

// uniqueIDs drops empty, malformed and repeated ids and normalizes the
// rest, so one bad id cannot fail the whole insert's uuid[] cast.
func uniqueIDs(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		u, err := uuid.Parse(raw)
		if err != nil {
			continue
		}
		id := u.String()
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
