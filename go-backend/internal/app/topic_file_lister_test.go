package app

import (
	"context"
	"testing"

	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/kb"
)

type fakeTopicFileStore struct{ rows []kb.FileRow }

func (f fakeTopicFileStore) ListFiles(_ context.Context, _ string, limit, offset int) ([]kb.FileRow, int, error) {
	end := min(offset+limit, len(f.rows))
	if offset >= len(f.rows) {
		return nil, len(f.rows), nil
	}
	return f.rows[offset:end], len(f.rows), nil
}

func TestTopicFileListerFiltersSortsAndPages(t *testing.T) {
	var rows []kb.FileRow
	rows = append(rows,
		kb.FileRow{ID: "z", Name: "z.pdf", Status: "completed"},
		kb.FileRow{ID: "e", Name: "e.pdf", Status: "error"},
		kb.FileRow{ID: "p", Name: "b.pdf", Status: "partial"},
		kb.FileRow{ID: "q", Name: "q.pdf", Status: "processing"},
	)
	// Past the first page of 500, so the loop must continue.
	for i := 0; i < 600; i++ {
		rows = append(rows, kb.FileRow{ID: "x", Name: "zz-late.pdf", Status: "error"})
	}
	rows = append(rows, kb.FileRow{ID: "a", Name: "a.pdf", Status: "completed"})

	got, err := topicFileLister{store: fakeTopicFileStore{rows: rows}}.ListReadyFiles(context.Background(), "kb")
	if err != nil {
		t.Fatal(err)
	}
	want := []chat.TopicFile{{ID: "a", Name: "a.pdf"}, {ID: "p", Name: "b.pdf", Partial: true}, {ID: "z", Name: "z.pdf"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
}
