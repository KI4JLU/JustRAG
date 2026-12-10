// Package publicationcfg is a leaf: the global-only site_config keys of the
// publication thresholds and their bounds. internal/siteconfig validates
// them at save time and internal/kbfeedback reads them; it lives apart so
// siteconfig need not import kbfeedback (which imports notifications, which
// imports chatturn, which imports siteconfig).
package publicationcfg

// The global-only site_config keys of the publication thresholds. Each has a
// save-time validator in internal/siteconfig and is clamped on read.
const (
	KeyMinRatings       = "publication_min_ratings"
	KeyMinAverage       = "publication_min_rating_avg"
	KeyMaxOpenDays      = "publication_feedback_max_open_days"
	KeyRatingMaxAgeDays = "publication_rating_max_age_days"
	KeyReviewDays       = "publication_review_days"
)

// Bounds of the thresholds, shared by the save-time validators and the
// readers' clamps.
const (
	MinRatingsLo, MinRatingsHi             = 1, 1000
	MinAverageLo, MinAverageHi             = 1.0, 5.0
	MaxOpenDaysLo, MaxOpenDaysHi           = 1, 365
	RatingMaxAgeDaysLo, RatingMaxAgeDaysHi = 30, 3650
	ReviewDaysLo, ReviewDaysHi             = 1, 90
)
