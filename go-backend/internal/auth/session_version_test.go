package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeVersions is a SessionVersionStore over a map; it counts reads and can
// fail or block them.
type fakeVersions struct {
	mu       sync.Mutex
	versions map[string]int64
	err      error
	reads    atomic.Int64
	// gate, when set, blocks each read until it is closed; started receives
	// one value per read that reached the gate.
	gate    chan struct{}
	started chan struct{}
}

func (f *fakeVersions) set(id string, v int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.versions[id] = v
}

// SessionVersion reads the value first, then waits at the gate: a blocked
// read returns what the row held when it began.
func (f *fakeVersions) SessionVersion(_ context.Context, id string) (int64, bool, error) {
	f.reads.Add(1)
	f.mu.Lock()
	v, ok := f.versions[id]
	err := f.err
	f.mu.Unlock()
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.gate != nil {
		<-f.gate
	}
	if err != nil {
		return 0, false, err
	}
	return v, ok, nil
}

func newFake() *fakeVersions { return &fakeVersions{versions: map[string]int64{}} }

// TestSessionVersions_CutoffDecidesFreshness. Oracle: the type's contract —
// an entry serves callers who saw the cutoff it was read under, or none; any
// other cutoff (a revocation in another process, whatever that process's
// clock said) forces a read, whose result then serves that cutoff.
func TestSessionVersions_CutoffDecidesFreshness(t *testing.T) {
	ctx := context.Background()
	store := newFake()
	store.set("u", 1)
	s := NewSessionVersions(store)

	for i, tc := range []struct {
		cutoff    int64
		set       int64 // the row's generation before the call; 0 = unchanged
		want      int64
		wantReads int64
	}{
		{cutoff: 0, want: 1, wantReads: 1},
		{cutoff: 0, want: 1, wantReads: 1},            // cached
		{cutoff: 1000, set: 2, want: 2, wantReads: 2}, // new cutoff: re-read sees the bump
		{cutoff: 1000, want: 2, wantReads: 2},         // cached under that cutoff
		{cutoff: 0, want: 2, wantReads: 2},            // an evicted cutoff is served until the TTL
		{cutoff: 500, set: 3, want: 3, wantReads: 3},  // a numerically older cutoff (clock skew) is still new
	} {
		if tc.set != 0 {
			store.set("u", tc.set)
		}
		v, found, err := s.Current(ctx, "u", tc.cutoff)
		if err != nil || !found || v != tc.want || store.reads.Load() != tc.wantReads {
			t.Fatalf("step %d: got %d, %v, %v, reads %d; want %d, true, nil, reads %d",
				i, v, found, err, store.reads.Load(), tc.want, tc.wantReads)
		}
	}
}

// TestSessionVersions_ForgetAndTTL. Oracle: Forget (a revocation in this
// process) and expiry each force the next call to read the store.
func TestSessionVersions_ForgetAndTTL(t *testing.T) {
	ctx := context.Background()
	store := newFake()
	store.set("u", 1)
	s := NewSessionVersions(store)
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }

	if v, _, _ := s.Current(ctx, "u", 0); v != 1 {
		t.Fatalf("v = %d, want 1", v)
	}
	store.set("u", 2)
	s.Forget("u")
	if v, _, _ := s.Current(ctx, "u", 0); v != 2 || store.reads.Load() != 2 {
		t.Fatalf("after Forget v = %d, reads %d; want 2, 2", v, store.reads.Load())
	}
	store.set("u", 3)
	now = now.Add(sessionVersionTTL)
	if v, _, _ := s.Current(ctx, "u", 0); v != 3 || store.reads.Load() != 3 {
		t.Fatalf("after TTL v = %d, reads %d; want 3, 3", v, store.reads.Load())
	}
}

// TestSessionVersions_Missing. Oracle: a deleted user reads as found=false,
// never as an error and never as generation 0 being valid.
func TestSessionVersions_Missing(t *testing.T) {
	s := NewSessionVersions(newFake())
	v, found, err := s.Current(context.Background(), "gone", 0)
	if err != nil || found || v != 0 {
		t.Fatalf("got %d, %v, %v; want 0, false, nil", v, found, err)
	}
}

// TestSessionVersions_FailureCachedBriefly. Oracle: a failed read fails the
// caller (fail closed), the failure is served from the cache for failTTL so
// a broken database is not hit by every request, then the store is asked
// again.
func TestSessionVersions_FailureCachedBriefly(t *testing.T) {
	ctx := context.Background()
	store := newFake()
	store.set("u", 1)
	store.err = errors.New("db down")
	s := NewSessionVersions(store)
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }

	if _, _, err := s.Current(ctx, "u", 0); err == nil {
		t.Fatal("want the read error")
	}
	if _, _, err := s.Current(ctx, "u", 0); !errors.Is(err, ErrSessionVersionUnavailable) || store.reads.Load() != 1 {
		t.Fatalf("cached failure: err %v, reads %d; want ErrSessionVersionUnavailable, 1", err, store.reads.Load())
	}
	store.err = nil
	now = now.Add(sessionVersionFailTTL)
	if v, found, err := s.Current(ctx, "u", 0); err != nil || !found || v != 1 {
		t.Fatalf("after failTTL: %d, %v, %v; want 1, true, nil", v, found, err)
	}
}

// TestSessionVersions_Bounded. Oracle: never more than maxEntries users are
// kept; the least recently used goes first.
func TestSessionVersions_Bounded(t *testing.T) {
	ctx := context.Background()
	store := newFake()
	s := NewSessionVersions(store)
	s.maxEntries = 3
	for i := range 5 {
		id := fmt.Sprint("u", i)
		store.set(id, int64(i))
		if _, _, err := s.Current(ctx, id, 0); err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			// Touch u0 so u1 is the least recently used.
			if _, _, err := s.Current(ctx, "u0", 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(s.entries) != 3 || s.order.Len() != 3 {
		t.Fatalf("entries %d, list %d; want 3", len(s.entries), s.order.Len())
	}
	for _, id := range []string{"u0", "u3", "u4"} {
		if _, ok := s.entries[id]; !ok {
			t.Errorf("%s evicted, want kept", id)
		}
	}
}

// TestSessionVersions_CollapsesMisses. Oracle: concurrent misses for one
// user share one store read.
func TestSessionVersions_CollapsesMisses(t *testing.T) {
	store := newFake()
	store.set("u", 4)
	store.gate = make(chan struct{})
	store.started = make(chan struct{}, 16)
	s := NewSessionVersions(store)

	const n = 8
	var wg sync.WaitGroup
	results := make([]int64, n)
	for i := range n {
		wg.Go(func() {
			results[i], _, _ = s.Current(context.Background(), "u", 0)
		})
	}
	<-store.started
	// Give the other callers time to join the read before releasing it.
	time.Sleep(50 * time.Millisecond)
	close(store.gate)
	wg.Wait()
	if store.reads.Load() != 1 {
		t.Errorf("reads = %d, want 1", store.reads.Load())
	}
	for i, v := range results {
		if v != 4 {
			t.Errorf("caller %d got %d, want 4", i, v)
		}
	}
}

// TestSessionVersions_ForgetDuringRead. Oracle: a read that began before a
// Forget may have seen the old generation — its result is not cached, and a
// caller after the Forget does not join it but reads again.
func TestSessionVersions_ForgetDuringRead(t *testing.T) {
	store := newFake()
	store.set("u", 1)
	store.gate = make(chan struct{})
	store.started = make(chan struct{}, 4)
	s := NewSessionVersions(store)

	done := make(chan int64)
	go func() {
		v, _, _ := s.Current(context.Background(), "u", 0)
		done <- v
	}()
	<-store.started // the first read has seen generation 1
	store.set("u", 2)
	s.Forget("u")

	second := make(chan int64)
	go func() {
		v, _, _ := s.Current(context.Background(), "u", 0)
		second <- v
	}()
	<-store.started // the second caller started its own read
	close(store.gate)
	if v := <-done; v != 1 {
		t.Errorf("caller before Forget got %d, want 1 (its read began first)", v)
	}
	if v := <-second; v != 2 {
		t.Errorf("caller after Forget got %d, want 2", v)
	}
	if store.reads.Load() != 2 {
		t.Errorf("reads = %d, want 2", store.reads.Load())
	}
	// Nothing stale was cached: the next call is served the new generation.
	if v, _, _ := s.Current(context.Background(), "u", 0); v != 2 {
		t.Errorf("cached v = %d, want 2", v)
	}
}

// TestSessionVersions_CallerCancel. Oracle: a caller whose context ends gets
// its error without waiting for the shared read.
func TestSessionVersions_CallerCancel(t *testing.T) {
	store := newFake()
	store.gate = make(chan struct{})
	defer close(store.gate)
	s := NewSessionVersions(store)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.Current(ctx, "u", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// seqVersions returns its values in order, the last one from then on; a
// negative value reads as "no session". With gate set, the first read waits
// for it after signalling started.
type seqVersions struct {
	mu      sync.Mutex
	vals    []int64
	reads   int
	gate    chan struct{}
	started chan struct{}
}

func (q *seqVersions) SessionVersion(context.Context, string) (int64, bool, error) {
	q.mu.Lock()
	v := q.vals[min(q.reads, len(q.vals)-1)]
	first := q.reads == 0
	q.reads++
	q.mu.Unlock()
	if first && q.gate != nil {
		q.started <- struct{}{}
		<-q.gate
	}
	if v < 0 {
		return 0, false, nil
	}
	return v, true, nil
}

func (q *seqVersions) count() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.reads
}

// TestSessionVersions_Matches. Oracle: Matches' contract for a lone caller —
// a cached generation that disagrees with the token in either direction is
// re-read before the answer; a read this caller started alone is final; the
// answer is the row's generation.
func TestSessionVersions_Matches(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		vals      []int64 // what successive reads return
		warm      bool    // a first Current call caches vals[0]
		want      int64
		match     bool
		wantReads int
	}{
		{name: "cached match", vals: []int64{2}, warm: true, want: 2, match: true, wantReads: 1},
		{name: "cache older than token, row caught up", vals: []int64{0, 1}, warm: true, want: 1, match: true, wantReads: 2},
		{name: "cache newer than token, re-read confirms", vals: []int64{3, 3}, warm: true, want: 2, match: false, wantReads: 2},
		{name: "cached no-session, re-enabled since", vals: []int64{-1, 1}, warm: true, want: 1, match: true, wantReads: 2},
		{name: "own read older than token is final", vals: []int64{0, 1}, want: 1, match: false, wantReads: 1},
		{name: "token from the future stays refused", vals: []int64{1}, want: 5, match: false, wantReads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &seqVersions{vals: tc.vals}
			s := NewSessionVersions(store)
			if tc.warm {
				if _, _, err := s.Current(ctx, "u", 0); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.Matches(ctx, "u", 0, tc.want)
			if err != nil || got != tc.match {
				t.Fatalf("Matches = %v, %v; want %v", got, err, tc.match)
			}
			if store.count() != tc.wantReads {
				t.Errorf("reads = %d, want %d", store.count(), tc.wantReads)
			}
		})
	}
}

// TestSessionVersions_MatchesRetriesSharedRead. Oracle: a shared read may
// have begun before the change the token was issued after — when it says
// "no session" (a re-enable since) or an older generation, each caller that
// shared it reads once more on its own, and the newer token matches.
func TestSessionVersions_MatchesRetriesSharedRead(t *testing.T) {
	for _, first := range []int64{-1, 0} {
		t.Run(fmt.Sprint("shared read says ", first), func(t *testing.T) {
			store := &seqVersions{vals: []int64{first, 1}, gate: make(chan struct{}), started: make(chan struct{}, 1)}
			s := NewSessionVersions(store)
			results := make([]bool, 2)
			var wg sync.WaitGroup
			for i := range 2 {
				wg.Go(func() {
					results[i], _ = s.Matches(context.Background(), "u", 0, 1)
				})
			}
			<-store.started
			time.Sleep(50 * time.Millisecond) // let the second caller join
			close(store.gate)
			wg.Wait()
			for i, ok := range results {
				if !ok {
					t.Errorf("caller %d refused the newer token", i)
				}
			}
		})
	}
}

// TestSessionVersions_Monotonic. Oracle: generations only grow — a read
// that began before the cached one does not replace it, and a cached
// generation is never lowered by a read that saw less.
func TestSessionVersions_Monotonic(t *testing.T) {
	s := NewSessionVersions(newFake())
	t0 := time.Unix(1000, 0)
	s.now = func() time.Time { return t0.Add(time.Second) }
	s.put(sessionVersionEntry{userID: "u", version: 5, found: true, started: t0.Add(time.Second)}, 0)
	s.put(sessionVersionEntry{userID: "u", version: 4, found: true, started: t0}, 0) // began earlier
	if e, _ := s.lookup("u", 0); e == nil || e.version != 5 {
		t.Fatalf("after an earlier read: %+v, want 5", e)
	}
	s.put(sessionVersionEntry{userID: "u", version: 3, found: true, started: t0.Add(2 * time.Second)}, 0)
	if e, _ := s.lookup("u", 0); e == nil || e.version != 5 {
		t.Fatalf("after a lower later read: %+v, want 5 kept", e)
	}
	// The TTL counts from the read's start.
	s.put(sessionVersionEntry{userID: "v", version: 1, found: true, started: t0.Add(-sessionVersionTTL)}, 0)
	if _, ok := s.lookup("v", 0); ok {
		t.Error("an entry whose read began a TTL ago is still served")
	}
}

// TestSessionVersions_ObserveCutoff. Oracle: an entry read under one cutoff
// is dropped when a caller sees another one, and a read begun before the
// drop is not cached.
func TestSessionVersions_ObserveCutoff(t *testing.T) {
	ctx := context.Background()
	store := newFake()
	store.set("u", 1)
	s := NewSessionVersions(store)
	if _, _, err := s.Current(ctx, "u", 100); err != nil {
		t.Fatal(err)
	}
	s.ObserveCutoff("u", 100)
	if _, ok := s.entries["u"]; !ok {
		t.Fatal("same cutoff dropped the entry")
	}
	s.ObserveCutoff("u", 0)
	if _, ok := s.entries["u"]; !ok {
		t.Fatal("an unknown cutoff dropped the entry")
	}
	epoch := s.epoch.Load()
	s.ObserveCutoff("u", 200)
	if _, ok := s.entries["u"]; ok {
		t.Error("a new cutoff kept the entry")
	}
	s.put(sessionVersionEntry{userID: "u", version: 1, found: true, started: time.Now()}, epoch)
	if _, ok := s.entries["u"]; ok {
		t.Error("a read begun before the drop was cached")
	}
}
