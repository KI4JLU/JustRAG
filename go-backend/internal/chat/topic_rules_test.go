package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/vector"
)

type fakeTopicFiles struct{ files []TopicFile }

func (f fakeTopicFiles) ListReadyFiles(context.Context, string) ([]TopicFile, error) {
	return f.files, nil
}

// fakeTopicChunks serves leaf chunks per file and records the dimension it
// was asked for. GetChunksByFileID must not be used: it carries RAPTOR rows.
type fakeTopicChunks struct {
	byFile  map[string][]vector.FileChunkRow
	gotDims int
	// tables, when set, are the existing chunk tables: a read from any other
	// dimension fails like a missing relation, and rows live only in the last
	// one.
	tables []int
}

func (f *fakeTopicChunks) ListChunkTableDimensions(context.Context) ([]int, error) {
	return f.tables, nil
}

func (f *fakeTopicChunks) GetChunksByFileID(context.Context, string, string, int) ([]vector.FileChunkRow, error) {
	panic("topic rules must read leaf chunks only")
}

func (f *fakeTopicChunks) GetLeafChunksByFileID(_ context.Context, _, fileID string, dims int) ([]vector.FileChunkRow, error) {
	f.gotDims = dims
	if f.tables != nil {
		if !slices.Contains(f.tables, dims) {
			return nil, fmt.Errorf("relation document_chunks_%d does not exist", dims)
		}
		if dims != f.tables[len(f.tables)-1] {
			return nil, nil
		}
	}
	return f.byFile[fileID], nil
}

func newTopicRulesHandler(files []TopicFile, chunks *fakeTopicChunks) *Handler {
	h := NewHandler(newMockStore(), ai.NewConfigResolver(&starterConfigStore{baseURL: "http://127.0.0.1:0"}), nil,
		WithCorpusChunks(chunks), WithTopicFileLister(fakeTopicFiles{files: files}))
	// One token per byte keeps the limits in the tests readable.
	h.attachTokens.countFn = func(_ context.Context, _ *ai.ResolvedConfig, _, text string) (int, error) {
		return len(text), nil
	}
	return h
}

func TestChatTopicAgentEnabledDefaultsOff(t *testing.T) {
	ctx := context.Background()
	if ChatTopicAgentEnabled(ctx, &fakeSiteConfigReader{}) {
		t.Fatal("default must be off")
	}
	if ChatTopicAgentEnabled(ctx, nil) {
		t.Fatal("nil reader must be off")
	}
	on := "true"
	if !ChatTopicAgentEnabled(ctx, &fakeSiteConfigReader{values: map[string]*string{"chat_topic_agent_enabled": &on}}) {
		t.Fatal("true must enable")
	}
}

func TestInlineKBTokensDefaultAndClamp(t *testing.T) {
	ctx := context.Background()
	get := func(v *string) int {
		return ChatTopicAgentInlineKBTokens(ctx, &fakeSiteConfigReader{values: map[string]*string{"chat_topic_agent_inline_kb_tokens": v}})
	}
	if got := get(nil); got != 24000 {
		t.Fatalf("unset: got %d, want 24000", got)
	}
	for in, want := range map[string]int{"300000": 200000, "-5": 0, "0": 0, " 5000 ": 5000, "abc": 24000} {
		if got := get(&in); got != want {
			t.Errorf("%q: got %d, want %d", in, got, want)
		}
	}
}

func TestTopicRulesInlinesSmallTopic(t *testing.T) {
	chunks := &fakeTopicChunks{byFile: map[string][]vector.FileChunkRow{
		"f1": {{Content: "Regel A", ContextualPrefix: "prefix darf nicht erscheinen"}, {Content: "Regel B"}},
		"f2": {{Content: "Regel C"}},
	}}
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "a.pdf"}, {ID: "f2", Name: "b.pdf"}}, chunks)

	cc, tokens, ok := h.topicRulesContext(context.Background(), "kb1", 1000, nil)
	if !ok || cc == nil {
		t.Fatal("expected the topic to be inlined")
	}
	if len(cc.Sources) != 2 {
		t.Fatalf("sources = %d, want 2", len(cc.Sources))
	}
	s1, s2 := cc.Sources[0], cc.Sources[1]
	if s1.Index != 1 || s2.Index != 2 || s1.FileID != "f1" || s2.FileID != "f2" || s1.FileName != "a.pdf" {
		t.Fatalf("sources not numbered in file order: %+v %+v", s1, s2)
	}
	if s1.Content != "Regel A\nRegel B" || s2.Content != "Regel C" {
		t.Fatalf("source text = %q / %q", s1.Content, s2.Content)
	}
	for _, want := range []string{"[1] [Source: a.pdf]", "Regel A\nRegel B", "[2] [Source: b.pdf]", "Regel C"} {
		if !strings.Contains(cc.Context, want) {
			t.Errorf("context lacks %q:\n%s", want, cc.Context)
		}
	}
	if strings.Contains(cc.Context, "prefix darf nicht erscheinen") || strings.Contains(s1.Content, "prefix") {
		t.Error("contextual prefixes must not be inlined")
	}
	if tokens != len("Regel A\nRegel B")+len("Regel C") {
		t.Errorf("tokens = %d", tokens)
	}
	if chunks.gotDims != 1024 {
		t.Errorf("dims = %d, want the embedder's 1024", chunks.gotDims)
	}
}

func TestTopicRulesSkipsLargeTopic(t *testing.T) {
	chunks := &fakeTopicChunks{byFile: map[string][]vector.FileChunkRow{
		"f1": {{Content: strings.Repeat("x", 60)}},
		"f2": {{Content: strings.Repeat("y", 60)}},
	}}
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "a"}, {ID: "f2", Name: "b"}}, chunks)
	cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 100, nil)
	if ok || cc != nil {
		t.Fatalf("120 tokens over a limit of 100 must not inline, got ok=%v cc=%v", ok, cc)
	}
	// Exactly at the limit still fits.
	if _, _, ok := h.topicRulesContext(context.Background(), "kb1", 120, nil); !ok {
		t.Fatal("a total equal to the limit must inline")
	}
}

func TestTopicRulesZeroLimitNeverInlines(t *testing.T) {
	chunks := &fakeTopicChunks{byFile: map[string][]vector.FileChunkRow{"f1": {{Content: "x"}}}}
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "a"}}, chunks)
	if cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 0, nil); ok || cc != nil {
		t.Fatal("limit 0 must never inline")
	}
}

func TestTopicRulesNoReadyFile(t *testing.T) {
	h := newTopicRulesHandler(nil, &fakeTopicChunks{})
	if cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 1000, nil); ok || cc != nil {
		t.Fatal("a topic without ready files must not inline")
	}
}

func TestTopicRulesPartialFileNeverInlines(t *testing.T) {
	chunks := &fakeTopicChunks{byFile: map[string][]vector.FileChunkRow{
		"f1": {{Content: "a"}}, "f2": {{Content: "b"}},
	}}
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "a"}, {ID: "f2", Name: "b", Partial: true}}, chunks)
	if cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 1000, nil); ok || cc != nil {
		t.Fatal("a partial file must disable inlining")
	}
}

func TestTopicRulesHugeFileSkipsTokenCounting(t *testing.T) {
	chunks := &fakeTopicChunks{byFile: map[string][]vector.FileChunkRow{
		"f1": {{Content: strings.Repeat("x", 1000)}},
	}}
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "a"}}, chunks)
	calls := 0
	h.attachTokens.countFn = func(context.Context, *ai.ResolvedConfig, string, string) (int, error) {
		calls++
		return 1, nil
	}
	if _, _, ok := h.topicRulesContext(context.Background(), "kb1", 100, nil); ok {
		t.Fatal("1000 bytes over a 100-token limit (800 byte bound) must not inline")
	}
	if calls != 0 {
		t.Fatalf("token counter called %d times, want 0", calls)
	}
}

type failingTopicChunks struct{ fakeTopicChunks }

func (*failingTopicChunks) GetLeafChunksByFileID(context.Context, string, string, int) ([]vector.FileChunkRow, error) {
	return nil, context.DeadlineExceeded
}

func TestTopicRulesReadErrorNeverInlines(t *testing.T) {
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "a"}}, &fakeTopicChunks{})
	h.corpusChunks = &failingTopicChunks{}
	if cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 1000, nil); ok || cc != nil {
		t.Fatal("a read error must disable inlining")
	}
}

func TestTopicRulesBlankFileIsSkipped(t *testing.T) {
	chunks := &fakeTopicChunks{byFile: map[string][]vector.FileChunkRow{
		"f1": {{Content: "  \n "}}, "f2": {{Content: "Regel"}},
	}}
	h := newTopicRulesHandler([]TopicFile{{ID: "f1", Name: "leer"}, {ID: "f2", Name: "voll"}}, chunks)
	cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 1000, nil)
	if !ok || len(cc.Sources) != 1 || cc.Sources[0].Index != 1 || cc.Sources[0].FileID != "f2" {
		t.Fatalf("blank file must be skipped and numbering stay dense: ok=%v cc=%+v", ok, cc)
	}
}

// Production shape: the embedder's size is "auto" (ai_models.dimensions 0), so
// the resolver reports 0 dimensions. The rules must still be read, from the
// chunk table that holds the topic's files.
func TestTopicRulesContextFindsTableWithAutoEmbeddingSize(t *testing.T) {
	chunks := &fakeTopicChunks{tables: []int{1024, 2560}, byFile: map[string][]vector.FileChunkRow{
		"f1": {{Content: "Regel A"}},
	}}
	h := NewHandler(newMockStore(), ai.NewConfigResolver(topicWiringConfig{baseURL: "http://127.0.0.1:0/v1/"}), nil,
		WithCorpusChunks(chunks), WithTopicFileLister(fakeTopicFiles{files: []TopicFile{{ID: "f1", Name: "a.pdf"}}}))
	h.attachTokens.countFn = func(_ context.Context, _ *ai.ResolvedConfig, _, text string) (int, error) {
		return len(text), nil
	}
	cfg, err := h.aiResolver.Resolve(context.Background(), "kb1")
	if err != nil || cfg.EmbeddingDimensions != 0 {
		t.Fatalf("resolver must report auto dims (0), got %v, %v", cfg, err)
	}
	cc, _, ok := h.topicRulesContext(context.Background(), "kb1", 1000, nil)
	if !ok || cc == nil || len(cc.Sources) != 1 {
		t.Fatalf("expected the rules inlined from the 2560 table, ok=%v cc=%+v", ok, cc)
	}
	if chunks.gotDims != 2560 {
		t.Fatalf("read from dims %d, want 2560", chunks.gotDims)
	}
}
