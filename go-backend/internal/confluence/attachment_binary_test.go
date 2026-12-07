package confluence

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/jobs"
)

type recordingStorage struct {
	fakeStorage
	stored []string
}

func (s *recordingStorage) StoreFile(_ context.Context, path string, _ []byte, _ string) error {
	s.stored = append(s.stored, path)
	return nil
}

// Binary attachments no parser reads are left out; readable ones and those
// with a parser are stored, recorded and enqueued.
func TestImportPageAttachmentsSkipsUnsupportedBinary(t *testing.T) {
	files := []struct{ title, mime, body string }{
		{"plan.vsdx", "application/vnd.ms-visio.drawing", "PK\x03\x04\x14\x00"},
		{"bild.png", "image/png", "\x89PNG\r\n\x1a\n\x00"},
		{"data.tsv", "text/tab-separated-values", "a\tb\n1\t2\n"},
		{"Bericht 1.2", "application/pdf", "%PDF-1.4\x00"},
	}
	want := []string{"bild.png", "data.tsv", "Bericht 1.2"}

	mux := http.NewServeMux()
	var results []any
	for i, f := range files {
		link := "/download/" + string(rune('a'+i))
		mux.HandleFunc(link, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(f.body)) })
		results = append(results, map[string]any{
			"id": f.title, "title": f.title,
			"metadata": map[string]any{"mediaType": f.mime},
			"_links":   map[string]any{"download": link},
		})
	}
	mux.HandleFunc("/rest/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "size": len(results), "limit": 50})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	client, insp := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = insp.Close() })

	store, stor := &recordingFileStore{}, &recordingStorage{}
	importPageAttachments(context.Background(),
		SyncDeps{Store: store, AsynqClient: client, Storage: stor, ChunkService: fakeChunkDeleter{}},
		&ConfluenceSourceRow{ID: "src-1", KbID: "kb-1"}, NewConfluenceClient(srv.URL, "token"), "p1")

	var created []string
	for _, c := range store.created {
		created = append(created, c.Name)
	}
	if !slices.Equal(created, want) {
		t.Errorf("created = %v, want %v", created, want)
	}
	if len(stor.stored) != len(want) {
		t.Errorf("stored = %v, want %d objects", stor.stored, len(want))
	}
	tasks, err := insp.ListPendingTasks(jobs.QueueQuick)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != len(want) {
		t.Errorf("enqueued %d tasks, want %d", len(tasks), len(want))
	}
}
