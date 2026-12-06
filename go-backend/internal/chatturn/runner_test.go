package chatturn

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/requestid"
	"github.com/justrag/go-backend/internal/safego"
)

type settings map[string]string

func (s settings) GetSiteConfigValue(_ context.Context, key string) (*string, error) {
	if value, ok := s[key]; ok {
		return &value, nil
	}
	return nil, nil
}

type runnerFake struct {
	admitFn      func(Admission, int, time.Duration) (Snapshot, lease, error)
	checkpointFn func(lease, progress) (bool, error)
	finishPostFn func(lease, progress, AnswerWriter) error
	settled      chan settledTurn
	swept        []string
}

type settledTurn struct {
	owner lease
	progress
	ending
}

func (*runnerFake) preflight(context.Context, string, string, string, int) (Snapshot, error) {
	return Snapshot{}, nil
}

func (f *runnerFake) admit(_ context.Context, in Admission, limit int, runtime time.Duration) (Snapshot, lease, error) {
	if f.admitFn != nil {
		return f.admitFn(in, limit, runtime)
	}
	started := time.Now()
	return Snapshot{ID: "turn", StartedAt: started, DeadlineAt: started.Add(runtime)}, lease{id: "turn", token: "owner"}, nil
}

func (f *runnerFake) checkpoint(_ context.Context, owner lease, p progress) (bool, error) {
	if f.checkpointFn != nil {
		return f.checkpointFn(owner, p)
	}
	return false, nil
}

func (f *runnerFake) settle(_ context.Context, owner lease, p progress, end ending) (Status, error) {
	f.settled <- settledTurn{owner: owner, progress: p, ending: end}
	return end.status, nil
}

func (*runnerFake) cancel(context.Context, string, string, string) (cancelState, error) {
	return cancelState{}, nil
}

func (f *runnerFake) sweep(context.Context) ([]StateChange, error) {
	changes := make([]StateChange, 0, len(f.swept))
	for _, id := range f.swept {
		changes = append(changes, StateChange{TurnID: id})
	}
	return changes, nil
}

func (*runnerFake) notifyChanges(context.Context, []StateChange) {}

func (f *runnerFake) promote(context.Context, lease, time.Duration) (time.Time, error) {
	return time.Now().Add(time.Minute), nil
}

func (f *runnerFake) finishPost(_ context.Context, owner lease, p progress, write AnswerWriter) error {
	if f.finishPostFn != nil {
		return f.finishPostFn(owner, p, write)
	}
	return nil
}

type relayFake struct {
	mu        sync.Mutex
	refreshed []string
}

func (*relayFake) append(context.Context, string, []frame) error { return nil }

func (f *relayFake) refresh(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshed = append(f.refreshed, id)
	return nil
}

func (*relayFake) listen(ctx context.Context, _ func(string)) { <-ctx.Done() }

func admission() Admission {
	return Admission{UserID: "user", ChatID: "chat", ClientRequestID: "request", Kind: RAG,
		InsertQuestion: func(context.Context, pgx.Tx, string) (string, error) { return "question", nil },
	}
}

func getWithin[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for runner")
		var unused T
		return unused
	}
}

func TestRunnerAdmissionDecisions(t *testing.T) {
	// Oracle: settings reach the store once and only a new admission starts
	// work. Busy and user-cap errors retain their typed identity.
	busy, limit := &BusyError{TurnID: "running-id"}, &LimitError{}
	for _, tc := range []struct {
		name    string
		enabled string
		kind    Kind
		want    error
		new     bool
	}{
		{name: "off", enabled: "false", kind: RAG, want: ErrDisabled},
		{name: "new", enabled: "true", kind: Agent, new: true},
		{name: "dedupe", enabled: "true", kind: RAG},
		{name: "chat busy", enabled: "true", kind: RAG, want: busy},
		{name: "user cap", enabled: "true", kind: RAG, want: limit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			work := make(chan struct{}, 1)
			store := &runnerFake{settled: make(chan settledTurn, 1)}
			store.admitFn = func(in Admission, limit int, runtime time.Duration) (Snapshot, lease, error) {
				calls++
				require.Equal(t, tc.kind, in.Kind)
				require.Equal(t, 3, limit)
				if in.Kind == Agent {
					require.Equal(t, 1200*time.Second, runtime)
				} else {
					require.Equal(t, 42*time.Second, runtime)
				}
				if tc.want != nil {
					return Snapshot{}, lease{}, tc.want
				}
				started := time.Now()
				turn := Snapshot{ID: "turn", StartedAt: started, DeadlineAt: started.Add(runtime)}
				if tc.new {
					return turn, lease{id: "turn", token: "owner"}, nil
				}
				return turn, lease{}, nil
			}
			r := NewRunner(t.Context(), store, &relayFake{}, settings{
				"chat_async_turns_enabled": tc.enabled, "chat_turn_max_concurrent_per_user": "3",
				"chat_turn_max_runtime_seconds": "42", "chat_turn_max_runtime_agent_seconds": "9",
			})
			in := admission()
			in.Kind = tc.kind
			result, started, err := r.Start(t.Context(), in, func(context.Context, Snapshot, *Sink) error {
				work <- struct{}{}
				return nil
			})
			require.ErrorIs(t, err, tc.want)
			require.Equal(t, tc.new, started)
			if tc.want == nil {
				require.Equal(t, "turn", result.ID)
			}
			require.Equal(t, tc.enabled == "true", calls == 1)
			require.NoError(t, r.Shutdown(t.Context()))
			require.Equal(t, tc.new, len(work) == 1)
		})
	}
}

func TestRunnerShutdown(t *testing.T) {
	// Oracle: drain blocks new admissions, then either preserves a natural
	// completion or cancels work and settles its accepted partial output.
	for _, tc := range []struct {
		name string
		end  ending
	}{
		{name: "graceful", end: ending{status: Finished}},
		{name: "forced", end: ending{status: Failed, reason: Interrupted}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &runnerFake{settled: make(chan settledTurn, 1)}
			r := NewRunner(t.Context(), store, &relayFake{}, settings{"chat_async_turns_enabled": "true"})
			sent, release := make(chan error, 1), make(chan struct{})
			httpCtx, endRequest := context.WithCancel(requestid.NewContext(t.Context(), "request-id"))
			defer endRequest()
			_, _, err := r.Start(httpCtx, admission(), func(ctx context.Context, _ Snapshot, sink *Sink) error {
				if requestid.FromContext(ctx) != "request-id" {
					sent <- errors.New("request ID was lost")
					return nil
				}
				sent <- sink.Emit(Frame{Data: map[string]string{"content": "partial"}}, TextUpdate{Text: "partial"})
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-release:
					return nil
				}
			})
			require.NoError(t, err)
			endRequest()
			require.NoError(t, getWithin(t, sent))
			r.BeginDrain()
			unexpected := func(context.Context, Snapshot, *Sink) error { return nil }
			_, _, err = r.Start(t.Context(), admission(), unexpected)
			require.ErrorIs(t, err, ErrDraining)

			shutdownCtx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.end.status == Finished {
				close(release)
			} else {
				cancel()
			}
			require.NoError(t, r.Shutdown(shutdownCtx))
			got := getWithin(t, store.settled)
			require.Equal(t, tc.end, got.ending)
			require.Equal(t, progress{cursor: 1, content: "partial"}, got.progress)
		})
	}
}

func TestRunnerCheckpointAndCancel(t *testing.T) {
	// Oracle: confirmed cancellation settles the last text, but a rejected
	// owner fence cancels local work without attempting a stale final write.
	for _, tc := range []struct {
		name      string
		cancelled bool
		err       error
	}{
		{name: "poll cancellation", cancelled: true},
		{name: "lease ownership lost", err: errLeaseLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fenced, emitted, exited := make(chan settledTurn, 1), make(chan error, 1), make(chan struct{})
			store := &runnerFake{settled: make(chan settledTurn, 1), checkpointFn: func(owner lease, p progress) (bool, error) {
				fenced <- settledTurn{owner: owner, progress: p}
				return tc.cancelled, tc.err
			}}
			r := NewRunner(t.Context(), store, &relayFake{}, settings{"chat_async_turns_enabled": "true"})
			_, _, err := r.Start(t.Context(), admission(), func(ctx context.Context, _ Snapshot, sink *Sink) error {
				defer close(exited)
				emitted <- sink.Emit(Frame{Data: "chunk"}, TextUpdate{Text: "chunk"})
				<-ctx.Done()
				return ctx.Err()
			})
			require.NoError(t, err)
			require.NoError(t, getWithin(t, emitted))
			got := getWithin(t, fenced)
			require.Equal(t, lease{id: "turn", token: "owner"}, got.owner)
			require.Equal(t, progress{cursor: 1, content: "chunk"}, got.progress)
			getWithin(t, exited)
			require.NoError(t, r.Shutdown(t.Context()))
			if tc.cancelled {
				require.Equal(t, ending{status: Stopped}, getWithin(t, store.settled).ending)
			} else {
				require.Empty(t, store.settled)
			}
		})
	}
}

func TestSweeperRefreshesCommittedTurns(t *testing.T) {
	// Oracle: the sweeper refreshes only the Redis streams returned by the
	// expired-lease commit; with no expired rows it touches no streams.
	for _, ids := range [][]string{nil, {"expired-a", "expired-b"}} {
		relay := &relayFake{}
		r := NewRunner(t.Context(), &runnerFake{swept: ids}, relay, nil)
		r.sweep(t.Context())
		require.Equal(t, ids, relay.refreshed)
	}
}

func TestSinkBackpressureUnblocksOnStop(t *testing.T) {
	// Oracle: the bounded sink returns once cancelled even with no consumer.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sink := newSink(ctx)
	for range batchFrames {
		require.NoError(t, sink.Emit(Frame{Data: "one"}, TextUpdate{}))
	}
	result := make(chan error, 1)
	safego.Go(func() { result <- sink.Emit(Frame{Data: "two"}, TextUpdate{}) })
	getWithin(t, sink.wake)
	cancel()
	require.ErrorIs(t, getWithin(t, result), context.Canceled)
}

func TestRunnerDeadline(t *testing.T) {
	// Oracle: a server deadline ends work and preserves the partial answer
	// with timeout as the durable reason.
	store := &runnerFake{settled: make(chan settledTurn, 1)}
	store.admitFn = func(Admission, int, time.Duration) (Snapshot, lease, error) {
		started := time.Now()
		return Snapshot{ID: "turn", StartedAt: started, DeadlineAt: started.Add(250 * time.Millisecond)},
			lease{id: "turn", token: "owner"}, nil
	}
	r := NewRunner(t.Context(), store, &relayFake{}, settings{"chat_async_turns_enabled": "true"})
	_, _, err := r.Start(t.Context(), admission(), func(ctx context.Context, _ Snapshot, sink *Sink) error {
		if err := sink.Emit(Frame{Data: "partial"}, TextUpdate{Text: "partial"}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})
	require.NoError(t, err)
	got := getWithin(t, store.settled)
	require.Equal(t, ending{status: Failed, reason: Timeout}, got.ending)
	require.Equal(t, progress{cursor: 1, content: "partial"}, got.progress)
	require.NoError(t, r.Shutdown(t.Context()))
}

func TestShutdownTimesOutWhileExecutorUnwinds(t *testing.T) {
	// Oracle: a settled turn is still active until its executor returns.
	// Shutdown reports its bounded timeout while a provider ignores cancel.
	store := &runnerFake{settled: make(chan settledTurn, 1)}
	r := NewRunner(t.Context(), store, &relayFake{}, settings{"chat_async_turns_enabled": "true"})
	started, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(release)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.NoError(t, r.Shutdown(ctx))
	})
	_, _, err := r.Start(t.Context(), admission(), func(ctx context.Context, _ Snapshot, _ *Sink) error {
		close(started)
		<-ctx.Done()
		<-release
		return ctx.Err()
	})
	require.NoError(t, err)
	getWithin(t, started)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, r.Shutdown(ctx), context.DeadlineExceeded)
	require.Equal(t, Interrupted, getWithin(t, store.settled).ending.reason)
}

func TestRunnerCancelsPostWorkOnAccessLoss(t *testing.T) {
	// Oracle: the post context is cancelled by the permission poll and the
	// only settlement closes the window at the first answer's cursor and text.
	var revoked atomic.Bool
	type postSettlement struct {
		progress
		hasWriter bool
	}
	closed := make(chan postSettlement, 1)
	store := &runnerFake{
		settled: make(chan settledTurn, 1),
		finishPostFn: func(_ lease, p progress, write AnswerWriter) error {
			closed <- postSettlement{p, write != nil}
			return nil
		},
	}
	r := NewRunner(t.Context(), store, &relayFake{}, settings{"chat_async_turns_enabled": "true"})
	in := admission()
	in.CheckAccess = func(context.Context, Snapshot) error {
		if revoked.Load() {
			return errors.New("access revoked")
		}
		return nil
	}
	postEnded := make(chan error, 1)
	_, _, err := r.Start(t.Context(), in, func(ctx context.Context, _ Snapshot, sink *Sink) error {
		if err := sink.Emit(Frame{Data: "authorized answer"}, TextUpdate{Text: "authorized answer"}); err != nil {
			return err
		}
		post, err := sink.Commit(ctx, "authorized answer", func(context.Context, pgx.Tx, string) error { return nil }, time.Minute)
		if err != nil {
			return err
		}
		sink.SetPostAnswerWriter(func(context.Context, pgx.Tx, string) error { return nil })
		if err := sink.Emit(Frame{Data: "tentative refinement"}, TextUpdate{Text: "tentative refinement", Replace: true}); err != nil {
			return err
		}
		revoked.Store(true)
		<-post.Done()
		postEnded <- post.Err()
		return post.Err()
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		require.NoError(t, r.Shutdown(ctx))
	})
	initial := getWithin(t, store.settled)
	require.Equal(t, Finished, initial.status)
	require.ErrorIs(t, getWithin(t, postEnded), context.Canceled)
	require.Equal(t, postSettlement{progress: initial.progress}, getWithin(t, closed))
}
