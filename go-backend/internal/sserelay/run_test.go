package sserelay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/jobs"
)

const testChannel, testAbortKey = "relay:test", "relay:test:abort"

// notifyWriter signals the first write.
type notifyWriter struct {
	*httptest.ResponseRecorder
	wrote chan struct{}
}

func (w *notifyWriter) Write(b []byte) (int, error) {
	select {
	case w.wrote <- struct{}{}:
	default:
	}
	return w.ResponseRecorder.Write(b)
}

func startRelay(t *testing.T, ctx context.Context, opts Options) (*miniredis.Miniredis, *httptest.ResponseRecorder, <-chan error) {
	t.Helper()
	rec := httptest.NewRecorder()
	mr, done := startRelayOn(t, ctx, rec, opts)
	return mr, rec, done
}

// startRelayOn runs a relay against miniredis and returns once it subscribed.
func startRelayOn(t *testing.T, ctx context.Context, w http.ResponseWriter, opts Options) (*miniredis.Miniredis, <-chan error) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	ac := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close(); _ = ac.Close() })

	opts.Channel, opts.AbortKey = testChannel, testAbortKey
	done := make(chan error, 1)
	go func() { done <- New(rdb, ac).Run(ctx, w, opts) }()
	deadline := time.Now().Add(5 * time.Second)
	for mr.PubSubNumSub(testChannel)[testChannel] == 0 {
		if time.Now().After(deadline) {
			t.Fatal("relay did not subscribe")
		}
		time.Sleep(time.Millisecond)
	}
	return mr, done
}

func waitRelay(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
}

// Zero timeouts: were the defaults not applied, Run would panic on the
// heartbeat ticker.
func TestRunForwardsEventsUntilDone(t *testing.T) {
	mr, rec, done := startRelay(t, context.Background(), Options{SkipEnqueue: true})
	mr.Publish(testChannel, `{"type":"a"}`)
	mr.Publish(testChannel, `{"type":"b"}`)
	mr.Publish(testChannel, "__done__")
	waitRelay(t, done)

	if got, want := rec.Body.String(), "data: {\"type\":\"a\"}\n\ndata: {\"type\":\"b\"}\n\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	for header, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("header %s = %q, want %q", header, got, want)
		}
	}
	if mr.Exists(testAbortKey) {
		t.Error("a finished job must not be aborted")
	}
}

func TestRunEnqueuesTheJob(t *testing.T) {
	mr, _, done := startRelay(t, context.Background(), Options{JobType: jobs.TypeResearchExecution, JobPayload: []byte(`{"x":1}`)})
	mr.Publish(testChannel, "__done__")
	waitRelay(t, done)

	insp := asynq.NewInspector(asynq.RedisClientOpt{Addr: mr.Addr()})
	defer insp.Close()
	tasks, err := insp.ListPendingTasks(jobs.QueueQuick)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Type != jobs.TypeResearchExecution || string(tasks[0].Payload) != `{"x":1}` {
		t.Errorf("pending tasks = %+v, want the one research job", tasks)
	}
}

// The worker stops only because it sees the abort key.
func TestRunSetsAbortKeyOnDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &notifyWriter{ResponseRecorder: httptest.NewRecorder(), wrote: make(chan struct{}, 1)}
	mr, done := startRelayOn(t, ctx, w, Options{SkipEnqueue: true})
	mr.Publish(testChannel, `{"type":"a"}`)
	<-w.wrote // the relay loop is running
	cancel()
	waitRelay(t, done)
	if got, _ := mr.Get(testAbortKey); got != "1" {
		t.Errorf("abort key = %q, want 1", got)
	}
}

func TestRunEndsOnInactivity(t *testing.T) {
	_, rec, done := startRelay(t, context.Background(), Options{SkipEnqueue: true, InactivityTimeout: 30 * time.Millisecond})
	waitRelay(t, done)
	if want := "data: {\"type\":\"error\",\"message\":\"Research timed out due to inactivity\"}\n\n"; rec.Body.String() != want {
		t.Errorf("body = %q, want %q", rec.Body.String(), want)
	}
}
