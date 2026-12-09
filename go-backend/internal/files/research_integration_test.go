//go:build integration

package files_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// researchFixture is a user and a topic, removed again after the test.
func researchFixture(t *testing.T, pool *pgxpool.Pool) (userID, kbID string, stor storage.Storage) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('research-'||gen_random_uuid(), 'x', 'user') RETURNING id::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO knowledge_bases (name, description, visibility) VALUES ('research-fixture', 'fixture', 'public') RETURNING id::text`).Scan(&kbID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM research_runs WHERE user_id = $1::uuid`, userID)    //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM files WHERE kb_id = $1::uuid`, kbID)                //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM user_files WHERE owner_user_id = $1::uuid`, userID) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM chats WHERE user_id = $1::uuid`, userID)            //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, kbID)         //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, userID)                 //nolint:errcheck
	})
	s, err := storage.New(storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return userID, kbID, s
}

func researchWriter(pool *pgxpool.Pool, stor storage.Storage) (*files.ResearchSourceWriter, *userfiles.PGStore) {
	lib := userfiles.NewStore(pool)
	return files.NewResearchSourceWriter(files.NewStore(pool), userfiles.NewIngester(lib, stor, nil), lib,
		files.NewSwapFinalizer(pool, cascade.New(pool, nil, stor)), nil, cascade.New(pool, nil, stor)), lib
}

type memFile struct{ *bytes.Reader }

func (memFile) Close() error { return nil }

// Oracle: a research report is listed with its run (Word export, run
// again) — also when the user already held the same bytes as an upload:
// dedup then keeps that row, which becomes the report.
func TestResearchReportTakesOverIdenticalUpload(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userID, _, stor := researchFixture(t, pool)
	md := []byte("# Klimawandel\n\nDer Bericht.\n")
	lib := userfiles.NewStore(pool)
	up, created, err := userfiles.NewIngester(lib, stor, nil).Ingest(ctx, userID, &uploadcheck.Upload{
		File: memFile{bytes.NewReader(md)}, Header: &multipart.FileHeader{Filename: "bericht.md", Size: int64(len(md))}, MimeType: "text/markdown",
	})
	if err != nil || !created || up.Origin != userfiles.OriginUpload {
		t.Fatalf("upload = %+v created %v, %v", up, created, err)
	}
	writer, _ := researchWriter(pool, stor)
	saved, err := writer.WriteReport(ctx, files.ResearchReport{OwnerID: userID, Goal: "Klimawandel", Markdown: md})
	if err != nil || saved.UserFileID != up.ID {
		t.Fatalf("saved = %+v, %v; want the upload's row", saved, err)
	}
	f, err := lib.Get(ctx, userID, up.ID)
	if err != nil || f.Origin != userfiles.OriginResearch {
		t.Fatalf("origin = %q, %v; want research", f.Origin, err)
	}
}

// Oracle: migration 0133 — 'research' is a library origin, an unknown one
// is still refused.
func TestResearchOriginCheck(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userID, _, _ := researchFixture(t, pool)
	insert := func(origin string) error {
		_, err := pool.Exec(ctx, `INSERT INTO user_files (id, owner_user_id, name, mime, size, sha256, storage_path, origin)
			VALUES (gen_random_uuid(), $1::uuid, 'r.md', 'text/markdown', 1, md5(random()::text), 'p', $2)`, userID, origin)
		return err
	}
	if err := insert("research"); err != nil {
		t.Fatalf("research origin refused: %v", err)
	}
	if err := insert("chat"); err == nil {
		t.Fatal("an unknown origin was accepted")
	}
}

// Oracle: the run lifecycle of research_runs — running runs are listed and
// counted, complete records the file and addresses, a late end changes
// nothing, and the library shows the run as the file's metadata.
func TestResearchRunsAndWriterEndToEnd(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userID, kbID, stor := researchFixture(t, pool)
	runs := research.NewRunStore(pool)

	run, err := runs.Create(ctx, research.NewRun{UserID: userID, KBID: kbID, Goal: "Klimawandel", Mode: "web", Language: "de", MaxSteps: 5})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := runs.ListRunning(ctx, userID, kbID); err != nil || len(list) != 1 || list[0].ID != run.ID {
		t.Fatalf("running = %v, %v", list, err)
	}
	if _, err := runs.Create(ctx, research.NewRun{UserID: userID, KBID: kbID, Goal: "x", Mode: "web", Language: "de", MaxSteps: 5, MaxRunning: 1}); !errors.Is(err, research.ErrBusy) {
		t.Fatalf("create at the cap = %v, want ErrBusy", err)
	}
	if err := runs.SetProgress(ctx, run.ID, []byte(`{"type":"searching"}`)); err != nil {
		t.Fatal(err)
	}

	writer, lib := researchWriter(pool, stor)
	md := research.ReportMarkdown("Klimawandel", "de", "Bericht.", []research.ReportSource{{Title: "A", URL: "https://a.example/"}})
	saved, err := writer.WriteReport(ctx, files.ResearchReport{OwnerID: userID, UploaderID: userID, KBID: kbID, Goal: "Klimawandel", Markdown: md})
	ufID, copyID := saved.UserFileID, saved.CopyID
	if err != nil || ufID == "" || copyID == "" {
		t.Fatalf("write = %+v %v", saved, err)
	}
	if err := runs.Complete(ctx, run.ID, ufID, []string{"https://a.example/"}); err != nil {
		t.Fatal(err)
	}
	if ended, err := runs.End(ctx, run.ID, research.RunCancelled, "late"); err != nil || ended {
		t.Fatalf("end of a complete run = %v, %v; want it kept", ended, err)
	}
	got, err := runs.Get(ctx, run.ID)
	if err != nil || got.Status != research.RunComplete || got.UserFileID != ufID || string(got.Progress) == "" {
		t.Fatalf("run = %+v, %v", got, err)
	}
	if list, _ := runs.ListRunning(ctx, userID, kbID); len(list) != 0 {
		t.Fatalf("still running: %v", list)
	}

	var origin, uploadedBy, mime string
	if err := pool.QueryRow(ctx, `SELECT origin, COALESCE(uploaded_by::text, ''), type FROM files WHERE id = $1::uuid`, copyID).Scan(&origin, &uploadedBy, &mime); err != nil {
		t.Fatal(err)
	}
	if origin != "research" || uploadedBy != userID || mime != "text/markdown" {
		t.Fatalf("copy origin %q uploader %q type %q", origin, uploadedBy, mime)
	}
	f, err := lib.Get(ctx, userID, ufID)
	if err != nil {
		t.Fatal(err)
	}
	if f.Origin != userfiles.OriginResearch || f.Name != "Klimawandel.md" || f.Research == nil ||
		f.Research.Goal != "Klimawandel" || f.Research.RunID != run.ID || f.Research.KBID != kbID ||
		len(f.Research.URLs) != 1 || f.Research.URLs[0] != "https://a.example/" {
		t.Fatalf("library file = %+v research %+v", f, f.Research)
	}
	if list, _, err := lib.List(ctx, userID, 50, 0); err != nil || len(list) != 1 || list[0].Research == nil {
		t.Fatalf("list = %v, %v", list, err)
	}

	// Run again: the new report is a new version of the old one, and in the
	// topic its copy is marked to take the old copy's place.
	run2, err := runs.Create(ctx, research.NewRun{UserID: userID, KBID: kbID, Goal: "Klimawandel", Mode: "web", Language: "de", MaxSteps: 5, ReplacesUserFileID: ufID})
	if err != nil || run2.ReplacesUserFileID != ufID {
		t.Fatalf("run2 = %+v, %v", run2, err)
	}
	saved2, err := writer.WriteReport(ctx, files.ResearchReport{OwnerID: userID, UploaderID: userID, KBID: kbID, Goal: "Klimawandel",
		Markdown: []byte("# Klimawandel\n\nNeuer Bericht.\n"), ReplacesUserFileID: ufID})
	if err != nil {
		t.Fatal(err)
	}
	uf2, copy2 := saved2.UserFileID, saved2.CopyID
	var replaces, pendingOf string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(replaces_id::text, '') FROM user_files WHERE id = $1::uuid`, uf2).Scan(&replaces); err != nil || replaces != ufID {
		t.Fatalf("replaces_id = %q, %v", replaces, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(pending_replace_of::text, '') FROM files WHERE id = $1::uuid`, copy2).Scan(&pendingOf); err != nil || pendingOf != copyID {
		t.Fatalf("pending_replace_of = %q, %v; want the old copy", pendingOf, err)
	}

	// Deleting the report removes its run (cascade's explicit step) and
	// clears the later run's earlier-version link.
	if _, err := pool.Exec(ctx, `DELETE FROM files WHERE kb_id = $1::uuid`, kbID); err != nil {
		t.Fatal(err)
	}
	if gone, err := cascade.New(pool, nil, stor).DeleteUserFileIfUnused(ctx, userID, ufID); err != nil || !gone {
		t.Fatalf("delete = %v, %v", gone, err)
	}
	var left int
	var link *string
	if err := pool.QueryRow(ctx, `SELECT count(*)::int FROM research_runs WHERE id = $1::uuid`, run.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("run of the deleted report left: %d, %v", left, err)
	}
	if err := pool.QueryRow(ctx, `SELECT replaces_user_file_id::text FROM research_runs WHERE id = $1::uuid`, run2.ID).Scan(&link); err != nil || link != nil {
		t.Fatalf("replaces link = %v, %v", link, err)
	}
}

// Oracle: the decision on Atlas#314 — every old research chat becomes a
// research library file of its owner with a run row as its metadata, a
// chat without a report is deleted, and a second pass changes nothing. The
// Codex review of the backfill: a research chat was private to its author,
// so the report goes to the library only (no topic copy other members see);
// follow-up turns and the academic import's paper list are kept; a chat
// still in use (younger than the minimum age) is left alone.
func TestLegacyChatBackfill(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userID, kbID, stor := researchFixture(t, pool)

	chat := func(typ, title string, msgs ...[3]string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id, user_id, title, type, updated_at) VALUES ($1::uuid, $2::uuid, $3, $4, now() - interval '1 day') RETURNING id::text`,
			kbID, userID, title, typ).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for i, m := range msgs {
			var src any
			if m[2] != "" {
				src = m[2]
			}
			if _, err := pool.Exec(ctx, `INSERT INTO messages (chat_id, role, content, sources, created_at) VALUES ($1::uuid, $2, $3, $4::jsonb, now() - interval '1 day' + make_interval(secs => $5))`,
				id, m[0], m[1], src, i); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	findings, _ := json.Marshal([]research.Finding{{Content: "f", Sources: []research.SourceRef{{FileName: "Seite", URL: "https://x.example/"}}}})
	withReport := chat("research", "Klimawandel",
		[3]string{"user", "Klimawandel heute", ""},
		[3]string{"ai", "Der Bericht.", string(findings)},
		[3]string{"user", "Und morgen?", ""},
		[3]string{"ai", "Die Nachfrage-Antwort.", `[{"index":1,"fileName":"a.pdf","fileId":"x","content":"c","score":1,"pages":[3]}]`})
	academic := chat("academic-research", "Paper",
		[3]string{"ai", "Alter Bericht.", `[{"id":"p1","title":"Ein Paper","authors":["Ada Lovelace"],"year":1843,"doi":"10.1000/xyz","url":""}]`})
	empty := chat("research", "Abgebrochen")
	normal := chat("chat", "Ein Gespräch", [3]string{"user", "hallo", ""})
	// The old SaveResearchResults wrote question and report in one
	// transaction: same created_at. The report's id sorts first here, yet the
	// question must stay the goal and not become a follow-up.
	sameTime := chat("research", "Gleichzeitig")
	if _, err := pool.Exec(ctx, `INSERT INTO messages (id, chat_id, role, content, created_at) VALUES
		('00000000-0000-4000-8000-000000000001', $1::uuid, 'ai', 'Bericht zur gleichen Zeit.', now() - interval '1 day'),
		('ffffffff-ffff-4fff-8fff-ffffffffffff', $1::uuid, 'user', 'Frage zur gleichen Zeit', now() - interval '1 day')`, sameTime); err != nil {
		t.Fatal(err)
	}
	var young string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id, user_id, title, type) VALUES ($1::uuid, $2::uuid, 'Läuft noch', 'research') RETURNING id::text`,
		kbID, userID).Scan(&young); err != nil {
		t.Fatal(err)
	}

	writer, lib := researchWriter(pool, stor)
	// Only the fixture user's chats: another user's chats in a shared
	// database must not be moved into a library that vanishes with the test.
	bf := research.NewLegacyChatBackfill(pool, writer).WithMinAge(time.Hour).WithOwner(userID)
	moved, dropped, err := bf.Backfill(ctx)
	if err != nil || moved != 3 || dropped != 1 {
		t.Fatalf("backfill = %d moved, %d dropped, %v", moved, dropped, err)
	}
	var chats int
	if err := pool.QueryRow(ctx, `SELECT count(*)::int FROM chats WHERE id = ANY($1::uuid[])`, []string{withReport, academic, empty}).Scan(&chats); err != nil || chats != 0 {
		t.Fatalf("research chats left: %d, %v", chats, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*)::int FROM chats WHERE id = ANY($1::uuid[])`, []string{normal, young}).Scan(&chats); err != nil || chats != 2 {
		t.Fatalf("a normal or young chat was touched: %d left of 2, %v", chats, err)
	}

	var ufID, goal, mode string
	var urls []byte
	if err := pool.QueryRow(ctx, `SELECT user_file_id::text, goal, mode, source_urls FROM research_runs WHERE legacy_chat_id = $1::uuid`, withReport).
		Scan(&ufID, &goal, &mode, &urls); err != nil {
		t.Fatal(err)
	}
	if goal != "Klimawandel heute" || mode != "web" || !strings.Contains(string(urls), "https://x.example/") {
		t.Fatalf("run goal %q mode %q urls %s", goal, mode, urls)
	}
	f, err := lib.Get(ctx, userID, ufID)
	if err != nil || f.Origin != userfiles.OriginResearch || len(f.KBs) != 0 {
		t.Fatalf("library file = %+v, %v; want a research file in no topic", f, err)
	}
	body, err := stor.ReadFile(ctx, f.StoragePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Der Bericht.", "Und morgen?", "Die Nachfrage-Antwort.", "_Quellen: a.pdf (S. 3)_", "## Quellen"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("report body lacks %q: %q", want, body)
		}
	}

	var acadUF string
	if err := pool.QueryRow(ctx, `SELECT user_file_id::text, source_urls FROM research_runs WHERE legacy_chat_id = $1::uuid`, academic).
		Scan(&acadUF, &urls); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(urls), "https://doi.org/10.1000/xyz") {
		t.Fatalf("academic urls = %s", urls)
	}
	af, err := lib.Get(ctx, userID, acadUF)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := stor.ReadFile(ctx, af.StoragePath); err != nil || !strings.Contains(string(body), "Ada Lovelace: Ein Paper (1843)") {
		t.Fatalf("academic body = %q, %v", body, err)
	}

	var sameGoal string
	if err := pool.QueryRow(ctx, `SELECT goal FROM research_runs WHERE legacy_chat_id = $1::uuid`, sameTime).Scan(&sameGoal); err != nil || sameGoal != "Frage zur gleichen Zeit" {
		t.Fatalf("same-time goal = %q, %v; want the question", sameGoal, err)
	}

	if moved, dropped, err := bf.Backfill(ctx); err != nil || moved+dropped != 0 {
		t.Fatalf("second run = %d, %d, %v", moved, dropped, err)
	}
}

// Oracle: CodeRabbit review of #301 — Cancel and MarkStoring compete for
// the row and exactly one wins; a run's age counts from its last start, the
// same for Get, ListRunning and the cap.
func TestResearchRunsCancelStoringAndStaleness(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userID, kbID, _ := researchFixture(t, pool)
	runs := research.NewRunStore(pool)
	newRun := func() *research.Run {
		t.Helper()
		r, err := runs.Create(ctx, research.NewRun{UserID: userID, KBID: kbID, Goal: "g", Mode: "web", Language: "de", MaxSteps: 5})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	a := newRun()
	if ok, err := runs.Start(ctx, a.ID); err != nil || !ok {
		t.Fatalf("start = %v, %v", ok, err)
	}
	if ok, err := runs.Cancel(ctx, a.ID); err != nil || !ok {
		t.Fatalf("cancel = %v, %v", ok, err)
	}
	if ok, err := runs.MarkStoring(ctx, a.ID); err != nil || ok {
		t.Fatalf("storing after cancel = %v, %v; want false", ok, err)
	}
	// The worker's failure after the cancel won changes nothing and tells
	// nobody (End: false).
	if ended, err := runs.End(ctx, a.ID, research.RunFailed, "LLM down"); err != nil || ended {
		t.Fatalf("End after Cancel = %v, %v; want false", ended, err)
	}
	if ok, err := runs.Start(ctx, a.ID); err != nil || ok {
		t.Fatalf("start after cancel = %v, %v; want false", ok, err)
	}

	b := newRun()
	if ok, err := runs.MarkStoring(ctx, b.ID); err != nil || !ok {
		t.Fatalf("storing = %v, %v", ok, err)
	}
	if ok, err := runs.Cancel(ctx, b.ID); err != nil || ok {
		t.Fatalf("cancel while storing = %v, %v; want false", ok, err)
	}
	if got, _ := runs.Get(ctx, b.ID); got.Status != research.RunRunning || !research.Storing(got) {
		t.Fatalf("storing run = %+v", got)
	}

	// Long in the queue, but started just now: still working everywhere.
	if _, err := pool.Exec(ctx, `UPDATE research_runs SET created_at = now() - interval '5 hours', started_at = now() WHERE id = $1::uuid`, b.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := runs.Get(ctx, b.ID); got.Status != research.RunRunning {
		t.Fatalf("recently started run reads %q", got.Status)
	}
	if list, _ := runs.ListRunning(ctx, userID, kbID); len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("running = %v", list)
	}
	if _, err := runs.Create(ctx, research.NewRun{UserID: userID, KBID: kbID, Goal: "x", Mode: "web", Language: "de", MaxSteps: 5, MaxRunning: 1}); !errors.Is(err, research.ErrBusy) {
		t.Fatalf("create at the cap = %v, want ErrBusy", err)
	}
	// Started long ago: gone everywhere.
	if _, err := pool.Exec(ctx, `UPDATE research_runs SET started_at = now() - interval '5 hours' WHERE id = $1::uuid`, b.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := runs.Get(ctx, b.ID); got.Status != research.RunFailed {
		t.Fatalf("stale run reads %q", got.Status)
	}
	if list, _ := runs.ListRunning(ctx, userID, kbID); len(list) != 0 {
		t.Fatalf("stale run listed: %v", list)
	}
}

// interferingWriter adds a follow-up to a chat while its report is being
// written, as a user still asking in the old chat during the move would.
type interferingWriter struct {
	research.ReportWriter
	once func()
}

func (w *interferingWriter) WriteReport(ctx context.Context, r files.ResearchReport) (files.SavedReport, error) {
	saved, err := w.ReportWriter.WriteReport(ctx, r)
	if w.once != nil {
		w.once()
		w.once = nil
	}
	return saved, err
}

// Oracle: a chat that changed during its move stays and is moved again
// later; its run must then describe the newer report, and the superseded
// one must not linger in the library without its run.
func TestLegacyChatBackfill_ChangedChatMovesAgain(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userID, kbID, stor := researchFixture(t, pool)
	var chatID string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id, user_id, title, type, updated_at) VALUES ($1::uuid, $2::uuid, 'K', 'research', now() - interval '1 day') RETURNING id::text`,
		kbID, userID).Scan(&chatID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO messages (chat_id, role, content, created_at) VALUES
		($1::uuid, 'user', 'Frage', now() - interval '1 day'), ($1::uuid, 'ai', 'Bericht A.', now() - interval '1 day' + interval '1 second')`, chatID); err != nil {
		t.Fatal(err)
	}
	inner, lib := researchWriter(pool, stor)
	w := &interferingWriter{ReportWriter: inner, once: func() {
		if _, err := pool.Exec(ctx, `INSERT INTO messages (chat_id, role, content, created_at) VALUES ($1::uuid, 'user', 'Nachfrage', now() - interval '1 day' + interval '2 seconds')`, chatID); err != nil {
			t.Error(err)
		}
	}}
	bf := research.NewLegacyChatBackfill(pool, w).WithMinAge(time.Hour).WithOwner(userID)
	if moved, _, err := bf.Backfill(ctx); err != nil || moved != 0 {
		t.Fatalf("first pass moved %d, %v; want the changed chat kept", moved, err)
	}
	var first string
	if err := pool.QueryRow(ctx, `SELECT user_file_id::text FROM research_runs WHERE legacy_chat_id = $1::uuid`, chatID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if moved, _, err := bf.Backfill(ctx); err != nil || moved != 1 {
		t.Fatalf("second pass moved %d, %v", moved, err)
	}
	var second string
	if err := pool.QueryRow(ctx, `SELECT user_file_id::text FROM research_runs WHERE legacy_chat_id = $1::uuid`, chatID).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("the run still points at the report from before the follow-up")
	}
	f, err := lib.Get(ctx, userID, second)
	if err != nil || f == nil {
		t.Fatalf("newer report: %v", err)
	}
	if body, err := stor.ReadFile(ctx, f.StoragePath); err != nil || !strings.Contains(string(body), "Nachfrage") {
		t.Fatalf("newer report body = %q, %v", body, err)
	}
	// The earlier report stays as the newer one's earlier version.
	var replaces string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(replaces_id::text, '') FROM user_files WHERE id = $1::uuid`, second).Scan(&replaces); err != nil {
		t.Fatal(err)
	}
	if replaces != first {
		t.Fatalf("newer report replaces %q, want the earlier report %q", replaces, first)
	}
}

// Oracle: API.md — at most 3 runs working per user; requests at once must
// not all pass the count (Codex review: count and insert are one locked step).
func TestResearchRunsCapUnderConcurrency(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userID, kbID, _ := researchFixture(t, pool)
	// A few connections are enough to race the requests; a shared dev
	// database has few to spare.
	cfg := pool.Config().Copy()
	cfg.MaxConns = 3
	small, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(small.Close)
	runs := research.NewRunStore(small)
	const tries, limit = 8, 3
	var wg sync.WaitGroup
	var mu sync.Mutex
	created, busy := 0, 0
	for range tries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := runs.Create(ctx, research.NewRun{UserID: userID, KBID: kbID, Goal: "g", Mode: "web", Language: "de", MaxSteps: 5, MaxRunning: limit})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				created++
			case errors.Is(err, research.ErrBusy):
				busy++
			default:
				t.Errorf("create: %v", err)
			}
		}()
	}
	wg.Wait()
	if created != limit || busy != tries-limit {
		t.Fatalf("created %d, busy %d; want %d and %d", created, busy, limit, tries-limit)
	}
}
