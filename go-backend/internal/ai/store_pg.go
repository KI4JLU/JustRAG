package ai

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/pgxutil"
)

// PGStore is a PostgreSQL-backed implementation of ai.ConfigStore.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a new PGStore backed by pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertion.
var _ ConfigStore = (*PGStore)(nil)

// ---------------------------------------------------------------------------
// Internal scan structs
// ---------------------------------------------------------------------------

// aiProviderInfoRow is an internal struct for scanning ai_providers with api_key/base_url.
type aiProviderInfoRow struct {
	ID      string  `db:"id"`
	Name    string  `db:"name"`
	APIKey  string  `db:"api_key"`
	BaseURL *string `db:"base_url"`
}

// aiModelInfoRow is an internal struct for scanning ai_models classification columns.
type aiModelInfoRow struct {
	Name        string `db:"name"`
	IsReasoning bool   `db:"is_reasoning"`
	IsEmbedding bool   `db:"is_embedding"`
	IsRerank    bool   `db:"is_rerank"`
	IsTts       bool   `db:"is_tts"`
	IsStt       bool   `db:"is_stt"`
	Dimensions  int    `db:"dimensions"`
	// ContextWindow is NULL for models without an admin-set window; COALESCE
	// in the query turns that into 0 = unknown.
	ContextWindow int  `db:"context_window"`
	IsDefault     bool `db:"is_default"`
}

// derefBaseURL returns the string value of a *string base_url, or empty string when nil.
func derefBaseURL(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ---------------------------------------------------------------------------
// ConfigStore implementation
// ---------------------------------------------------------------------------

// GetActiveAIProvider returns the provider whose is_active flag is true.
// Returns nil, nil when no active provider exists.
func (s *PGStore) GetActiveAIProvider(ctx context.Context) (*AIProviderInfo, error) {
	r, err := pgxutil.QueryOne[aiProviderInfoRow](ctx, s.pool,
		`SELECT id, name, api_key, base_url FROM ai_providers WHERE is_active = true`)
	if err != nil {
		return nil, fmt.Errorf("GetActiveAIProvider: %w", err)
	}
	if r == nil {
		return nil, nil
	}
	return &AIProviderInfo{
		ID:      r.ID,
		Name:    r.Name,
		APIKey:  r.APIKey,
		BaseURL: derefBaseURL(r.BaseURL),
	}, nil
}

// GetAIModelsByProvider returns all models belonging to providerID.
func (s *PGStore) GetAIModelsByProvider(ctx context.Context, providerID string) ([]AIModelInfo, error) {
	rows, err := pgxutil.QueryRows[aiModelInfoRow](ctx, s.pool,
		`SELECT name, is_reasoning, is_embedding, is_rerank, is_tts, is_stt, dimensions,
		        COALESCE(context_window, 0) AS context_window, is_default
		 FROM ai_models WHERE provider_id = $1
		 ORDER BY name, id`, providerID)
	if err != nil {
		return nil, fmt.Errorf("GetAIModelsByProvider: %w", err)
	}
	result := make([]AIModelInfo, len(rows))
	for i, r := range rows {
		result[i] = AIModelInfo(r)
	}
	return result, nil
}
