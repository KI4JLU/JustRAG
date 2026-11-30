package processor

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/libfacts"
	"github.com/justrag/go-backend/internal/parser"
)

// memFacts is an in-memory libfacts.Store.
type memFacts struct {
	mu      sync.Mutex
	tokens  map[string]int
	pages   map[string]int
	summary map[string]string
}

func newMemFacts() *memFacts {
	return &memFacts{tokens: map[string]int{}, pages: map[string]int{}, summary: map[string]string{}}
}

func (m *memFacts) MissingFacts(_ context.Context, id string) (libfacts.Missing, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, hasTokens := m.tokens[id]
	_, hasSummary := m.summary[id]
	return libfacts.Missing{Counts: !hasTokens, Summary: !hasSummary}, nil
}

func (m *memFacts) RecordCounts(_ context.Context, id string, tokens, pages int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tokens[id]; !ok {
		m.tokens[id], m.pages[id] = tokens, pages
	}
	return nil
}

func (m *memFacts) RecordSummary(_ context.Context, id, s string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.summary[id]; !ok {
		m.summary[id] = s
	}
	return nil
}

func (m *memFacts) summaryOf(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.summary[id]
	return s, ok
}

func pdfLike() *parser.ParseResult {
	return &parser.ParseResult{Pages: []parser.PageText{{PageNumber: 1, Text: "Seite eins über Urlaub."}, {PageNumber: 2, Text: "Seite zwei über Fristen."}}}
}

// Oracle: Atlas#244 — a library copy's parse records the file's token and
// page counts; the summary is written only with a fast tier configured, in
// the background, and a degraded parse records nothing.
func TestRecordLibraryFacts(t *testing.T) {
	ctx := context.Background()
	orig := summarizeLibraryFile
	t.Cleanup(func() { summarizeLibraryFile = orig })
	calls := make(chan string, 4)
	summarizeLibraryFile = func(_ context.Context, _ *ai.ConfigResolver, in ProcessFileInput, model, excerpt string) (string, error) {
		calls <- model
		return "  Eine Urlaubsregelung mit Fristen.  ", nil
	}

	t.Run("counts without a fast tier, no summary", func(t *testing.T) {
		facts := newMemFacts()
		p := newScreeningProcessor(&mockStore{}, nil)
		p.aiResolver = &ai.ConfigResolver{}
		p.SetLibraryFacts(facts)
		p.recordLibraryFacts(ctx, ProcessFileInput{UserFileID: "u1", FileName: "a.pdf"}, pdfLike())
		if facts.tokens["u1"] == 0 || facts.pages["u1"] != 2 {
			t.Errorf("counts = %d tokens, %d pages; want >0 and 2", facts.tokens["u1"], facts.pages["u1"])
		}
		select {
		case <-calls:
			t.Error("a summary was asked for without a fast tier")
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("summary with a fast tier", func(t *testing.T) {
		facts := newMemFacts()
		fast := "small-model"
		p := newScreeningProcessor(&mockStore{}, map[string]*string{"model_tier_fast": &fast})
		p.aiResolver = &ai.ConfigResolver{}
		p.SetLibraryFacts(facts)
		p.recordLibraryFacts(ctx, ProcessFileInput{UserFileID: "u2", FileName: "a.pdf"}, pdfLike())
		if got := <-calls; got != fast {
			t.Errorf("summary model = %q, want the fast tier %q", got, fast)
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			if s, ok := facts.summaryOf("u2"); ok {
				if s != "Eine Urlaubsregelung mit Fristen." {
					t.Errorf("summary = %q, want it trimmed", s)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("summary not recorded")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})

	t.Run("degraded parse records nothing", func(t *testing.T) {
		facts := newMemFacts()
		p := newScreeningProcessor(&mockStore{}, nil)
		p.SetLibraryFacts(facts)
		res := pdfLike()
		res.Degraded = true
		p.recordLibraryFacts(ctx, ProcessFileInput{UserFileID: "u3"}, res)
		if len(facts.tokens) != 0 {
			t.Error("a degraded parse recorded counts")
		}
	})
}

// Oracle: the excerpt contract — the start of the text, cut on a rune
// boundary.
func TestLibfactsExcerptAndText(t *testing.T) {
	if got := libfacts.Excerpt("äöüß", 2); got != "äö" {
		t.Errorf("Excerpt = %q, want äö", got)
	}
	if got := libfacts.Text(pdfLike()); !strings.Contains(got, "Seite eins") || !strings.Contains(got, "Seite zwei") {
		t.Errorf("Text = %q, want both pages", got)
	}
}

// Oracle: Atlas#244 review — the page count is the highest page number, as a
// parser leaves blank pages out.
func TestLibfactsPagesUsesTheHighestPage(t *testing.T) {
	res := &parser.ParseResult{Pages: []parser.PageText{{PageNumber: 1, Text: "a"}, {PageNumber: 3, Text: "c"}}}
	if got := libfacts.Pages(res); got != 3 {
		t.Errorf("Pages = %d, want 3", got)
	}
}
