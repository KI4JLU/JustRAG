package chat

import (
	"context"
	"strings"
	"testing"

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
	turn, manifest, err := codeTurnFor(t, codeTurnHandler(), td)
	if err != nil {
		t.Fatal(err)
	}
	if turn == nil {
		t.Fatal("nil turn")
	}
	for _, want := range []string{
		"/work/in/inv.pdf (2048 bytes)\n",
		"/work/in/inv.pdf.md (",
		"/work/in/inv.pdf__table_01.csv (",
		"/work/in/inv.pdf__table_02.csv (",
		"/work/in/inv.pdf__tables.json (",
		"tables: 2 (see /work/in/inv.pdf__tables.json)",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("manifest lacks %q:\n%s", want, manifest)
		}
	}
}

func TestCodeTurnNoTables(t *testing.T) {
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: "just prose"}}}
	_, manifest, err := codeTurnFor(t, codeTurnHandler(), td)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(manifest, "tables: 0 (see /work/in/inv.pdf__tables.json)") ||
		!strings.Contains(manifest, "/work/in/inv.pdf.md (") || strings.Contains(manifest, "__table_01") {
		t.Errorf("manifest:\n%s", manifest)
	}
}

func TestCodeTurnNilDocuments(t *testing.T) {
	turn, manifest, err := codeTurnFor(t, codeTurnHandler(), nil)
	if err != nil || turn == nil || manifest != "" {
		t.Fatalf("turn=%v manifest=%q err=%v", turn, manifest, err)
	}
}

func TestCodeTurnUnloadableOriginalStillGetsDerived(t *testing.T) {
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "gone", Name: "x.pdf", Text: twoTables}}}
	_, manifest, err := codeTurnFor(t, codeTurnHandler(), td)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(manifest, "/work/in/x.pdf (") || !strings.Contains(manifest, "x.pdf.md") {
		t.Errorf("manifest:\n%s", manifest)
	}
}

func codeTurnFor(t *testing.T, h *Handler, td *turnDocuments) (any, string, error) {
	t.Helper()
	turn, m, err := h.codeTurnFor(context.Background(), "u1", td)
	return turn, m, err
}
