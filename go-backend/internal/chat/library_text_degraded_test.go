package chat

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/parser"
)

type countingDegradedParser struct{ calls *atomic.Int32 }

func (countingDegradedParser) Name() string              { return "counting-degraded" }
func (countingDegradedParser) CanParse(_, f string) bool { return f == "d.degr" }
func (p countingDegradedParser) Parse(context.Context, parser.ParseContext) (*parser.ParseResult, error) {
	p.calls.Add(1)
	return &parser.ParseResult{Text: "fallback", Degraded: true}, nil
}

// A fallback parse (Docling failed) is not cached in storage, so Docling is
// tried again later. The send right after an upload must not wait for Docling
// a second time: the fallback text is reused for a short while.
func TestLibraryTextSource_DegradedReusedBriefly(t *testing.T) {
	ctx := context.Background()
	s, _, uf := libFixture(t, "d.degr", "x")
	var calls atomic.Int32
	s.factory = parser.DefaultFactoryWith(nil, countingDegradedParser{calls: &calls})
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }

	for range 2 {
		res, err := s.Text(ctx, uf)
		if err != nil || res.Text != "fallback" {
			t.Fatalf("Text: %v %+v", err, res)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("parses within the reuse window = %d, want 1", got)
	}

	now = now.Add(degradedReuseTTL + time.Second)
	if _, err := s.Text(ctx, uf); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("parses after the reuse window = %d, want 2 (Docling tried again)", got)
	}
}

// All parse slots busy: the read must give up after the admission wait with a
// "took too long" error (the upload's answer deadline counts the wait), not
// block until a slot frees.
func TestLibraryTextSource_BusySlotsGiveUp(t *testing.T) {
	s, _, uf := libFixture(t, "a.txt", "hello")
	s.admissionWait = 20 * time.Millisecond
	for range cap(s.sem) {
		s.sem <- struct{}{}
	}
	start := time.Now()
	_, err := s.Text(context.Background(), uf)
	if !errors.Is(err, ErrLibraryBusy) || !errors.Is(err, ErrLibraryParseTimeout) {
		t.Fatalf("err = %v, want ErrLibraryBusy (a parse timeout)", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("waited %v", d)
	}
}

// A full reuse map evicts its oldest entry instead of dropping the new parse:
// the newest upload is the one whose send comes next.
func TestLibraryTextSource_DegradedReuseEvictsOldest(t *testing.T) {
	s := &LibraryTextSource{}
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	for i := range degradedReuseMax {
		s.keepDegraded(fmt.Sprintf("f%d", i), &parser.ParseResult{Text: "x"})
		now = now.Add(time.Millisecond)
	}
	s.keepDegraded("new", &parser.ParseResult{Text: "new"})
	if s.recentDegraded("new") == nil {
		t.Fatal("new fallback parse not kept")
	}
	if s.recentDegraded("f0") != nil {
		t.Fatal("oldest entry not evicted")
	}
	if len(s.degraded) != degradedReuseMax {
		t.Fatalf("entries = %d, want %d", len(s.degraded), degradedReuseMax)
	}
}
