package auth

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

// SessionVersionStore reads a user's session generation (users.session_version).
type SessionVersionStore interface {
	// SessionVersion returns the user's current generation; found is false
	// when the user holds no session at all (deleted or disabled).
	SessionVersion(ctx context.Context, userID string) (version int64, found bool, err error)
}

// ErrSessionVersionUnavailable is returned while a recent failed read of a
// user's generation is still cached. The original error was returned to the
// request that hit it.
var ErrSessionVersionUnavailable = errors.New("auth: session version unavailable")

const (
	sessionVersionTTL         = 5 * time.Second
	sessionVersionFailTTL     = time.Second
	sessionVersionMaxEntries  = 10000
	sessionVersionLoadTimeout = 3 * time.Second
)

// SessionVersions caches users' session generations for the auth middleware,
// so a request costs no database read while nothing was revoked:
//
//   - bounded: at most maxEntries users, least recently used evicted first;
//   - short-lived: an entry is used for ttl, a failed read for failTTL, both
//     counted from the moment the read began;
//   - collapsing: concurrent misses for one user share one read;
//   - monotonic: generations only grow, so a read that began before the
//     cached one never replaces it, and a cached generation is never lowered;
//   - revocation-aware: an entry serves only callers who saw the Redis
//     revocation cutoff it was read under (or none: an evicted cutoff only
//     falls back to the TTL). A caller that sees another cutoff — a
//     revocation in another process — drops the entry (ObserveCutoff), so
//     the row is read again. Cutoffs are compared for equality, not order,
//     so clock skew between the writing processes cannot make a new cutoff
//     look old. Forget drops the entry of a revocation made in this process,
//     which also covers a cutoff that could not be written.
//
// Process-local: every server replica keeps its own copy.
type SessionVersions struct {
	store       SessionVersionStore
	ttl         time.Duration
	failTTL     time.Duration
	maxEntries  int
	loadTimeout time.Duration
	now         func() time.Time

	// epoch counts dropped entries (Forget, ObserveCutoff). A read that began
	// before one may have seen the old generation: its result is not cached,
	// and callers after it start a read of their own instead of joining it.
	epoch atomic.Uint64

	mu      sync.Mutex
	order   *list.List               // front = most recently used
	entries map[string]*list.Element // value: *sessionVersionEntry
	flight  singleflight.Group
}

type sessionVersionEntry struct {
	userID  string
	version int64
	found   bool
	failed  bool
	// cutoffMs is the revocation cutoff (Unix ms, 0 = none) the caller that
	// started the read had seen: the read began after that revocation
	// committed.
	cutoffMs int64
	started  time.Time // when the read began
	expires  time.Time
}

// readSource says where a generation came from, which decides whether a
// disagreeing answer is worth another read.
type readSource int

const (
	fromCache  readSource = iota // a cached entry
	sharedRead                   // a read other callers joined, maybe begun before this caller
	ownRead                      // a read only this caller waited for, begun after it arrived
)

// NewSessionVersions returns a cache reading through store.
func NewSessionVersions(store SessionVersionStore) *SessionVersions {
	return &SessionVersions{
		store:       store,
		ttl:         sessionVersionTTL,
		failTTL:     sessionVersionFailTTL,
		maxEntries:  sessionVersionMaxEntries,
		loadTimeout: sessionVersionLoadTimeout,
		now:         time.Now,
		order:       list.New(),
		entries:     make(map[string]*list.Element),
	}
}

// Current returns userID's session generation as read after the revocation
// cutoff cutoffMs (Unix ms, 0 = none) the caller saw in Redis; found is false
// for a user who holds no session (deleted or disabled). An error means the
// generation is unknown: the caller must refuse the token, never accept it.
func (s *SessionVersions) Current(ctx context.Context, userID string, cutoffMs int64) (int64, bool, error) {
	e, _, err := s.current(ctx, userID, cutoffMs)
	if err != nil {
		return 0, false, err
	}
	return e.version, e.found, nil
}

// Matches reports whether want is userID's current session generation.
//
// A cached generation only confirms a match. When it disagrees with want in
// either direction (or says the user holds no session), the row is read
// again before the answer: this process may have cached the generation
// before a change committed elsewhere whose cutoff it never saw, and a token
// issued after that change must not be refused for it. A shared read that
// returns an older generation than want, or no session, may have begun
// before the change the token was issued after (a re-enable, a password
// change), so it is repeated once by this caller alone.
//
// What stays open: an old token whose generation equals a stale cached one is
// accepted until the entry expires (ttl after its read began) when this
// process never saw the cutoff of the change that ended it (the cutoff write
// failed, or the key was evicted before this process read it).
func (s *SessionVersions) Matches(ctx context.Context, userID string, cutoffMs, want int64) (bool, error) {
	match := func(e *sessionVersionEntry) bool { return e.found && e.version == want }
	e, src, err := s.current(ctx, userID, cutoffMs)
	if err != nil {
		return false, err
	}
	if match(e) {
		return true, nil
	}
	if src == fromCache {
		if e, src, err = s.read(ctx, userID, cutoffMs, "reread"); err != nil {
			return false, err
		}
		if match(e) {
			return true, nil
		}
	}
	if src == sharedRead && (!e.found || e.version < want) {
		if e, err = s.readUnshared(ctx, userID, cutoffMs); err != nil {
			return false, err
		}
	}
	return match(e), nil
}

// ObserveCutoff tells the cache which revocation cutoff (Unix ms, 0 = none or
// unknown) a request saw for userID. An entry read under another cutoff is
// dropped: a revocation happened since it was read.
func (s *SessionVersions) ObserveCutoff(userID string, cutoffMs int64) {
	if cutoffMs == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, ok := s.entries[userID]; ok && el.Value.(*sessionVersionEntry).cutoffMs != cutoffMs {
		s.dropLocked(userID, el)
	}
}

// Forget drops userID's cached generation. Called when this process revokes
// the user's sessions, after the change committed.
func (s *SessionVersions) Forget(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.epoch.Add(1)
	if el, ok := s.entries[userID]; ok {
		s.order.Remove(el)
		delete(s.entries, userID)
	}
}

// dropLocked removes userID's entry and advances the epoch, so a read begun
// before the drop is not cached. s.mu is held.
func (s *SessionVersions) dropLocked(userID string, el *list.Element) {
	s.epoch.Add(1)
	s.order.Remove(el)
	delete(s.entries, userID)
}

// current returns the cached entry for userID that may serve cutoffMs, or
// reads the row.
func (s *SessionVersions) current(ctx context.Context, userID string, cutoffMs int64) (*sessionVersionEntry, readSource, error) {
	if e, ok := s.lookup(userID, cutoffMs); ok {
		if e.failed {
			return nil, fromCache, ErrSessionVersionUnavailable
		}
		return e, fromCache, nil
	}
	return s.read(ctx, userID, cutoffMs, "read")
}

// read loads userID's generation once across concurrent callers of the same
// kind, cutoff and epoch, and caches it.
func (s *SessionVersions) read(ctx context.Context, userID string, cutoffMs int64, kind string) (*sessionVersionEntry, readSource, error) {
	epoch := s.epoch.Load()
	key := kind + "|" + userID + "|" + strconv.FormatInt(cutoffMs, 10) + "|" + strconv.FormatUint(epoch, 10)
	ch := s.flight.DoChan(key, func() (v any, err error) {
		defer func() {
			// A panic inside a DoChan function is re-raised on a fresh
			// goroutine and would take the process down; fail the read
			// instead.
			if r := recover(); r != nil {
				err = fmt.Errorf("load session version: panicked: %v", r)
			}
		}()
		// Detached from the first caller: if it disconnects, the callers
		// sharing the read still get its result.
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.loadTimeout)
		defer cancel()
		return s.load(lctx, userID, cutoffMs, epoch)
	})
	select {
	case <-ctx.Done():
		return nil, ownRead, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, ownRead, res.Err
		}
		e, _ := res.Val.(*sessionVersionEntry)
		if res.Shared {
			return e, sharedRead, nil
		}
		return e, ownRead, nil
	}
}

// readUnshared loads userID's generation for this caller alone.
func (s *SessionVersions) readUnshared(ctx context.Context, userID string, cutoffMs int64) (*sessionVersionEntry, error) {
	epoch := s.epoch.Load()
	lctx, cancel := context.WithTimeout(ctx, s.loadTimeout)
	defer cancel()
	return s.load(lctx, userID, cutoffMs, epoch)
}

// load reads the store and caches the outcome (a failure for failTTL).
func (s *SessionVersions) load(ctx context.Context, userID string, cutoffMs int64, epoch uint64) (*sessionVersionEntry, error) {
	started := s.now()
	version, found, err := s.store.SessionVersion(ctx, userID)
	e := &sessionVersionEntry{userID: userID, version: version, found: found, failed: err != nil, cutoffMs: cutoffMs, started: started}
	s.put(*e, epoch)
	if err != nil {
		return nil, fmt.Errorf("load session version: %w", err)
	}
	return e, nil
}

// lookup returns a live entry for userID that may serve a caller who saw
// cutoffMs (0 = none), and marks it recently used. An entry read under
// another cutoff is dropped. A cached failure serves every caller until it
// expires (the token is refused either way).
func (s *SessionVersions) lookup(userID string, cutoffMs int64) (*sessionVersionEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	el, ok := s.entries[userID]
	if !ok {
		return nil, false
	}
	e := el.Value.(*sessionVersionEntry)
	if !s.now().Before(e.expires) {
		s.order.Remove(el)
		delete(s.entries, userID)
		return nil, false
	}
	if !e.failed && cutoffMs != 0 && e.cutoffMs != cutoffMs {
		s.dropLocked(userID, el)
		return nil, false
	}
	s.order.MoveToFront(el)
	return e, true
}

// put caches e unless an entry was dropped since the read began (epoch) or
// the cached entry comes from a read that began later. The cached generation
// never goes down: a read that saw a lower one keeps the higher.
func (s *SessionVersions) put(e sessionVersionEntry, epoch uint64) {
	ttl := s.ttl
	if e.failed {
		ttl = s.failTTL
	}
	e.expires = e.started.Add(ttl)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch.Load() != epoch {
		return
	}
	if el, ok := s.entries[e.userID]; ok {
		old := el.Value.(*sessionVersionEntry)
		if old.started.After(e.started) {
			return
		}
		if !old.failed && !e.failed && old.found && e.found && old.version > e.version {
			e.version = old.version
		}
		el.Value = &e
		s.order.MoveToFront(el)
		return
	}
	s.entries[e.userID] = s.order.PushFront(&e)
	for s.order.Len() > s.maxEntries {
		last := s.order.Back()
		s.order.Remove(last)
		delete(s.entries, last.Value.(*sessionVersionEntry).userID)
	}
}
