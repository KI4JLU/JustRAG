package worker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/safego"
)

const (
	rsRunID  = "44444444-4444-4444-4444-444444444444"
	rsUserID = "11111111-1111-1111-1111-111111111111"
	rsKBID   = "33333333-3333-3333-3333-333333333333"
)

type fakeRuns struct {
	mu        sync.Mutex
	run       *research.Run
	progress  [][]byte
	completed string
	urls      []string
	ended     string
	endMsg    string
	// completeErr is what Complete answers; completeCalls counts the tries.
	completeErr   error
	completeCalls int
	// trace orders the run's writes and the report write ("start",
	// "storing", "write").
	trace []string
	// cancelled: the run was cancelled while it waited in the queue.
	cancelled bool
	// cancelAtStoring: the cancel button wins the row against MarkStoring.
	cancelAtStoring bool
	// cancelledAtEnd: the cancel button ended the row before the worker's End.
	cancelledAtEnd bool
}

func (f *fakeRuns) note(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trace = append(f.trace, s)
}

func (f *fakeRuns) Start(context.Context, string) (bool, error) {
	f.note("start")
	return !f.cancelled, nil
}

func (f *fakeRuns) MarkStoring(context.Context, string) (bool, error) {
	if f.cancelled || f.cancelAtStoring {
		return false, nil
	}
	f.note("storing")
	return true, nil
}

func (f *fakeRuns) Get(context.Context, string) (*research.Run, error) {
	if f.run == nil {
		return nil, nil
	}
	c := *f.run
	return &c, nil
}

func (f *fakeRuns) SetProgress(_ context.Context, _ string, ev []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.progress = append(f.progress, ev)
	return nil
}

func (f *fakeRuns) Complete(_ context.Context, _ string, userFileID string, urls []string) error {
	f.completeCalls++
	if f.completeErr != nil {
		return f.completeErr
	}
	f.completed, f.urls = userFileID, urls
	return nil
}

func (f *fakeRuns) End(_ context.Context, _ string, status, msg string) (bool, error) {
	if f.cancelledAtEnd {
		return false, nil
	}
	f.ended, f.endMsg = status, msg
	return true, nil
}

type fakeWriter struct {
	got *files.ResearchReport
	err error
	// saved is what WriteReport returns; zero = a new copy being indexed.
	saved *files.SavedReport
	runs  *fakeRuns // notes "write" in its trace
}

func (w *fakeWriter) WriteReport(_ context.Context, r files.ResearchReport) (files.SavedReport, error) {
	if w.runs != nil {
		w.runs.note("write")
	}
	w.got = &r
	if w.err != nil {
		return files.SavedReport{}, w.err
	}
	if w.saved != nil {
		return *w.saved, nil
	}
	return files.SavedReport{UserFileID: "uf-1", CopyID: "copy-1", Indexing: true}, nil
}

type fakeAccess struct{ ok bool }

func (a fakeAccess) CanAddSources(context.Context, string, string) (bool, error) { return a.ok, nil }

type fakeNotifier struct{ failed, completed []string }

func (n *fakeNotifier) ResearchCompleted(_ context.Context, userID, kbID, goal string) {
	n.completed = append(n.completed, userID+":"+kbID+":"+goal)
}

func (n *fakeNotifier) ResearchFailed(_ context.Context, userID, _, goal string) {
	n.failed = append(n.failed, userID+":"+goal)
}

// scriptedAgent emits events; with waitCancel it blocks until its context
// ends and then reports "cancelled", as the real agent does on an abort.
type scriptedAgent struct {
	events     []research.ProgressEvent
	waitCancel bool
	// reportOnCancel, with waitCancel: the fallback report the real agent
	// writes from what it has when cancelled during its synthesis.
	reportOnCancel string
}

func (a scriptedAgent) Run(ctx context.Context) <-chan research.ProgressEvent {
	ch := make(chan research.ProgressEvent, len(a.events)+1)
	safego.Go(func() {
		defer close(ch)
		for _, e := range a.events {
			ch <- e
		}
		if a.waitCancel {
			<-ctx.Done()
			if a.reportOnCancel != "" {
				ch <- research.ProgressEvent{Type: "complete", Report: a.reportOnCancel}
				return
			}
			ch <- research.ProgressEvent{Type: "cancelled"}
		}
	})
	return ch
}

type researchFixture struct {
	runs     *fakeRuns
	writer   *fakeWriter
	notifier *fakeNotifier
	mr       *miniredis.Miniredis
	rdb      *redis.Client
	msgs     func() []string
}

func newResearchFixture(t *testing.T, agent scriptedAgent, access bool) (*researchFixture, asynq.HandlerFunc) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	sub := rdb.Subscribe(context.Background(), research.ChannelOf(rsRunID))
	if _, err := sub.Receive(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sub.Close() })
	var mu sync.Mutex
	var msgs []string
	done := make(chan struct{})
	safego.Go(func() {
		defer close(done)
		for m := range sub.Channel() {
			mu.Lock()
			msgs = append(msgs, m.Payload)
			mu.Unlock()
			if m.Payload == "__done__" {
				return
			}
		}
	})
	f := &researchFixture{
		runs: &fakeRuns{run: &research.Run{ID: rsRunID, UserID: rsUserID, KBID: rsKBID, Goal: "Klimawandel",
			Mode: "web", Language: "de", MaxSteps: 5, Status: research.RunRunning, ReplacesUserFileID: "old-uf"}},
		writer: &fakeWriter{}, notifier: &fakeNotifier{}, mr: mr, rdb: rdb,
		msgs: func() []string {
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), msgs...)
		},
	}
	f.writer.runs = f.runs
	h := NewResearchExecutionHandler(ResearchDeps{
		Redis: rdb, Runs: f.runs, Writer: f.writer, Access: fakeAccess{ok: access}, Notifier: f.notifier,
		NewAgent: func(*research.Run, *research.WebClient) ResearchAgent { return agent },
	})
	return f, h
}

func researchTask(t *testing.T) *asynq.Task {
	t.Helper()
	raw, err := json.Marshal(jobs.ResearchExecutionPayload{RunID: rsRunID})
	if err != nil {
		t.Fatal(err)
	}
	return asynq.NewTask(jobs.TypeResearchExecution, raw)
}

// Oracle: the user is told once a report is ready. When no ingest follows
// (library only, or the topic holds the same report already), FileFinished
// never fires, so the job tells the user itself.
func TestResearchJob_NotifiesWhenNothingIsIndexed(t *testing.T) {
	agent := scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "Der Bericht."}}}
	for _, tc := range []struct {
		name  string
		saved files.SavedReport
		want  string
	}{
		{"library only", files.SavedReport{UserFileID: "uf-1"}, rsUserID + "::Klimawandel"},
		{"copy already in the topic", files.SavedReport{UserFileID: "uf-1", CopyID: "have"}, rsUserID + ":" + rsKBID + ":Klimawandel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, h := newResearchFixture(t, agent, true)
			f.writer.saved = &tc.saved
			if err := h(context.Background(), researchTask(t)); err != nil {
				t.Fatal(err)
			}
			if len(f.notifier.completed) != 1 || f.notifier.completed[0] != tc.want {
				t.Fatalf("completed = %v, want [%s]", f.notifier.completed, tc.want)
			}
		})
	}
}

func TestResearchJob_CompleteStoresLibrarySource(t *testing.T) {
	agent := scriptedAgent{events: []research.ProgressEvent{
		{Type: "searching", Message: "suche"},
		{Type: "finding", Findings: []research.Finding{{Content: "f", Sources: []research.SourceRef{{FileName: "Seite", URL: "https://x.example/a"}}}}},
		// As the agent does: the report's event carries every finding again.
		{Type: "complete", Report: "Der Bericht.", Findings: []research.Finding{{Content: "f", Sources: []research.SourceRef{{FileName: "Seite", URL: "https://x.example/a"}}}}},
	}}
	f, h := newResearchFixture(t, agent, true)
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	w := f.writer.got
	if w == nil {
		t.Fatal("report not written")
	}
	if w.OwnerID != rsUserID || w.UploaderID != rsUserID || w.KBID != rsKBID || w.Goal != "Klimawandel" || w.ReplacesUserFileID != "old-uf" {
		t.Fatalf("report = %+v", w)
	}
	md := string(w.Markdown)
	if !strings.Contains(md, "Der Bericht.") || !strings.Contains(md, "## Quellen") || !strings.Contains(md, "https://x.example/a") {
		t.Fatalf("markdown = %q", md)
	}
	if f.runs.completed != "uf-1" || len(f.runs.urls) != 1 || f.runs.urls[0] != "https://x.example/a" {
		t.Fatalf("complete = %q %v", f.runs.completed, f.runs.urls)
	}
	if f.runs.ended != "" || len(f.notifier.failed) != 0 || len(f.notifier.completed) != 0 {
		// The copy's ingest end tells the user (FileFinished), not the job.
		t.Fatalf("ended %q, notifications failed %v completed %v", f.runs.ended, f.notifier.failed, f.notifier.completed)
	}
	// The stored progress never carries the report or findings.
	for _, p := range f.runs.progress {
		if strings.Contains(string(p), "Der Bericht") || strings.Contains(string(p), "x.example") {
			t.Fatalf("progress kept content: %s", p)
		}
	}
	msgs := f.msgs()
	if len(msgs) < 2 || msgs[len(msgs)-1] != "__done__" || !strings.Contains(msgs[len(msgs)-2], `"type":"saved"`) ||
		!strings.Contains(msgs[len(msgs)-2], `"userFileId":"uf-1"`) {
		t.Fatalf("published = %v", msgs)
	}
}

func TestResearchJob_NoTopicCopyWithoutAddSources(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, false)
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.writer.got == nil || f.writer.got.KBID != "" {
		t.Fatalf("report = %+v, want library only", f.writer.got)
	}
}

func TestResearchJob_FailureNotifies(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "error", Message: "LLM down"}}}, true)
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.runs.ended != research.RunFailed || f.runs.endMsg != "LLM down" || f.writer.got != nil {
		t.Fatalf("ended %q %q, written %v", f.runs.ended, f.runs.endMsg, f.writer.got)
	}
	if len(f.notifier.failed) != 1 || f.notifier.failed[0] != rsUserID+":Klimawandel" {
		t.Fatalf("notifications = %v", f.notifier.failed)
	}
}

// Oracle: CodeRabbit on #314 — the cancel button ended the row before the
// worker's failure (the abort key not yet set): the run stays cancelled and
// nobody is told it failed.
func TestResearchJob_FailureAfterCancelNotifiesNobody(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "error", Message: "LLM down"}}}, true)
	f.runs.cancelledAtEnd = true
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if len(f.notifier.failed) != 0 {
		t.Fatalf("failed notifications = %v, want none for a cancelled run", f.notifier.failed)
	}
}

func TestResearchJob_StoreFailureEndsFailed(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
	f.writer.err = errors.New("quota")
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.runs.ended != research.RunFailed || f.runs.completed != "" || len(f.notifier.failed) != 1 {
		t.Fatalf("ended %q completed %q notified %v", f.runs.ended, f.runs.completed, f.notifier.failed)
	}
}

// Oracle: the cancel button's abort key — the only thing that stops a run.
func TestResearchJob_AbortKeyCancels(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "searching"}}, waitCancel: true}, true)
	if err := f.rdb.Set(context.Background(), research.AbortKeyOf(rsRunID), "1", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	safego.Go(func() { errc <- h(context.Background(), researchTask(t)) })
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop on the abort key")
	}
	if f.runs.ended != research.RunCancelled || f.writer.got != nil || len(f.notifier.failed) != 0 {
		t.Fatalf("ended %q written %v notified %v", f.runs.ended, f.writer.got, f.notifier.failed)
	}
}

func TestResearchJob_EndedRunIsSkipped(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
	f.runs.run.Status = research.RunCancelled
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.writer.got != nil || f.runs.ended != "" {
		t.Fatalf("an ended run ran again: written %v, ended %q", f.writer.got, f.runs.ended)
	}
}

// Oracle: API.md — the cancel button stops a run; an acknowledged abort
// must not still store the agent's fallback report.
func TestResearchJob_AbortWinsOverFallbackReport(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{waitCancel: true, reportOnCancel: "Teilbericht"}, true)
	if err := f.rdb.Set(context.Background(), research.AbortKeyOf(rsRunID), "1", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.runs.ended != research.RunCancelled || f.writer.got != nil {
		t.Fatalf("ended %q written %v, want cancelled and nothing stored", f.runs.ended, f.writer.got)
	}
}

// A worker shutdown is no cancel: the run stays running and the job errs,
// so asynq retries it.
func TestResearchJob_ShutdownRetries(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{waitCancel: true}, true)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	safego.Go(func() { errc <- h(ctx, researchTask(t)) })
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("want an error so the job is retried")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("handler did not return")
	}
	if f.runs.ended != "" || f.writer.got != nil || len(f.notifier.failed) != 0 {
		t.Fatalf("ended %q written %v notified %v, want the run left running", f.runs.ended, f.writer.got, f.notifier.failed)
	}
}

// A retry after a crash while storing must not run the agent again (a
// second, different report would bypass dedup): the run ends failed.
func TestResearchJob_RetryAfterStoringDoesNotRunAgain(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R2"}}}, true)
	f.runs.run.Progress = json.RawMessage(`{"type":"storing"}`)
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.writer.got != nil || f.runs.ended != research.RunFailed || len(f.notifier.failed) != 1 {
		t.Fatalf("written %v ended %q notified %v", f.writer.got, f.runs.ended, f.notifier.failed)
	}
}

// Oracle: a retry must find the storing mark whenever a report may have
// been written, so the mark comes before the write, after the start.
func TestResearchJob_MarksStoringBeforeWriting(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.runs.trace, ","); got != "start,storing,write" {
		t.Fatalf("trace = %s, want start,storing,write", got)
	}
}

// Oracle: a cancel the endpoint accepted wins over the report (Cancel and
// MarkStoring compete for the row): nothing is stored, nobody is told.
func TestResearchJob_CancelledBeforeStoringStoresNothing(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
	f.runs.cancelAtStoring = true
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.writer.got != nil || f.runs.completed != "" || len(f.notifier.failed)+len(f.notifier.completed) != 0 {
		t.Fatalf("written %v completed %q notified %v %v", f.writer.got, f.runs.completed, f.notifier.failed, f.notifier.completed)
	}
}

// A run cancelled while it waited in the queue never runs its agent.
func TestResearchJob_CancelledInQueueDoesNotRun(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
	f.runs.cancelled = true
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.writer.got != nil || strings.Join(f.runs.trace, ",") != "start" {
		t.Fatalf("written %v trace %v", f.writer.got, f.runs.trace)
	}
}

// Get reports a run long past any job's time as failed (FinishedAt nil):
// the worker records that instead of acknowledging silently.
func TestResearchJob_ExpiredRunIsRecorded(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
	f.runs.run.Status = research.RunFailed
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.writer.got != nil || f.runs.ended != research.RunFailed {
		t.Fatalf("written %v ended %q", f.writer.got, f.runs.ended)
	}
}

func TestResearchJob_LegacyPayloadSkipsRetry(t *testing.T) {
	_, h := newResearchFixture(t, scriptedAgent{}, true)
	err := h(context.Background(), asynq.NewTask(jobs.TypeResearchExecutionLegacy, []byte(`{"researchId":"r","sessionId":"s"}`)))
	if !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err = %v, want SkipRetry", err)
	}
}

// Oracle: finding "library file, topic copy and run status can disagree" —
// once the report is stored the run is a success for the runner: a run row
// that cannot be completed ends failed, but nobody is told "failed" (the
// copy's ingest end tells research_completed) and the saved frame goes out.
func TestResearchJob_CompleteFailureKeepsStoredReport(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		calls int
	}{
		{"not running", research.ErrNotRunning, 1},
		{"db error", errors.New("conn reset"), completeAttempts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
			f.runs.completeErr = tc.err
			f.writer.saved = &files.SavedReport{UserFileID: "uf-1", CopyID: "copy-1", Indexing: true}
			if err := h(context.Background(), researchTask(t)); err != nil {
				t.Fatal(err)
			}
			if f.runs.completeCalls != tc.calls {
				t.Fatalf("Complete tried %d times, want %d", f.runs.completeCalls, tc.calls)
			}
			if f.runs.ended != research.RunFailed || len(f.notifier.failed) != 0 {
				t.Fatalf("ended %q, failed notifications %v", f.runs.ended, f.notifier.failed)
			}
			msgs := f.msgs()
			if len(msgs) < 2 || !strings.Contains(msgs[len(msgs)-2], `"type":"saved"`) {
				t.Fatalf("published = %v", msgs)
			}
		})
	}
}

// Oracle: finding "on worker shutdown the progress stream ends" — a job
// that is retried publishes no __done__: listeners keep waiting for the run.
func TestResearchJob_ShutdownPublishesNoDone(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{waitCancel: true}, true)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- h(ctx, researchTask(t)) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-errc; err == nil {
		t.Fatal("want an error so the job is retried")
	}
	for _, m := range f.msgs() {
		if m == "__done__" {
			t.Fatal("__done__ published for a run that goes on")
		}
	}
}

// Oracle: finding "a run whose topic was deleted while queued ends silently"
// — it ends failed and the runner is told, like every other failure.
func TestResearchJob_DeletedTopicNotifies(t *testing.T) {
	f, h := newResearchFixture(t, scriptedAgent{events: []research.ProgressEvent{{Type: "complete", Report: "R"}}}, true)
	f.runs.run.KBID = ""
	if err := h(context.Background(), researchTask(t)); err != nil {
		t.Fatal(err)
	}
	if f.runs.ended != research.RunFailed || len(f.notifier.failed) != 1 || f.writer.got != nil {
		t.Fatalf("ended %q notified %v written %v", f.runs.ended, f.notifier.failed, f.writer.got)
	}
}
