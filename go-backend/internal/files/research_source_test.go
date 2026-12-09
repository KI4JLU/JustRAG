package files

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

type rsLibrary struct {
	created bool
	id      string
	got     []byte
	name    string
	origin  string
}

func (l *rsLibrary) IngestOrigin(_ context.Context, _ string, up *uploadcheck.Upload, origin string) (*userfiles.UserFile, bool, error) {
	b, _ := io.ReadAll(up.File)
	l.got, l.name, l.origin = b, up.Header.Filename, origin
	return &userfiles.UserFile{ID: l.id, Name: up.Header.Filename, StoragePath: "users/u/" + l.id}, l.created, nil
}

type rsFiles struct {
	copies    map[string]string // kb/userFile → copy
	created   []CreateFileData
	createErr error
	marked    [][2]string
	markOK    bool
	deleted   []string
	full      bool // the topic is at its file caps
	// states: copy id → ingest status (uploader "u"); reset: copies reset
	// for a retry.
	states map[string]string
	reset  []string
	// errored: copies put back in error.
	errored []string
	// onCreate runs inside CreateFile (a concurrent writer's insert).
	onCreate func()
}

func (f *rsFiles) CopyState(_ context.Context, id string) (string, string, error) {
	if st, ok := f.states[id]; ok {
		return st, "u", nil
	}
	return "completed", "u", nil
}

func (f *rsFiles) ResetFileForRetry(_ context.Context, id string) (bool, error) {
	f.reset = append(f.reset, id)
	return f.states[id] == "error", nil
}

func (f *rsFiles) MarkFileError(_ context.Context, id, _, _ string) error {
	f.errored = append(f.errored, id)
	return nil
}

func (f *rsFiles) KBHasRoomFor(context.Context, string, int64) (bool, error) {
	return !f.full, nil
}

func (f *rsFiles) CreateFile(_ context.Context, d CreateFileData) (*FileRecord, error) {
	if f.onCreate != nil {
		f.onCreate()
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, d)
	return &FileRecord{ID: "new-copy", KbID: d.KbID, Name: d.Name}, nil
}

func (f *rsFiles) GetKBCopy(_ context.Context, kbID, userFileID string) (string, error) {
	return f.copies[kbID+"/"+userFileID], nil
}

func (f *rsFiles) MarkPendingReplace(_ context.Context, newCopy, oldCopy string, deleteOld bool) (bool, error) {
	if deleteOld {
		return false, errors.New("a new version must keep the earlier report")
	}
	f.marked = append(f.marked, [2]string{newCopy, oldCopy})
	return f.markOK, nil
}

func (f *rsFiles) DeleteFileRecord(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

type rsVersions struct{ set [][2]string }

func (v *rsVersions) SetReplaces(_ context.Context, _, id, replacesID string) error {
	v.set = append(v.set, [2]string{id, replacesID})
	return nil
}

type rsFinalizer struct{ ids []string }

func (f *rsFinalizer) FinalizeReplace(_ context.Context, id string) error {
	f.ids = append(f.ids, id)
	return nil
}

type rsEnq struct {
	tasks []*asynq.Task
	err   error
}

func (e *rsEnq) Enqueue(t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	if e.err != nil {
		return nil, e.err
	}
	e.tasks = append(e.tasks, t)
	return &asynq.TaskInfo{}, nil
}

type rsUnused struct{ ids []string }

func (u *rsUnused) DeleteUserFileIfUnused(_ context.Context, _, id string) (bool, error) {
	u.ids = append(u.ids, id)
	return true, nil
}

func TestResearchSourceWriter_NewReportBecomesTopicSource(t *testing.T) {
	lib := &rsLibrary{id: "uf-new", created: true}
	fs := &rsFiles{copies: map[string]string{}}
	enq := &rsEnq{}
	w := NewResearchSourceWriter(fs, lib, &rsVersions{}, &rsFinalizer{}, enq, &rsUnused{})
	saved, err := w.WriteReport(context.Background(), ResearchReport{
		OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: "Klima/wandel", Markdown: []byte("# Klima\n\nText"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved != (SavedReport{UserFileID: "uf-new", CopyID: "new-copy", Indexing: true}) {
		t.Fatalf("saved = %+v", saved)
	}
	if lib.origin != userfiles.OriginResearch || lib.name != "Klima-wandel.md" || string(lib.got) != "# Klima\n\nText" {
		t.Fatalf("library got origin %q name %q", lib.origin, lib.name)
	}
	if len(fs.created) != 1 {
		t.Fatalf("copies = %v", fs.created)
	}
	c := fs.created[0]
	if c.KbID != "kb" || c.UploadedBy != "u" || c.Origin != "research" || c.Type != "text/markdown" || c.UserFileID != "uf-new" || c.Name != "Klima/wandel" {
		t.Fatalf("copy = %+v", c)
	}
	if len(enq.tasks) != 1 || enq.tasks[0].Type() != jobs.TypeFileProcessing {
		t.Fatalf("tasks = %v", enq.tasks)
	}
	var p jobs.FileProcessingPayload
	if err := json.Unmarshal(enq.tasks[0].Payload(), &p); err != nil || p.FileID != "new-copy" || p.UserFileID != "uf-new" || p.MimeType != "text/markdown" {
		t.Fatalf("payload = %s", enq.tasks[0].Payload())
	}
}

// Running a report again: the new file records the old one, and in the
// topic the new copy is marked to take the old copy's place (keeping the
// earlier library file), then the swap is tried at once.
func TestResearchSourceWriter_NewVersionReplacesTopicCopy(t *testing.T) {
	lib := &rsLibrary{id: "uf-new", created: true}
	fs := &rsFiles{copies: map[string]string{"kb/uf-old": "old-copy"}, markOK: true}
	ver, fin := &rsVersions{}, &rsFinalizer{}
	w := NewResearchSourceWriter(fs, lib, ver, fin, &rsEnq{}, &rsUnused{})
	if _, err := w.WriteReport(context.Background(), ResearchReport{
		OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r"), ReplacesUserFileID: "uf-old",
	}); err != nil {
		t.Fatal(err)
	}
	if len(ver.set) != 1 || ver.set[0] != [2]string{"uf-new", "uf-old"} {
		t.Fatalf("versions = %v", ver.set)
	}
	if len(fs.marked) != 1 || fs.marked[0] != [2]string{"new-copy", "old-copy"} {
		t.Fatalf("marked = %v", fs.marked)
	}
	if len(fin.ids) != 1 || fin.ids[0] != "new-copy" {
		t.Fatalf("finalized = %v", fin.ids)
	}
}

func TestResearchSourceWriter_LibraryOnlyAndDedup(t *testing.T) {
	// No topic: library file only.
	lib := &rsLibrary{id: "uf", created: true}
	fs := &rsFiles{copies: map[string]string{}}
	w := NewResearchSourceWriter(fs, lib, nil, nil, &rsEnq{}, nil)
	saved, err := w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", Goal: "g", Markdown: []byte("r")})
	if err != nil || saved != (SavedReport{UserFileID: "uf"}) || len(fs.created) != 0 {
		t.Fatalf("saved %+v err %v copies %v", saved, err, fs.created)
	}
	// The same report already in the topic: its copy is kept, nothing queued.
	lib = &rsLibrary{id: "uf"}
	fs = &rsFiles{copies: map[string]string{"kb/uf": "have"}}
	enq := &rsEnq{}
	w = NewResearchSourceWriter(fs, lib, nil, nil, enq, nil)
	saved, err = w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r")})
	if err != nil || saved != (SavedReport{UserFileID: "uf", CopyID: "have"}) || len(fs.created) != 0 || len(enq.tasks) != 0 {
		t.Fatalf("saved %+v err %v copies %v tasks %d", saved, err, fs.created, len(enq.tasks))
	}
	// Empty report: refused before anything is stored.
	lib = &rsLibrary{id: "uf"}
	w = NewResearchSourceWriter(&rsFiles{}, lib, nil, nil, nil, nil)
	if _, err := w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", Goal: "g", Markdown: []byte("  \n")}); err == nil || lib.origin != "" {
		t.Fatalf("empty report: err %v, stored %v", err, lib.origin != "")
	}
}

// Oracle: a new version takes the earlier report's place in the topic
// (NewVersionReplacesTopicCopy). When the new text is already in the topic
// (an earlier run wrote it), that copy takes the place instead of no swap at
// all, and nothing is queued, so the caller must tell the user itself.
func TestResearchSourceWriter_NewVersionAlreadyInTopicReplacesEarlierCopy(t *testing.T) {
	lib := &rsLibrary{id: "uf-same"}
	fs := &rsFiles{copies: map[string]string{"kb/uf-same": "have", "kb/uf-old": "old-copy"}, markOK: true}
	fin, enq := &rsFinalizer{}, &rsEnq{}
	w := NewResearchSourceWriter(fs, lib, &rsVersions{}, fin, enq, &rsUnused{})
	saved, err := w.WriteReport(context.Background(), ResearchReport{
		OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r"), ReplacesUserFileID: "uf-old",
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved != (SavedReport{UserFileID: "uf-same", CopyID: "have"}) {
		t.Fatalf("saved = %+v, want the existing copy and nothing indexing", saved)
	}
	if len(fs.marked) != 1 || fs.marked[0] != [2]string{"have", "old-copy"} {
		t.Fatalf("marked = %v, want the existing copy to replace the earlier one", fs.marked)
	}
	if len(fin.ids) != 1 || fin.ids[0] != "have" {
		t.Fatalf("finalized = %v", fin.ids)
	}
	if len(fs.created) != 0 || len(enq.tasks) != 0 {
		t.Fatalf("created %v, tasks %d: want neither", fs.created, len(enq.tasks))
	}
}

// Oracle: the runner is told once the report is searchable. A failed copy
// of the same report is queued again as the file retry does, and its
// ingest's end tells them; a copy already being indexed may be a re-embed
// that tells nobody (CodeRabbit on #314), so the run's end tells them.
func TestResearchSourceWriter_ExistingCopyByState(t *testing.T) {
	for _, tc := range []struct {
		state    string
		indexing bool
		requeued bool
	}{
		{"completed", false, false},
		{"processing", false, false},
		{"pending", false, false},
		{"error", true, true},
	} {
		t.Run(tc.state, func(t *testing.T) {
			lib := &rsLibrary{id: "uf"}
			fs := &rsFiles{copies: map[string]string{"kb/uf": "have"}, states: map[string]string{"have": tc.state}}
			enq := &rsEnq{}
			w := NewResearchSourceWriter(fs, lib, nil, nil, enq, nil)
			saved, err := w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r")})
			if err != nil || saved.CopyID != "have" || saved.Indexing != tc.indexing {
				t.Fatalf("saved %+v err %v, want indexing %v", saved, err, tc.indexing)
			}
			if got := len(enq.tasks) == 1 && enq.tasks[0].Type() == jobs.TypeReEmbedding; got != tc.requeued {
				t.Fatalf("requeued = %v (tasks %d), want %v", got, len(enq.tasks), tc.requeued)
			}
		})
	}
}

// Oracle: the file retry endpoint — a reset copy that cannot be queued goes
// back to error instead of sitting in pending with no task behind it.
func TestResearchSourceWriter_FailedCopyUnqueuedBackToError(t *testing.T) {
	lib := &rsLibrary{id: "uf"}
	fs := &rsFiles{copies: map[string]string{"kb/uf": "have"}, states: map[string]string{"have": "error"}}
	w := NewResearchSourceWriter(fs, lib, nil, nil, &rsEnq{err: errors.New("redis down")}, nil)
	saved, err := w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r")})
	if err != nil || saved.CopyID != "have" || saved.Indexing {
		t.Fatalf("saved %+v err %v, want the copy, not indexing", saved, err)
	}
	if len(fs.reset) != 1 || len(fs.errored) != 1 || fs.errored[0] != "have" {
		t.Fatalf("reset %v errored %v, want the reset copy back in error", fs.reset, fs.errored)
	}
}

// Oracle: a rerun's copy takes the earlier report's place however it was
// found — also when a concurrent run of the same text inserted it first.
func TestResearchSourceWriter_InsertConflictStillReplaces(t *testing.T) {
	lib := &rsLibrary{id: "uf"}
	fs := &rsFiles{copies: map[string]string{"kb/uf-old": "old-copy"}, createErr: &pgconn.PgError{Code: "23505"}, markOK: true}
	fs.onCreate = func() { fs.copies["kb/uf"] = "theirs" }
	fin := &rsFinalizer{}
	w := NewResearchSourceWriter(fs, lib, &rsVersions{}, fin, &rsEnq{}, nil)
	saved, err := w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r"), ReplacesUserFileID: "uf-old"})
	if err != nil || saved.CopyID != "theirs" {
		t.Fatalf("saved %+v err %v", saved, err)
	}
	if len(fs.marked) != 1 || fs.marked[0] != [2]string{"theirs", "old-copy"} || len(fin.ids) != 1 {
		t.Fatalf("marked %v finalized %v, want the found copy to replace the earlier one", fs.marked, fin.ids)
	}
}

// A failure after the library file was created takes the new file back
// (only while unused), so a failed write charges no quota.
func TestResearchSourceWriter_FailureDropsNewFile(t *testing.T) {
	lib := &rsLibrary{id: "uf-new", created: true}
	fs := &rsFiles{copies: map[string]string{}}
	unused := &rsUnused{}
	w := NewResearchSourceWriter(fs, lib, nil, nil, &rsEnq{err: errors.New("redis down")}, unused)
	if _, err := w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r")}); err == nil {
		t.Fatal("expected the enqueue error")
	}
	if len(fs.deleted) != 1 || fs.deleted[0] != "new-copy" || len(unused.ids) != 1 || unused.ids[0] != "uf-new" {
		t.Fatalf("deleted copies %v, dropped files %v", fs.deleted, unused.ids)
	}

	// A copy that a concurrent write added meanwhile (unique violation) is
	// taken as the copy, not an error.
	lib = &rsLibrary{id: "uf"}
	fs = &rsFiles{copies: map[string]string{}, createErr: &pgconn.PgError{Code: "23505"}}
	w = NewResearchSourceWriter(fs, lib, nil, nil, nil, nil)
	fs.copies["kb/uf"] = ""
	if _, err := w.WriteReport(context.Background(), ResearchReport{OwnerID: "u", KBID: "kb", Goal: "g", Markdown: []byte("r")}); err == nil {
		t.Fatal("a unique violation with no copy found must fail")
	}
}

// Oracle: an upload into a full topic is refused (kbFileLimitReached); a
// report is not lost over it — it stays in the library, without a copy.
func TestResearchSourceWriter_FullTopicKeepsLibraryOnly(t *testing.T) {
	lib := &rsLibrary{id: "uf-new", created: true}
	fs := &rsFiles{copies: map[string]string{}, full: true}
	enq := &rsEnq{}
	w := NewResearchSourceWriter(fs, lib, &rsVersions{}, &rsFinalizer{}, enq, &rsUnused{})
	saved, err := w.WriteReport(context.Background(), ResearchReport{
		OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: "Klima", Markdown: []byte("# Klima\n\nText"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved != (SavedReport{UserFileID: "uf-new"}) || len(fs.created) != 0 || len(enq.tasks) != 0 {
		t.Fatalf("saved=%+v created=%v tasks=%d, want the library file only, nothing indexing", saved, fs.created, len(enq.tasks))
	}
}

// Oracle: files.name is varchar(255) (migration 0076/0001); the endpoint
// takes goals up to 2000 characters, so the copy's name must be cut to fit.
func TestResearchSourceWriter_LongGoalFitsTheName(t *testing.T) {
	lib := &rsLibrary{id: "uf-new", created: true}
	fs := &rsFiles{copies: map[string]string{}}
	w := NewResearchSourceWriter(fs, lib, &rsVersions{}, &rsFinalizer{}, &rsEnq{}, &rsUnused{})
	goal := strings.Repeat("ä", 1500)
	if _, err := w.WriteReport(context.Background(), ResearchReport{
		OwnerID: "u", UploaderID: "u", KBID: "kb", Goal: goal, Markdown: []byte("# R\n\nText"),
	}); err != nil {
		t.Fatal(err)
	}
	if len(fs.created) != 1 {
		t.Fatalf("created %d copies, want 1", len(fs.created))
	}
	if n := utf8.RuneCountInString(fs.created[0].Name); n > 255 {
		t.Fatalf("copy name has %d characters, want at most 255", n)
	}
}
