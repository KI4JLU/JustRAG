package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/mcp"
)

type fakeOutlineFetcher struct {
	name     string
	headings []string
	gotKbID  string
	gotFile  string
}

func (f *fakeOutlineFetcher) DocumentOutline(_ context.Context, kbID, fileID string) (string, []string, error) {
	f.gotKbID = kbID
	f.gotFile = fileID
	return f.name, f.headings, nil
}

func TestDocumentOutline_RequiresFileID(t *testing.T) {
	t.Parallel()
	tool := NewDocumentOutline(&fakeOutlineFetcher{})
	_, err := tool.Handler.Invoke(context.Background(), json.RawMessage(`{"kb_id":"kb-1"}`))
	if err == nil {
		t.Error("expected error on missing file_id")
	}
}

// TestDocumentOutline_HeadingsInMeta: next to the text, the headings are a
// list in `Meta["outline"]`, never Chunks — those are chunk content.
func TestDocumentOutline_HeadingsInMeta(t *testing.T) {
	t.Parallel()
	fake := &fakeOutlineFetcher{
		headings: []string{"Chapter 1", "Chapter 1 / Section 1.2", "Chapter 2"},
	}
	tool := NewDocumentOutline(fake)
	got, err := tool.Handler.Invoke(context.Background(),
		json.RawMessage(`{"file_id":"f1","kb_id":"kb-1"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Chunks) != 0 {
		t.Errorf("outline must NOT populate Chunks (it's not chunk content); got %d", len(got.Chunks))
	}
	outline, ok := got.Meta["outline"].([]string)
	if !ok {
		t.Fatalf("meta.outline must be []string, got %T", got.Meta["outline"])
	}
	if len(outline) != 3 || outline[0] != "Chapter 1" {
		t.Errorf("outline content lost: %v", outline)
	}
	if got.Meta["heading_count"].(int) != 3 {
		t.Errorf("heading_count mismatch: %v", got.Meta["heading_count"])
	}
}

// The model only reads Text, Chunks and Structured; an outline that lives in
// Meta alone reaches no model.
func TestDocumentOutline_TextCarriesHeadings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		file     string
		headings []string
		want     string
	}{
		{"headings", "", []string{"Chapter 1", "Chapter 1 / Section 1.2"}, "Chapter 1\nChapter 1 / Section 1.2"},
		{"named file", "a.pdf", []string{"Chapter 1"}, "Document: a.pdf\nChapter 1"},
		{"none", "", nil, "No headings found for this file_id."},
	} {
		got, err := NewDocumentOutline(&fakeOutlineFetcher{name: tc.file, headings: tc.headings}).Handler.Invoke(context.Background(),
			json.RawMessage(`{"file_id":"f1","kb_id":"kb-1"}`))
		if err != nil {
			t.Fatal(err)
		}
		if got.Text != tc.want {
			t.Errorf("%s: text %q, want %q", tc.name, got.Text, tc.want)
		}
		if none := got.Meta[mcp.MetaNoEvidence]; none != (len(tc.headings) == 0) {
			t.Errorf("%s: %s = %v", tc.name, mcp.MetaNoEvidence, none)
		}
	}
}

func TestDocumentOutline_TextCapped(t *testing.T) {
	t.Parallel()
	headings := make([]string, 1000)
	for i := range headings {
		headings[i] = strings.Repeat("ä", 50)
	}
	got, err := NewDocumentOutline(&fakeOutlineFetcher{headings: headings}).Handler.Invoke(context.Background(),
		json.RawMessage(`{"file_id":"f1","kb_id":"kb-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Text) > outlineMaxBytes+100 {
		t.Errorf("text is %d bytes, cap %d", len(got.Text), outlineMaxBytes)
	}
	if !strings.Contains(got.Text, "of 1000 headings]") {
		t.Errorf("no truncation note: %q", got.Text[len(got.Text)-80:])
	}
}
