// Package notifications is the in-app notification feed: the bell with its
// unread badge, the popover and the /notifications page read it.
//
// Producers (ingest, sharing, the system notice, the release check) call
// Service.Notify or Service.Broadcast. Each recipient gets one row in
// `notifications`; the row holds structured data (a Type and a data object),
// never display text, so the web app renders it in the user's language.
// Read state lives on the row, so it is the same on every device. After a
// change the service publishes a small message on one Redis channel; every
// server process runs one Hub that subscribes to that channel and wakes the
// SSE streams of the affected users (GET /api/notifications/stream).
// A user's per-type delivery (in-app, e-mail, off) is read when an entry is
// created; "email" also enqueues one e-mail job (see email.go).
//
// The contract the web app builds against is docs/api-contracts/notifications.md.
package notifications

import "time"

// Type is a notification type. The list is closed in Go; the database
// stores the string without a CHECK so a new type needs no migration.
type Type string

// The notification types. Keep in sync with the contract's type table and
// the web app's translations.
const (
	TypeKBUpdated       Type = "kb_updated"       // a public topic the user joined got new or changed documents
	TypeSourceUpdated   Type = "source_updated"   // an RSS/crawl/sync source added documents to the user's topic
	TypeKBShared        Type = "kb_shared"        // a topic was shared with the user
	TypeKBRemoved       Type = "kb_removed"       // someone removed the user from a topic they can no longer open
	TypeKBRoleChanged   Type = "kb_role_changed"  // someone raised or lowered the user's role on a topic
	TypeChatShared      Type = "chat_shared"      // a chat was shared with the user (producer ships with chat sharing)
	TypeIngestCompleted Type = "ingest_completed" // the user's upload finished processing
	TypeIngestFailed    Type = "ingest_failed"    // the user's upload failed
	// TypeResearchCompleted: the user's web research report is indexed in
	// its topic (a library source now). TypeResearchFailed: the run failed,
	// or its report could not be stored or indexed.
	TypeResearchCompleted Type = "research_completed"
	TypeResearchFailed    Type = "research_failed"
	TypeAnnouncement      Type = "announcement" // the system notice, mirrored into the feed
	TypeRelease           Type = "release"      // a new version was deployed

	// Publishing a topic for everyone (internal/kbpublication).
	TypePublicationProposed       Type = "publication_proposed"         // a topic was proposed (system admins)
	TypePublicationReviewRequest  Type = "publication_review_requested" // the user is asked for an expert review
	TypePublicationRecommendation Type = "publication_recommendation"   // an expert review came in (system admins)
	TypePublicationReviewDue      Type = "publication_review_due"       // the user's expert review ends soon
	TypePublicationAccepted       Type = "publication_accepted"         // the user's topic was published
	TypePublicationDeclined       Type = "publication_declined"         // the proposal for the user's topic was declined

	// Group feedback on a topic (internal/kbfeedback).
	TypeFeedbackReceived Type = "feedback_received" // new feedback on a topic the user owns or administers
	TypeFeedbackResolved Type = "feedback_resolved" // the user's feedback was worked on
	TypeKBUpdateDue      Type = "kb_update_due"
	// A technical report: the reporter's receipt, then the system admins
	// taking it up („In Prüfung") and resolving it („Erledigt").
	TypeTechReportReceived  Type = "tech_report_received"
	TypeTechReportReviewing Type = "tech_report_reviewing"
	TypeTechReportResolved  Type = "tech_report_resolved"
	TypeRatingRequested     Type = "rating_requested" // the topic's owners ask the user to rate it
)

// AllTypes lists every Type in the order the preferences are shown.
var AllTypes = []Type{
	TypeKBUpdated, TypeSourceUpdated,
	TypeKBShared, TypeKBRoleChanged, TypeKBRemoved, TypeChatShared,
	TypeIngestCompleted, TypeIngestFailed,
	TypeResearchCompleted, TypeResearchFailed,
	TypeFeedbackReceived, TypeFeedbackResolved, TypeRatingRequested, TypeKBUpdateDue,
	TypeTechReportReceived, TypeTechReportReviewing, TypeTechReportResolved,
	TypePublicationProposed, TypePublicationReviewRequest, TypePublicationRecommendation,
	TypePublicationReviewDue, TypePublicationAccepted, TypePublicationDeclined,
	TypeAnnouncement, TypeRelease,
}

// Category groups types for the filter chips on the page.
type Category string

// The categories.
const (
	CategoryTopics        Category = "topics"
	CategoryShares        Category = "shares"
	CategoryProcessing    Category = "processing"
	CategoryAnnouncements Category = "announcements"
)

// AllCategories lists every Category.
var AllCategories = []Category{CategoryTopics, CategoryShares, CategoryProcessing, CategoryAnnouncements}

var typeCategory = map[Type]Category{
	TypeKBUpdated:         CategoryTopics,
	TypeSourceUpdated:     CategoryTopics,
	TypeKBShared:          CategoryShares,
	TypeKBRemoved:         CategoryShares,
	TypeKBRoleChanged:     CategoryShares,
	TypeChatShared:        CategoryShares,
	TypeIngestCompleted:   CategoryProcessing,
	TypeIngestFailed:      CategoryProcessing,
	TypeResearchCompleted: CategoryProcessing,
	TypeResearchFailed:    CategoryProcessing,
	TypeAnnouncement:      CategoryAnnouncements,
	TypeRelease:           CategoryAnnouncements,

	TypeFeedbackReceived:    CategoryTopics,
	TypeFeedbackResolved:    CategoryTopics,
	TypeRatingRequested:     CategoryTopics,
	TypeKBUpdateDue:         CategoryTopics,
	TypeTechReportReceived:  CategoryProcessing,
	TypeTechReportReviewing: CategoryProcessing,
	TypeTechReportResolved:  CategoryProcessing,

	TypePublicationProposed:       CategoryTopics,
	TypePublicationReviewRequest:  CategoryTopics,
	TypePublicationRecommendation: CategoryTopics,
	TypePublicationReviewDue:      CategoryTopics,
	TypePublicationAccepted:       CategoryTopics,
	TypePublicationDeclined:       CategoryTopics,
}

// InAppOnly is true for the reporter's receipt of a technical report: it
// answers the reporter's own action, so it is neither configurable nor
// mailed. The later updates (in review, resolved) follow the preferences.
func (t Type) InAppOnly() bool {
	return t == TypeTechReportReceived
}

// Valid reports whether t is a known type.
func (t Type) Valid() bool { _, ok := typeCategory[t]; return ok }

// Category returns the category of t ("" for an unknown type).
func (t Type) Category() Category { return typeCategory[t] }

// Valid reports whether c is a known category.
func (c Category) Valid() bool {
	for _, k := range AllCategories {
		if c == k {
			return true
		}
	}
	return false
}

// typesOf returns the types of category c, as strings for a SQL array.
func typesOf(c Category) []string {
	out := make([]string, 0, 2)
	for _, t := range AllTypes {
		if typeCategory[t] == c {
			out = append(out, string(t))
		}
	}
	return out
}

// announcementTypes never count towards the badge number; they only show
// the dot when nothing else is unread.
var announcementTypes = typesOf(CategoryAnnouncements)

// Delivery is how a user wants a type delivered.
type Delivery string

// The deliveries. DeliveryEmail means in-app and an e-mail.
const (
	DeliveryInApp Delivery = "in_app"
	DeliveryEmail Delivery = "email"
	DeliveryOff   Delivery = "off"
)

// DefaultDelivery is the delivery of a type the user never set: in-app for
// every type. Mail goes to the account address without a confirmation, so
// it is only ever sent for a type the user switched to e-mail themselves.
func (t Type) DefaultDelivery() Delivery {
	return DeliveryInApp
}

// Valid reports whether d is a known delivery.
func (d Delivery) Valid() bool {
	return d == DeliveryInApp || d == DeliveryEmail || d == DeliveryOff
}

// Retention is how long an entry is kept.
const Retention = 90 * 24 * time.Hour

// Actor is the user who caused an entry (who shared).
type Actor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Notification is one entry as the API returns it.
type Notification struct {
	ID        string         `json:"id"`
	Type      Type           `json:"type"`
	Category  Category       `json:"category"`
	CreatedAt time.Time      `json:"createdAt"`
	ReadAt    *time.Time     `json:"readAt,omitempty"`
	KBID      string         `json:"kbId,omitempty"`
	FileID    string         `json:"fileId,omitempty"`
	ChatID    string         `json:"chatId,omitempty"`
	Actor     *Actor         `json:"actor,omitempty"`
	Data      map[string]any `json:"data"`
}

// Unread is the unread state: Count is the badge number (everything but
// announcements), Announcements the unread announcement and release entries.
type Unread struct {
	Count         int `json:"count"`
	Announcements int `json:"announcements"`
}

// Event is one thing that happened, addressed to a list of users.
type Event struct {
	Type    Type
	KBID    string
	FileID  string
	ChatID  string
	ActorID string
	// Data is the per-type data object. For a coalesced type, "count" is
	// added to the unread entry's count (default 1).
	Data map[string]any
	// CoalesceKey, when set, merges this event into the recipient's unread
	// entry with the same key instead of adding a row.
	CoalesceKey string
}
