package kbfeedback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/notifications"
)

// topicFreshness is what the topic's „Veröffentlichung" section shows: the
// effective update interval (none for a private, unshared topic that chose
// none — then there is no due date), whether the topic must have one (shared
// or public), when the topic was last published (an accepted proposal, or a
// system admin's direct publish in the audit log; none for a topic made
// public before either was recorded), and when its sources were last
// updated — the date the update reminder counts from (notifications.SweepUpdateDue).
// Shared is notifications.UsedBySharedSQL (an expert reviewer's temporary
// access does not count, as for the interval rule); Users counts the people who use the topic:
// its active members without expert reviewers' temporary access, and the
// subscribers of a public topic.
type topicFreshness struct {
	Months        *int       `json:"updateIntervalMonths"`
	Required      bool       `json:"updateIntervalRequired"`
	Shared        bool       `json:"shared"`
	Users         int        `json:"userCount"`
	PublishedAt   *time.Time `json:"publishedAt,omitempty"`
	LastUpdatedAt *time.Time `json:"lastUpdatedAt,omitempty"`
}

// ErrUpdateIntervalRequired rejects clearing the interval of a shared or
// public topic.
var ErrUpdateIntervalRequired = errors.New("kbfeedback: update interval required")

// updateInterval reads the topic's freshness and, when set is true, first
// stores months (nil clears it). Clearing is refused on a shared or public
// topic, checked in the same statement as the write; a topic that is gone
// is ErrNotFound either way.
func (s *PGStore) updateInterval(ctx context.Context, kbID string, set bool, months *int) (topicFreshness, error) {
	var out topicFreshness
	refused := false
	if set {
		tag, err := s.pool.Exec(ctx, `UPDATE knowledge_bases kb SET update_interval_months = $2
			WHERE kb.id = $1 AND ($2::int IS NOT NULL OR NOT `+notifications.UpdateIntervalRequiredSQL+`)`, kbID, months)
		if err != nil {
			return out, fmt.Errorf("topic update interval: %w", err)
		}
		refused = tag.RowsAffected() == 0 && months == nil
	}
	err := s.pool.QueryRow(ctx, `
		SELECT `+notifications.UpdateIntervalSQL+`, `+notifications.UpdateIntervalRequiredSQL+`,
		       `+notifications.UsedBySharedSQL+`,
		       (SELECT count(*) FROM (
		            SELECT m.user_id FROM kb_members m WHERE m.kb_id = kb.id AND m.review_id IS NULL
		              AND `+kbaccess.ActiveMemberSQL("m")+`
		            UNION SELECT su.user_id FROM kb_subscriptions su WHERE su.kb_id = kb.id AND su.state = 'subscribed') users),
		       GREATEST(
		           (SELECT max(p.decided_at) FROM kb_publication_proposals p WHERE p.kb_id = kb.id AND p.status = 'accepted'),
		           (SELECT max(a.created_at)::timestamptz FROM admin_audit_logs a
		            WHERE a.action = 'kb_publish' AND a.target_id = kb.id::text)),
		       (SELECT max(COALESCE(f.progress_updated_at, f.created_at))::timestamptz
		        FROM files f WHERE f.kb_id = kb.id AND f.status IN ('completed', 'partial'))
		FROM knowledge_bases kb WHERE kb.id = $1`, kbID).Scan(&out.Months, &out.Required, &out.Shared, &out.Users, &out.PublishedAt, &out.LastUpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, fmt.Errorf("topic update interval: %w", err)
	}
	if refused {
		return out, ErrUpdateIntervalRequired
	}
	return out, nil
}

// UpdateInterval reads or sets the topic's source freshness interval. A PUT
// with updateIntervalMonths null turns the reminder off, which only a
// private, unshared topic may do.
func (h *AdditionalHandler) UpdateInterval(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var months *int
	set := r.Method == http.MethodPut
	if set {
		// The field must be there: null clears the interval, a missing or
		// misspelled one is a bad request, not a reset.
		var in map[string]json.RawMessage
		var raw json.RawMessage
		ok := json.NewDecoder(r.Body).Decode(&in) == nil
		if ok {
			raw, ok = in["updateIntervalMonths"]
		}
		if ok && string(raw) != "null" {
			var n int
			if json.Unmarshal(raw, &n) != nil || n < 1 || n > 36 {
				ok = false
			}
			months = &n
		}
		if !ok {
			httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "invalid_update_interval", "update interval must be between 1 and 36 months, or null for none")
			return
		}
	}
	freshness, err := h.store.updateInterval(ctx, kbID(r), set, months)
	if errors.Is(err, ErrUpdateIntervalRequired) {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "update_interval_required", "a shared or public topic needs an update interval")
		return
	}
	writeAdditional(w, r, freshness, err)
}
