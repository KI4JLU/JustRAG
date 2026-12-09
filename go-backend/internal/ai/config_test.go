package ai

import (
	"context"
	"errors"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Mock store
// ---------------------------------------------------------------------------

var _ ConfigStore = (*mockStore)(nil)

type mockStore struct {
	activeProvider  *AIProviderInfo
	activeErr       error
	modelsByProv    map[string][]AIModelInfo
	modelsByProvErr error

	callsGetActiveAIProvider   int
	callsGetAIModelsByProvider int
}

func (m *mockStore) GetActiveAIProvider(_ context.Context) (*AIProviderInfo, error) {
	m.callsGetActiveAIProvider++
	return m.activeProvider, m.activeErr
}

func (m *mockStore) GetAIModelsByProvider(_ context.Context, providerID string) ([]AIModelInfo, error) {
	m.callsGetAIModelsByProvider++
	if m.modelsByProvErr != nil {
		return nil, m.modelsByProvErr
	}
	return m.modelsByProv[providerID], nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func defaultModels() []AIModelInfo {
	return []AIModelInfo{
		{Name: "gpt-4o", IsReasoning: false},
		{Name: "o1", IsReasoning: true},
		{Name: "text-embedding-3-small", IsEmbedding: true},
		{Name: "rerank-english-v3.0", IsRerank: true},
		{Name: "tts-1", IsTts: true},
		{Name: "whisper-1", IsStt: true},
	}
}

func newStore() *mockStore {
	return &mockStore{
		activeProvider: &AIProviderInfo{
			ID:      "prov-1",
			Name:    "OpenAI",
			APIKey:  "sk-test",
			BaseURL: "https://api.openai.com/v1",
		},
		modelsByProv: map[string][]AIModelInfo{
			"prov-1": defaultModels(),
			"prov-2": {
				{Name: "azure-gpt-4", IsReasoning: false},
				{Name: "azure-embed", IsEmbedding: true},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

// Test 1: Resolve global config (no KB) returns active provider + first models.
func TestResolveGlobal(t *testing.T) {
	store := newStore()
	resolver := NewConfigResolver(store)
	ctx := context.Background()

	cfg, err := resolver.Resolve(ctx, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.ProviderID != "prov-1" {
		t.Errorf("expected ProviderID prov-1, got %s", cfg.ProviderID)
	}
	if cfg.ProviderName != "OpenAI" {
		t.Errorf("expected ProviderName OpenAI, got %s", cfg.ProviderName)
	}
	if cfg.APIKey != "sk-test" {
		t.Errorf("expected APIKey sk-test, got %s", cfg.APIKey)
	}
	if cfg.BaseURL != "https://api.openai.com/v1/" {
		t.Errorf("expected trailing slash in BaseURL, got %s", cfg.BaseURL)
	}
	if cfg.ChatModel != "gpt-4o" {
		t.Errorf("expected ChatModel gpt-4o, got %s", cfg.ChatModel)
	}
	if cfg.EmbeddingModel != "text-embedding-3-small" {
		t.Errorf("expected EmbeddingModel text-embedding-3-small, got %s", cfg.EmbeddingModel)
	}
	if cfg.RerankModel != "rerank-english-v3.0" {
		t.Errorf("expected RerankModel rerank-english-v3.0, got %s", cfg.RerankModel)
	}
	if cfg.TtsModel != "tts-1" {
		t.Errorf("expected TtsModel tts-1, got %s", cfg.TtsModel)
	}
	if cfg.SttModel != "whisper-1" {
		t.Errorf("expected SttModel whisper-1, got %s", cfg.SttModel)
	}
	if len(cfg.ReasoningModels) != 1 || cfg.ReasoningModels[0] != "o1" {
		t.Errorf("expected ReasoningModels [o1], got %v", cfg.ReasoningModels)
	}

	// GetActiveAIProvider must be called (no KB).
	if store.callsGetActiveAIProvider != 1 {
		t.Errorf("expected 1 call to GetActiveAIProvider, got %d", store.callsGetActiveAIProvider)
	}
}

// Test 2: A KB has no model of its own — every KB id resolves to the active
// provider's defaults, and the lookup runs once for all of them.
func TestResolveIgnoresKBID(t *testing.T) {
	store := newStore()
	resolver := NewConfigResolver(store)
	ctx := context.Background()

	want, err := resolver.Resolve(ctx, "")
	if err != nil {
		t.Fatalf("global resolve: %v", err)
	}
	for _, kbID := range []string{"kb-abc", "kb-azure"} {
		got, err := resolver.Resolve(ctx, kbID)
		if err != nil {
			t.Fatalf("resolve %s: %v", kbID, err)
		}
		if got != want {
			t.Errorf("resolve %s: expected the shared config %+v, got %+v", kbID, want, got)
		}
	}
	if store.callsGetActiveAIProvider != 1 {
		t.Errorf("expected 1 call to GetActiveAIProvider for all KBs, got %d", store.callsGetActiveAIProvider)
	}
}

// Test 3: Cache hit — second call doesn't hit store.
func TestCacheHit(t *testing.T) {
	store := newStore()
	resolver := NewConfigResolver(store)
	ctx := context.Background()

	_, err := resolver.Resolve(ctx, "")
	if err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	_, err = resolver.Resolve(ctx, "")
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}

	if store.callsGetActiveAIProvider != 1 {
		t.Errorf("expected exactly 1 DB call, got %d", store.callsGetActiveAIProvider)
	}
	if store.callsGetAIModelsByProvider != 1 {
		t.Errorf("expected exactly 1 models DB call, got %d", store.callsGetAIModelsByProvider)
	}
}

// Test 4: No active config — returns error.
func TestNoActiveConfig(t *testing.T) {
	store := newStore()
	store.activeProvider = nil // simulate no active provider

	resolver := NewConfigResolver(store)
	ctx := context.Background()

	_, err := resolver.Resolve(ctx, "")
	if err == nil {
		t.Fatal("expected error when no active provider, got nil")
	}
}

// Test 5: InvalidateAll clears cache.
func TestInvalidateAll(t *testing.T) {
	store := newStore()
	resolver := NewConfigResolver(store)
	ctx := context.Background()

	// Populate cache.
	_, err := resolver.Resolve(ctx, "")
	if err != nil {
		t.Fatalf("first resolve: %v", err)
	}

	resolver.InvalidateAll()

	// Second resolve should hit the store again.
	_, err = resolver.Resolve(ctx, "")
	if err != nil {
		t.Fatalf("second resolve after InvalidateAll: %v", err)
	}

	if store.callsGetActiveAIProvider != 2 {
		t.Errorf("expected 2 calls to GetActiveAIProvider after invalidation, got %d", store.callsGetActiveAIProvider)
	}
}

// Test 6: BaseURL defaults to OpenAI when empty.
func TestBaseURLDefault(t *testing.T) {
	store := newStore()
	store.activeProvider.BaseURL = ""

	resolver := NewConfigResolver(store)
	cfg, err := resolver.Resolve(context.Background(), "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if cfg.BaseURL != defaultBaseURL {
		t.Errorf("expected default BaseURL %s, got %s", defaultBaseURL, cfg.BaseURL)
	}
}

// Test 7: Store error propagates.
func TestStoreErrorPropagates(t *testing.T) {
	store := newStore()
	store.activeErr = errors.New("db down")

	resolver := NewConfigResolver(store)
	_, err := resolver.Resolve(context.Background(), "")
	if err == nil {
		t.Fatal("expected error to propagate, got nil")
	}
}

// Test 8: Cache expires after TTL (unit-testable via time mock — verified via
// direct cache manipulation since we can't mock time without interface injection).
func TestCacheExpiry(t *testing.T) {
	store := newStore()
	resolver := NewConfigResolver(store)
	ctx := context.Background()

	// Populate cache with an already-expired entry.
	if _, err := resolver.Resolve(ctx, ""); err != nil {
		t.Fatalf("initial resolve: %v", err)
	}

	// Manually expire the cache entry.
	resolver.mu.Lock()
	resolver.cache["active"].expiresAt = time.Now().Add(-1 * time.Second)
	resolver.mu.Unlock()

	// Next resolve should bypass cache and call store again.
	if _, err := resolver.Resolve(ctx, ""); err != nil {
		t.Fatalf("post-expiry resolve: %v", err)
	}

	if store.callsGetActiveAIProvider != 2 {
		t.Errorf("expected 2 calls to GetActiveAIProvider after expiry, got %d", store.callsGetActiveAIProvider)
	}
}
