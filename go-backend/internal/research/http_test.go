package research_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/sserelay"
	"github.com/justrag/go-backend/internal/userfiles"
)

// ---------------------------------------------------------------------------
// Stubs
// ---------------------------------------------------------------------------

const (
	runnerID = "11111111-1111-1111-1111-111111111111"
	otherID  = "22222222-2222-2222-2222-222222222222"
	kbID     = "33333333-3333-3333-3333-333333333333"
	runID    = "44444444-4444-4444-4444-444444444444"
	// Lowercase hex letters: strings.ToUpper changes it, so a test that
	// sends it upper-cased proves the handler uses the parsed id.
	fileID = "5ab5cd55-5ef5-4a55-b555-5c5d5e5f5a5b"
)

type stubRuns struct {
	mu      sync.Mutex
	runs    map[string]*research.Run
	created []research.NewRun
	ended   map[string]string
	running int
}

func newStubRuns() *stubRuns {
	return &stubRuns{runs: map[string]*research.Run{}, ended: map[string]string{}}
}

func (s *stubRuns) Create(_ context.Context, n research.NewRun) (*research.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n.MaxRunning > 0 && s.running >= n.MaxRunning {
		return nil, research.ErrBusy
	}
	s.created = append(s.created, n)
	r := &research.Run{ID: runID, UserID: n.UserID, KBID: n.KBID, Goal: n.Goal, Mode: n.Mode,
		Language: n.Language, MaxSteps: n.MaxSteps, Status: research.RunRunning,
		ReplacesUserFileID: n.ReplacesUserFileID, CreatedAt: time.Now()}
	s.runs[r.ID] = r
	return r, nil
}

func (s *stubRuns) Cancel(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[id]
	if !ok || r.Status != research.RunRunning || research.Storing(r) {
		return false, nil
	}
	r.Status = research.RunCancelled
	return true, nil
}

func (s *stubRuns) Get(_ context.Context, id string) (*research.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.runs[id]; ok {
		c := *r
		return &c, nil
	}
	return nil, nil
}

func (s *stubRuns) ListRunning(_ context.Context, userID, kb string) ([]research.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []research.Run
	for _, r := range s.runs {
		if r.UserID == userID && r.KBID == kb && r.Status == research.RunRunning {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (s *stubRuns) End(_ context.Context, id, status, _ string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended[id] = status
	if r, ok := s.runs[id]; ok {
		r.Status = status
	}
	return true, nil
}

type stubEnqueuer struct {
	tasks []*asynq.Task
	err   error
}

func (e *stubEnqueuer) Enqueue(t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	if e.err != nil {
		return nil, e.err
	}
	e.tasks = append(e.tasks, t)
	return &asynq.TaskInfo{}, nil
}

type stubConfig struct{ webSearch string }

func (c stubConfig) GetSiteConfigValue(_ context.Context, key string) (*string, error) {
	if key == "web_search_enabled" && c.webSearch != "" {
		v := c.webSearch
		return &v, nil
	}
	return nil, nil
}

type stubLibrary struct {
	files map[string]*userfiles.UserFile
} // key owner+"/"+id

func (l stubLibrary) Get(_ context.Context, ownerID, id string) (*userfiles.UserFile, error) {
	if f, ok := l.files[ownerID+"/"+id]; ok {
		return f, nil
	}
	return nil, userfiles.ErrNotFound
}

type stubBlobs map[string]string

func (b stubBlobs) ReadFileStream(_ context.Context, path string) (io.ReadCloser, error) {
	v, ok := b[path]
	if !ok {
		return nil, errors.New("no blob")
	}
	return io.NopCloser(strings.NewReader(v)), nil
}

func withUser(r *http.Request, userID string) *http.Request {
	return r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: userID, Role: "user"}))
}

func newRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

type fixture struct {
	runs *stubRuns
	enq  *stubEnqueuer
	lib  stubLibrary
	h    *research.Handler
	mr   *miniredis.Miniredis
	rdb  *redis.Client
}

func newFixture(t *testing.T, webSearch string) *fixture {
	t.Helper()
	mr, rdb := newRedis(t)
	f := &fixture{
		runs: newStubRuns(),
		enq:  &stubEnqueuer{},
		lib:  stubLibrary{files: map[string]*userfiles.UserFile{}},
		mr:   mr, rdb: rdb,
	}
	blobs := stubBlobs{"users/r/report": "# Klimawandel\n\nBericht."}
	f.h = research.NewHandler(f.runs, sserelay.New(rdb, nil), f.enq, rdb, stubConfig{webSearch: webSearch}, f.lib, blobs)
	return f
}

func startReq(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/kb/"+kbID+"/web-research", strings.NewReader(body))
	req.SetPathValue("id", kbID)
	return withUser(req, runnerID)
}

// ---------------------------------------------------------------------------
// StartWebResearch
// ---------------------------------------------------------------------------

// Oracle: the review bar's "refuse before side effects" — every refusal
// leaves no run and no queued task behind.
func TestStartWebResearch_RefusesBeforeSideEffects(t *testing.T) {
	cases := []struct {
		name      string
		webSearch string
		body      string
		running   int
		want      int
	}{
		{"web search off", "false", `{"topic":"x"}`, 0, http.StatusForbidden},
		{"empty topic", "true", `{"topic":"   "}`, 0, http.StatusBadRequest},
		{"topic too long", "true", `{"topic":"` + strings.Repeat("ä", 2001) + `"}`, 0, http.StatusBadRequest},
		{"bad json", "true", `{`, 0, http.StatusBadRequest},
		{"replaces unknown file", "true", `{"topic":"x","replacesFileId":"` + fileID + `"}`, 0, http.StatusNotFound},
		{"replaces malformed id", "true", `{"topic":"x","replacesFileId":"urn:uuid:nope"}`, 0, http.StatusNotFound},
		{"too many running", "true", `{"topic":"x"}`, research.MaxRunningPerUser, http.StatusTooManyRequests},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, tc.webSearch)
			f.runs.running = tc.running
			w := httptest.NewRecorder()
			f.h.StartWebResearch(w, startReq(tc.body))
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
			if len(f.runs.created) != 0 || len(f.enq.tasks) != 0 {
				t.Fatalf("side effects on refusal: runs %d, tasks %d", len(f.runs.created), len(f.enq.tasks))
			}
		})
	}
}

// A 2000-rune goal of multi-byte letters is accepted: the cap counts runes.
func TestStartWebResearch_QueuesRun(t *testing.T) {
	f := newFixture(t, "true")
	goal := strings.Repeat("ä", 2000)
	w := httptest.NewRecorder()
	f.h.StartWebResearch(w, startReq(`{"topic":"`+goal+`","maxSteps":99,"language":"de"}`))
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if len(f.runs.created) != 1 {
		t.Fatalf("runs created = %d", len(f.runs.created))
	}
	n := f.runs.created[0]
	if n.UserID != runnerID || n.KBID != kbID || n.Mode != "web" || n.Language != "de" || n.MaxSteps != 20 || n.Goal != goal {
		t.Fatalf("run = %+v", n)
	}
	if len(f.enq.tasks) != 1 || f.enq.tasks[0].Type() != jobs.TypeResearchExecution {
		t.Fatalf("tasks = %+v", f.enq.tasks)
	}
	var p jobs.ResearchExecutionPayload
	if err := json.Unmarshal(f.enq.tasks[0].Payload(), &p); err != nil || p.RunID != runID {
		t.Fatalf("payload = %s (%v)", f.enq.tasks[0].Payload(), err)
	}
	var got research.Run
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.ID != runID || got.Status != research.RunRunning {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestStartWebResearch_ReplacesOnlyOwnResearchFile(t *testing.T) {
	f := newFixture(t, "true")
	f.lib.files[runnerID+"/"+fileID] = &userfiles.UserFile{ID: fileID, Origin: userfiles.OriginResearch, Scope: userfiles.ScopeLibrary}
	w := httptest.NewRecorder()
	f.h.StartWebResearch(w, startReq(`{"topic":"x","replacesFileId":"`+strings.ToUpper(fileID)+`"}`))
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if got := f.runs.created[0].ReplacesUserFileID; got != fileID {
		t.Fatalf("replaces = %q, want the canonical id", got)
	}

	// An upload is not a report to run again.
	f2 := newFixture(t, "true")
	f2.lib.files[runnerID+"/"+fileID] = &userfiles.UserFile{ID: fileID, Origin: userfiles.OriginUpload, Scope: userfiles.ScopeLibrary}
	w = httptest.NewRecorder()
	f2.h.StartWebResearch(w, startReq(`{"topic":"x","replacesFileId":"`+fileID+`"}`))
	if w.Code != http.StatusNotFound || len(f2.runs.created) != 0 {
		t.Fatalf("upload as earlier report: status %d, runs %d", w.Code, len(f2.runs.created))
	}
}

func TestStartWebResearch_EnqueueFailureEndsRun(t *testing.T) {
	f := newFixture(t, "true")
	f.enq.err = errors.New("redis down")
	w := httptest.NewRecorder()
	f.h.StartWebResearch(w, startReq(`{"topic":"x"}`))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", w.Code)
	}
	if f.runs.ended[runID] != research.RunFailed {
		t.Fatalf("run not ended as failed: %v", f.runs.ended)
	}
}

// ---------------------------------------------------------------------------
// Abort, status, list
// ---------------------------------------------------------------------------

func runReq(method, path, user string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.SetPathValue("runId", runID)
	return withUser(req, user)
}

func TestAbort(t *testing.T) {
	f := newFixture(t, "true")
	f.runs.runs[runID] = &research.Run{ID: runID, UserID: runnerID, KBID: kbID, Status: research.RunRunning}

	// Another user: 404, no signal.
	w := httptest.NewRecorder()
	f.h.Abort(w, runReq(http.MethodPost, "/api/research/"+runID+"/abort", otherID))
	if w.Code != http.StatusNotFound {
		t.Fatalf("other user: status = %d", w.Code)
	}
	if f.mr.Exists(research.AbortKeyOf(runID)) {
		t.Fatal("other user set the abort key")
	}

	// The runner: the run ends cancelled at once, and the key the worker
	// watches is set.
	w = httptest.NewRecorder()
	f.h.Abort(w, runReq(http.MethodPost, "/api/research/"+runID+"/abort", runnerID))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("runner: status = %d: %s", w.Code, w.Body.String())
	}
	if f.runs.runs[runID].Status != research.RunCancelled {
		t.Fatalf("run status = %q, want cancelled", f.runs.runs[runID].Status)
	}
	if v, _ := f.mr.Get(research.AbortKeyOf(runID)); v != "1" {
		t.Fatalf("abort key = %q", v)
	}
}

// Oracle: once the worker marked the run storing, a cancel would come after
// the report is kept: the endpoint says it is too late instead of success.
func TestAbort_StoringIsTooLate(t *testing.T) {
	f := newFixture(t, "true")
	f.runs.runs[runID] = &research.Run{ID: runID, UserID: runnerID, KBID: kbID, Status: research.RunRunning,
		Progress: json.RawMessage(`{"type":"storing"}`)}
	w := httptest.NewRecorder()
	f.h.Abort(w, runReq(http.MethodPost, "/", runnerID))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "research_storing") {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if f.mr.Exists(research.AbortKeyOf(runID)) || f.runs.runs[runID].Status != research.RunRunning {
		t.Fatal("a too-late cancel changed the run")
	}
}

func TestAbort_EndedRunSetsNoKey(t *testing.T) {
	f := newFixture(t, "true")
	f.runs.runs[runID] = &research.Run{ID: runID, UserID: runnerID, Status: research.RunComplete}
	w := httptest.NewRecorder()
	f.h.Abort(w, runReq(http.MethodPost, "/", runnerID))
	if w.Code != http.StatusOK || f.mr.Exists(research.AbortKeyOf(runID)) {
		t.Fatalf("status %d, key set %v", w.Code, f.mr.Exists(research.AbortKeyOf(runID)))
	}
}

func TestGetStatus_NotFound(t *testing.T) {
	f := newFixture(t, "true")
	w := httptest.NewRecorder()
	f.h.GetStatus(w, runReq(http.MethodGet, "/", runnerID))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestListRunning_EmptyIsArray(t *testing.T) {
	f := newFixture(t, "true")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetPathValue("id", kbID)
	w := httptest.NewRecorder()
	f.h.ListRunning(w, withUser(req, runnerID))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"runs":[]}` {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// Events
// ---------------------------------------------------------------------------

func readFrames(t *testing.T, body io.Reader) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(data), &m); err == nil && m["type"] != "heartbeat" {
			out = append(out, m)
		}
	}
	return out
}

// A run that ended already: the stream sends the snapshot and closes.
func TestEvents_EndedRunSnapshotOnly(t *testing.T) {
	f := newFixture(t, "true")
	f.runs.runs[runID] = &research.Run{ID: runID, UserID: runnerID, Status: research.RunComplete, UserFileID: fileID}
	w := httptest.NewRecorder()
	f.h.Events(w, runReq(http.MethodGet, "/", runnerID))
	frames := readFrames(t, w.Body)
	if len(frames) != 1 || frames[0]["type"] != "snapshot" {
		t.Fatalf("frames = %v", frames)
	}
	run, _ := frames[0]["run"].(map[string]any)
	if run["status"] != research.RunComplete || run["userFileId"] != fileID {
		t.Fatalf("snapshot run = %v", run)
	}
}

// A running run: snapshot, then the worker's events until __done__; the
// closed stream sets no abort key (the run outlives its listener).
func TestEvents_RelaysWithoutAbortOnClose(t *testing.T) {
	f := newFixture(t, "true")
	f.runs.runs[runID] = &research.Run{ID: runID, UserID: runnerID, Status: research.RunRunning}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("runId", runID)
		f.h.Events(w, withUser(r, runnerID))
	}))
	defer srv.Close()

	go func() {
		ch := research.ChannelOf(runID)
		for i := 0; i < 200 && f.mr.PubSubNumSub(ch)[ch] == 0; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		_ = f.rdb.Publish(context.Background(), ch, `{"type":"searching","message":"m"}`).Err()
		_ = f.rdb.Publish(context.Background(), ch, "__done__").Err()
	}()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(srv.URL) // bounded: a stream that never ends fails the test
	if err != nil {
		t.Fatal(err)
	}
	frames := readFrames(t, resp.Body)
	_ = resp.Body.Close()
	if len(frames) != 2 || frames[0]["type"] != "snapshot" || frames[1]["type"] != "searching" {
		t.Fatalf("frames = %v", frames)
	}
	if f.mr.Exists(research.AbortKeyOf(runID)) {
		t.Fatal("the stream set the abort key")
	}
}

// Oracle: closing the stream must not stop the run. The listener leaves
// while the run still works (no __done__), the handler returns, and no
// abort key is set.
func TestEvents_DisconnectWhileRunningSetsNoAbort(t *testing.T) {
	f := newFixture(t, "true")
	f.runs.runs[runID] = &research.Run{ID: runID, UserID: runnerID, Status: research.RunRunning}
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	req.SetPathValue("runId", runID)
	req = withUser(req, runnerID)
	exited := make(chan struct{})
	returned := false
	safego.GoCtx(ctx, func() {
		defer close(exited)
		f.h.Events(httptest.NewRecorder(), req)
		returned = true // not reached when Events panics (safego recovers)
	})
	ch := research.ChannelOf(runID)
	for i := 0; i < 200 && f.mr.PubSubNumSub(ch)[ch] == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end after the client left")
	}
	if !returned {
		t.Fatal("Events panicked")
	}
	if f.mr.Exists(research.AbortKeyOf(runID)) {
		t.Fatal("a closed stream set the abort key")
	}
}

// ---------------------------------------------------------------------------
// DOCX export
// ---------------------------------------------------------------------------

func TestExportLibraryReport(t *testing.T) {
	f := newFixture(t, "true")
	f.lib.files[runnerID+"/"+fileID] = &userfiles.UserFile{ID: fileID, Name: "Klimawandel.md",
		Origin: userfiles.OriginResearch, Scope: userfiles.ScopeLibrary, StoragePath: "users/r/report"}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetPathValue("id", fileID)
	w := httptest.NewRecorder()
	f.h.ExportLibraryReport(w, withUser(req, runnerID))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "wordprocessingml") {
		t.Fatalf("content type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "Klimawandel.docx") {
		t.Fatalf("disposition = %q", cd)
	}
	if b := w.Body.Bytes(); len(b) < 2 || b[0] != 'P' || b[1] != 'K' {
		t.Fatal("not a zip")
	}

	// Another user's file, or a file that is no report: 404.
	f.lib.files[runnerID+"/"+runID] = &userfiles.UserFile{ID: runID, Origin: userfiles.OriginUpload, Scope: userfiles.ScopeLibrary}
	for _, tc := range []struct{ user, id string }{{otherID, fileID}, {runnerID, runID}} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.SetPathValue("id", tc.id)
		w := httptest.NewRecorder()
		f.h.ExportLibraryReport(w, withUser(req, tc.user))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s/%s: status = %d", tc.user, tc.id, w.Code)
		}
	}
}

func TestGenerateDocx_NonEmpty(t *testing.T) {
	docx := research.GenerateDocx("Test Title", "# Heading\n\nBody text **bold** end.")
	if len(docx) < 2 || docx[0] != 'P' || docx[1] != 'K' {
		t.Fatal("expected a ZIP (PK) document")
	}
}

// Oracle: finding "a full library loses the whole report" — a runner whose
// library is full is refused with the library upload's 413 before a run is
// recorded or queued; a check that errs otherwise is a 500, no run either.
func TestStartWebResearch_FullLibraryRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"full", &userfiles.QuotaError{UsedBytes: 10, QuotaBytes: 10}, http.StatusRequestEntityTooLarge},
		{"check failed", errors.New("db down"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "true")
			var owner string
			f.h.SetQuotaCheck(func(_ context.Context, ownerID string) error { owner = ownerID; return tc.err })
			w := httptest.NewRecorder()
			f.h.StartWebResearch(w, startReq(`{"topic":"x"}`))
			if w.Code != tc.want || owner != runnerID {
				t.Fatalf("status = %d (checked %q), want %d: %s", w.Code, owner, tc.want, w.Body.String())
			}
			if tc.want == http.StatusRequestEntityTooLarge && !strings.Contains(w.Body.String(), `"code":"quota_exceeded"`) {
				t.Fatalf("body = %s", w.Body.String())
			}
			if len(f.runs.created) != 0 || len(f.enq.tasks) != 0 {
				t.Fatalf("side effects on refusal: runs %d, tasks %d", len(f.runs.created), len(f.enq.tasks))
			}
		})
	}
	f := newFixture(t, "true")
	f.h.SetQuotaCheck(func(context.Context, string) error { return nil })
	w := httptest.NewRecorder()
	f.h.StartWebResearch(w, startReq(`{"topic":"x"}`))
	if w.Code != http.StatusAccepted {
		t.Fatalf("room left: status = %d", w.Code)
	}
}
