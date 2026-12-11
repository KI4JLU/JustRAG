package manager

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// ErrBusy means that no pod became free for the caller in time.
var ErrBusy = errors.New("sandbox: busy")

// PoolConfig tunes a Pool. Zero values mean the defaults.
type PoolConfig struct {
	Idle         int           // unused pods to keep, starting ones included (3)
	Max          int           // pods in total, terminating ones included (6)
	MaxIdleAge   time.Duration // an unused pod is replaced after this time (45m)
	ReadyTimeout time.Duration // a pod not ready by then is replaced (2m)
	Wait         time.Duration // how long Acquire waits (15s)
	Tick         time.Duration // how often the pods are polled (1s)
}

// After a failed start the pool waits before it creates pods again, twice as
// long each time.
const (
	minBackoff = time.Second
	maxBackoff = 2 * time.Minute
)

// lostCreateTime is how long after a failed Create its pod may still appear.
// The API server gives up on the call after 8 s.
const lostCreateTime = 10 * time.Second

type podState string

const (
	stateStarting podState = "starting"
	stateIdle     podState = "idle"
	stateBusy     podState = "busy"
	stateDeleting podState = "deleting"
)

// podEntry is a pod as the pool knows it. A pod moves from starting to idle
// (and back, if it stops being ready), then to busy and to deleting, never
// back from there: that is what keeps two users out of one pod.
type podEntry struct {
	Pod
	state podState
	token string // exists only here; the pod knows its hash
	// Both are the manager's own time: node clocks may be wrong.
	born  time.Time
	since time.Time // when it began starting
	// wasReady tells a pod that ended later on from a failed start.
	wasReady bool
}

type waiter struct {
	owner string
	got   chan *podEntry // buffered: the sender holds the lock
}

// Pool keeps a few unused runner pods ready and hands each out once.
type Pool struct {
	kube Kube
	cfg  PoolConfig
	wake chan struct{}

	mu      sync.Mutex
	pods    map[string]*podEntry // by name, until a list shows them gone
	owners  map[string]struct{}  // owners that hold a pod
	waiters []*waiter            // oldest first

	// Only used by Run's goroutine.
	clean  bool                 // the pods of an earlier manager are gone
	warned map[string]time.Time // last log line per kind of failure
	// No pod is created before createAfter.
	backoff     time.Duration
	createAfter time.Time
	// The same after a pod ended that had been ready. Kept apart because this
	// pause never grows, and another pod getting ready does not end it.
	replaceAfter time.Time
	// The last failed Create. Zero once a list was late enough to show its pod.
	createFailed time.Time
}

// NewPool returns a pool that does nothing until Run is called.
func NewPool(k Kube, cfg PoolConfig) *Pool {
	cfg.Idle = cmp.Or(cfg.Idle, 3)
	cfg.Max = cmp.Or(cfg.Max, 6)
	cfg.MaxIdleAge = cmp.Or(cfg.MaxIdleAge, 45*time.Minute)
	cfg.ReadyTimeout = cmp.Or(cfg.ReadyTimeout, 2*time.Minute)
	cfg.Wait = cmp.Or(cfg.Wait, 15*time.Second)
	cfg.Tick = cmp.Or(cfg.Tick, time.Second)
	return &Pool{
		kube:   k,
		cfg:    cfg,
		wake:   make(chan struct{}, 1),
		pods:   map[string]*podEntry{},
		owners: map[string]struct{}{},
		warned: map[string]time.Time{},
	}
}

// Run deletes all runner pods, then keeps the pool filled until ctx ends.
//
// Every API call is made from here, one step after the other. So a list always
// shows the result of all earlier calls, and a pod it lacks is really gone.
func (p *Pool) Run(ctx context.Context) error {
	tick := time.NewTicker(p.cfg.Tick)
	defer tick.Stop()
	for {
		p.expire()
		p.deletePods(ctx)
		if p.refresh(ctx) { // without a list nobody knows how many pods exist
			p.fill(ctx)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		case <-p.wake:
		}
	}
}

// Acquire claims a pod for owner, who may hold one at a time. It returns
// ErrBusy when none is free within the configured wait. The release function
// must be called; it gives the owner's slot back at once and has Run delete
// the pod, whatever happened to the caller's context.
func (p *Pool) Acquire(ctx context.Context, owner string) (Pod, func(), error) {
	if err := ctx.Err(); err != nil {
		return Pod{}, nil, err
	}
	w := &waiter{owner: owner, got: make(chan *podEntry, 1)}
	p.mu.Lock()
	p.waiters = append(p.waiters, w)
	p.dispatch()
	p.mu.Unlock()

	timer := time.NewTimer(p.cfg.Wait)
	defer timer.Stop()
	var e *podEntry
	err := ErrBusy
	select {
	case e = <-w.got:
	case <-timer.C:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if e == nil {
		p.mu.Lock()
		p.waiters = slices.DeleteFunc(p.waiters, func(o *waiter) bool { return o == w })
		p.mu.Unlock()
		select {
		case e = <-w.got: // a pod came at the last moment
		default:
			return Pod{}, nil, err
		}
	}
	release := sync.OnceFunc(func() { p.release(e, owner) })
	if err := ctx.Err(); err != nil {
		release()
		return Pod{}, nil, err
	}
	pod := e.Pod
	pod.Token = e.token
	return pod, release, nil
}

func (p *Pool) release(e *podEntry, owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e.state = stateDeleting
	delete(p.owners, owner)
	p.dispatch()
	p.poke()
}

// dispatch gives idle pods to the waiters, oldest first. A waiter whose owner
// holds a pod is passed over. The caller holds the lock.
func (p *Pool) dispatch() {
	p.waiters = slices.DeleteFunc(p.waiters, func(w *waiter) bool {
		if _, held := p.owners[w.owner]; held {
			return false
		}
		var oldest *podEntry
		for _, e := range p.pods {
			if e.state == stateIdle && (oldest == nil || e.born.Before(oldest.born)) {
				oldest = e
			}
		}
		if oldest == nil {
			return false
		}
		oldest.state = stateBusy
		p.owners[w.owner] = struct{}{}
		w.got <- oldest
		p.poke() // refill
		return true
	})
}

// WaitDeleted waits until all released pods are gone, or ctx ends. Run must
// still be running.
func (p *Pool) WaitDeleted(ctx context.Context) {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for p.count(stateDeleting) > 0 {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// poke makes Run start its next round now.
func (p *Pool) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// count returns the number of pods in one of the states.
func (p *Pool) count(states ...podState) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.pods {
		if slices.Contains(states, e.state) {
			n++
		}
	}
	return n
}

// expire gives up on pods that never got ready or have waited too long.
func (p *Pool) expire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.pods {
		unready := e.state == stateStarting && time.Since(e.since) >= p.cfg.ReadyTimeout
		old := e.state == stateIdle && time.Since(e.born) >= p.cfg.MaxIdleAge
		if unready {
			slog.Warn("sandbox.pool.pod_not_ready", "pod", e.Name)
		}
		if unready || old {
			e.state = stateDeleting
		}
	}
}

// deletePods asks for every deletion again until a list shows the pod gone.
func (p *Pool) deletePods(ctx context.Context) {
	p.mu.Lock()
	var names []string
	for name, e := range p.pods {
		if e.state == stateDeleting {
			names = append(names, name)
		}
	}
	p.mu.Unlock()

	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { errs[i] = p.kube.Delete(ctx, name) })
	}
	wg.Wait()
	p.warn(ctx, "delete", errors.Join(errs...))
}

// refresh updates the pool from the cluster and reports whether pods may be
// created now.
func (p *Pool) refresh(ctx context.Context) bool {
	pods, err := p.kube.List(ctx)
	if err != nil {
		p.warn(ctx, "list", err)
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	gotReady, failedStart, readyEnded := false, false, false
	exists := make(map[string]bool, len(pods))
	for _, pod := range pods {
		exists[pod.Name] = true
		e := p.pods[pod.Name]
		if e == nil {
			// Left by an earlier manager or by a Create whose answer was lost.
			// Otherwise a second manager is at work: the two delete each
			// other's pods, and nothing else would show it.
			if p.clean && p.createFailed.IsZero() && p.mayLog("unknown_pod") {
				slog.Warn("sandbox.pool.unknown_pod", "pod", pod.Name,
					"hint", "deleted; is a second manager running in this namespace?")
			}
			e = &podEntry{Pod: pod, state: stateDeleting}
			p.pods[pod.Name] = e
			p.poke()
			failedStart = failedStart || p.clean
		}
		if e.state != stateStarting && e.state != stateIdle {
			continue
		}
		e.Pod = pod
		switch {
		case pod.Failed:
			e.state = stateDeleting
			p.poke()
			failedStart = failedStart || !e.wasReady
			readyEnded = readyEnded || e.wasReady
			if p.mayLog("pod") {
				slog.Warn("sandbox.pool.pod_failed", "pod", pod.Name, "was_ready", e.wasReady,
					"phase", pod.Phase, "reason", pod.Reason)
			}
		case pod.Ready:
			gotReady = gotReady || e.state == stateStarting
			e.state, e.wasReady = stateIdle, true
		case e.state == stateIdle:
			e.state, e.since = stateStarting, now
		}
	}
	for name, e := range p.pods {
		// A busy pod stays until its release, which ends the owner's slot.
		if !exists[name] && e.state != stateBusy {
			if e.state != stateDeleting {
				failedStart = failedStart || !e.wasReady
				readyEnded = readyEnded || e.wasReady
			}
			delete(p.pods, name)
		}
	}
	if now.Sub(p.createFailed) >= lostCreateTime {
		p.createFailed = time.Time{}
	}
	if gotReady {
		p.backoff, p.createAfter = 0, time.Time{}
	}
	if failedStart {
		p.backOff()
	}
	if readyEnded && !now.Before(p.replaceAfter) {
		p.replaceAfter = now.Add(minBackoff)
	}
	p.dispatch()
	if len(pods) == 0 {
		p.clean = true
	}
	return p.clean
}

// backOff puts off the next creation. Failures during the wait belong to the
// same attempt and do not make it longer.
func (p *Pool) backOff() {
	now := time.Now()
	if now.Before(p.createAfter) {
		return
	}
	p.backoff = min(max(2*p.backoff, minBackoff), maxBackoff)
	p.createAfter = now.Add(p.backoff)
}

// fill creates the missing pods, unless it has to wait. It stops at the first
// error: the pod may exist all the same, which only the next list can tell.
func (p *Pool) fill(ctx context.Context) {
	if now := time.Now(); now.Before(p.createAfter) || now.Before(p.replaceAfter) {
		return
	}
	for p.count(stateStarting, stateIdle) < p.cfg.Idle &&
		p.count(stateStarting, stateIdle, stateBusy, stateDeleting) < p.cfg.Max {
		// A token per pod: without a working NetworkPolicy, code in one pod
		// could otherwise claim an idle one and wait there for the next user.
		token := newToken()
		pod, err := p.kube.Create(ctx, hashToken(token))
		if err != nil {
			p.warn(ctx, "create", err)
			p.createFailed = time.Now()
			p.backOff()
			return
		}
		now := time.Now()
		p.mu.Lock()
		p.pods[pod.Name] = &podEntry{Pod: pod, token: token, state: stateStarting, born: now, since: now}
		p.mu.Unlock()
	}
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

// hashToken returns what the runner gets as SANDBOX_TOKEN_SHA256.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// mayLog allows one log line a minute per kind of failure.
func (p *Pool) mayLog(kind string) bool {
	if time.Since(p.warned[kind]) < time.Minute {
		return false
	}
	p.warned[kind] = time.Now()
	return true
}

// warn logs a failed operation.
func (p *Pool) warn(ctx context.Context, op string, err error) {
	if err == nil || ctx.Err() != nil || !p.mayLog(op) {
		return
	}
	slog.Warn("sandbox.pool.kube_failed", "op", op, "error", err)
}
