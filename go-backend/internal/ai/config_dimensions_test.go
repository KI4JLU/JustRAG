package ai

import (
	"context"
	"testing"
)

// EmbeddingDimensions resolves from the embedding model's dimensions column.
func TestResolveEmbeddingDimensions(t *testing.T) {
	store := newStore()
	store.modelsByProv["prov-1"] = []AIModelInfo{
		{Name: "gpt-4o"},
		{Name: "qwen3-embedding-8b", IsEmbedding: true, Dimensions: 2048},
	}
	resolver := NewConfigResolver(store)

	cfg, err := resolver.Resolve(context.Background(), "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.EmbeddingModel != "qwen3-embedding-8b" {
		t.Fatalf("expected EmbeddingModel qwen3-embedding-8b, got %s", cfg.EmbeddingModel)
	}
	if cfg.EmbeddingDimensions != 2048 {
		t.Errorf("expected EmbeddingDimensions 2048, got %d", cfg.EmbeddingDimensions)
	}
}

// A model row without dimensions set (0 = auto/native) resolves to 0.
func TestResolveEmbeddingDimensions_ZeroWhenUnset(t *testing.T) {
	store := newStore() // defaultModels has no Dimensions set
	resolver := NewConfigResolver(store)

	cfg, err := resolver.Resolve(context.Background(), "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.EmbeddingDimensions != 0 {
		t.Errorf("expected EmbeddingDimensions 0, got %d", cfg.EmbeddingDimensions)
	}
}
