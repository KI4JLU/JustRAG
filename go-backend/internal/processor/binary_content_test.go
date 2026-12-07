package processor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/storage"
)

func writeBinary(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("PK\x03\x04\x14\x00garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertFinalUnsupported(t *testing.T, store *mockStore, err error) {
	t.Helper()
	if !errors.Is(err, asynq.SkipRetry) || !errors.Is(err, parser.ErrBinaryContent) {
		t.Fatalf("err = %v, want SkipRetry wrapping ErrBinaryContent", err)
	}
	if len(store.errStages) != 1 || store.errStages[0] != "unsupported_type" {
		t.Errorf("error stages = %v, want [unsupported_type]", store.errStages)
	}
}

// A binary file no parser reads fails at once as an unsupported type. The
// embedder is nil: reaching the embedding step would panic.
func TestProcessFile_BinaryContentIsUnsupportedAndNotRetried(t *testing.T) {
	withAttempt(t, 0, 3)
	store := &mockStore{}
	p := NewProcessor(parser.DefaultFactory(nil), nil, nil, store)

	err := p.ProcessFile(context.Background(), ProcessFileInput{
		FileID: "f1", FilePath: writeBinary(t, "plan.vsdx"), FileName: "plan.vsdx",
		MimeType: "application/vnd.ms-visio.drawing", KBID: "kb",
	})
	assertFinalUnsupported(t, store, err)
}

// A parse cached before binary files were rejected holds their raw bytes. It
// must not bypass the check: the NUL bytes no longer stop the insert.
func TestProcessFile_CachedBinaryTextIsNotUsed(t *testing.T) {
	withAttempt(t, 0, 3)
	ctx := context.Background()
	stor, err := storage.New(storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	store := &mockStore{}
	p := NewProcessor(parser.DefaultFactory(nil), nil, nil, store)
	p.parseCache = NewParseCache(stor, "builtin")
	key := p.libraryParseCacheKey(ctx, "owner-1", "uf-1", "application/octet-stream", "blob")
	if key == "" {
		t.Fatal("no cache key")
	}
	if err := p.parseCache.Put(ctx, key, &parser.ParseResult{Text: "PK\x03\x04\x14\x00garbage"}); err != nil {
		t.Fatal(err)
	}

	err = p.ProcessFile(ctx, ProcessFileInput{
		FileID: "f1", FilePath: writeBinary(t, "blob"), FileName: "blob",
		MimeType: "application/octet-stream", KBID: "kb", OwnerUserID: "owner-1", UserFileID: "uf-1",
	})
	assertFinalUnsupported(t, store, err)
}
