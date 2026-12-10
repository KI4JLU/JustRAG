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
	"regexp"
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

// Why the name rule is unmet (Rule.Reason).
const (
	NameMissing     = "missing" // empty or still the default name
	NameTest        = "test"    // marked as a test topic
	NamePersonTitle = "person"  // names a person by title or form of address
)

// testName matches a name marked as a test: the word „Test"/„Tests" on its
// own (Rollen-Test, Test KI) or the compounds people use for a trial topic
// (Testthema, Testkurs, Testraum, Testumgebung). Subjects such as
// Testtheorie or Software Testing stay allowed.
var testName = regexp.MustCompile(`(?i)(^|[^\p{L}])(tests?|testthema|testkurs|testraum|testumgebung|testseite)($|[^\p{L}])`)

// personTitle matches an academic title or a form of address followed by a
// capitalised word — a person's name („Vorlesung Prof. Mustermann",
// „Sprechstunde Frau Dr. Muster", „Fragen an Herrn Schmidt"). The title alone
// does not count: „Professur für …", „Professorinnenprogramm" and „Die Frau
// im Mittelalter" name no one. A bare name without a title cannot be told
// from other words.
var personTitle = regexp.MustCompile(`(^|[^\p{L}])(?i:prof\.?|professor|professorin|dr\.?|herrn?|frau|pd|apl\.?)\s+\p{Lu}`)

// nameProblem reports why name may not be published, or "" when it may.
func nameProblem(name string) string {
	switch {
	case name == "" || placeholderNames[strings.ToLower(name)]:
		return NameMissing
	case testName.MatchString(name):
		return NameTest
	case personTitle.MatchString(name):
		return NamePersonTitle
	}
	return ""
}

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
	// Reason says why a text rule is unmet (the name rule: Name*).
	Reason string `json:"reason,omitempty"`
}

// Signals are numbers the admins see next to the rules; they never block.
type Signals struct {
	// ActiveUsers / Chats: people whose feedback counts (not those who run
	// the topic) who chatted in the last 30 days, and their chats.
	ActiveUsers int `json:"activeUsers"`
	Chats       int `json:"chats"`
	Members     int `json:"members"`
	// Unrated: people who chatted and have no current rating (none, or
	// one older than Thresholds.RatingMaxAgeDays).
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
// rule. It is the detail: every number, the source stats included. A list
// of topics takes Summaries instead.
func (c *Checker) Check(ctx context.Context, kbID string, th kbfeedback.Thresholds, newCategory string) (*Checkup, error) {
	contents, err := c.contents(ctx, []string{kbID})
	if err != nil {
		return nil, err
	}
	content, ok := contents[kbID]
	if !ok {
		return nil, fmt.Errorf("checkup: content: topic %s not found", kbID)
	}
	sum, err := c.feedback.Summary(ctx, kbID, th)
	if err != nil {
		return nil, fmt.Errorf("checkup: feedback: %w", err)
	}
	sig, err := c.signals(ctx, kbID, th)
	if err != nil {
		return nil, err
	}
	out := &Checkup{
		Rating: sum.Rating, Answers: sum.Answers, Open: sum.Open, Overdue: sum.Overdue,
		Signals: sig, Content: *content, Thresholds: th,
	}
	out.Rules = evaluate(content, sum.Rating, sum.Overdue, th, newCategory)
	out.Total = len(out.Rules)
	for _, r := range out.Rules {
		if r.Met {
			out.Met++
		}
	}
	out.Ready = out.Met == out.Total
	return out, nil
}

// SummaryInput names a topic of a list and the new category its open
// proposal carries ("" for none).
type SummaryInput struct {
	KBID, NewCategory string
}

// Summaries computes the checkup summary of every topic in topics with a
// fixed number of queries (content, ratings, open items), whatever their
// number: what a list row shows, without the source stats and signals only
// the detail needs. The rules come from evaluate, as in Check, so a row and
// its detail never disagree.
func (c *Checker) Summaries(ctx context.Context, topics []SummaryInput, th kbfeedback.Thresholds) (map[string]CheckupSummary, error) {
	out := make(map[string]CheckupSummary, len(topics))
	if len(topics) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(topics))
	for _, t := range topics {
		ids = append(ids, t.KBID)
	}
	contents, err := c.contents(ctx, ids)
	if err != nil {
		return nil, err
	}
	counts, err := c.feedback.Counts(ctx, ids, th)
	if err != nil {
		return nil, fmt.Errorf("checkup: feedback: %w", err)
	}
	for _, t := range topics {
		content, ok := contents[t.KBID]
		if !ok {
			continue // deleted since the list was read
		}
		fc := counts[t.KBID]
		rules := evaluate(content, fc.Rating, fc.Overdue, th, t.NewCategory)
		sum := CheckupSummary{Total: len(rules), Rating: fc.Rating, Failed: []string{}}
		for _, r := range rules {
			if r.Met {
				sum.Met++
			} else {
				sum.Failed = append(sum.Failed, r.ID)
			}
		}
		sum.Ready = sum.Met == sum.Total
		out[t.KBID] = sum
	}
	return out, nil
}

// evaluate is the rule set: the one place that decides whether a rule is
// met, for Check and Summaries alike.
func evaluate(content *Content, rating kbfeedback.RatingSummary, overdue int, th kbfeedback.Thresholds, newCategory string) []Rule {
	var rules []Rule
	name := strings.TrimSpace(content.Name)
	problem := nameProblem(name)
	rules = append(rules, Rule{ID: RuleName, Group: GroupContent, Detail: name, Met: problem == "", Reason: problem})
	desc := strings.TrimSpace(content.Description)
	if desc == "" {
		desc = strings.TrimSpace(content.HeaderText)
	}
	rules = append(rules, Rule{
		ID: RuleDescription, Group: GroupContent, Met: desc != "", Value: num(float64(len([]rune(desc)))),
	})
	// A proposal's category replaces the topic's categories on accept, so
	// it is the one the checkup shows while the proposal is open.
	cat := strings.TrimSpace(newCategory)
	if cat == "" {
		cat = strings.Join(content.Categories, ", ")
	}
	rules = append(rules, Rule{ID: RuleCategory, Group: GroupContent, Met: cat != "", Detail: cat})
	docs := Rule{ID: RuleDocuments, Group: GroupContent, Met: content.FileCount > 0, Value: num(float64(content.FileCount))}
	if content.LastIngestedAt != nil {
		docs.Detail = content.LastIngestedAt.Format(time.RFC3339)
	}
	rules = append(rules, docs)
	rules = append(rules, Rule{
		ID: RuleFailedFiles, Group: GroupContent, Met: content.FailedCount == 0,
		Value: num(float64(content.FailedCount)), Items: content.FailedFiles,
	})

	rules = append(rules, Rule{
		ID: RuleRatings, Group: GroupTesting, Met: rating.Count >= th.MinRatings,
		Value: num(float64(rating.Count)), Threshold: num(float64(th.MinRatings)),
	})
	avg := Rule{ID: RuleAverage, Group: GroupTesting, Threshold: num(th.MinAverage),
		Met: rating.Count > 0 && rating.Average >= th.MinAverage}
	if rating.Count > 0 {
		avg.Value = num(rating.Average)
	}
	rules = append(rules, avg)
	rules = append(rules, Rule{
		ID: RuleOpenFeedback, Group: GroupTesting, Met: overdue == 0,
		Value: num(float64(overdue)), Threshold: num(float64(th.MaxOpenDays)),
	})
	return rules
}

func num(f float64) *float64 { return &f }

// contents loads the content facts of the topics, keyed by id; a topic
// that does not exist is absent. One query for any number of topics.
func (c *Checker) contents(ctx context.Context, kbIDs []string) (map[string]*Content, error) {
	rows, err := c.pool.Query(ctx, `
		SELECT kb.id::text, kb.name, COALESCE(kb.description, ''), COALESCE(kb.header_text, ''),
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
		FROM knowledge_bases kb WHERE kb.id = ANY($1::uuid[])`, kbIDs)
	if err != nil {
		return nil, fmt.Errorf("checkup: content: %w", err)
	}
	defer rows.Close()
	out := make(map[string]*Content, len(kbIDs))
	for rows.Next() {
		var id string
		ct := &Content{}
		if err := rows.Scan(&id, &ct.Name, &ct.Description, &ct.HeaderText, &ct.Categories,
			&ct.FileCount, &ct.LastIngestedAt, &ct.FailedCount, &ct.FailedFiles); err != nil {
			return nil, fmt.Errorf("checkup: content: %w", err)
		}
		if ct.Categories == nil {
			ct.Categories = []string{}
		}
		if ct.FailedFiles == nil {
			ct.FailedFiles = []string{}
		}
		out[id] = ct
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("checkup: content: %w", err)
	}
	return out, nil
}

func (c *Checker) signals(ctx context.Context, kbID string, th kbfeedback.Thresholds) (Signals, error) {
	var s Signals
	err := c.pool.QueryRow(ctx, `
		WITH counted AS (
			SELECT c.user_id, c.created_at FROM chats c
			WHERE c.kb_id = $1::uuid AND c.preview_role IS NULL
			  AND `+kbfeedback.CountsSQL("c.kb_id", "c.user_id")+`
		)
		SELECT (SELECT COUNT(DISTINCT user_id)::int FROM counted WHERE created_at > now() - interval '30 days'),
		       (SELECT COUNT(*)::int FROM counted WHERE created_at > now() - interval '30 days'),
		       (SELECT COUNT(*)::int FROM kb_members WHERE kb_id = $1::uuid AND review_id IS NULL),
		       (SELECT COUNT(DISTINCT ct.user_id)::int FROM counted ct
		        WHERE NOT EXISTS (SELECT 1 FROM kb_ratings r WHERE r.kb_id = $1::uuid AND r.user_id = ct.user_id
		                            AND r.updated_at > now() - make_interval(days => $2)))`,
		kbID, th.RatingMaxAgeDays).Scan(&s.ActiveUsers, &s.Chats, &s.Members, &s.Unrated)
	if err != nil {
		return Signals{}, fmt.Errorf("checkup: signals: %w", err)
	}
	return s, nil
}
