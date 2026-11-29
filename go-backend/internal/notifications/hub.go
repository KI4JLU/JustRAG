package notifications

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/logctx"
)

// Channel is the one Redis pub/sub channel every change is published on.
// One channel for all users (instead of one per user) lets each server
// process hold a single subscription, however many streams it serves.
const Channel = "notifications"

// message is one published change. UserID addresses one user; All addresses
// everyone (a broadcast). Item is the new or updated entry, when there is one
// for exactly that user; BroadcastID lets a stream load its user's entry of a
// broadcast.
type message struct {
	UserID      string        `json:"u,omitempty"`
	All         bool          `json:"all,omitempty"`
	Item        *Notification `json:"n,omitempty"`
	BroadcastID string        `json:"b,omitempty"`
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

// Changed tells userID's streams that their state changed.
func (p *Publisher) Changed(ctx context.Context, userID string) {
	p.publish(ctx, message{UserID: userID})
}

// Created tells userID's streams about a new or updated entry.
func (p *Publisher) Created(ctx context.Context, userID string, n Notification) {
	p.publish(ctx, message{UserID: userID, Item: &n})
}

// BroadcastCreated tells every stream about a broadcast.
func (p *Publisher) BroadcastCreated(ctx context.Context, broadcastID string) {
	p.publish(ctx, message{All: true, BroadcastID: broadcastID})
}

// subBuffer bounds how many messages wait for one slow stream. Overflow
// drops the message but marks the subscription dirty, so the stream still
// sends a fresh unread count.
const subBuffer = 16

// Subscription is one stream's view of the hub.
type Subscription struct {
	userID string
	msgs   chan message
	dirty  chan struct{}
}

// Hub fans the channel out to the streams of this process. One goroutine
// holds one Redis subscription; go-redis reconnects it on its own.
type Hub struct {
	rdb  *redis.Client
	mu   sync.Mutex
	subs map[string]map[*Subscription]struct{}
}

// NewHub creates a Hub; Run starts it.
func NewHub(rdb *redis.Client) *Hub {
	return &Hub{rdb: rdb, subs: map[string]map[*Subscription]struct{}{}}
}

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
	if m.All {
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

// Subscribe registers a stream for userID.
func (h *Hub) Subscribe(userID string) *Subscription {
	s := &Subscription{
		userID: userID,
		msgs:   make(chan message, subBuffer),
		dirty:  make(chan struct{}, 1),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.subs[userID]
	if set == nil {
		set = map[*Subscription]struct{}{}
		h.subs[userID] = set
	}
	set[s] = struct{}{}
	return s
}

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
