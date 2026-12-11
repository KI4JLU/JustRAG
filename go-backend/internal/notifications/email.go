package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/logctx"
)

// emailPayload is the TypeNotificationEmail task payload. Only the id: the
// job reads the entry, the address and the delivery when it runs, so a
// changed preference or address applies to jobs still in the queue.
type emailPayload struct {
	NotificationID string `json:"notificationId"`
}

// emailMaxRetry bounds retries of one e-mail; an SMTP outage longer than the
// backoff loses the mail, never the in-app entry.
const emailMaxRetry = 5

// newEmailTask builds the task for one entry.
func newEmailTask(notificationID string) (*asynq.Task, error) {
	b, err := json.Marshal(emailPayload{NotificationID: notificationID})
	if err != nil {
		return nil, fmt.Errorf("encode email payload: %w", err)
	}
	return asynq.NewTask(jobs.TypeNotificationEmail, b,
		asynq.Queue(jobs.QueueQuick),
		asynq.MaxRetry(emailMaxRetry),
		asynq.Timeout(jobs.TimeoutFor(jobs.TypeNotificationEmail)),
	), nil
}

// Mailer sends one plain-text message.
type Mailer interface {
	Send(ctx context.Context, to, subject, body string) error
}

// emailStore is what the e-mail job reads.
type emailStore interface {
	LoadEmailJob(ctx context.Context, id string) (EmailJob, error)
}

// EmailHandler is the worker's TypeNotificationEmail handler.
type EmailHandler struct {
	store     emailStore
	mailer    Mailer
	publicURL string
	appName   string
}

// NewEmailHandler creates the handler. A nil mailer makes every job a no-op.
func NewEmailHandler(store *PGStore, mailer Mailer, publicURL, appName string) *EmailHandler {
	return &EmailHandler{store: store, mailer: mailer, publicURL: publicURL, appName: appName}
}

// errNoMailer is returned by a worker without SMTP for a queued e-mail, so
// asynq retries it (another worker, or this one after a fixed config, may
// send it) instead of acknowledging it unsent.
var errNoMailer = errors.New("notification email: SMTP is not configured on this worker")

// ProcessTask implements asynq.Handler. It sends nothing — and returns nil,
// as these are final — when the entry is gone, the recipient's account is
// disabled when the job runs, the user switched the type away
// from e-mail, has no confirmed address, or already read the entry in the
// app before the job ran (the mail would tell them what they have already
// seen).
func (h *EmailHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.mailer == nil {
		return errNoMailer
	}
	var p emailPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("notification email: decode payload: %w: %w", err, asynq.SkipRetry)
	}
	j, err := h.store.LoadEmailJob(ctx, p.NotificationID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if j.Disabled || j.ReadAt != nil || j.Delivery != DeliveryEmail || j.Email == "" {
		return nil
	}
	subject, body := RenderEmail(j.Notification, h.appName, h.publicURL)
	if err := h.mailer.Send(ctx, j.Email, subject, body); err != nil {
		logctx.From(ctx).Warn("notifications.email_failed", "notification_id", j.ID, "error", err)
		return err
	}
	return nil
}

// dataString reads a string field of an entry's data.
func dataString(d map[string]any, key string) string {
	if v, ok := d[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// dataInt reads a numeric field (JSON numbers decode as float64).
func dataInt(d map[string]any, key string) int {
	switch v := d[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

// RenderEmail returns the German subject and plain-text body of an entry.
// The web app is German-first and the user's language choice lives only in
// the browser, so the mail is German. Every value from data is inserted as
// plain text (the body is text/plain).
func RenderEmail(n Notification, appName, publicURL string) (subject, body string) {
	d := n.Data
	kb := dataString(d, "kbTitle")
	actor := ""
	if n.Actor != nil {
		actor = n.Actor.Name
	}
	var line string
	switch n.Type {
	case TypeKBUpdated:
		subject = fmt.Sprintf("Neue Dokumente in „%s“", kb)
		line = fmt.Sprintf("Im abonnierten Thema „%s“ gibt es %d neue oder geänderte Dokumente.", kb, max(dataInt(d, "count"), 1))
	case TypeSourceUpdated:
		if src := dataString(d, "sourceName"); src != "" {
			subject = fmt.Sprintf("Quelle aktualisiert: %s", src)
			line = fmt.Sprintf("Die Quelle „%s“ hat %d neue Dokumente in „%s“ hinzugefügt.", src, max(dataInt(d, "count"), 1), kb)
		} else {
			subject = fmt.Sprintf("Quellen aktualisiert in „%s“", kb)
			line = fmt.Sprintf("Eine Quelle hat %d neue Dokumente in „%s“ hinzugefügt.", max(dataInt(d, "count"), 1), kb)
		}
	case TypeKBShared:
		subject = fmt.Sprintf("Thema „%s“ wurde mit dir geteilt", kb)
		line = fmt.Sprintf("%s hat das Thema „%s“ mit dir geteilt.", nonEmpty(actor, "Jemand"), kb)
	case TypeKBRemoved:
		subject = fmt.Sprintf("Kein Zugriff mehr auf „%s“", kb)
		line = fmt.Sprintf("%s hat dich aus dem Thema „%s“ entfernt.", nonEmpty(actor, "Jemand"), kb)
	case TypeKBRoleChanged:
		subject = fmt.Sprintf("Deine Rolle in „%s“ wurde geändert", kb)
		line = fmt.Sprintf("%s hat deine Rolle im Thema „%s“ auf „%s“ geändert.", nonEmpty(actor, "Jemand"), kb, roleName(dataString(d, "role")))
	case TypeChatShared:
		subject = "Ein Chat wurde mit dir geteilt"
		line = fmt.Sprintf("%s hat den Chat „%s“ mit dir geteilt.", nonEmpty(actor, "Jemand"), dataString(d, "chatTitle"))
	case TypeIngestCompleted:
		subject = fmt.Sprintf("Verarbeitung abgeschlossen in „%s“", kb)
		if name := dataString(d, "fileName"); name != "" && dataInt(d, "count") <= 1 {
			line = fmt.Sprintf("„%s“ wurde verarbeitet und ist jetzt in „%s“ durchsuchbar.", name, kb)
		} else {
			line = fmt.Sprintf("%d Dateien wurden verarbeitet und sind jetzt in „%s“ durchsuchbar.", max(dataInt(d, "count"), 1), kb)
		}
	case TypeIngestFailed:
		if name := dataString(d, "fileName"); name != "" {
			subject = fmt.Sprintf("Verarbeitung fehlgeschlagen: %s", name)
			line = fmt.Sprintf("„%s“ konnte in „%s“ nicht verarbeitet werden.", name, kb)
		} else {
			subject = fmt.Sprintf("Verarbeitung fehlgeschlagen in „%s“", kb)
			line = fmt.Sprintf("Eine Datei konnte in „%s“ nicht verarbeitet werden.", kb)
		}
		if reason := dataString(d, "reason"); reason != "" {
			line += "\nGrund: " + reason
		}
	case TypeResearchCompleted:
		goal := dataString(d, "goal")
		subject = "Webrecherche fertig"
		report := "Der Bericht deiner Webrecherche"
		if goal != "" {
			subject = fmt.Sprintf("Webrecherche fertig: %s", goal)
			report = fmt.Sprintf("Der Bericht zu „%s“", goal)
		}
		if kb != "" {
			line = fmt.Sprintf("%s liegt in deiner Bibliothek und ist in „%s“ durchsuchbar.", report, kb)
		} else {
			// Library only: the topic was full or is no longer open to the user.
			line = report + " liegt in deiner Bibliothek."
		}
	case TypeResearchFailed:
		goal := dataString(d, "goal")
		where := ""
		if kb != "" {
			where = fmt.Sprintf(" in „%s“", kb)
		}
		subject = "Webrecherche fehlgeschlagen"
		if goal != "" {
			subject = fmt.Sprintf("Webrecherche fehlgeschlagen: %s", goal)
			line = fmt.Sprintf("Die Webrecherche zu „%s“%s hat keinen Bericht ergeben.", goal, where)
		} else {
			line = fmt.Sprintf("Eine Webrecherche%s hat keinen Bericht ergeben.", where)
		}
		if reason := dataString(d, "reason"); reason != "" {
			line += "\nGrund: " + reason
		}
	case TypeAnnouncement:
		subject = nonEmpty(dataString(d, "title"), "Ankündigung")
		line = dataString(d, "text")
		if u := dataString(d, "linkUrl"); u != "" {
			line += "\n" + nonEmpty(dataString(d, "linkLabel"), "Mehr") + ": " + absoluteURL(publicURL, u)
		}
	case TypeRelease:
		subject = fmt.Sprintf("Neu in %s: %s", appName, dataString(d, "version"))
		line = fmt.Sprintf("%s wurde auf Version %s aktualisiert.", appName, dataString(d, "version"))
	case TypePublicationProposed:
		subject = fmt.Sprintf("Neuer Vorschlag: „%s“", kb)
		line = fmt.Sprintf("%s schlägt das Thema „%s“ zur Veröffentlichung vor. Du findest den Vorschlag in den Admin-Einstellungen unter „Freigaben“.", nonEmpty(actor, "Jemand"), kb)
	case TypePublicationReviewRequest:
		subject = fmt.Sprintf("Fach-Review angefragt: „%s“", kb)
		line = fmt.Sprintf("Die System-Admins bitten dich, das Thema „%s“ zu testen und eine Empfehlung abzugeben.", kb)
		if due := dataString(d, "dueAt"); due != "" {
			line += " Du hast Lesezugriff bis " + germanDate(due) + "."
		}
	case TypePublicationRecommendation:
		subject = fmt.Sprintf("Neue Fach-Empfehlung zu „%s“", kb)
		line = fmt.Sprintf("%s hat eine Empfehlung zu „%s“ abgegeben: %s.", nonEmpty(actor, "Jemand"), kb, recommendationName(dataString(d, "recommendation")))
	case TypePublicationReviewDue:
		subject = fmt.Sprintf("Review-Frist endet bald: „%s“", kb)
		line = fmt.Sprintf("Deine Review-Frist für „%s“ endet am %s. Danach endet dein Lesezugriff.", kb, germanDate(dataString(d, "dueAt")))
	case TypePublicationAccepted:
		subject = fmt.Sprintf("„%s“ ist veröffentlicht", kb)
		line = fmt.Sprintf("Das Thema „%s“ ist jetzt für alle in „Entdecken“ zu finden.", kb)
	case TypePublicationDeclined:
		subject = fmt.Sprintf("Vorschlag abgelehnt: „%s“", kb)
		line = fmt.Sprintf("Der Vorschlag, „%s“ zu veröffentlichen, wurde abgelehnt.", kb)
		if reason := dataString(d, "reason"); reason != "" {
			line += "\nBegründung: " + reason
		}
	case TypeFeedbackReceived:
		subject = fmt.Sprintf("Neues Feedback zu „%s“", kb)
		line = fmt.Sprintf("Zum Thema „%s“ gibt es %d neue Rückmeldungen. Du findest sie in den Thema-Einstellungen unter „Feedback“.", kb, max(dataInt(d, "count"), 1))
	case TypeFeedbackResolved:
		subject = fmt.Sprintf("Deine Rückmeldung zu „%s“ wurde bearbeitet", kb)
		line = fmt.Sprintf("Die Verantwortlichen von „%s“ haben deine Rückmeldung bearbeitet.", kb)
		if note := dataString(d, "note"); note != "" {
			line += "\n" + note
		}
	case TypeTechReportReviewing:
		subject = "Deine technische Meldung wird geprüft"
		line = "Die System-Admins prüfen deine technische Meldung."
	case TypeTechReportResolved:
		subject = "Deine technische Meldung ist erledigt"
		line = "Die System-Admins haben deine technische Meldung erledigt. Danke für den Hinweis."
	case TypeKBUpdateDue:
		subject = fmt.Sprintf("Aktualisierung fällig: „%s“", kb)
		line = fmt.Sprintf("Seit %d Monaten nicht aktualisiert · Inhalte prüfen", dataInt(d, "months"))
	case TypeRatingRequested:
		subject = fmt.Sprintf("Wie hilfreich ist „%s“?", kb)
		line = fmt.Sprintf("Die Verantwortlichen von „%s“ bitten dich, das Thema zu bewerten. Deine Bewertung bleibt anonym.", kb)
	default:
		subject = "Neue Benachrichtigung"
		line = "Es gibt eine neue Benachrichtigung."
	}
	subject = fmt.Sprintf("[%s] %s", appName, oneLine(subject))
	var b strings.Builder
	b.WriteString(line)
	b.WriteString("\n\n")
	if publicURL != "" {
		b.WriteString("Alle Benachrichtigungen: ")
		b.WriteString(publicURL)
		b.WriteString("/notifications\n\n")
	}
	b.WriteString("Du erhältst diese E-Mail wegen deiner Benachrichtigungseinstellungen. ")
	b.WriteString("Ändern kannst du sie in den Einstellungen unter „Benachrichtigungen“.\n")
	return subject, b.String()
}

// recommendationName is the German label of an expert recommendation.
func recommendationName(r string) string {
	switch r {
	case "recommend":
		return "empfohlen"
	case "recommend_with_changes":
		return "mit Änderungen empfohlen"
	case "not_recommend":
		return "nicht empfohlen"
	}
	return "unbekannt"
}

// germanDate formats an RFC 3339 timestamp as a German date (02.01.2006),
// or returns the input unchanged when it does not parse.
func germanDate(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return t.In(berlin()).Format("02.01.2006")
}

// berlin is the time zone dates in mails are shown in; UTC when the zone
// database is missing.
func berlin() *time.Location {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		return time.UTC
	}
	return loc
}

// roleName is the German label of a topic role, as the web app shows it.
func roleName(role string) string {
	switch role {
	case "view":
		return "Lesezugriff"
	case "edit":
		return "Bearbeiten"
	case "admin":
		return "Verwalten"
	case "owner":
		return "Besitzer"
	}
	return role
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// oneLine strips line breaks so a value cannot add mail headers through the
// subject (the subject is also Q-encoded, this keeps it readable).
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// absoluteURL turns a root-relative link of an announcement into an
// absolute one for the mail.
func absoluteURL(base, u string) string {
	if strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") && base != "" {
		return base + u
	}
	return u
}
