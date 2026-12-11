// Package kbfeedback is the group feedback on a topic: the 1..5 rating each
// person gives the whole topic (kb_ratings) and the answer feedback stored on
// messages, as the topic's owner and KB admins work through it.
//
// Feedback counts only from people who are not the topic's owner or a KB
// admin, and never from a chat started while previewing a role: the group
// rates the topic, not the people who build it. Owners never learn who gave
// a feedback; they see an item id, the text and (only with the giver's
// consent) the question and answer.
package kbfeedback

import (
	"context"
	"strconv"
	"strings"

	"github.com/justrag/go-backend/internal/publicationcfg"
)

// The global-only site_config keys of the publication thresholds and their
// bounds; they live in the leaf package publicationcfg, which
// internal/siteconfig validates them from.
const (
	KeyMinRatings       = publicationcfg.KeyMinRatings
	KeyMinAverage       = publicationcfg.KeyMinAverage
	KeyMaxOpenDays      = publicationcfg.KeyMaxOpenDays
	KeyRatingMaxAgeDays = publicationcfg.KeyRatingMaxAgeDays
	KeyReviewDays       = publicationcfg.KeyReviewDays

	MinRatingsLo, MinRatingsHi             = publicationcfg.MinRatingsLo, publicationcfg.MinRatingsHi
	MinAverageLo, MinAverageHi             = publicationcfg.MinAverageLo, publicationcfg.MinAverageHi
	MaxOpenDaysLo, MaxOpenDaysHi           = publicationcfg.MaxOpenDaysLo, publicationcfg.MaxOpenDaysHi
	RatingMaxAgeDaysLo, RatingMaxAgeDaysHi = publicationcfg.RatingMaxAgeDaysLo, publicationcfg.RatingMaxAgeDaysHi
	ReviewDaysLo, ReviewDaysHi             = publicationcfg.ReviewDaysLo, publicationcfg.ReviewDaysHi
)

// Thresholds are the numbers a topic must reach before it may be proposed
// for publication, and the length of an expert review.
type Thresholds struct {
	// MinRatings is the number of ratings the topic needs.
	MinRatings int `json:"minRatings"`
	// MinAverage is the average rating (1..5) the topic needs.
	MinAverage float64 `json:"minAverage"`
	// MaxOpenDays: no open feedback may be older than this many days.
	MaxOpenDays int `json:"maxOpenDays"`
	// RatingMaxAgeDays: older ratings no longer count.
	RatingMaxAgeDays int `json:"ratingMaxAgeDays"`
	// ReviewDays is the default length of an expert review.
	ReviewDays int `json:"reviewDays"`
}

// DefaultThresholds are the values used while an admin set none.
var DefaultThresholds = Thresholds{
	MinRatings: 15, MinAverage: 4.0, MaxOpenDays: 14, RatingMaxAgeDays: 365, ReviewDays: 14,
}

// SiteConfigReader reads one global site_config value.
type SiteConfigReader interface {
	GetSiteConfigValue(ctx context.Context, key string) (*string, error)
}

// ReadThresholds reads the thresholds, falling back to the default for a
// missing, unparseable or unreadable value and clamping to the bounds: the
// settings screens must still render when site_configs is unreachable.
func ReadThresholds(ctx context.Context, cfg SiteConfigReader) Thresholds {
	t := DefaultThresholds
	if cfg == nil {
		return t
	}
	t.MinRatings = readInt(ctx, cfg, KeyMinRatings, t.MinRatings, MinRatingsLo, MinRatingsHi)
	t.MaxOpenDays = readInt(ctx, cfg, KeyMaxOpenDays, t.MaxOpenDays, MaxOpenDaysLo, MaxOpenDaysHi)
	t.RatingMaxAgeDays = readInt(ctx, cfg, KeyRatingMaxAgeDays, t.RatingMaxAgeDays, RatingMaxAgeDaysLo, RatingMaxAgeDaysHi)
	t.ReviewDays = readInt(ctx, cfg, KeyReviewDays, t.ReviewDays, ReviewDaysLo, ReviewDaysHi)
	if raw := read(ctx, cfg, KeyMinAverage); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			t.MinAverage = min(max(f, MinAverageLo), MinAverageHi)
		}
	}
	return t
}

func read(ctx context.Context, cfg SiteConfigReader, key string) string {
	v, err := cfg.GetSiteConfigValue(ctx, key)
	if err != nil || v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

func readInt(ctx context.Context, cfg SiteConfigReader, key string, def, lo, hi int) int {
	raw := read(ctx, cfg, key)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return min(max(n, lo), hi)
}
