package kbpublication

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbvisibility"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// Proposal states.
const (
	StatusSubmitted       = "submitted"
	StatusInReview        = "in_review"
	StatusReviewRequested = "review_requested"
	StatusAccepted        = "accepted"
	StatusDeclined        = "declined"
	StatusWithdrawn       = "withdrawn"
)

// openStatuses are the states of a proposal not decided yet. A direct
// publication closes a proposal in one of them (kbvisibility.PublishTx);
// TestOpenStatusesMatchVisibility pins kbvisibility.OpenProposalStatuses to
// this list.
var openStatuses = []string{StatusSubmitted, StatusInReview, StatusReviewRequested}

// Recommendations an expert review can give.
var recommendations = map[string]bool{
	"recommend": true, "recommend_with_changes": true, "not_recommend": true,
}

var (
	// ErrNotFound: no such proposal, review or topic.
	ErrNotFound = errors.New("kbpublication: not found")
	// ErrNotPrivate: only a private topic can be proposed.
	ErrNotPrivate = errors.New("kbpublication: topic is not private")
	// ErrOpenProposal: the topic already has an open proposal.
	ErrOpenProposal = errors.New("kbpublication: topic already has an open proposal")
	// ErrNotOpen: the proposal is decided or withdrawn.
	ErrNotOpen = errors.New("kbpublication: proposal is not open")
	// ErrReviewClosed: the review was submitted or ended.
	ErrReviewClosed = errors.New("kbpublication: review is closed")
)

// Person is a user as the views name them.
type Person struct {
	ID   string `json:"id"   db:"id"`
	Name string `json:"name" db:"name"`
}

// Review is one expert review.
type Review struct {
	ID             string     `json:"id"`
	Reviewer       Person     `json:"reviewer"`
	RequestedBy    *Person    `json:"requestedBy,omitempty"`
	Note           *string    `json:"note,omitempty"`
	DueAt          time.Time  `json:"dueAt"`
	Recommendation *string    `json:"recommendation,omitempty"`
	Comment        *string    `json:"comment,omitempty"`
	SubmittedAt    *time.Time `json:"submittedAt,omitempty"`
	EndedAt        *time.Time `json:"endedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

// Proposal is one publication proposal.
type Proposal struct {
	ID     string  `json:"id"`
	KBID   string  `json:"kbId"`
	KBName string  `json:"kbName"`
	Status string  `json:"status"`
	Note   *string `json:"note,omitempty"`
	// Category is the category the proposer chose; accepting links it as
	// the topic's only category. NewCategory is the same name while no
	// category of that name exists yet (accepting creates it).
	Category      *string    `json:"category,omitempty"`
	NewCategory   *string    `json:"newCategory,omitempty"`
	DeclineReason *string    `json:"declineReason,omitempty"`
	ProposedBy    *Person    `json:"proposedBy,omitempty"`
	AssignedAdmin *Person    `json:"assignedAdmin,omitempty"`
	DecidedBy     *Person    `json:"decidedBy,omitempty"`
	DecidedAt     *time.Time `json:"decidedAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	// Reviews are filled for the admins' views only.
	Reviews []Review `json:"reviews,omitempty"`
	// ReviewCount / ReviewsSubmitted / ReviewDueAt summarise the reviews
	// without naming the reviewers (the owner's view).
	ReviewCount      int        `json:"reviewCount"`
	ReviewsSubmitted int        `json:"reviewsSubmitted"`
	ReviewDueAt      *time.Time `json:"reviewDueAt,omitempty"`
}

// Store is the proposal data layer. PGStore is its only implementation.
type Store struct{ pool *pgxpool.Pool }

// NewStore creates a Store over the main pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// personName is the display name of users alias u.
const personName = `COALESCE(NULLIF(btrim(concat_ws(' ', u.first_name, u.last_name)), ''), u.username)`

// proposalSelect loads proposals (alias p) with their people and review
// summary.
const proposalSelect = `
	SELECT p.id::text, p.kb_id::text, kb.name, p.status, p.note, p.new_category,
	       CASE WHEN NOT EXISTS (SELECT 1 FROM kb_categories c WHERE lower(c.name) = lower(p.new_category))
	            THEN p.new_category END,
	       p.decline_reason,
	       p.proposed_by::text, (SELECT ` + personName + ` FROM users u WHERE u.id = p.proposed_by),
	       p.assigned_admin::text, (SELECT ` + personName + ` FROM users u WHERE u.id = p.assigned_admin),
	       p.decided_by::text, (SELECT ` + personName + ` FROM users u WHERE u.id = p.decided_by),
	       p.decided_at, p.created_at, p.updated_at,
	       (SELECT COUNT(*)::int FROM kb_publication_reviews r WHERE r.proposal_id = p.id),
	       (SELECT COUNT(*)::int FROM kb_publication_reviews r WHERE r.proposal_id = p.id AND r.submitted_at IS NOT NULL),
	       (SELECT MAX(r.due_at) FROM kb_publication_reviews r WHERE r.proposal_id = p.id AND r.ended_at IS NULL)
	FROM kb_publication_proposals p
	JOIN knowledge_bases kb ON kb.id = p.kb_id`

func scanProposal(row pgx.Row) (*Proposal, error) {
	var (
		p                        Proposal
		proposedBy, proposedName *string
		assigned, assignedName   *string
		decidedBy, decidedName   *string
	)
	err := row.Scan(&p.ID, &p.KBID, &p.KBName, &p.Status, &p.Note, &p.Category, &p.NewCategory, &p.DeclineReason,
		&proposedBy, &proposedName, &assigned, &assignedName, &decidedBy, &decidedName,
		&p.DecidedAt, &p.CreatedAt, &p.UpdatedAt, &p.ReviewCount, &p.ReviewsSubmitted, &p.ReviewDueAt)
	if err != nil {
		return nil, err
	}
	p.ProposedBy = person(proposedBy, proposedName)
	p.AssignedAdmin = person(assigned, assignedName)
	p.DecidedBy = person(decidedBy, decidedName)
	return &p, nil
}

func person(id, name *string) *Person {
	if id == nil {
		return nil
	}
	out := &Person{ID: *id}
	if name != nil {
		out.Name = *name
	}
	return out
}

// Latest loads the topic's newest proposal, nil when it never had one.
func (s *Store) Latest(ctx context.Context, kbID string) (*Proposal, error) {
	p, err := scanProposal(s.pool.QueryRow(ctx, proposalSelect+`
		WHERE p.kb_id = $1::uuid ORDER BY p.created_at DESC LIMIT 1`, kbID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Latest: %w", err)
	}
	return p, nil
}

// Get loads one proposal with its reviews.
func (s *Store) Get(ctx context.Context, id string) (*Proposal, error) {
	p, err := scanProposal(s.pool.QueryRow(ctx, proposalSelect+` WHERE p.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("Get: %w", err)
	}
	reviews, err := s.reviews(ctx, id)
	if err != nil {
		return nil, err
	}
	p.Reviews = reviews
	return p, nil
}

// List lists one page of open (open = true) or decided proposals, newest
// first: at most limit, older than before when it is set. next is the cursor
// of the following page, nil on the last one.
func (s *Store) List(ctx context.Context, open bool, limit int, before *notifications.Cursor) (page []*Proposal, next *notifications.Cursor, err error) {
	cond := `p.status = ANY($1::text[])`
	if !open {
		cond = `NOT (p.status = ANY($1::text[]))`
	}
	var at, id any
	if before != nil {
		at, id = before.CreatedAt, before.ID
	}
	rows, err := s.pool.Query(ctx, proposalSelect+` WHERE `+cond+`
		  AND ($3::timestamptz IS NULL OR (p.created_at, p.id) < ($3::timestamptz, $4::uuid))
		ORDER BY p.created_at DESC, p.id DESC LIMIT $2`,
		openStatuses, limit+1, at, id)
	if err != nil {
		return nil, nil, fmt.Errorf("List: %w", err)
	}
	defer rows.Close()
	page = []*Proposal{}
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, nil, fmt.Errorf("List: scan: %w", err)
		}
		page = append(page, p)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("List: %w", err)
	}
	if len(page) > limit {
		page = page[:limit]
		last := page[limit-1]
		next = &notifications.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return page, next, nil
}

// CountOpen counts the open proposals (the badge on „Freigaben“).
func (s *Store) CountOpen(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*)::int FROM kb_publication_proposals WHERE status = ANY($1::text[])`, openStatuses).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("CountOpen: %w", err)
	}
	return n, nil
}

func (s *Store) reviews(ctx context.Context, proposalID string) ([]Review, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id::text, r.reviewer_id::text,
		       (SELECT `+personName+` FROM users u WHERE u.id = r.reviewer_id),
		       r.requested_by::text, (SELECT `+personName+` FROM users u WHERE u.id = r.requested_by),
		       r.note, r.due_at, r.recommendation, r.comment, r.submitted_at, r.ended_at, r.created_at
		FROM kb_publication_reviews r
		WHERE r.proposal_id = $1::uuid
		ORDER BY r.created_at`, proposalID)
	if err != nil {
		return nil, fmt.Errorf("reviews: %w", err)
	}
	defer rows.Close()
	out := []Review{}
	for rows.Next() {
		var (
			r                    Review
			reviewerName         *string
			requestedBy, reqName *string
		)
		if err := rows.Scan(&r.ID, &r.Reviewer.ID, &reviewerName, &requestedBy, &reqName, &r.Note,
			&r.DueAt, &r.Recommendation, &r.Comment, &r.SubmittedAt, &r.EndedAt, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("reviews: scan: %w", err)
		}
		if reviewerName != nil {
			r.Reviewer.Name = *reviewerName
		}
		r.RequestedBy = person(requestedBy, reqName)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reviews: %w", err)
	}
	return out, nil
}

// TopicState is what a proposal needs to know about the topic.
type TopicState struct {
	Visibility  string
	IsPublished bool
	Name        string
}

// Topic loads the topic's visibility and name.
func (s *Store) Topic(ctx context.Context, kbID string) (*TopicState, error) {
	var t TopicState
	err := s.pool.QueryRow(ctx,
		`SELECT visibility, is_published, name FROM knowledge_bases WHERE id = $1::uuid`, kbID).
		Scan(&t.Visibility, &t.IsPublished, &t.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("Topic: %w", err)
	}
	return &t, nil
}

// ProposeInput is a new proposal.
type ProposeInput struct {
	KBID, ProposedBy string
	Note             string
	// NewCategory is a category the proposer typed. It is stored on the
	// proposal and linked only when the proposal is accepted (an existing
	// one case-insensitively, a new one created then), so a declined or
	// withdrawn proposal leaves the topic's categories as they were.
	NewCategory string
}

// Propose creates the proposal. The caller checked the checkup.
func (s *Store) Propose(ctx context.Context, in ProposeInput) (string, error) {
	var id string
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var visibility string
		if err := tx.QueryRow(ctx,
			`SELECT visibility FROM knowledge_bases WHERE id = $1::uuid FOR UPDATE`, in.KBID).Scan(&visibility); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("lock topic: %w", err)
		}
		if visibility != "private" {
			return ErrNotPrivate
		}
		var newCategory any
		if name := strings.TrimSpace(in.NewCategory); name != "" {
			newCategory = name
		}
		var note any
		if n := strings.TrimSpace(in.Note); n != "" {
			note = n
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO kb_publication_proposals (kb_id, proposed_by, note, new_category)
			VALUES ($1::uuid, $2::uuid, $3, $4) RETURNING id::text`,
			in.KBID, in.ProposedBy, note, newCategory).Scan(&id)
		if pgxutil.IsUniqueViolation(err) {
			return ErrOpenProposal
		}
		if err != nil {
			return fmt.Errorf("insert: %w", err)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrNotPrivate) || errors.Is(err, ErrOpenProposal) {
			return "", err
		}
		return "", fmt.Errorf("Propose: %w", err)
	}
	return id, nil
}

// linkCategory makes catID the topic's only platform category (the catalog
// filter is single-select).
func linkCategory(ctx context.Context, tx pgx.Tx, kbID, catID string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM kb_category_links WHERE kb_id = $1::uuid`, kbID); err != nil {
		return fmt.Errorf("unlink categories: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO kb_category_links (kb_id, category_id) VALUES ($1::uuid, $2::uuid)`, kbID, catID); err != nil {
		return fmt.Errorf("link category: %w", err)
	}
	return nil
}

// lockOpen locks proposal id and returns its topic; ErrNotOpen when it is
// decided or withdrawn.
func lockOpen(ctx context.Context, tx pgx.Tx, id string) (kbID, status string, err error) {
	err = tx.QueryRow(ctx,
		`SELECT kb_id::text, status FROM kb_publication_proposals WHERE id = $1::uuid FOR UPDATE`, id).
		Scan(&kbID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("lock proposal: %w", err)
	}
	for _, s := range openStatuses {
		if status == s {
			return kbID, status, nil
		}
	}
	return kbID, status, ErrNotOpen
}

// lockTopicThenOpen locks the topic of proposal id, then the proposal
// (lockOpen). Every path that locks a proposal takes the topic first, the
// order Propose, Accept and a direct publication (kbvisibility.PublishTx)
// lock them in. Locking the proposal first deadlocks against those: inserting
// a kb_members row takes a KEY SHARE lock on the topic, which waits for their
// FOR UPDATE while they wait for the proposal. FOR NO KEY UPDATE conflicts
// with their FOR UPDATE (and with itself) but leaves the topic open to
// inserts that only reference it (chats, members).
func lockTopicThenOpen(ctx context.Context, tx pgx.Tx, id string) (kbID, status string, err error) {
	var topic string
	err = tx.QueryRow(ctx, `
		SELECT kb.id::text FROM knowledge_bases kb
		JOIN kb_publication_proposals p ON p.kb_id = kb.id
		WHERE p.id = $1::uuid FOR NO KEY UPDATE OF kb`, id).Scan(&topic)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("lock topic: %w", err)
	}
	return lockOpen(ctx, tx, id)
}

// lockTopic locks a topic row before its proposal is looked up by topic
// (see lockTopicThenOpen). A missing topic is not an error here: the
// proposal lookup that follows finds nothing.
func lockTopic(ctx context.Context, tx pgx.Tx, kbID string) error {
	if _, err := tx.Exec(ctx,
		`SELECT 1 FROM knowledge_bases WHERE id = $1::uuid FOR NO KEY UPDATE`, kbID); err != nil {
		return fmt.Errorf("lock topic: %w", err)
	}
	return nil
}

// Claim records that adminID started reviewing a submitted proposal. A
// proposal already in review keeps its admin.
func (s *Store) Claim(ctx context.Context, id, adminID string) error {
	return s.tx(ctx, "Claim", func(tx pgx.Tx) error {
		_, status, err := lockTopicThenOpen(ctx, tx, id)
		if err != nil {
			return err
		}
		if status != StatusSubmitted {
			return nil
		}
		_, err = tx.Exec(ctx, `
			UPDATE kb_publication_proposals
			SET status = 'in_review', assigned_admin = $2::uuid, updated_at = now()
			WHERE id = $1::uuid`, id, adminID)
		return err
	})
}

// Withdraw withdraws the open proposal of a topic and ends its reviews.
// It returns the proposal id.
func (s *Store) Withdraw(ctx context.Context, kbID string) (string, error) {
	var id string
	err := s.tx(ctx, "Withdraw", func(tx pgx.Tx) error {
		if err := lockTopic(ctx, tx, kbID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			SELECT id::text FROM kb_publication_proposals
			WHERE kb_id = $1::uuid AND status = ANY($2::text[]) FOR UPDATE`, kbID, openStatuses).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE kb_publication_proposals SET status = 'withdrawn', updated_at = now()
			WHERE id = $1::uuid`, id); err != nil {
			return fmt.Errorf("update: %w", err)
		}
		_, err = endReviews(ctx, tx, id, kbID, false)
		return err
	})
	return id, err
}

// Decline declines an open proposal with a reason and ends its reviews.
func (s *Store) Decline(ctx context.Context, id, adminID, reason string) (*Decided, error) {
	var out Decided
	err := s.tx(ctx, "Decline", func(tx pgx.Tx) error {
		kbID, _, err := lockTopicThenOpen(ctx, tx, id)
		if err != nil {
			return err
		}
		out.KBID = kbID
		if err := tx.QueryRow(ctx, `
			UPDATE kb_publication_proposals
			SET status = 'declined', decline_reason = $3, decided_by = $2::uuid,
			    decided_at = now(), updated_at = now()
			WHERE id = $1::uuid RETURNING proposed_by::text`, id, adminID, reason).Scan(&out.ProposedBy); err != nil {
			return fmt.Errorf("update: %w", err)
		}
		_, err = endReviews(ctx, tx, id, kbID, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Decided is what the caller needs after a decision.
type Decided struct {
	KBID       string
	ProposedBy *string
}

// Accept accepts an open proposal: the topic is published in one step
// (public and live), a new category is created and linked, the reviews end.
func (s *Store) Accept(ctx context.Context, id, adminID string) (*Decided, error) {
	var out Decided
	err := s.tx(ctx, "Accept", func(tx pgx.Tx) error {
		// The topic row first, then the proposal: the order Propose and a
		// direct publication (kbvisibility.PublishTx) lock them in.
		var topic string
		err := tx.QueryRow(ctx, `
			SELECT kb.id::text FROM knowledge_bases kb
			JOIN kb_publication_proposals p ON p.kb_id = kb.id
			WHERE p.id = $1::uuid FOR UPDATE OF kb`, id).Scan(&topic)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock topic: %w", err)
		}
		kbID, _, err := lockOpen(ctx, tx, id)
		if err != nil {
			return err
		}
		out.KBID = kbID
		var newCategory *string
		if err := tx.QueryRow(ctx, `
			UPDATE kb_publication_proposals
			SET status = 'accepted', decided_by = $2::uuid, decided_at = now(), updated_at = now()
			WHERE id = $1::uuid RETURNING proposed_by::text, new_category`, id, adminID).
			Scan(&out.ProposedBy, &newCategory); err != nil {
			return fmt.Errorf("update: %w", err)
		}
		if newCategory != nil && strings.TrimSpace(*newCategory) != "" {
			catID, err := ensureCategory(ctx, tx, strings.TrimSpace(*newCategory))
			if err != nil {
				return err
			}
			if err := linkCategory(ctx, tx, kbID, catID); err != nil {
				return err
			}
		}
		// The reviews end before the topic goes public: a reviewer's view
		// membership is removed while the topic is still private.
		if _, err := endReviews(ctx, tx, id, kbID, false); err != nil {
			return err
		}
		if err := kbvisibility.PublishTx(ctx, tx, kbID, true); err != nil {
			if errors.Is(err, kbvisibility.ErrAlreadyPublic) {
				return ErrNotPrivate
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ensureCategory returns the id of the category named name, creating it
// with the least-used color slot (as kbcategories.Create does).
func ensureCategory(ctx context.Context, tx pgx.Tx, name string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM kb_categories WHERE lower(name) = lower($1)`, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("find category: %w", err)
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO kb_categories (name, sort_order, color_slot)
		VALUES ($1, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM kb_categories), (
			SELECT s::smallint FROM generate_series(1, 9) s
			LEFT JOIN kb_categories c ON c.color_slot = s
			GROUP BY s ORDER BY count(c.id), s LIMIT 1))
		RETURNING id::text`, name).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("create category: %w", err)
	}
	return id, nil
}

// RequestInput asks people for an expert review.
type RequestInput struct {
	ProposalID, RequestedBy string
	ReviewerIDs             []string
	DueAt                   time.Time
	Note                    string
}

// RequestedReview is a review a request created.
type RequestedReview struct {
	ReviewID, ReviewerID string
}

// RequestReviews creates a review per reviewer and gives each reviewer view
// access when they had no membership. That access is temporary: the
// kb_members row carries the review's id and expires at its deadline
// (kbaccess.ActiveMemberSQL ignores it from then on). A temporary row left by
// an earlier review (expired, not yet swept) is taken over by the new review;
// a permanent membership is never touched. The upsert also makes a member
// added concurrently a no-op instead of a unique violation.
//
// A proposal holds one review per reviewer. Someone asked before on this
// proposal — open, submitted or ended — keeps that review and is returned in
// alreadyAsked rather than asked again.
func (s *Store) RequestReviews(ctx context.Context, in RequestInput) (kbID string, created []RequestedReview, alreadyAsked []string, err error) {
	err = s.tx(ctx, "RequestReviews", func(tx pgx.Tx) error {
		var e error
		kbID, _, e = lockTopicThenOpen(ctx, tx, in.ProposalID)
		if e != nil {
			return e
		}
		var note any
		if n := strings.TrimSpace(in.Note); n != "" {
			note = n
		}
		for _, reviewer := range in.ReviewerIDs {
			var reviewID string
			err := tx.QueryRow(ctx, `
				INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, requested_by, note, due_at)
				VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5)
				ON CONFLICT (proposal_id, reviewer_id) DO NOTHING
				RETURNING id::text`, in.ProposalID, reviewer, in.RequestedBy, note, in.DueAt).Scan(&reviewID)
			if errors.Is(err, pgx.ErrNoRows) {
				alreadyAsked = append(alreadyAsked, reviewer)
				continue
			}
			if pgxutil.IsForeignKeyViolation(err) {
				return ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("insert review: %w", err)
			}
			tag, err := tx.Exec(ctx, `
				INSERT INTO kb_members (kb_id, user_id, role, created_by, review_id, expires_at)
				VALUES ($1::uuid, $2::uuid, 'view', $3::uuid, $4::uuid, $5)
				ON CONFLICT (kb_id, user_id) DO UPDATE
				    SET review_id = EXCLUDED.review_id, expires_at = EXCLUDED.expires_at,
				        created_by = EXCLUDED.created_by
				    WHERE kb_members.review_id IS NOT NULL`,
				kbID, reviewer, in.RequestedBy, reviewID, in.DueAt)
			if err != nil {
				return fmt.Errorf("grant access: %w", err)
			}
			if tag.RowsAffected() > 0 {
				if _, err := tx.Exec(ctx, `UPDATE kb_publication_reviews SET granted_access = true WHERE id = $1::uuid`, reviewID); err != nil {
					return fmt.Errorf("record access grant: %w", err)
				}
			}
			created = append(created, RequestedReview{ReviewID: reviewID, ReviewerID: reviewer})
		}
		if len(created) == 0 {
			return nil
		}
		_, e = tx.Exec(ctx, `
			UPDATE kb_publication_proposals
			SET status = 'review_requested', assigned_admin = COALESCE(assigned_admin, $2::uuid), updated_at = now()
			WHERE id = $1::uuid`, in.ProposalID, in.RequestedBy)
		return e
	})
	return kbID, created, alreadyAsked, err
}

// ReviewerView is the open review of a reviewer on a topic.
type ReviewerView struct {
	Review
	ProposalID string `json:"proposalId"`
}

// OpenReview loads userID's open review of the topic's open proposal.
func (s *Store) OpenReview(ctx context.Context, kbID, userID string) (*ReviewerView, error) {
	var (
		v              ReviewerView
		reqID, reqName *string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT r.id::text, r.proposal_id::text, r.note, r.due_at, r.created_at,
		       r.requested_by::text, (SELECT `+personName+` FROM users u WHERE u.id = r.requested_by)
		FROM kb_publication_reviews r
		JOIN kb_publication_proposals p ON p.id = r.proposal_id
		WHERE p.kb_id = $1::uuid AND r.reviewer_id = $2::uuid
		  AND r.ended_at IS NULL AND r.due_at > now() AND p.status = ANY($3::text[])
		ORDER BY r.created_at DESC LIMIT 1`, kbID, userID, openStatuses).
		Scan(&v.ID, &v.ProposalID, &v.Note, &v.DueAt, &v.CreatedAt, &reqID, &reqName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("OpenReview: %w", err)
	}
	v.Reviewer.ID = userID
	v.RequestedBy = person(reqID, reqName)
	return &v, nil
}

// SubmitReview stores userID's recommendation and ends their review. A
// review past its deadline takes none (ErrReviewClosed), even before the
// sweep ended it. When no review of the proposal is left open, the proposal
// goes back to "in review".
//
// The topic is locked before the proposal, and the proposal before its
// review, the order every other path (Withdraw, Decline, Accept,
// RequestReviews, Sweep) takes. Two reviewers
// submitting at once are serialised on that lock, so the second one counts
// the first one's review as ended and moves the proposal on.
func (s *Store) SubmitReview(ctx context.Context, kbID, userID, recommendation, comment string) (proposalID string, err error) {
	err = s.tx(ctx, "SubmitReview", func(tx pgx.Tx) error {
		if e := lockTopic(ctx, tx, kbID); e != nil {
			return e
		}
		e := tx.QueryRow(ctx, `
			SELECT id::text FROM kb_publication_proposals
			WHERE kb_id = $1::uuid AND status = ANY($2::text[])`, kbID, openStatuses).Scan(&proposalID)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrReviewClosed
		}
		if e != nil {
			return fmt.Errorf("find proposal: %w", e)
		}
		if _, _, e := lockTopicThenOpen(ctx, tx, proposalID); e != nil {
			if errors.Is(e, ErrNotOpen) || errors.Is(e, ErrNotFound) {
				return ErrReviewClosed
			}
			return e
		}
		var reviewID string
		var due bool
		e = tx.QueryRow(ctx, `
			SELECT id::text, due_at > now() FROM kb_publication_reviews
			WHERE proposal_id = $1::uuid AND reviewer_id = $2::uuid AND ended_at IS NULL
			FOR UPDATE`, proposalID, userID).Scan(&reviewID, &due)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrReviewClosed
		}
		if e != nil {
			return fmt.Errorf("lock review: %w", e)
		}
		if !due {
			return ErrReviewClosed
		}
		var c any
		if t := strings.TrimSpace(comment); t != "" {
			c = t
		}
		if _, e := tx.Exec(ctx, `
			UPDATE kb_publication_reviews
			SET recommendation = $2, comment = $3, submitted_at = now()
			WHERE id = $1::uuid`, reviewID, recommendation, c); e != nil {
			return fmt.Errorf("store recommendation: %w", e)
		}
		if _, e := endReview(ctx, tx, reviewID, kbID); e != nil {
			return e
		}
		return reopenWhenReviewsEnded(ctx, tx, proposalID)
	})
	return proposalID, err
}

// reopenWhenReviewsEnded moves a proposal waiting for expert reviews back to
// "in review" once none is open. The caller holds the proposal's lock.
func reopenWhenReviewsEnded(ctx context.Context, tx pgx.Tx, proposalID string) error {
	var open int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::int FROM kb_publication_reviews
		WHERE proposal_id = $1::uuid AND ended_at IS NULL`, proposalID).Scan(&open); err != nil {
		return fmt.Errorf("count open reviews: %w", err)
	}
	if open > 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE kb_publication_proposals SET status = 'in_review', updated_at = now()
		WHERE id = $1::uuid AND status = 'review_requested'`, proposalID); err != nil {
		return fmt.Errorf("reopen proposal: %w", err)
	}
	return nil
}

// ReviewForRemind loads an open review of an open proposal for a reminder.
func (s *Store) ReviewForRemind(ctx context.Context, proposalID, reviewID string) (kbID, reviewerID string, dueAt time.Time, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT p.kb_id::text, r.reviewer_id::text, r.due_at
		FROM kb_publication_reviews r JOIN kb_publication_proposals p ON p.id = r.proposal_id
		WHERE r.id = $1::uuid AND p.id = $2::uuid AND r.ended_at IS NULL AND p.status = ANY($3::text[])`,
		reviewID, proposalID, openStatuses).Scan(&kbID, &reviewerID, &dueAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("ReviewForRemind: %w", err)
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE kb_publication_reviews SET reminded_at = now() WHERE id = $1::uuid`, reviewID); err != nil {
		return "", "", time.Time{}, fmt.Errorf("ReviewForRemind: %w", err)
	}
	return kbID, reviewerID, dueAt, nil
}

// endReviews ends every open review of the proposal (see endReview).
// onlyOverdue limits it to reviews past their deadline.
func endReviews(ctx context.Context, tx pgx.Tx, proposalID, kbID string, onlyOverdue bool) (int, error) {
	cond := ""
	if onlyOverdue {
		cond = " AND due_at < now()"
	}
	rows, err := tx.Query(ctx, `
		SELECT id::text FROM kb_publication_reviews
		WHERE proposal_id = $1::uuid AND ended_at IS NULL`+cond, proposalID)
	if err != nil {
		return 0, fmt.Errorf("end reviews: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, fmt.Errorf("end reviews: %w", err)
	}
	for _, id := range ids {
		if _, err := endReview(ctx, tx, id, kbID); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// endReview marks a review ended and takes back the temporary view
// membership its request granted (kbvisibility.RevokeReviewGrantTx): only
// the kb_members row carrying this review's id, so a membership someone made
// permanent meanwhile stays. It reports whether a membership was removed.
func endReview(ctx context.Context, tx pgx.Tx, reviewID, kbID string) (bool, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE kb_publication_reviews SET ended_at = now()
		WHERE id = $1::uuid AND ended_at IS NULL`, reviewID)
	if err != nil {
		return false, fmt.Errorf("end review: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	removed, err := kbvisibility.RevokeReviewGrantTx(ctx, tx, kbID, reviewID)
	if err != nil {
		return false, fmt.Errorf("end review: %w", err)
	}
	return removed, nil
}

// SweepResult reports one sweep.
type SweepResult struct {
	Ended int
	// DueSoon are the reviews whose deadline is near and whose reviewer
	// was not reminded yet (marked reminded by the sweep).
	DueSoon []DueReview
}

// DueReview is a review about to end.
type DueReview struct {
	KBID, ProposalID, ReviewerID string
	DueAt                        time.Time
}

// Sweep ends the reviews past their deadline and collects those ending
// within dueSoon that have no reminder yet. One proposal that fails does not
// hold up the others or the reminders: its error is returned with the result
// of everything else, and a proposal deleted since the listing is skipped.
func (s *Store) Sweep(ctx context.Context, dueSoon time.Duration) (*SweepResult, error) {
	out := &SweepResult{}
	type overdue struct {
		ProposalID string `db:"proposal_id"`
		KBID       string `db:"kb_id"`
	}
	props, err := pgxutil.QueryRows[overdue](ctx, s.pool, `
		SELECT DISTINCT r.proposal_id::text AS proposal_id, p.kb_id::text AS kb_id
		FROM kb_publication_reviews r JOIN kb_publication_proposals p ON p.id = r.proposal_id
		WHERE r.ended_at IS NULL AND r.due_at < now()`)
	if err != nil {
		return nil, fmt.Errorf("Sweep: overdue: %w", err)
	}
	var failed []error
	for _, p := range props {
		err := s.tx(ctx, "Sweep", func(tx pgx.Tx) error {
			if _, _, err := lockTopicThenOpen(ctx, tx, p.ProposalID); err != nil && !errors.Is(err, ErrNotOpen) {
				return err
			}
			// due_at < now() again, under the lock: Sweep listed the
			// reviews before taking it.
			n, err := endReviews(ctx, tx, p.ProposalID, p.KBID, true)
			if err != nil {
				return err
			}
			out.Ended += n
			return reopenWhenReviewsEnded(ctx, tx, p.ProposalID)
		})
		if err != nil && !errors.Is(err, ErrNotFound) {
			failed = append(failed, fmt.Errorf("proposal %s: %w", p.ProposalID, err))
		}
	}
	due, err := pgxutil.QueryRows[struct {
		KBID       string    `db:"kb_id"`
		ProposalID string    `db:"proposal_id"`
		ReviewerID string    `db:"reviewer_id"`
		DueAt      time.Time `db:"due_at"`
	}](ctx, s.pool, `
		UPDATE kb_publication_reviews r SET reminded_at = now()
		FROM kb_publication_proposals p
		WHERE p.id = r.proposal_id AND r.ended_at IS NULL AND r.submitted_at IS NULL
		  AND r.reminded_at IS NULL AND r.due_at < now() + make_interval(secs => $1)
		  AND p.status = ANY($2::text[])
		RETURNING p.kb_id::text AS kb_id, r.proposal_id::text AS proposal_id,
		          r.reviewer_id::text AS reviewer_id, r.due_at`, dueSoon.Seconds(), openStatuses)
	if err != nil {
		failed = append(failed, fmt.Errorf("Sweep: due soon: %w", err))
	}
	for _, d := range due {
		out.DueSoon = append(out.DueSoon, DueReview{KBID: d.KBID, ProposalID: d.ProposalID, ReviewerID: d.ReviewerID, DueAt: d.DueAt})
	}
	return out, errors.Join(failed...)
}

// tx runs fn in a transaction and wraps unexpected errors with op.
func (s *Store) tx(ctx context.Context, op string, fn func(pgx.Tx) error) error {
	err := pgxutil.WithTx(ctx, s.pool, fn)
	if err == nil {
		return nil
	}
	for _, known := range []error{ErrNotFound, ErrNotPrivate, ErrOpenProposal, ErrNotOpen, ErrReviewClosed} {
		if errors.Is(err, known) {
			return known
		}
	}
	return fmt.Errorf("%s: %w", op, err)
}

// PublicTopics lists the ids of every public topic.
func (s *Store) PublicTopics(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM knowledge_bases WHERE visibility = 'public' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("PublicTopics: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("PublicTopics: %w", err)
	}
	return ids, nil
}
