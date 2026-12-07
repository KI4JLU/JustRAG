package notifications

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/logctx"
)

// Channel is the one Redis pub/sub channel every change is published on.
// One channel for all users (instead of one per user) lets each server
// process hold a single subscription, however many streams it serves.
const Channel = "notifications"

// message is one published change. It carries ids only, never content:
// the stream loads the entry itself, scoped to its own user, so a message
// from anywhere else on the same Redis (another deployment sharing the
// server) can leak nothing. UserID addresses one user, All everyone (a
// broadcast); ID is the new or updated entry, BroadcastID a broadcast whose
// row each stream looks up for its user.
type message struct {
	UserID      string `json:"u,omitempty"`
	All         bool   `json:"all,omitempty"`
	ID          string `json:"n,omitempty"`
	BroadcastID string `json:"b,omitempty"`
	// Refresh: an admin changed entries everyone has (an announcement was
	// withdrawn, published again, edited or deleted); the stream tells the
	// client to refetch its list, not only the badge.
	Refresh bool        `json:"r,omitempty"`
	Chat    *chatChange `json:"chat,omitempty"`
}

// chatChange directs subscribers to the latest committed chat state. Keep
// the transition fields for subscribers running the previous release.
type chatChange struct {
	ChatID    string `json:"chatId"`
	TurnID    string `json:"turnId,omitempty"`
	Admission bool   `json:"admission,omitempty"`
}

// Publisher publishes changes. A nil Publisher, or one with a nil client, is
// a silent no-op so tests and tools can leave it unset.
type Publisher struct {
	rdb *redis.Client
}

// NewPublisher creates a Publisher.
func NewPublisher(rdb *redis.Client) *Publisher { return &Publisher{rdb: rdb} }

func (p *Publisher) publish(ctx context.Context, m message) {
	if p == nil || p.rdb == nil {
		return
	}
	b, err := json.Marshal(m)
	if err != nil {
		logctx.From(ctx).Warn("notifications.publish_encode_failed", "error", err)
		return
	}
	// Best effort: the database is the record; a lost message only delays
	// the badge until the client refetches (reconnect, tab visible).
	if err := p.rdb.Publish(ctx, Channel, b).Err(); err != nil {
		logctx.From(ctx).Warn("notifications.publish_failed", "error", err)
	}
}

// StatesChanged publishes committed chat changes within the caller's batch deadline.
func (p *Publisher) StatesChanged(ctx context.Context, changes []chatturn.StateChange) {
	if p == nil || p.rdb == nil || len(changes) == 0 || ctx.Err() != nil {
		return
	}
	pipe := p.rdb.Pipeline()
	for _, change := range changes {
		b, err := json.Marshal(message{
			UserID: change.UserID,
			Chat:   &chatChange{ChatID: change.ChatID, TurnID: change.TurnID, Admission: change.Status == chatturn.Running},
		})
		if err != nil {
			logctx.From(ctx).Warn("notifications.publish_encode_failed", "error", err)
			continue
		}
		pipe.Publish(ctx, Channel, b)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		logctx.From(ctx).Warn("notifications.publish_failed", "error", err)
	}
}

// Changed tells userID's streams that their state changed.
func (p *Publisher) Changed(ctx context.Context, userID string) {
	p.publish(ctx, message{UserID: userID})
}

// Created tells userID's streams about a new or updated entry.
func (p *Publisher) Created(ctx context.Context, userID, notificationID string) {
	p.publish(ctx, message{UserID: userID, ID: notificationID})
}

// AllChanged tells every stream that its state changed (an announcement was
// withdrawn, published again, edited or deleted): each sends a `refresh`
// event — its own event, so a client cannot take it for the echo of one of
// its own actions — and its unread state.
func (p *Publisher) AllChanged(ctx context.Context) {
	p.publish(ctx, message{All: true, Refresh: true})
}

// BroadcastCreated tells every stream about a broadcast.
func (p *Publisher) BroadcastCreated(ctx context.Context, broadcastID string) {
	p.publish(ctx, message{All: true, BroadcastID: broadcastID})
}

// subBuffer bounds how many messages wait for one slow stream. Overflow
// marks the subscription dirty; the stream then ends, and the client's
// reconnect refetches both the list and the badge.
const subBuffer = 16

// Subscription is one stream's view of the hub.
type Subscription struct {
	userID string
	seq    uint64 // order of subscription: the lowest is the oldest
	msgs   chan message
	dirty  chan struct{}
	// evicted is closed when a newer stream of the same user took its place.
	evicted chan struct{}
}

// Hub fans the channel out to the streams of this process. One goroutine
// holds one Redis subscription; go-redis reconnects it on its own.
type Hub struct {
	rdb       *redis.Client
	mu        sync.Mutex
	subs      map[string]map[*Subscription]struct{}
	nextSeq   uint64
	draining  chan struct{}
	drainOnce sync.Once
}

// NewHub creates a Hub; Run starts it.
func NewHub(rdb *redis.Client) *Hub {
	return &Hub{rdb: rdb, subs: map[string]map[*Subscription]struct{}{}, draining: make(chan struct{})}
}

// Drain tells every open stream to end now, so a server shutdown does not
// wait for idle streams; clients reconnect to another instance. Register it
// with http.Server.RegisterOnShutdown. Idempotent.
func (h *Hub) Drain() { h.drainOnce.Do(func() { close(h.draining) }) }

// Draining is closed once Drain was called.
func (h *Hub) Draining() <-chan struct{} { return h.draining }

// Run subscribes and dispatches until ctx ends. It blocks; start it in its
// own goroutine.
func (h *Hub) Run(ctx context.Context) {
	if h.rdb == nil {
		return
	}
	ps := h.rdb.Subscribe(ctx, Channel)
	defer ps.Close() //nolint:errcheck // shutdown path
	ch := ps.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case rm, ok := <-ch:
			if !ok {
				return
			}
			var m message
			if err := json.Unmarshal([]byte(rm.Payload), &m); err != nil {
				logctx.From(ctx).Warn("notifications.hub_decode_failed", "error", err)
				continue
			}
			h.dispatch(m)
		}
	}
}

func (h *Hub) dispatch(m message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m.All && m.Chat == nil {
		for _, set := range h.subs {
			for s := range set {
				s.deliver(m)
			}
		}
		return
	}
	for s := range h.subs[m.UserID] {
		s.deliver(m)
	}
}

func (s *Subscription) deliver(m message) {
	select {
	case s.msgs <- m:
	default:
		select {
		case s.dirty <- struct{}{}:
		default:
		}
	}
}

// MaxStreamsPerUser caps one user's open streams on one process. Each
// stream holds a connection and a few goroutines, and a broadcast makes
// every stream query the database, so an unbounded count lets one user's
// script exhaust the process. The web app opens one stream per browser, so
// eight covers a user's browsers and devices.
const MaxStreamsPerUser = 8

// Subscribe registers a stream for userID. A user at MaxStreamsPerUser
// loses their oldest stream (its Evicted channel closes): the newest is the
// one somebody just opened, the oldest is most likely a forgotten tab or a
// dead connection.
func (h *Hub) Subscribe(userID string) *Subscription {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextSeq++
	s := &Subscription{
		userID:  userID,
		seq:     h.nextSeq,
		msgs:    make(chan message, subBuffer),
		dirty:   make(chan struct{}, 1),
		evicted: make(chan struct{}),
	}
	set := h.subs[userID]
	if set == nil {
		set = map[*Subscription]struct{}{}
		h.subs[userID] = set
	}
	for len(set) >= MaxStreamsPerUser {
		var oldest *Subscription
		for o := range set {
			if oldest == nil || o.seq < oldest.seq {
				oldest = o
			}
		}
		delete(set, oldest)
		close(oldest.evicted)
	}
	set[s] = struct{}{}
	return s
}

// Evicted is closed when a newer stream of the same user replaced this one.
func (s *Subscription) Evicted() <-chan struct{} { return s.evicted }

// Unsubscribe removes a stream.
func (h *Hub) Unsubscribe(s *Subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.subs[s.userID]
	delete(set, s)
	if len(set) == 0 {
		delete(h.subs, s.userID)
	}
}

// count returns the number of open streams (tests).
func (h *Hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, set := range h.subs {
		n += len(set)
	}
	return n
}
