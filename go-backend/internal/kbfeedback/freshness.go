package kbfeedback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/httputil"
)

func (s *PGStore) updateInterval(ctx context.Context, kbID string, months int) (int, error) {
	var interval int
	var err error
	if months > 0 {
		err = s.pool.QueryRow(ctx, `UPDATE knowledge_bases SET update_interval_months = $2 WHERE id = $1
			RETURNING update_interval_months`, kbID, months).Scan(&interval)
	} else {
		err = s.pool.QueryRow(ctx, `SELECT update_interval_months FROM knowledge_bases WHERE id = $1`, kbID).Scan(&interval)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("topic update interval: %w", err)
	}
	return interval, nil
}

// UpdateInterval reads or sets the topic's source freshness interval.
func (h *AdditionalHandler) UpdateInterval(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Months int `json:"updateIntervalMonths"`
	}
	if r.Method == http.MethodPut {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Months < 1 || in.Months > 36 {
			httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "invalid_update_interval", "update interval must be between 1 and 36 months")
			return
		}
	}
	months, err := h.store.updateInterval(ctx, kbID(r), in.Months)
	writeAdditional(w, r, map[string]int{"updateIntervalMonths": months}, err)
}
