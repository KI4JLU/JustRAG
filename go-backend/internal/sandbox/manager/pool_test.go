//nolint:thelper // the poolTest callbacks are test bodies, not helpers
package manager

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// fakeKube is a cluster in memory. Pods are ready as soon as they exist.
type fakeKube struct {
	mu          sync.Mutex
	pods        map[string]Pod
	gone        map[string]time.Time // when a pod being deleted disappears
	terminate   time.Duration        // how long a deleted pod still exists
	ip          string               // of every pod, default: one each
	neverReady  bool
	endAtOnce   bool // new pods end before they are ready
	loseAnswer  int  // how many Creates make the pod but fail
	createErrs  int  // how many Creates fail from now on
	listErr     error
	deleteErr   error
	created     []string
	hashes      map[string]string // token hash by pod name
	deleted     []string
	maxExisting int
}

func newFakeKube(existing ...string) *fakeKube {
	k := &fakeKube{pods: map[string]Pod{}, gone: map[string]time.Time{}, hashes: map[string]string{}}
	for _, name := range existing {
		k.pods[name] = Pod{Name: name, IP: "10.0.0.99", Ready: true}
	}
	return k
}

func (k *fakeKube) reap() {
	for name, at := range k.gone {
		if !time.Now().Before(at) {
			delete(k.pods, name)
			delete(k.gone, name)
		}
	}
}

func (k *fakeKube) List(context.Context) ([]Pod, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.listErr != nil {
		return nil, k.listErr
	}
	k.reap()
	var pods []Pod
	for _, p := range k.pods {
		pods = append(pods, p)
	}
	return pods, nil
}

func (k *fakeKube) Create(_ context.Context, tokenSHA256 string) (Pod, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.reap()
	if k.createErrs > 0 {
		k.createErrs--
		return Pod{}, errors.New("create failed")
	}
	n := len(k.created) + 1
	p := Pod{Name: fmt.Sprintf("pod-%d", n), Created: time.Now()}
	k.created = append(k.created, p.Name)
	k.hashes[p.Name] = tokenSHA256
	stored := p
	if !k.neverReady {
		stored.Ready, stored.IP = true, cmp.Or(k.ip, fmt.Sprintf("10.0.0.%d", n))
	}
	if k.endAtOnce {
		stored = Pod{Name: p.Name, Failed: true, Phase: "Failed", Reason: "Error (exit code 127)"}
	}
	k.pods[p.Name] = stored
	k.maxExisting = max(k.maxExisting, len(k.pods))
	if k.loseAnswer > 0 {
		k.loseAnswer--
		return Pod{}, errors.New("answer lost")
	}
	return p, nil
}

func (k *fakeKube) Delete(_ context.Context, name string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.deleteErr != nil {
		return k.deleteErr
	}
	if _, ok := k.pods[name]; !ok {
		return nil
	}
	if !slices.Contains(k.deleted, name) {
		k.deleted = append(k.deleted, name)
		k.gone[name] = time.Now().Add(k.terminate)
	}
	k.reap()
	return nil
}

func (k *fakeKube) set(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f()
}

func (k *fakeKube) counts() (created, deleted, existing int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.reap()
	return len(k.created), len(k.deleted), len(k.pods)
}

func (k *fakeKube) wasDeleted(name string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Contains(k.deleted, name)
}

// poolTest runs f in a bubble with fake time and a running pool.
func poolTest(t *testing.T, k *fakeKube, f func(t *testing.T, p *Pool)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		p := NewPool(k, PoolConfig{})
		done := make(chan error, 1)
		go func() { done <- p.Run(ctx) }()
		f(t, p)
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run = %v, want context.Canceled", err)
		}
	})
}

// settle lets the pool work for d.
func settle(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func wantIdle(t *testing.T, p *Pool, want int) {
	t.Helper()
	if got := p.count(stateIdle); got != want {
		t.Fatalf("idle pods = %d, want %d", got, want)
	}
}

// wantNobody checks that no owner slot and no queue entry is left behind.
func wantNobody(t *testing.T, p *Pool) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.owners) != 0 || len(p.waiters) != 0 {
		t.Fatalf("left behind: %d owners, %d waiters", len(p.owners), len(p.waiters))
	}
}

func mustAcquire(t *testing.T, p *Pool, owner string) (Pod, func()) {
	t.Helper()
	pod, release, err := p.Acquire(t.Context(), owner)
	if err != nil {
		t.Fatalf("Acquire(%s): %v", owner, err)
	}
	return pod, release
}

func TestStartDeletesOldPods(t *testing.T) {
	k := newFakeKube("old-1", "old-2")
	k.terminate = 5 * time.Second
	poolTest(t, k, func(t *testing.T, p *Pool) {
		settle(3 * time.Second)
		if created, deleted, _ := k.counts(); created != 0 || deleted != 2 {
			t.Fatalf("while old pods exist: created %d, deleted %d; want 0, 2", created, deleted)
		}
		settle(10 * time.Second)
		if created, deleted, existing := k.counts(); created != 3 || deleted != 2 || existing != 3 {
			t.Fatalf("created %d, deleted %d, existing %d; want 3, 2, 3", created, deleted, existing)
		}
		wantIdle(t, p, 3)
	})
}

func TestAcquireDeletesAfterRelease(t *testing.T) {
	k := newFakeKube()
	k.terminate = 3 * time.Second
	poolTest(t, k, func(t *testing.T, p *Pool) {
		seen := map[string]bool{}
		for i := range 20 {
			pod, release := mustAcquire(t, p, fmt.Sprint("owner-", i))
			if seen[pod.Name] {
				t.Fatalf("%s was handed out twice", pod.Name)
			}
			seen[pod.Name] = true
			if len(pod.Token) != 64 || seen[pod.Token] {
				t.Fatal("the pod has no token of its own")
			}
			seen[pod.Token] = true
			k.set(func() {
				if k.hashes[pod.Name] != hashToken(pod.Token) {
					t.Error("the pod was created with the hash of another token")
				}
			})
			if pod.IP == "" {
				t.Fatal("pod without an IP")
			}
			release()
			release() // must be harmless
			synctest.Wait()
			if !k.wasDeleted(pod.Name) {
				t.Fatalf("%s was not deleted on release", pod.Name)
			}
		}
		settle(10 * time.Second)
		wantIdle(t, p, 3)
		if _, _, existing := k.counts(); existing != 3 {
			t.Fatalf("existing pods = %d, want 3", existing)
		}
	})
}

func TestReleaseRetriesDelete(t *testing.T) {
	k := newFakeKube()
	poolTest(t, k, func(t *testing.T, p *Pool) {
		pod, release := mustAcquire(t, p, "a")
		k.set(func() { k.deleteErr = errors.New("api down"); k.listErr = k.deleteErr })
		release()
		settle(time.Minute)
		if k.wasDeleted(pod.Name) {
			t.Fatal("the fake should have refused the delete")
		}
		// Deleting must not depend on a working list.
		k.set(func() { k.deleteErr = nil })
		settle(2 * time.Second)
		if !k.wasDeleted(pod.Name) {
			t.Fatal("delete was not retried")
		}
	})
}

func TestMaxPods(t *testing.T) {
	k := newFakeKube()
	k.terminate = 20 * time.Second
	poolTest(t, k, func(t *testing.T, p *Pool) {
		type result struct {
			release func()
			err     error
		}
		results := make(chan result, 7)
		for i := range 7 {
			go func() {
				_, release, err := p.Acquire(t.Context(), fmt.Sprint("owner-", i))
				results <- result{release, err}
			}()
		}
		var releases []func()
		busy := 0
		for range 7 {
			r := <-results
			switch {
			case r.err == nil:
				releases = append(releases, r.release)
			case errors.Is(r.err, ErrBusy):
				busy++
			default:
				t.Fatal(r.err)
			}
		}
		if len(releases) != 6 || busy != 1 {
			t.Fatalf("got %d pods and %d busy, want 6 and 1", len(releases), busy)
		}
		for _, release := range releases {
			release()
		}
		// Terminating pods still use memory on the node: they count.
		settle(10 * time.Second)
		if created, _, _ := k.counts(); created != 6 {
			t.Fatalf("created %d pods while 6 were terminating", created)
		}
		settle(30 * time.Second)
		wantIdle(t, p, 3)
		k.set(func() {
			if k.maxExisting != 6 {
				t.Errorf("at most %d pods existed, want 6", k.maxExisting)
			}
		})
	})
}

func TestOnePerOwner(t *testing.T) {
	poolTest(t, newFakeKube(), func(t *testing.T, p *Pool) {
		_, release := mustAcquire(t, p, "a")
		start := time.Now()
		if _, _, err := p.Acquire(t.Context(), "a"); !errors.Is(err, ErrBusy) {
			t.Fatalf("second Acquire = %v, want ErrBusy", err)
		}
		if waited := time.Since(start); waited != 15*time.Second {
			t.Fatalf("waited %v, want 15s", waited)
		}
		// The owner's queue must not hold up anybody else.
		time.AfterFunc(5*time.Second, release)
		got := make(chan func(), 1)
		start = time.Now()
		go func() {
			_, release, err := p.Acquire(t.Context(), "a")
			if err != nil {
				t.Errorf("Acquire after the release: %v", err)
				release = func() {}
			}
			got <- release
		}()
		synctest.Wait()
		_, releaseB := mustAcquire(t, p, "b")
		if time.Since(start) != 0 {
			t.Fatal("another owner had to wait")
		}
		releaseA := <-got
		if waited := time.Since(start); waited != 5*time.Second {
			t.Fatalf("waited %v, want 5s (until the release)", waited)
		}
		releaseA()
		releaseB()
		wantNobody(t, p)
	})
}

func TestAcquireCancelled(t *testing.T) {
	k := newFakeKube()
	k.listErr = errors.New("api down")
	poolTest(t, k, func(t *testing.T, p *Pool) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, _, err := p.Acquire(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Acquire = %v, want the context's error", err)
		}
		k.set(func() { k.listErr = nil })
		settle(3 * time.Second)
		wantIdle(t, p, 3)
		// A dead caller costs no pod.
		if _, _, err := p.Acquire(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Acquire = %v, want the context's error", err)
		}
		wantIdle(t, p, 3)
		wantNobody(t, p)
	})
}

func TestKubeDown(t *testing.T) {
	t.Run("create fails", func(t *testing.T) {
		k := newFakeKube()
		k.createErrs = 20
		poolTest(t, k, func(t *testing.T, p *Pool) {
			if _, _, err := p.Acquire(t.Context(), "a"); !errors.Is(err, ErrBusy) {
				t.Fatalf("Acquire = %v, want ErrBusy", err)
			}
			settle(30 * time.Minute) // the last attempts are 2 min apart
			wantIdle(t, p, 3)
		})
	})
	t.Run("pods never ready", func(t *testing.T) {
		k := newFakeKube()
		k.neverReady = true
		poolTest(t, k, func(t *testing.T, p *Pool) {
			settle(119 * time.Second)
			if created, deleted, _ := k.counts(); created != 3 || deleted != 0 {
				t.Fatalf("created %d, deleted %d; want 3, 0", created, deleted)
			}
			k.set(func() { k.neverReady = false })
			settle(5 * time.Second)
			if created, deleted, existing := k.counts(); created != 6 || deleted != 3 || existing != 3 {
				t.Fatalf("created %d, deleted %d, existing %d; want 6, 3, 3", created, deleted, existing)
			}
			wantIdle(t, p, 3)
		})
	})
	t.Run("list fails", func(t *testing.T) {
		k := newFakeKube()
		poolTest(t, k, func(t *testing.T, p *Pool) {
			settle(2 * time.Second)
			k.set(func() { k.listErr = errors.New("api down") })
			for i := range 3 { // warm pods are still good
				mustAcquire(t, p, fmt.Sprint("owner-", i))
			}
			settle(30 * time.Second)
			if created, _, _ := k.counts(); created != 3 {
				t.Fatalf("created %d pods without knowing what exists", created)
			}
			k.set(func() { k.listErr = nil })
			settle(3 * time.Second)
			wantIdle(t, p, 3)
		})
	})
	t.Run("create answer lost", func(t *testing.T) {
		k := newFakeKube()
		k.loseAnswer = 1
		poolTest(t, k, func(t *testing.T, p *Pool) {
			settle(5 * time.Second)
			wantIdle(t, p, 3)
			if !k.wasDeleted("pod-1") {
				t.Fatal("the pod nobody knows was not deleted")
			}
			if _, _, existing := k.counts(); existing != 3 {
				t.Fatalf("existing pods = %d, want 3", existing)
			}
		})
	})
}

func TestIdleAge(t *testing.T) {
	k := newFakeKube()
	poolTest(t, k, func(t *testing.T, p *Pool) {
		settle(44 * time.Minute)
		if created, _, _ := k.counts(); created != 3 {
			t.Fatalf("created %d pods, want 3", created)
		}
		// Also without a working list: k8s ends the pods after an hour.
		k.set(func() { k.listErr = errors.New("api down") })
		settle(2 * time.Minute)
		if _, deleted, _ := k.counts(); deleted != 3 {
			t.Fatalf("deleted %d pods, want 3", deleted)
		}
		wantIdle(t, p, 0)
		k.set(func() { k.listErr = nil })
		settle(3 * time.Second)
		wantIdle(t, p, 3)
	})
}

func TestBrokenIdlePods(t *testing.T) {
	k := newFakeKube()
	poolTest(t, k, func(t *testing.T, p *Pool) {
		settle(2 * time.Second)
		k.set(func() {
			delete(k.pods, "pod-1")
			k.pods["pod-2"] = Pod{Name: "pod-2", IP: "10.0.0.2", Failed: true}
			k.pods["pod-3"] = Pod{Name: "pod-3", IP: "10.0.0.3"} // no longer ready
		})
		settle(5 * time.Second)
		if !k.wasDeleted("pod-2") {
			t.Fatal("the failed pod was not deleted")
		}
		if idle, starting := p.count(stateIdle), p.count(stateStarting); idle != 2 || starting != 1 {
			t.Fatalf("idle %d, starting %d; want 2, 1", idle, starting)
		}
		settle(2 * time.Minute)
		if !k.wasDeleted("pod-3") {
			t.Fatal("the unready pod was not replaced")
		}
		wantIdle(t, p, 3)
	})
}

// A broken image must not flood the cluster with new pods.
func TestCreateBackoff(t *testing.T) {
	for name, set := range map[string]func(k *fakeKube, broken bool){
		"pods end at once": func(k *fakeKube, broken bool) { k.endAtOnce = broken },
		"create answers lost": func(k *fakeKube, broken bool) {
			k.loseAnswer = 0
			if broken {
				k.loseAnswer = 1 << 30
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			k := newFakeKube()
			set(k, true)
			poolTest(t, k, func(t *testing.T, p *Pool) {
				settle(10 * time.Minute)
				// 1+2+4+...+64 s, then every 2 min: about 12 rounds of 3 pods.
				if created, _, _ := k.counts(); created < 5 || created > 40 {
					t.Errorf("created %d pods in 10 min, want 5 to 40", created)
				}
				k.set(func() { set(k, false) })
				settle(2*time.Minute + 5*time.Second)
				wantIdle(t, p, 3)

				// A used pod is replaced at once.
				before, _, _ := k.counts()
				_, release := mustAcquire(t, p, "a")
				synctest.Wait()
				if created, _, _ := k.counts(); created != before+1 {
					t.Errorf("created %d pods for a used one, want 1", created-before)
				}
				release()

				// The ready pods reset the backoff: the next failure costs 1 s.
				k.set(func() { k.createErrs = 1 })
				_, release = mustAcquire(t, p, "b")
				release()
				settle(4 * time.Second)
				wantIdle(t, p, 3)
			})
			if name == "pods end at once" {
				n := strings.Count(logs.String(), "sandbox.pool.pod_failed")
				if n < 1 || n > 12 || !strings.Contains(logs.String(), `phase=Failed reason="Error (exit code 127)"`) {
					t.Errorf("%d log lines about failed pods, want 1 to 12 with phase and reason:\n%s", n, logs)
				}
			}
		})
	}
}

// Pods that get ready and then end must not be replaced in an endless fast
// loop. The pause stays short: a lost node is no reason to wait for minutes.
func TestReadyPodEndsShortPause(t *testing.T) {
	k := newFakeKube()
	poolTest(t, k, func(t *testing.T, p *Pool) {
		settle(1500 * time.Millisecond)
		wantIdle(t, p, 3)
		k.set(func() { k.pods["pod-1"] = Pod{Name: "pod-1", Failed: true} })
		settle(600 * time.Millisecond) // the next tick
		if created, deleted, _ := k.counts(); created != 3 || deleted != 1 {
			t.Errorf("created %d, deleted %d; want 3, 1", created, deleted)
		}
		settle(time.Second)
		if created, _, _ := k.counts(); created != 4 {
			t.Errorf("created %d pods after the pause, want 4", created)
		}

		before, _, _ := k.counts()
		for range 120 { // a minute
			if p.count(stateIdle) == 3 { // else it would be a failed start
				k.set(func() {
					for name := range k.pods {
						k.pods[name] = Pod{Name: name, Failed: true}
					}
				})
			}
			settle(500 * time.Millisecond)
		}
		// 3 pods every 3 s. Without the pause it would be every second, with a
		// growing one about 20 in all.
		if created, _, _ := k.counts(); created-before < 50 || created-before > 70 {
			t.Errorf("created %d pods in a minute, want 50 to 70", created-before)
		}
		settle(3 * time.Second)
		wantIdle(t, p, 3)

		// A used pod is still replaced at once.
		before, _, _ = k.counts()
		_, release := mustAcquire(t, p, "a")
		synctest.Wait()
		release()
		synctest.Wait()
		if created, _, _ := k.counts(); created != before+1 {
			t.Errorf("created %d pods for a used one, want 1", created-before)
		}
	})
}

// Another pod that gets ready ends the backoff, but not this pause.
func TestReadyPodDoesNotEndPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for name, end := range map[string]func(k *fakeKube){
			"failed": func(k *fakeKube) { k.pods["pod-1"] = Pod{Name: "pod-1", Failed: true} },
			"gone":   func(k *fakeKube) { delete(k.pods, "pod-1") },
		} {
			k := newFakeKube()
			k.neverReady = true
			p := NewPool(k, PoolConfig{})
			round := func(change func(), want int) {
				t.Helper()
				k.set(change)
				if p.refresh(t.Context()) {
					p.fill(t.Context())
				}
				if created, _, _ := k.counts(); created != want {
					t.Fatalf("%s: created %d pods, want %d", name, created, want)
				}
			}
			ready := func(pod string) func() {
				return func() { k.pods[pod] = Pod{Name: pod, IP: "10.0.0.1", Ready: true} }
			}
			round(func() {}, 3)
			round(ready("pod-1"), 3)
			round(func() { end(k) }, 3)
			round(ready("pod-2"), 3)
			time.Sleep(minBackoff)
			round(func() {}, 4)
		}
	})
}

// Unknown pods are the only sign of a second manager in the namespace.
func TestUnknownPodWarning(t *testing.T) {
	const msg = "sandbox.pool.unknown_pod"
	t.Run("second manager", func(t *testing.T) {
		logs := captureLogs(t)
		k := newFakeKube("old-1") // expected at the start
		poolTest(t, k, func(t *testing.T, p *Pool) {
			settle(5 * time.Second)
			if strings.Contains(logs.String(), msg) {
				t.Errorf("warned about a pod of the earlier manager:\n%s", logs)
			}
			for i := range 10 {
				name := fmt.Sprint("foreign-", i)
				k.set(func() { k.pods[name] = Pod{Name: name, Ready: true, IP: "10.0.0.98"} })
				settle(5 * time.Second)
				if !k.wasDeleted(name) {
					t.Fatalf("%s was not deleted", name)
				}
			}
		})
		if n := strings.Count(logs.String(), msg); n != 1 {
			t.Errorf("%d warnings in 50 s, want 1:\n%s", n, logs)
		}
	})
	t.Run("failed create makes its pod later", func(t *testing.T) {
		logs := captureLogs(t)
		k := newFakeKube()
		k.createErrs = 1
		poolTest(t, k, func(t *testing.T, p *Pool) {
			settle(7 * time.Second)
			k.set(func() { k.pods["late"] = Pod{Name: "late"} })
			settle(2 * time.Second)
			if !k.wasDeleted("late") || strings.Contains(logs.String(), msg) {
				t.Errorf("deleted %v, log:\n%s", k.wasDeleted("late"), logs)
			}
		})
	})
	for name, outage := range map[string]time.Duration{
		"create answer lost":                 0,
		"create answer lost, then list down": time.Minute,
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			k := newFakeKube()
			poolTest(t, k, func(t *testing.T, p *Pool) {
				settle(1500 * time.Millisecond)
				k.set(func() { k.loseAnswer = 1 })
				_, release := mustAcquire(t, p, "a")
				synctest.Wait()
				if outage > 0 {
					k.set(func() { k.listErr = errors.New("api down") })
					settle(outage)
					k.set(func() { k.listErr = nil })
				}
				release()
				settle(5 * time.Second)
				if !k.wasDeleted("pod-4") {
					t.Fatal("the pod nobody knows was not deleted")
				}
				if strings.Contains(logs.String(), msg) {
					t.Errorf("warned about an own pod:\n%s", logs)
				}
				// The excuse does not last.
				settle(time.Minute)
				k.set(func() { k.pods["foreign"] = Pod{Name: "foreign"} })
				settle(2 * time.Second)
				if !strings.Contains(logs.String(), msg) {
					t.Error("no warning about a foreign pod later on")
				}
			})
		})
	}
}

func TestWaitDeleted(t *testing.T) {
	k := newFakeKube()
	k.terminate = 3 * time.Second
	poolTest(t, k, func(t *testing.T, p *Pool) {
		pod, release := mustAcquire(t, p, "a")
		release()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := time.Now()
		p.WaitDeleted(ctx)
		if !k.wasDeleted(pod.Name) || p.count(stateDeleting) != 0 || time.Since(start) > 5*time.Second {
			t.Errorf("returned after %v with %d pods left", time.Since(start), p.count(stateDeleting))
		}
		k.set(func() { k.deleteErr = errors.New("api down") })
		_, release = mustAcquire(t, p, "a")
		release()
		ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		p.WaitDeleted(ctx) // must give up
	})
}

// logBuffer collects log lines from several goroutines.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(b)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func captureLogs(t *testing.T) *logBuffer {
	t.Helper()
	old, l := slog.Default(), &logBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(l, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return l
}
