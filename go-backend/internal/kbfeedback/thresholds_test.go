package kbfeedback

import (
	"context"
	"errors"
	"testing"
)

type fakeCfg map[string]string

func (f fakeCfg) GetSiteConfigValue(_ context.Context, key string) (*string, error) {
	if key == "broken" {
		return nil, errors.New("down")
	}
	v, ok := f[key]
	if !ok {
		return nil, nil
	}
	return &v, nil
}

// Oracle: the bounds constants — values outside are clamped, junk and
// missing values fall back to DefaultThresholds.
func TestReadThresholds(t *testing.T) {
	ctx := context.Background()
	if got := ReadThresholds(ctx, nil); got != DefaultThresholds {
		t.Errorf("nil reader: %+v", got)
	}
	got := ReadThresholds(ctx, fakeCfg{
		KeyMinRatings: "0", KeyMinAverage: "9", KeyMaxOpenDays: "abc", KeyRatingMaxAgeDays: " 400 ", KeyReviewDays: "200",
	})
	want := Thresholds{MinRatings: MinRatingsLo, MinAverage: MinAverageHi, MaxOpenDays: DefaultThresholds.MaxOpenDays,
		RatingMaxAgeDays: 400, ReviewDays: ReviewDaysHi}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Oracle: item ids are "a:" or "r:" plus a uuid; anything else is refused.
func TestSplitItemID(t *testing.T) {
	for id, ok := range map[string]bool{
		"a:6f1c1f1e-1d1a-4b1b-9c1c-1d1e1f101112": true,
		"r:6F1C1F1E-1D1A-4B1B-9C1C-1D1E1F101112": true,
		"x:6f1c1f1e-1d1a-4b1b-9c1c-1d1e1f101112": false,
		"a:not-a-uuid":                           false,
		"6f1c1f1e-1d1a-4b1b-9c1c-1d1e1f101112":   false,
	} {
		if _, _, got := splitItemID(id); got != ok {
			t.Errorf("%s: ok = %v, want %v", id, got, ok)
		}
	}
}
