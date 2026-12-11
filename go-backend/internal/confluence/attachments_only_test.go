package confluence

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/jobs"
)

const testSyncSecret = "0123456789abcdef0123456789abcdef"

type attachmentSyncStore struct {
	recordingFileStore
	source  *ConfluenceSourceRow
	rows    []ConfluenceFileRow
	baseURL string
}

func (s *attachmentSyncStore) GetConfluenceSourceByID(context.Context, string) (*ConfluenceSourceRow, error) {
	return s.source, nil
}

func (s *attachmentSyncStore) GetFilesByConfluenceSourceID(context.Context, string) ([]ConfluenceFileRow, error) {
	return s.rows, nil
}

func (s *attachmentSyncStore) GetConfluenceConnectionByID(context.Context, string) (*ConfluenceConnectionRow, error) {
	token, err := EncryptToken("token", testSyncSecret)
	return &ConfluenceConnectionRow{Status: "active", Token: token}, err
}

func (s *attachmentSyncStore) GetSiteConfigValue(context.Context, string) (*string, error) {
	return &s.baseURL, nil
}

// Attachment changes do not change the page's version date. On an unchanged
// page without text the sync still imports new and replaced attachments and
// deletes removed ones, and leaves the others alone.
func TestSyncUpdatesAttachmentsOfUnchangedPageWithoutText(t *testing.T) {
	imported := time.Date(2026, 8, 1, 8, 0, 0, 0, time.UTC)
	before, after := imported.Add(-time.Hour), imported.Add(time.Hour)
	type att struct {
		title string
		when  time.Time
	}
	current := []att{
		{"same.pdf", before},
		{"replaced.pdf", after},
		{"new.pdf", after},
		{"failed.pdf", before},   // known type without a row: its download failed
		{"skipped.vsdx", before}, // skipped as binary at the last import
		{"new.sql", after},       // unknown type, readable
	}
	rows := func(types ...string) []ConfluenceFileRow {
		pageID := "p1"
		var out []ConfluenceFileRow
		for _, n := range append([]string{"same.pdf", "replaced.pdf", "removed.pdf"}, types...) {
			mime := "application/pdf"
			if strings.HasSuffix(n, ".md") {
				mime = "text/markdown"
			}
			out = append(out, ConfluenceFileRow{ID: n, Name: n, Type: mime, ConfluencePageID: &pageID, CreatedAt: imported})
		}
		return out
	}

	for name, tc := range map[string]struct {
		rows                    []ConfluenceFileRow
		include, listFails      bool
		wantCreated, wantDelete []string
	}{
		"attachments only": {
			rows: rows(), include: true,
			wantCreated: []string{"replaced.pdf", "new.pdf", "failed.pdf", "new.sql"},
			wantDelete:  []string{"replaced.pdf", "removed.pdf"},
		},
		"listing fails":        {rows: rows(), include: true, listFails: true},
		"attachments disabled": {rows: rows()},
		"page with text":       {rows: rows("page.md"), include: true},
	} {
		t.Run(name, func(t *testing.T) {
			var downloads []string
			mux := http.NewServeMux()
			mux.HandleFunc("/rest/api/content", func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{
					"id": "p1", "title": "Ablage", "version": map[string]any{"when": before.Format(time.RFC3339)},
				}}})
			})
			mux.HandleFunc("/rest/api/content/p1/child/attachment", func(w http.ResponseWriter, r *http.Request) {
				if tc.listFails {
					http.Error(w, "no", http.StatusBadRequest)
					return
				}
				if r.URL.Query().Get("expand") != "version" {
					t.Errorf("attachment listing without expand=version: %s", r.URL)
				}
				var results []any
				for _, a := range current {
					results = append(results, map[string]any{
						"id": a.title, "title": a.title,
						"metadata": map[string]any{"mediaType": "application/octet-stream"},
						"version":  map[string]any{"when": a.when.Format("2006-01-02T15:04:05.000Z07:00")},
						"_links":   map[string]any{"download": "/download/" + a.title},
					})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
			})
			mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
				downloads = append(downloads, path.Base(r.URL.Path))
				_, _ = w.Write([]byte("SELECT 1;"))
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			connID := "conn-1"
			store := &attachmentSyncStore{
				source:  &ConfluenceSourceRow{ID: "src-1", KbID: "kb-1", ConnectionID: &connID, SpaceKey: "S", Status: "active", IncludeAttachments: tc.include},
				rows:    tc.rows,
				baseURL: srv.URL,
			}
			deps := importPageDeps(t, store)
			deps.JWTSecret = testSyncSecret
			payload, _ := json.Marshal(jobs.ConfluenceSyncPayload{SourceID: "src-1"})
			if err := NewSyncHandler(deps)(context.Background(), asynq.NewTask(jobs.TypeConfluenceSync, payload)); err != nil {
				t.Fatal(err)
			}

			var created []string
			for _, c := range store.created {
				created = append(created, c.Name)
			}
			if !slices.Equal(created, tc.wantCreated) {
				t.Errorf("created = %v, want %v", created, tc.wantCreated)
			}
			if !slices.Equal(downloads, tc.wantCreated) {
				t.Errorf("downloaded = %v, want %v", downloads, tc.wantCreated)
			}
			if !slices.Equal(store.deletedIDs, tc.wantDelete) {
				t.Errorf("deleted = %v, want %v", store.deletedIDs, tc.wantDelete)
			}
		})
	}
}
