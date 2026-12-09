package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

const cacheTTL = 30 * time.Second

// ErrNoActiveProvider is returned by Resolve when no AI provider is active in
// the database — typically a fresh install before the admin has configured a
// provider. Callers (e.g. the ingestion enrichment loop) use errors.Is to
// distinguish "AI not configured yet" from a real provider/network failure and
// degrade gracefully with a single info log instead of flooding warnings.
var ErrNoActiveProvider = errors.New("ai: no active AI provider configured")

// ---------------------------------------------------------------------------
// Types exposed by this package
// ---------------------------------------------------------------------------

// ResolvedConfig holds a fully resolved AI provider configuration for a
// given KB (or for the global active provider when no KB is specified).
type ResolvedConfig struct {
	ProviderID      string
	ProviderName    string
	APIKey          string
	BaseURL         string // always has trailing slash; defaults to defaultBaseURL
	ChatModel       string
	ChatModels      []string // all chat-capable model names for the resolved provider
	EmbeddingModel  string
	RerankModel     string   // empty if none configured
	TtsModel        string   // empty if none configured
	SttModel        string   // empty if none configured
	ReasoningModels []string // names of models where is_reasoning = true

	// EmbeddingDimensions is the admin-configured output size for
	// EmbeddingModel (ai_models.dimensions). 0 means "auto": use the model's
	// native size and do NOT send a `dimensions` parameter. A positive value
	// asks the provider for MRL-truncated vectors of that size (OpenAI-style
	// `dimensions` request field).
	EmbeddingDimensions int

	// ChatContextWindows maps each chat model of the provider that has an
	// admin-set ai_models.context_window (migration 0090) to it, in tokens.
	// Models without one are absent. Read through ContextWindow.
	ChatContextWindows map[string]int
}

// ContextWindow returns model's context window in tokens, or 0 when it is
// not configured (or model is not one of the provider's chat models).
func (c *ResolvedConfig) ContextWindow(model string) int {
	if c == nil {
		return 0
	}
	return c.ChatContextWindows[model]
}

// AIProviderInfo holds the raw provider fields needed for config resolution.
type AIProviderInfo struct {
	ID      string
	Name    string
	APIKey  string
	BaseURL string
}

// AIModelInfo holds the raw model fields needed for config resolution.
type AIModelInfo struct {
	Name        string
	IsReasoning bool
	IsEmbedding bool
	IsRerank    bool
	IsTts       bool
	IsStt       bool
	// Dimensions is the admin-configured embedding output size.
	// 0 = auto (model-native, no truncation requested).
	Dimensions int
	// ContextWindow is ai_models.context_window in tokens; 0 = unknown.
	ContextWindow int
	// IsDefault marks the provider's default model of this kind
	// (ai_models.is_default, migration 0098): the one a KB without its own
	// override uses. At most one per provider and kind.
	IsDefault bool
}

// defaultModel returns the model of one kind a KB without an override gets:
// the one flagged IsDefault, else the first of the list. The store returns the
// list ordered by name, so the fallback (a kind whose default was never set,
// e.g. rows written outside the admin form) is still deterministic.
func defaultModel(models []AIModelInfo) AIModelInfo {
	for _, m := range models {
		if m.IsDefault {
			return m
		}
	}
	return models[0]
}

// ---------------------------------------------------------------------------
// ConfigStore interface
// ---------------------------------------------------------------------------

// ConfigStore is the subset of the DB store that ConfigResolver needs.
type ConfigStore interface {
	// GetActiveAIProvider returns the provider whose is_active flag is true.
	// Returns nil, nil when no active provider exists.
	GetActiveAIProvider(ctx context.Context) (*AIProviderInfo, error)

	// GetAIModelsByProvider returns all models belonging to providerID.
	GetAIModelsByProvider(ctx context.Context, providerID string) ([]AIModelInfo, error)
}

// ---------------------------------------------------------------------------
// Cache
// ---------------------------------------------------------------------------

type cacheEntry struct {
	config    *ResolvedConfig
	expiresAt time.Time
}

// ---------------------------------------------------------------------------
// ConfigResolver
// ---------------------------------------------------------------------------

// ConfigResolver resolves the AI provider configuration: the active provider
// and, per kind, its default model. No KB overrides either; a KB has no model
// of its own. The result is cached briefly in memory.
type ConfigResolver struct {
	store ConfigStore
	mu    sync.RWMutex
	cache map[string]*cacheEntry
	group singleflight.Group

	// completionHook is an optional per-instance override for the LLM-call path
	// used by NeedsMoreInfo, VerifyFactuality, DecideNextAction, PlanQueries,
	// etc. Production code leaves it nil and falls through to
	// GenerateCompletionWithModel. Tests construct a hook-bearing resolver via
	// newTestResolverWithCompletion (see completion_hook_test.go) to stub the
	// LLM round-trip without spinning up a real provider. Held in an
	// atomic.Pointer so a test that swaps it mid-flight stays race-free with
	// concurrent callers and the race detector.
	completionHook atomic.Pointer[completionFunc]
}

// NewConfigResolver creates a ConfigResolver backed by store.
func NewConfigResolver(store ConfigStore) *ConfigResolver {
	return &ConfigResolver{
		store: store,
		cache: make(map[string]*cacheEntry),
	}
}

// Resolve returns the ResolvedConfig of the active provider. The KB id is
// accepted so call sites keep naming the KB they work for, but a KB has no
// model of its own and the result is the same for every KB. Results are
// cached for cacheTTL. Concurrent requests are coalesced via singleflight to
// prevent cache stampedes on expiry.
func (r *ConfigResolver) Resolve(ctx context.Context, _ string) (*ResolvedConfig, error) {
	const key = "active"

	// Fast path: cache hit.
	r.mu.RLock()
	entry, ok := r.cache[key]
	r.mu.RUnlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.config, nil
	}

	// Slow path: resolve from DB, coalescing concurrent requests.
	// DoChan lets each caller select on their own context while the shared
	// DB lookup uses a detached context — if the winning caller disconnects,
	// the lookup continues for the remaining waiters, but any individual
	// caller can still bail early when their own context is cancelled.
	ch := r.group.DoChan(key, func() (any, error) {
		// Double-check cache inside singleflight — another goroutine may have filled it.
		r.mu.RLock()
		entry, ok := r.cache[key]
		r.mu.RUnlock()
		if ok && time.Now().Before(entry.expiresAt) {
			return entry.config, nil
		}

		// Detach cancellation (singleflight winner may outlive the originating
		// request) but preserve tracing/request-id via context.WithoutCancel.
		resolveCtx, resolveCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer resolveCancel()

		cfg, err := r.resolve(resolveCtx)
		if err != nil {
			return nil, err
		}

		r.mu.Lock()
		r.cache[key] = &cacheEntry{config: cfg, expiresAt: time.Now().Add(cacheTTL)}
		r.mu.Unlock()

		return cfg, nil
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.(*ResolvedConfig), nil
	}
}

// InvalidateAll clears the entire cache.
func (r *ConfigResolver) InvalidateAll() {
	r.mu.Lock()
	r.cache = make(map[string]*cacheEntry)
	r.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Internal resolution logic
// ---------------------------------------------------------------------------

func (r *ConfigResolver) resolve(ctx context.Context) (*ResolvedConfig, error) {
	// Step 1: the provider is the active one.
	provider, err := r.store.GetActiveAIProvider(ctx)
	if err != nil {
		return nil, fmt.Errorf("ai: get active provider: %w", err)
	}
	if provider == nil {
		return nil, ErrNoActiveProvider
	}

	// Step 2: load models for the resolved provider.
	models, err := r.store.GetAIModelsByProvider(ctx, provider.ID)
	if err != nil {
		return nil, fmt.Errorf("ai: get models for provider: %w", err)
	}

	// Step 3: classify models.
	var chatModels, embeddingModels, rerankModels, ttsModels, sttModels []AIModelInfo
	for _, m := range models {
		switch {
		case m.IsEmbedding:
			embeddingModels = append(embeddingModels, m)
		case m.IsRerank:
			rerankModels = append(rerankModels, m)
		case m.IsTts:
			ttsModels = append(ttsModels, m)
		case m.IsStt:
			sttModels = append(sttModels, m)
		default:
			// All remaining models (including reasoning) are chat models.
			chatModels = append(chatModels, m)
		}
	}

	var reasoningNames []string
	for _, m := range chatModels {
		if m.IsReasoning {
			reasoningNames = append(reasoningNames, m.Name)
		}
	}

	// Step 4: pick defaults from provider model lists.
	cfg := &ResolvedConfig{
		ProviderID:      provider.ID,
		ProviderName:    provider.Name,
		APIKey:          provider.APIKey,
		BaseURL:         normalizeBaseURL(provider.BaseURL),
		ReasoningModels: reasoningNames,
	}

	if len(chatModels) > 0 {
		cfg.ChatModel = defaultModel(chatModels).Name
		names := make([]string, len(chatModels))
		for i, m := range chatModels {
			names[i] = m.Name
			if m.ContextWindow > 0 {
				if cfg.ChatContextWindows == nil {
					cfg.ChatContextWindows = make(map[string]int, len(chatModels))
				}
				cfg.ChatContextWindows[m.Name] = m.ContextWindow
			}
		}
		cfg.ChatModels = names
	}
	if len(embeddingModels) > 0 {
		def := defaultModel(embeddingModels)
		cfg.EmbeddingModel = def.Name
		cfg.EmbeddingDimensions = def.Dimensions
	}
	if len(rerankModels) > 0 {
		cfg.RerankModel = defaultModel(rerankModels).Name
	}
	if len(ttsModels) > 0 {
		cfg.TtsModel = defaultModel(ttsModels).Name
	}
	if len(sttModels) > 0 {
		cfg.SttModel = defaultModel(sttModels).Name
	}

	return cfg, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// normalizeBaseURL ensures the base URL has a trailing slash and falls back to
// the OpenAI default when empty.
func normalizeBaseURL(u string) string {
	if u == "" {
		return defaultBaseURL
	}
	if !strings.HasSuffix(u, "/") {
		return u + "/"
	}
	return u
}
