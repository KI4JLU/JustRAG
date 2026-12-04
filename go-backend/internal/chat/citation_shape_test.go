package chat

import (
	"context"
	"testing"
	"time"
)

type shapeLookup map[string]FileDates

func (l shapeLookup) FileDatesByIDs(_ context.Context, ids []string) (map[string]FileDates, error) {
	out := map[string]FileDates{}
	for _, id := range ids {
		if d, ok := l[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}

// Oracle: Atlas#245 — a KB citation of a library copy carries the library
// file id next to its KB copy id, so it names the same file and page as a
// library chat's citation; a source that is no library copy is unchanged.
func TestEnrichSourceDates_AddsTheLibraryFileID(t *testing.T) {
	sources := []ChatSource{
		{Index: 1, FileID: "copy-1", Pages: []int{3}},
		{Index: 2, FileID: "rss-1"},
	}
	enrichSourceDates(context.Background(), shapeLookup{
		"copy-1": {CreatedAt: time.Now(), UserFileID: "lib-1"},
		"rss-1":  {CreatedAt: time.Now()},
	}, sources)
	library := ChatSource{UserFileID: "lib-1", Pages: []int{3}}
	if sources[0].UserFileID != library.UserFileID || sources[0].Pages[0] != library.Pages[0] {
		t.Errorf("KB citation = %+v, want userFileId lib-1 and page 3 like the library chat's", sources[0])
	}
	if sources[1].UserFileID != "" {
		t.Errorf("a non-library source got userFileId %q", sources[1].UserFileID)
	}
}

// Oracle: the seeCitations contract — a KB source of a library copy (both
// ids) is a topic source: a reader without the citation right does not keep
// it; only the reader's own files (userFileId alone) stay.
func TestOwnSourcesKeepOnlyTheReadersFiles(t *testing.T) {
	sources := []ChatSource{
		{Index: 1, FileID: "copy-1", UserFileID: "lib-1"},
		{Index: 2, UserFileID: "att-1"},
		{Index: 3, FileID: "kb-2"},
	}
	own := ownSources(sources)
	if len(own) != 1 || own[0].UserFileID != "att-1" {
		t.Fatalf("own sources = %+v, want only the attachment", own)
	}
	keep := keptCitationNumbers(sources)
	if keep[1] || !keep[2] || keep[3] {
		t.Errorf("kept citation numbers = %v, want only 2", keep)
	}
	if got := capWireSources([]ChatSource{{Index: 1, FileID: "copy-1", UserFileID: "lib-1", Content: string(make([]byte, 5000))}}); len(got[0].Content) != 5000 {
		t.Error("a KB source of a library copy must not be capped like an attachment")
	}
}
