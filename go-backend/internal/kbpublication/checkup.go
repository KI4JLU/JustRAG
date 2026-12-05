// Package kbpublication is the way a private topic becomes public: the
// readiness checkup, the owner's proposal, the system admins' review with
// optional expert reviews, and the decision.
//
// The checkup is one rule set for every view (the owner's section, the
// admins' queue and the list of global topics), computed on the server so
// the views agree. Its "testing" rules rest on the group feedback of
// internal/kbfeedback.
package kbpublication

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbfeedback"
)

// Rule ids. The web app maps them to labels and fix links.
const (
	RuleName         = "name"
	RuleDescription  = "description"
	RuleCategory     = "category"
	RuleDocuments    = "documents"
	RuleFailedFiles  = "failed_files"
	RuleRatings      = "ratings"
	RuleAverage      = "average"
	RuleOpenFeedback = "open_feedback"
)

// Rule groups.
const (
	GroupContent = "content"
	GroupTesting = "testing"
)

// placeholderNames are names a topic gets from the UI's defaults; they do
// not tell anyone what the topic is about.
var placeholderNames = map[string]bool{"neues thema": true, "new topic": true}

// Rule is one checkup rule with what was measured.
type Rule struct {
	ID    string `json:"id"`
	Group string `json:"group"`
	Met   bool   `json:"met"`
	// Value / Threshold are the measured number and the number required
	// (count rules); Detail carries the text rules' value (a name, a file).
	Value     *float64 `json:"value,omitempty"`
	Threshold *float64 `json:"threshold,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	// Items lists names that explain an unmet rule (failed files).
	Items []string `json:"items,omitempty"`
}

// Signals are numbers the admins see next to the rules; they never block.
type Signals struct {
	// ActiveUsers / Chats: people (not owner or KB admin) who chatted in
	// the last 30 days, and their chats.
	ActiveUsers int `json:"activeUsers"`
	Chats       int `json:"chats"`
	Members     int `json:"members"`
	// Unrated: people who chatted and have not rated yet.
	Unrated int `json:"unrated"`
}

// Content is what the "Entdecken" card is built from.
type Content struct {
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	HeaderText     string     `json:"headerText"`
	Categories     []string   `json:"categories"`
	FileCount      int        `json:"fileCount"`
	LastIngestedAt *time.Time `json:"lastIngestedAt,omitempty"`
	FailedFiles    []string   `json:"failedFiles"`
	FailedCount    int        `json:"failedCount"`
}

// Checkup is the readiness of one topic.
type Checkup struct {
	Rules []Rule `json:"rules"`
	Met   int    `json:"met"`
	Total int    `json:"total"`
	// Ready: every rule is met.
	Ready      bool                     `json:"ready"`
	Rating     kbfeedback.RatingSummary `json:"rating"`
	Answers    kbfeedback.AnswerSummary `json:"answers"`
	Open       int                      `json:"open"`
	Overdue    int                      `json:"overdue"`
	Signals    Signals                  `json:"signals"`
	Content    Content                  `json:"content"`
	Thresholds kbfeedback.Thresholds    `json:"thresholds"`
}

// Checker computes checkups.
type Checker struct {
	pool     *pgxpool.Pool
	feedback kbfeedback.Store
}

// NewChecker creates a Checker.
func NewChecker(pool *pgxpool.Pool, feedback kbfeedback.Store) *Checker {
	return &Checker{pool: pool, feedback: feedback}
}

// Check computes the checkup of kbID. newCategory is a category name a
// pending or about-to-be-made proposal carries; it satisfies the category
// rule.
func (c *Checker) Check(ctx context.Context, kbID string, th kbfeedback.Thresholds, newCategory string) (*Checkup, error) {
	content, err := c.content(ctx, kbID)
	if err != nil {
		return nil, err
	}
	sum, err := c.feedback.Summary(ctx, kbID, th)
	if err != nil {
		return nil, fmt.Errorf("checkup: feedback: %w", err)
	}
	sig, err := c.signals(ctx, kbID)
	if err != nil {
		return nil, err
	}
	out := &Checkup{
		Rating: sum.Rating, Answers: sum.Answers, Open: sum.Open, Overdue: sum.Overdue,
		Signals: sig, Content: *content, Thresholds: th,
	}

	name := strings.TrimSpace(content.Name)
	out.Rules = append(out.Rules, Rule{
		ID: RuleName, Group: GroupContent, Detail: name,
		Met: name != "" && !placeholderNames[strings.ToLower(name)],
	})
	desc := strings.TrimSpace(content.Description)
	if desc == "" {
		desc = strings.TrimSpace(content.HeaderText)
	}
	out.Rules = append(out.Rules, Rule{
		ID: RuleDescription, Group: GroupContent, Met: desc != "", Value: num(float64(len([]rune(desc)))),
	})
	cat := strings.Join(content.Categories, ", ")
	if cat == "" {
		cat = strings.TrimSpace(newCategory)
	}
	out.Rules = append(out.Rules, Rule{ID: RuleCategory, Group: GroupContent, Met: cat != "", Detail: cat})
	docs := Rule{ID: RuleDocuments, Group: GroupContent, Met: content.FileCount > 0, Value: num(float64(content.FileCount))}
	if content.LastIngestedAt != nil {
		docs.Detail = content.LastIngestedAt.Format(time.RFC3339)
	}
	out.Rules = append(out.Rules, docs)
	out.Rules = append(out.Rules, Rule{
		ID: RuleFailedFiles, Group: GroupContent, Met: content.FailedCount == 0,
		Value: num(float64(content.FailedCount)), Items: content.FailedFiles,
	})

	out.Rules = append(out.Rules, Rule{
		ID: RuleRatings, Group: GroupTesting, Met: sum.Rating.Count >= th.MinRatings,
		Value: num(float64(sum.Rating.Count)), Threshold: num(float64(th.MinRatings)),
	})
	avg := Rule{ID: RuleAverage, Group: GroupTesting, Threshold: num(th.MinAverage),
		Met: sum.Rating.Count > 0 && sum.Rating.Average >= th.MinAverage}
	if sum.Rating.Count > 0 {
		avg.Value = num(sum.Rating.Average)
	}
	out.Rules = append(out.Rules, avg)
	out.Rules = append(out.Rules, Rule{
		ID: RuleOpenFeedback, Group: GroupTesting, Met: sum.Overdue == 0,
		Value: num(float64(sum.Overdue)), Threshold: num(float64(th.MaxOpenDays)),
	})

	out.Total = len(out.Rules)
	for _, r := range out.Rules {
		if r.Met {
			out.Met++
		}
	}
	out.Ready = out.Met == out.Total
	return out, nil
}

func num(f float64) *float64 { return &f }

func (c *Checker) content(ctx context.Context, kbID string) (*Content, error) {
	out := &Content{Categories: []string{}, FailedFiles: []string{}}
	err := c.pool.QueryRow(ctx, `
		SELECT kb.name, COALESCE(kb.description, ''), COALESCE(kb.header_text, ''),
		       COALESCE((SELECT array_agg(cat.name ORDER BY cat.sort_order, cat.name)
		                 FROM kb_category_links l JOIN kb_categories cat ON cat.id = l.category_id
		                 WHERE l.kb_id = kb.id), '{}'),
		       (SELECT COUNT(*)::int FROM files f
		        WHERE f.kb_id = kb.id AND f.status IN ('completed', 'partial')),
		       (SELECT MAX(COALESCE(f.progress_updated_at, f.created_at))::timestamptz FROM files f
		        WHERE f.kb_id = kb.id AND f.status IN ('completed', 'partial')),
		       (SELECT COUNT(*)::int FROM files f WHERE f.kb_id = kb.id AND f.status = 'error'),
		       COALESCE((SELECT array_agg(x.name) FROM (
		                   SELECT f.name FROM files f WHERE f.kb_id = kb.id AND f.status = 'error'
		                   ORDER BY f.created_at DESC LIMIT 3) x), '{}')
		FROM knowledge_bases kb WHERE kb.id = $1::uuid`, kbID).
		Scan(&out.Name, &out.Description, &out.HeaderText, &out.Categories,
			&out.FileCount, &out.LastIngestedAt, &out.FailedCount, &out.FailedFiles)
	if err != nil {
		return nil, fmt.Errorf("checkup: content: %w", err)
	}
	return out, nil
}

func (c *Checker) signals(ctx context.Context, kbID string) (Signals, error) {
	var s Signals
	err := c.pool.QueryRow(ctx, `
		WITH counted AS (
			SELECT c.user_id, c.created_at FROM chats c
			WHERE c.kb_id = $1::uuid AND c.preview_role IS NULL
			  AND NOT EXISTS (SELECT 1 FROM kb_members km WHERE km.kb_id = c.kb_id
			                  AND km.user_id = c.user_id AND km.role IN ('owner', 'admin'))
		)
		SELECT (SELECT COUNT(DISTINCT user_id)::int FROM counted WHERE created_at > now() - interval '30 days'),
		       (SELECT COUNT(*)::int FROM counted WHERE created_at > now() - interval '30 days'),
		       (SELECT COUNT(*)::int FROM kb_members WHERE kb_id = $1::uuid),
		       (SELECT COUNT(DISTINCT ct.user_id)::int FROM counted ct
		        WHERE NOT EXISTS (SELECT 1 FROM kb_ratings r WHERE r.kb_id = $1::uuid AND r.user_id = ct.user_id))`,
		kbID).Scan(&s.ActiveUsers, &s.Chats, &s.Members, &s.Unrated)
	if err != nil {
		return Signals{}, fmt.Errorf("checkup: signals: %w", err)
	}
	return s, nil
}
