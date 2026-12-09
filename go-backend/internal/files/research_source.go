package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"strings"
	"unicode/utf8"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// researchMime is the type a research report is stored and parsed as.
const researchMime = "text/markdown"

// ResearchLibrary is the library surface the research writer needs
// (*userfiles.Ingester).
type ResearchLibrary interface {
	IngestOrigin(ctx context.Context, ownerID string, up *uploadcheck.Upload, origin string) (*userfiles.UserFile, bool, error)
}

// ResearchFiles is the files-side surface the research writer needs (*PGStore).
type ResearchFiles interface {
	CreateFile(ctx context.Context, data CreateFileData) (*FileRecord, error)
	GetKBCopy(ctx context.Context, kbID, userFileID string) (string, error)
	MarkPendingReplace(ctx context.Context, newCopy, oldCopy string, deleteOld bool) (bool, error)
	DeleteFileRecord(ctx context.Context, id string) error
	// KBHasRoomFor reports whether kbID takes one more file of size bytes
	// under the caps an upload has (kbFileLimitReached).
	KBHasRoomFor(ctx context.Context, kbID string, size int64) (bool, error)
}

// ResearchReport is a finished research run's report, to be stored.
type ResearchReport struct {
	OwnerID string // the user who ran it: owns the library file
	// UploaderID is the topic copy's uploaded_by: the runner, who is then
	// told when it is indexed. "" leaves it empty and tells no one (the
	// backfill of old research chats).
	UploaderID string
	// KBID is the topic the copy goes into; "" stores the library file only
	// (the topic is gone, or its owner may no longer add sources there).
	KBID     string
	Goal     string // the topic copy's name; the library name is derived from it
	Markdown []byte
	// ReplacesUserFileID is the earlier report this one is a new version of
	// ("" for none). The new file records it, and in KBID the new copy takes
	// the old copy's place once indexed.
	ReplacesUserFileID string
}

// ResearchSourceWriter stores a research report as a library source (the
// research-execution job, Atlas#314): a library file of origin "research"
// owned by the runner, and a copy of it in the topic the run was started
// from, queued for ingest like a text source. A new version of an earlier
// report records the lineage and, in that topic, replaces the old copy the
// way the library's replace does (SwapFinalizer removes it once the new one
// is indexed; the old library file stays as the earlier version).
type ResearchSourceWriter struct {
	files     ResearchFiles
	library   ResearchLibrary
	versions  LibraryVersions
	finalizer ReplaceFinalizer
	enq       taskEnqueuer
	unused    UnusedUserFileDeleter
}

// NewResearchSourceWriter wires the writer. versions, finalizer, enq and
// unused may be nil (tests): then no lineage, no swap, no ingest, no cleanup.
func NewResearchSourceWriter(files ResearchFiles, library ResearchLibrary, versions LibraryVersions,
	finalizer ReplaceFinalizer, enq taskEnqueuer, unused UnusedUserFileDeleter) *ResearchSourceWriter {
	return &ResearchSourceWriter{files: files, library: library, versions: versions,
		finalizer: finalizer, enq: enq, unused: unused}
}

// SavedReport is where WriteReport put a report.
type SavedReport struct {
	UserFileID string // the library file
	CopyID     string // the topic copy; "" when the topic got none
	// Indexing: CopyID is a new copy queued for ingest, and the ingest's end
	// tells the uploader (notifications.Producers.FileFinished). False: no
	// ingest follows, so nobody is told unless the caller does it.
	Indexing bool
}

// WriteReport stores r. The same report twice is one library file (dedup by
// content); a topic that holds it already keeps its copy, which then takes
// the earlier report's place there as a new copy would.
func (w *ResearchSourceWriter) WriteReport(ctx context.Context, r ResearchReport) (SavedReport, error) {
	if len(bytes.TrimSpace(r.Markdown)) == 0 {
		return SavedReport{}, errors.New("research report: empty")
	}
	up := &uploadcheck.Upload{
		File:     bytesFile{bytes.NewReader(r.Markdown)},
		Header:   &multipart.FileHeader{Filename: userfiles.ResearchLibraryName(r.Goal), Size: int64(len(r.Markdown))},
		MimeType: researchMime,
	}
	uf, created, err := w.library.IngestOrigin(ctx, r.OwnerID, up, userfiles.OriginResearch)
	if err != nil {
		return SavedReport{}, fmt.Errorf("research report: library: %w", err)
	}
	// A library file this call created goes again if what follows fails, so
	// a failed write charges nobody's quota (only while nothing uses it).
	dropNew := func() {
		if created && w.unused != nil {
			if _, err := w.unused.DeleteUserFileIfUnused(context.WithoutCancel(ctx), r.OwnerID, uf.ID); err != nil {
				slog.Warn("research report: remove unused new file", "userFileId", uf.ID, "error", err)
			}
		}
	}
	replaces := r.ReplacesUserFileID
	if replaces == uf.ID {
		replaces = "" // the very same text again: nothing to replace
	}
	// The lineage first, as the library's replace does: it holds whatever
	// happens to the topic below.
	if replaces != "" && w.versions != nil {
		if err := w.versions.SetReplaces(ctx, r.OwnerID, uf.ID, replaces); err != nil {
			// The earlier report may be gone meanwhile; the new one still counts.
			slog.Warn("research report: record version", "userFileId", uf.ID, "replaces", replaces, "error", err)
			replaces = ""
		}
	}
	if r.KBID == "" {
		return SavedReport{UserFileID: uf.ID}, nil
	}

	existing, err := w.files.GetKBCopy(ctx, r.KBID, uf.ID)
	if err != nil {
		dropNew()
		return SavedReport{}, fmt.Errorf("research report: find copy: %w", err)
	}
	if existing != "" {
		if replaces != "" {
			// The report is in this topic already (an earlier run wrote the
			// same text): that copy takes the earlier report's place. The
			// report is stored either way, so a failure here only logs.
			if marked, err := w.markReplace(ctx, r.KBID, existing, replaces); err != nil {
				slog.Warn("research report: replace earlier copy", "copyId", existing, "error", err)
			} else if marked {
				w.finalizeNow(ctx, existing)
			}
		}
		return SavedReport{UserFileID: uf.ID, CopyID: existing}, nil
	}
	// A full topic takes no copy, as it takes no upload: the report stays in
	// the library only.
	room, err := w.files.KBHasRoomFor(ctx, r.KBID, int64(len(r.Markdown)))
	if err != nil {
		dropNew()
		return SavedReport{}, fmt.Errorf("research report: check topic limits: %w", err)
	}
	if !room {
		slog.Info("research report: topic is full, kept in the library only", "kbId", r.KBID, "userFileId", uf.ID)
		return SavedReport{UserFileID: uf.ID}, nil
	}
	rec, err := w.files.CreateFile(ctx, CreateFileData{
		KbID: r.KBID, UploadedBy: r.UploaderID, Name: copyName(r.Goal), Type: researchMime, Size: len(r.Markdown),
		Origin: userfiles.OriginResearch, StoragePath: uf.StoragePath, UserFileID: uf.ID,
	})
	if err != nil {
		if pgxutil.IsUniqueViolation(err) {
			// A concurrent write of the same report added it meanwhile.
			copyID, gerr := w.files.GetKBCopy(ctx, r.KBID, uf.ID)
			if gerr == nil && copyID != "" {
				return SavedReport{UserFileID: uf.ID, CopyID: copyID}, nil
			}
		}
		dropNew()
		return SavedReport{}, fmt.Errorf("research report: create copy: %w", err)
	}
	dropCopy := func() {
		if derr := w.files.DeleteFileRecord(context.WithoutCancel(ctx), rec.ID); derr != nil {
			slog.Warn("research report: drop unqueued copy", "copyId", rec.ID, "error", derr)
		}
		dropNew()
	}

	// In this topic the new copy takes the earlier report's place. Marked
	// before the ingest is queued, so the ingest's end finds the mark.
	marked := false
	if replaces != "" {
		if marked, err = w.markReplace(ctx, r.KBID, rec.ID, replaces); err != nil {
			dropCopy()
			return SavedReport{}, err
		}
	}
	if err := w.enqueueIngest(rec, r.KBID, uf); err != nil {
		dropCopy() // a mark goes with the row
		return SavedReport{}, err
	}
	if marked {
		w.finalizeNow(ctx, rec.ID)
	}
	return SavedReport{UserFileID: uf.ID, CopyID: rec.ID, Indexing: w.enq != nil}, nil
}

// markReplace marks newCopy to take the place of the earlier report's copy
// in kbID, if that topic has one. False: no earlier copy, or another replace
// of it is under way (then both stay).
func (w *ResearchSourceWriter) markReplace(ctx context.Context, kbID, newCopy, replaces string) (bool, error) {
	oldCopy, err := w.files.GetKBCopy(ctx, kbID, replaces)
	if err != nil {
		return false, fmt.Errorf("research report: find earlier copy: %w", err)
	}
	if oldCopy == "" || oldCopy == newCopy {
		return false, nil
	}
	marked, err := w.files.MarkPendingReplace(ctx, newCopy, oldCopy, false)
	if err != nil {
		return false, fmt.Errorf("research report: mark replace: %w", err)
	}
	if !marked {
		slog.Info("research report: earlier copy busy, kept next to the new one", "copyId", oldCopy)
	}
	return marked, nil
}

// finalizeNow swaps a marked copy in if it is indexed already; otherwise its
// ingest's end does.
func (w *ResearchSourceWriter) finalizeNow(ctx context.Context, copyID string) {
	if w.finalizer == nil {
		return
	}
	if err := w.finalizer.FinalizeReplace(ctx, copyID); err != nil {
		slog.Warn("research report: finalize now failed; the ingest's end retries", "copyId", copyID, "error", err)
	}
}

// enqueueIngest queues the copy's ingest, as adding a text source does.
func (w *ResearchSourceWriter) enqueueIngest(rec *FileRecord, kbID string, uf *userfiles.UserFile) error {
	if w.enq == nil {
		return nil
	}
	payload, err := json.Marshal(jobs.FileProcessingPayload{
		FileID: rec.ID, KbID: kbID, FilePath: uf.StoragePath, OriginalName: rec.Name, MimeType: researchMime, UserFileID: uf.ID,
	})
	if err != nil {
		return fmt.Errorf("research report: marshal ingest: %w", err)
	}
	if _, err := w.enq.Enqueue(asynq.NewTask(jobs.TypeFileProcessing, payload),
		asynq.Queue(jobs.QueueQuick), asynq.MaxRetry(3), asynq.Timeout(jobs.TimeoutFor(jobs.TypeFileProcessing))); err != nil {
		return fmt.Errorf("research report: enqueue ingest: %w", err)
	}
	return nil
}

// maxCopyNameRunes is files.name's varchar(255).
const maxCopyNameRunes = 255

// copyName is a topic copy's name: the goal, cut to fit files.name (the
// run keeps the whole goal).
func copyName(goal string) string {
	goal = strings.TrimSpace(goal)
	if utf8.RuneCountInString(goal) <= maxCopyNameRunes {
		return goal
	}
	r := []rune(goal)
	return strings.TrimSpace(string(r[:maxCopyNameRunes-1])) + "…"
}
