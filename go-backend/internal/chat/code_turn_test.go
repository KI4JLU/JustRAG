package chat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/doctables"
	"github.com/justrag/go-backend/internal/userfiles"
)

type codeTurnFiles map[string]userfiles.UserFile

func (m codeTurnFiles) Get(_ context.Context, owner, id string) (*userfiles.UserFile, error) {
	f, ok := m[id]
	if !ok || f.OwnerUserID != owner {
		return nil, userfiles.ErrNotFound
	}
	return &f, nil
}

const twoTables = "# Rechnung\n\n| Pos | Betrag |\n|---|---|\n| A | 1,00 |\n\nText\n\n| X | Y |\n|---|---|\n| 1 | 2 |\n"

func codeTurnHandler() *Handler {
	return &Handler{libraryFiles: codeTurnFiles{
		"f1": {ID: "f1", OwnerUserID: "u1", Name: "inv.pdf", Size: 2048},
	}}
}

func TestCodeTurnMountsOriginalTextAndTables(t *testing.T) {
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: twoTables}}}
	turn, manifest, _, err := codeTurnHandler().codeTurnFor(context.Background(), "u1", td)
	if err != nil {
		t.Fatal(err)
	}
	assertManifestIsMounts(t, turn.Mounts(), manifest)
	for _, want := range []string{
		"/work/in/inv.pdf (2048 bytes)\n",
		"/work/in/A1_inv.pdf.md (",
		"/work/in/A1_inv.pdf__table_01.csv (",
		"/work/in/A1_inv.pdf__table_02.csv (",
		"/work/in/A1_inv.pdf__tables.json (",
		"tables: 2 (see /work/in/A1_inv.pdf__tables.json)",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("manifest lacks %q:\n%s", want, manifest)
		}
	}
}

func TestCodeTurnNoTables(t *testing.T) {
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: "just prose"}}}
	_, manifest, _, err := codeTurnHandler().codeTurnFor(context.Background(), "u1", td)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(manifest, "tables: 0 (see /work/in/A1_inv.pdf__tables.json)") ||
		!strings.Contains(manifest, "/work/in/A1_inv.pdf.md (") || strings.Contains(manifest, "__table_01") {
		t.Errorf("manifest:\n%s", manifest)
	}
}

func TestCodeTurnNilDocuments(t *testing.T) {
	turn, manifest, _, err := codeTurnHandler().codeTurnFor(context.Background(), "u1", nil)
	if err != nil || turn == nil || manifest != "" {
		t.Fatalf("turn=%v manifest=%q err=%v", turn, manifest, err)
	}
}

func TestCodeTurnUnloadableOriginalStillGetsDerived(t *testing.T) {
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "gone", Name: "x.pdf", Text: twoTables}}}
	_, manifest, _, err := codeTurnHandler().codeTurnFor(context.Background(), "u1", td)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(manifest, "/work/in/x.pdf (") || !strings.Contains(manifest, "A1_x.pdf.md") {
		t.Errorf("manifest:\n%s", manifest)
	}
}

// assertManifestIsMounts checks the manifest lists exactly the mount names.
func assertManifestIsMounts(t *testing.T, mounts []codeexec.Mount, manifest string) {
	t.Helper()
	var listed []string
	for _, l := range strings.Split(manifest, "\n") {
		if p, ok := strings.CutPrefix(l, "/work/in/"); ok && !strings.HasPrefix(l, "tables:") {
			listed = append(listed, p[:strings.LastIndex(p, " (")])
		}
	}
	var want []string
	for _, m := range mounts {
		want = append(want, m.Name)
	}
	slices.Sort(listed)
	slices.Sort(want)
	if !slices.Equal(listed, want) {
		t.Errorf("manifest names %q != mounts %q", listed, want)
	}
}

func TestCodeTurnSameNameDocumentsDoNotCollide(t *testing.T) {
	h := &Handler{libraryFiles: codeTurnFiles{
		"f1": {ID: "f1", OwnerUserID: "u1", Name: "k.pdf", Size: 1},
		"f2": {ID: "f2", OwnerUserID: "u1", Name: "k.pdf", Size: 2},
	}}
	td := &turnDocuments{all: []turnDocument{
		{DocID: "A1", UserFileID: "f1", Name: "k.pdf", Text: twoTables},
		{DocID: "A2", UserFileID: "f2", Name: "k.pdf", Text: twoTables},
	}}
	turn, manifest, _, err := h.codeTurnFor(context.Background(), "u1", td)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range turn.Mounts() {
		if seen[m.Name] {
			t.Errorf("duplicate mount %q", m.Name)
		}
		seen[m.Name] = true
	}
	assertManifestIsMounts(t, turn.Mounts(), manifest)
	if !strings.Contains(manifest, "/work/in/A1_k.pdf.md (") || !strings.Contains(manifest, "/work/in/A2_k.pdf.md (") {
		t.Errorf("manifest:\n%s", manifest)
	}
}

func TestCodeTurnUnsafeNameMatchesMounts(t *testing.T) {
	name := "a/b\x01c.pdf"
	h := &Handler{libraryFiles: codeTurnFiles{"f1": {ID: "f1", OwnerUserID: "u1", Name: name, Size: 3}}}
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: name, Text: twoTables}}}
	turn, manifest, _, err := h.codeTurnFor(context.Background(), "u1", td)
	if err != nil {
		t.Fatal(err)
	}
	assertManifestIsMounts(t, turn.Mounts(), manifest)
	for _, m := range turn.Mounts() {
		if strings.ContainsAny(m.Name, "/\x01") {
			t.Errorf("unsafe mount %q", m.Name)
		}
	}
}

func TestCodeTurnIndexFileNamesAreCSVMounts(t *testing.T) {
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: twoTables}}}
	h := codeTurnHandler()
	_, _, _, err := h.codeTurnFor(context.Background(), "u1", td)
	if err != nil {
		t.Fatal(err)
	}
	// Rebuild the index the way codeTurnFor does and compare with the mounts.
	turn, _, _, _ := h.codeTurnFor(context.Background(), "u1", td)
	mounts := map[string]bool{}
	for _, m := range turn.Mounts() {
		mounts[m.Name] = true
	}
	base := "A1_" + codeexec.SafeName("inv.pdf")
	tables, skipped := doctables.ExtractWithSkipped(twoTables)
	var idx struct {
		Tables []struct{ File string } `json:"tables"`
	}
	if err := json.Unmarshal(doctables.IndexWithSkipped(base, tables, skipped), &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Tables) != 2 {
		t.Fatalf("tables = %d", len(idx.Tables))
	}
	for _, e := range idx.Tables {
		if !mounts[e.File] {
			t.Errorf("index file %q is not a mount", e.File)
		}
	}
}

// A header that may be a booking is named in the manifest.
func TestCodeTurnNamesDoubtfulHeader(t *testing.T) {
	text := "| 3 Feb | Fee | 30,00 xy |\n|---|---|---|\n| 4 Feb | Post | 40,00 xy |\n"
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: text}}}
	_, manifest, _, err := codeTurnHandler().codeTurnFor(context.Background(), "u1", td)
	if err != nil || !strings.Contains(manifest, "A1_inv.pdf__table_01.csv: the header may be a row of data (header_may_be_row in the index)\n") {
		t.Errorf("err %v, manifest:\n%s", err, manifest)
	}
}
