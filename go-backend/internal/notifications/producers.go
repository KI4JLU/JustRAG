package notifications

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
)

// Producers turns domain events into notifications. It reads what it needs
// (file, topic, members) itself, so the callers only pass ids. Every
// method logs and never returns an error: a notification must not fail the
// action that caused it. A nil *Producers is a no-op.
type Producers struct {
	pool *pgxpool.Pool
	kbs  *kbaccess.PGStore
	svc  *Service
}

// NewProducers creates Producers.
func NewProducers(pool *pgxpool.Pool, svc *Service) *Producers {
	return &Producers{pool: pool, kbs: kbaccess.NewStore(pool), svc: svc}
}

// fileInfo is what FileFinished reads about one file.
type fileInfo struct {
	kbID, kbTitle, name, status, errMsg, uploadedBy, origin string
	sourceType, sourceName                                  string
	// freshReport: a topic copy a research run wrote within
	// researchReportWindow (not a re-ingest of an older report, nor another
	// file of origin research).
	freshReport bool
}

// researchReportWindow is how long after its run ended the ingest of a
// report's topic copy counts as that run's result (the research_completed
// notification); a later ingest is a re-ingest, reported like any file.
const researchReportWindow = 24 * time.Hour

// FileFinished reports a file whose ingest task ended for good (see
// worker.NotifyOnFinish):
//
//   - the uploader (uploaded_by set), while they can still open the topic:
//     ingest_completed, coalesced per topic, or ingest_failed with the
//     reason. File name and reason are left out when their current role may
//     not see the topic's sources;
//   - a file a sync source added (RSS, Confluence, git, crawl): the topic's
//     owners and admins other than the uploader get source_updated,
//     coalesced per topic; a failed sync file reports nothing (the source's
//     own status shows it);
//   - any completed file: members of a public topic who can open it get
//     kb_updated, coalesced per topic and excluding the recipients above.
//
// Status "partial" counts as completed (searchable); any status other than
// completed, partial or error reports nothing.
func (p *Producers) FileFinished(ctx context.Context, fileID string) {
	if p == nil || p.svc == nil {
		return
	}
	log := logctx.From(ctx)
	f, err := p.loadFile(ctx, fileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return // deleted meanwhile
	}
	if err != nil {
		log.Warn("notifications.file_finished_load_failed", "file_id", fileID, "error", err)
		return
	}
	completed := f.status == "completed" || f.status == "partial"
	failed := f.status == "error"
	if !completed && !failed {
		return
	}
	kb, err := p.kbs.GetKBByID(ctx, f.kbID)
	if err != nil || kb == nil {
		if err != nil {
			log.Warn("notifications.file_finished_kb_failed", "kb_id", f.kbID, "error", err)
		}
		return
	}
	told := map[string]bool{}
	if f.uploadedBy != "" {
		role, err := p.roleOf(ctx, kb, f.uploadedBy)
		if err != nil {
			log.Warn("notifications.uploader_role_failed", "file_id", fileID, "error", err)
		}
		if role != "" {
			data := map[string]any{"kbTitle": f.kbTitle}
			details := kbaccess.CapabilitiesFor(kb, role).SeeSources
			if details {
				data["fileName"] = f.name
			}
			ev := Event{Type: TypeIngestCompleted, KBID: f.kbID, CoalesceKey: "ingest:" + f.kbID, Data: data}
			if failed {
				if details && f.errMsg != "" {
					data["reason"] = f.errMsg
				}
				ev = Event{Type: TypeIngestFailed, KBID: f.kbID, Data: data}
			}
			if details {
				ev.FileID = fileID
			}
			if f.freshReport && completed {
				// A research run's report: its own entry, never coalesced
				// with uploads — the user waited for this one. A copy whose
				// ingest failed stays ingest_failed: the report is in the
				// library all the same, only the topic could not index it.
				data["goal"] = f.name
				ev.Type, ev.CoalesceKey = TypeResearchCompleted, ""
			}
			for _, id := range p.svc.Notify(ctx, ev, f.uploadedBy) {
				told[id] = true
			}
		}
	}
	if !completed {
		return
	}
	if f.sourceType != "" {
		admins, err := p.filterVisible(ctx, kb, topicAdminsSQL, kbaccess.RoleAdmin)
		if err != nil {
			log.Warn("notifications.topic_admins_failed", "kb_id", f.kbID, "error", err)
		}
		others := admins[:0]
		for _, id := range admins {
			if id != f.uploadedBy {
				others = append(others, id)
			}
		}
		data := map[string]any{"kbTitle": f.kbTitle, "sourceType": f.sourceType}
		if f.sourceName != "" {
			data["sourceName"] = f.sourceName
		}
		for _, id := range p.svc.Notify(ctx, Event{
			Type: TypeSourceUpdated, KBID: f.kbID,
			CoalesceKey: "source:" + f.kbID, Data: data,
		}, others...) {
			told[id] = true
		}
	}
	if !kb.IsGlobal {
		return
	}
	members, err := p.filterVisible(ctx, kb, topicMembersSQL, kbaccess.RoleView)
	if err != nil {
		log.Warn("notifications.topic_members_failed", "kb_id", f.kbID, "error", err)
		return
	}
	recipients := members[:0]
	for _, id := range members {
		if !told[id] {
			recipients = append(recipients, id)
		}
	}
	p.svc.Notify(ctx, Event{
		Type: TypeKBUpdated, KBID: f.kbID,
		CoalesceKey: "kb:" + f.kbID,
		Data:        map[string]any{"kbTitle": f.kbTitle},
	}, recipients...)
}

func (p *Producers) loadFile(ctx context.Context, fileID string) (fileInfo, error) {
	var (
		f                     fileInfo
		rss, confluence, repo *string
		feedURL               string
		fresh                 *bool
	)
	err := p.pool.QueryRow(ctx, `
		SELECT f.kb_id::text, kb.name, f.name, f.status, COALESCE(f.error_message, ''),
		       COALESCE(f.uploaded_by::text, ''), COALESCE(f.origin, ''),
		       f.origin = '`+originResearch+`' AND EXISTS (
		           SELECT 1 FROM research_runs r
		           WHERE r.user_file_id = f.user_file_id
		             AND r.finished_at > now() - make_interval(secs => $2)),
		       CASE WHEN f.rss_feed_id IS NOT NULL THEN COALESCE(NULLIF(rf.title, ''), '') END,
		       COALESCE(rf.url, ''),
		       CASE WHEN f.confluence_source_id IS NOT NULL THEN COALESCE(cs.root_page_title, '') END,
		       CASE WHEN f.git_repo_source_id IS NOT NULL THEN COALESCE(gr.repo_url, '') END
		FROM files f
		JOIN knowledge_bases kb ON kb.id = f.kb_id
		LEFT JOIN rss_feeds rf ON rf.id = f.rss_feed_id
		LEFT JOIN confluence_sources cs ON cs.id = f.confluence_source_id
		LEFT JOIN git_repo_sources gr ON gr.id = f.git_repo_source_id
		WHERE f.id = $1::uuid`, fileID, researchReportWindow.Seconds()).Scan(&f.kbID, &f.kbTitle, &f.name, &f.status, &f.errMsg,
		&f.uploadedBy, &f.origin, &fresh, &rss, &feedURL, &confluence, &repo)
	if err != nil {
		return fileInfo{}, err
	}
	f.freshReport = fresh != nil && *fresh
	switch {
	case rss != nil:
		// An untitled feed shows its host only: the full URL of a private
		// feed can carry an access token, and the name reaches e-mail.
		f.sourceType, f.sourceName = "rss", *rss
		if f.sourceName == "" {
			if u, err := url.Parse(feedURL); err == nil {
				f.sourceName = u.Hostname()
			}
		}
	case confluence != nil:
		f.sourceType, f.sourceName = "confluence", *confluence
	case repo != nil:
		// The repository's host and path only, without credentials or query.
		f.sourceType = "git"
		if u, err := url.Parse(*repo); err == nil && u.Host != "" {
			f.sourceName = u.Host + u.Path
		}
	case f.origin == "crawl":
		f.sourceType = "crawl"
	}
	return f, nil
}

// candidate is one user with the raw inputs of the access ladder.
type candidate struct {
	id, sysRole, memberRole string
}

// topicMembersSQL loads the members of topic $1 with the access ladder's
// inputs (user id, system role, member role). An expert review's access that
// has expired is no membership (kbaccess.ActiveMemberSQL).
var topicMembersSQL = `
	SELECT u.id::text, u.role, m.role
	FROM kb_members m
	JOIN users u ON u.id = m.user_id
	WHERE m.kb_id = $1::uuid AND ` + kbaccess.ActiveMemberSQL("m")

// topicAdminsSQL loads the members of topic $1 with role admin or owner.
const topicAdminsSQL = `
	SELECT u.id::text, u.role, m.role
	FROM kb_members m
	JOIN users u ON u.id = m.user_id
	WHERE m.kb_id = $1::uuid AND m.role IN ('` + kbaccess.RoleAdmin + `', '` + kbaccess.RoleOwner + `')`

// roleOf returns userID's effective role on kb ("" for none), through
// kbaccess.EffectiveRole.
func (p *Producers) roleOf(ctx context.Context, kb *kbaccess.KnowledgeBase, userID string) (string, error) {
	var sysRole, memberRole string
	err := p.pool.QueryRow(ctx, `
		SELECT u.role, COALESCE(m.role, '')
		FROM users u
		LEFT JOIN kb_members m ON m.kb_id = $1::uuid AND m.user_id = u.id AND `+kbaccess.ActiveMemberSQL("m")+`
		WHERE u.id = $2::uuid`, kb.ID, userID).Scan(&sysRole, &memberRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load uploader role: %w", err)
	}
	return kbaccess.EffectiveRole(kb, sysRole, memberRole), nil
}

// filterVisible runs a candidate query ($1 = kb id; columns: user id,
// system role, member role) and keeps the users whose effective role
// (kbaccess.EffectiveRole, the one ladder) is at least minRole. The query
// only loads the ladder's inputs; the decision is made in Go.
func (p *Producers) filterVisible(ctx context.Context, kb *kbaccess.KnowledgeBase, query, minRole string) ([]string, error) {
	rows, err := p.pool.Query(ctx, query, kb.ID)
	if err != nil {
		return nil, fmt.Errorf("load candidates: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.sysRole, &c.memberRole); err != nil {
			return nil, fmt.Errorf("scan candidate: %w", err)
		}
		if kbaccess.AtLeast(kbaccess.EffectiveRole(kb, c.sysRole, c.memberRole), minRole) {
			out = append(out, c.id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load candidates: %w", err)
	}
	return out, nil
}

// KBShared reports that actorID gave userID a role on a topic: a new
// membership, not a role change. Sharing with yourself reports nothing.
func (p *Producers) KBShared(ctx context.Context, kbID, userID, actorID, role string) {
	if p == nil || p.svc == nil || userID == actorID {
		return
	}
	var title string
	if err := p.pool.QueryRow(ctx, `SELECT name FROM knowledge_bases WHERE id = $1::uuid`, kbID).Scan(&title); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			logctx.From(ctx).Warn("notifications.kb_shared_load_failed", "kb_id", kbID, "error", err)
		}
		return
	}
	p.svc.Notify(ctx, Event{
		Type: TypeKBShared, KBID: kbID, ActorID: actorID,
		Data: map[string]any{"kbTitle": title, "role": role},
	}, userID)
}

// KBRemoved reports that actorID removed userID's membership of a topic
// (previousRole: the membership's role, "" if unknown; title: the topic's
// name read before the removal — a later name the user never saw is not
// theirs to learn). When the user can
// no longer open the topic: kb_removed, after their unread entries about it
// are dropped (they would lead nowhere); the entry carries no kb_id, so it
// links nowhere and outlives the topic's deletion. When they still can (a
// public topic leaves them the view role): kb_role_changed, if the role
// differs. Removing yourself reports nothing.
func (p *Producers) KBRemoved(ctx context.Context, kbID, userID, actorID, previousRole, title string) {
	if p == nil || p.svc == nil || userID == actorID {
		return
	}
	log := logctx.From(ctx)
	kb, err := p.kbs.GetKBByID(ctx, kbID)
	if err != nil || kb == nil {
		if err != nil {
			log.Warn("notifications.kb_removed_kb_failed", "kb_id", kbID, "error", err)
		}
		return
	}
	role, err := p.roleOf(ctx, kb, userID)
	if err != nil {
		log.Warn("notifications.kb_removed_role_failed", "kb_id", kbID, "error", err)
		return
	}
	if role != "" {
		if previousRole != "" {
			p.KBRoleChanged(ctx, kbID, userID, actorID, previousRole, role)
		}
		return
	}
	if title == "" {
		return
	}
	p.svc.DropUnreadForKB(ctx, userID, kbID)
	p.svc.Notify(ctx, Event{
		Type: TypeKBRemoved, ActorID: actorID,
		Data: map[string]any{"kbTitle": title},
	}, userID)
}

// KBRoleChanged reports that actorID changed userID's role on a topic from
// one role to another (view, edit, admin or owner). Same role or your own
// change reports nothing. Not coalesced: each change is its own entry.
func (p *Producers) KBRoleChanged(ctx context.Context, kbID, userID, actorID, from, to string) {
	if p == nil || p.svc == nil || userID == actorID || from == to || to == "" {
		return
	}
	title, ok := p.kbTitle(ctx, kbID)
	if !ok {
		return
	}
	data := map[string]any{"kbTitle": title, "role": to}
	if from != "" {
		data["previousRole"] = from
	}
	p.svc.Notify(ctx, Event{Type: TypeKBRoleChanged, KBID: kbID, ActorID: actorID, Data: data}, userID)
}

// KBTitle is the topic's name now, "" when it is gone or the read failed.
func (p *Producers) KBTitle(ctx context.Context, kbID string) string {
	if p == nil || p.pool == nil {
		return ""
	}
	title, _ := p.kbTitle(ctx, kbID)
	return title
}

// kbTitle loads a topic's name; false when it is gone or the read failed
// (logged).
func (p *Producers) kbTitle(ctx context.Context, kbID string) (string, bool) {
	var title string
	err := p.pool.QueryRow(ctx, `SELECT name FROM knowledge_bases WHERE id = $1::uuid`, kbID).Scan(&title)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			logctx.From(ctx).Warn("notifications.kb_title_failed", "kb_id", kbID, "error", err)
		}
		return "", false
	}
	return title, true
}

// originResearch is files.origin of a web research report (Atlas#314).
const originResearch = "research"

// ResearchFailed tells userID that their web research in kbID ended
// without a report (the agent failed, or storing the report did). A
// completed run is reported by FileFinished once its report is indexed.
func (p *Producers) ResearchFailed(ctx context.Context, userID, kbID, goal string) {
	if p == nil || p.svc == nil || userID == "" {
		return
	}
	data := map[string]any{"goal": goal}
	if kbID != "" {
		if title, ok := p.kbTitle(ctx, kbID); ok {
			data["kbTitle"] = title
		} else {
			kbID = "" // the topic is gone: its id would fail the entry's FK
		}
	}
	p.svc.Notify(ctx, Event{Type: TypeResearchFailed, KBID: kbID, Data: data}, userID)
}

// ResearchCompleted reports a finished research run whose report no ingest
// follows: it stays in the library only (kbID ""), or the topic kbID holds
// the same report already. A report being indexed is reported by
// FileFinished instead.
func (p *Producers) ResearchCompleted(ctx context.Context, userID, kbID, goal string) {
	if p == nil || p.svc == nil || userID == "" {
		return
	}
	data := map[string]any{"goal": goal}
	if kbID != "" {
		if title, ok := p.kbTitle(ctx, kbID); ok {
			data["kbTitle"] = title
		} else {
			kbID = ""
		}
	}
	p.svc.Notify(ctx, Event{Type: TypeResearchCompleted, KBID: kbID, Data: data}, userID)
}

// ChatShared reports that actorID shared a chat with the recipients. It has
// no caller yet: chat sharing ships later and calls it then.
func (p *Producers) ChatShared(ctx context.Context, chatID, chatTitle, actorID string, recipients ...string) {
	if p == nil || p.svc == nil {
		return
	}
	others := make([]string, 0, len(recipients))
	for _, r := range recipients {
		if r != actorID {
			others = append(others, r)
		}
	}
	p.svc.Notify(ctx, Event{
		Type: TypeChatShared, ChatID: chatID, ActorID: actorID,
		Data: map[string]any{"chatTitle": chatTitle},
	}, others...)
}

// Announcement is the system notice as it is mirrored into the feed.
type Announcement struct {
	Title, Text, TitleEn, TextEn, Tone, LinkURL, LinkLabel string
}

// Announce mirrors a system notice into everyone's feed, once per content:
// the broadcast key is a hash of the notice, so saving the same notice again
// (or from two replicas) adds nothing, and a changed text is a new entry.
// An empty text announces nothing.
func (p *Producers) Announce(ctx context.Context, a Announcement) {
	if p == nil || p.svc == nil || strings.TrimSpace(a.Text) == "" {
		return
	}
	p.svc.Broadcast(ctx, a.key(), TypeAnnouncement, a.data())
}

// key is the broadcast key of this content: a hash, so the same notice saved
// again (or from two replicas) is broadcast once.
func (a Announcement) key() string {
	parts := []string{a.Title, a.Text, a.Tone, a.LinkURL, a.LinkLabel}
	// An English title by itself is never shown. Keep the existing broadcast
	// key until there is an English body to publish.
	if textEn := strings.TrimSpace(a.TextEn); textEn != "" {
		parts = append(parts, strings.TrimSpace(a.TitleEn), textEn)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "announcement:" + hex.EncodeToString(sum[:])
}

// data is the announcement as an entry stores it: text and tone, the other
// fields only when set.
func (a Announcement) data() map[string]any {
	data := map[string]any{"text": a.Text, "tone": a.Tone}
	for k, v := range map[string]string{"title": a.Title, "titleEn": a.TitleEn, "textEn": a.TextEn, "linkUrl": a.LinkURL, "linkLabel": a.LinkLabel} {
		if v != "" {
			data[k] = v
		}
	}
	return data
}

// releaseVersion matches a CalVer tag (vYY.M.N) with an optional release
// candidate suffix. Production runs the image built for the last release
// candidate, retagged on promotion, so the binary reports "v26.11.0-rc.2"
// while serving v26.11.0: the entry and its key use the version without the
// suffix, so staging (on the candidate) and production each announce it once
// in their own database. Branch builds ("development", a commit hash) and
// "dev" match nothing.
var releaseVersion = regexp.MustCompile(`^(v\d{2}\.\d{1,2}\.\d+)(?:-rc\.\d+)?$`)

// AnnounceRelease puts a "Neu in …" entry for version into everyone's feed,
// once per release across all replicas and restarts. Not a release build:
// nothing.
func (p *Producers) AnnounceRelease(ctx context.Context, version string) {
	if p == nil || p.svc == nil {
		return
	}
	m := releaseVersion.FindStringSubmatch(version)
	if m == nil {
		return
	}
	p.svc.Broadcast(ctx, "release:"+m[1], TypeRelease, map[string]any{"version": m[1]})
}

// usersSQL loads the given users ($2) with the access ladder's inputs for
// topic $1.
var usersSQL = `
	SELECT u.id::text, u.role, COALESCE(m.role, '')
	FROM users u
	LEFT JOIN kb_members m ON m.kb_id = $1::uuid AND m.user_id = u.id AND ` + kbaccess.ActiveMemberSQL("m") + `
	WHERE u.id = ANY($2::uuid[])`

// systemAdminsSQL loads the enabled system admins and superadmins.
const systemAdminsSQL = `
	SELECT id::text FROM users
	WHERE role IN ('admin', 'superadmin') AND disabled_at IS NULL`

// NotifyVisible sends ev to those of userIDs whose effective role on topic
// kbID is at least minRole (kbaccess.EffectiveRole). Users who lost access get
// nothing: the entry would lead nowhere. Logged, never returned.
func (p *Producers) NotifyVisible(ctx context.Context, kbID, minRole string, ev Event, userIDs ...string) []string {
	if p == nil || p.svc == nil || len(userIDs) == 0 {
		return nil
	}
	log := logctx.From(ctx)
	kb, err := p.kbs.GetKBByID(ctx, kbID)
	if err != nil || kb == nil {
		if err != nil {
			log.Warn("notifications.notify_visible_kb_failed", "kb_id", kbID, "error", err)
		}
		return nil
	}
	rows, err := p.pool.Query(ctx, usersSQL, kbID, uniqueIDs(userIDs))
	if err != nil {
		log.Warn("notifications.notify_visible_load_failed", "kb_id", kbID, "error", err)
		return nil
	}
	defer rows.Close()
	var keep []string
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.sysRole, &c.memberRole); err != nil {
			log.Warn("notifications.notify_visible_scan_failed", "kb_id", kbID, "error", err)
			return nil
		}
		if kbaccess.AtLeast(kbaccess.EffectiveRole(kb, c.sysRole, c.memberRole), minRole) {
			keep = append(keep, c.id)
		}
	}
	if err := rows.Err(); err != nil {
		log.Warn("notifications.notify_visible_load_failed", "kb_id", kbID, "error", err)
		return nil
	}
	return p.svc.Notify(ctx, ev, keep...)
}

// NotifyTopicAdmins sends ev to the owner and KB admins of topic kbID, except
// the users in skip. Logged, never returned.
func (p *Producers) NotifyTopicAdmins(ctx context.Context, kbID string, ev Event, skip ...string) []string {
	if p == nil || p.svc == nil {
		return nil
	}
	kb, err := p.kbs.GetKBByID(ctx, kbID)
	if err != nil || kb == nil {
		if err != nil {
			logctx.From(ctx).Warn("notifications.topic_admins_kb_failed", "kb_id", kbID, "error", err)
		}
		return nil
	}
	admins, err := p.filterVisible(ctx, kb, topicAdminsSQL, kbaccess.RoleAdmin)
	if err != nil {
		logctx.From(ctx).Warn("notifications.topic_admins_failed", "kb_id", kbID, "error", err)
		return nil
	}
	return p.svc.Notify(ctx, ev, without(admins, skip)...)
}

// NotifySystemAdmins sends ev to every enabled system admin and superadmin,
// except the users in skip. Logged, never returned.
func (p *Producers) NotifySystemAdmins(ctx context.Context, ev Event, skip ...string) []string {
	if p == nil || p.svc == nil {
		return nil
	}
	rows, err := p.pool.Query(ctx, systemAdminsSQL)
	if err != nil {
		logctx.From(ctx).Warn("notifications.system_admins_failed", "error", err)
		return nil
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		logctx.From(ctx).Warn("notifications.system_admins_failed", "error", err)
		return nil
	}
	return p.svc.Notify(ctx, ev, without(ids, skip)...)
}

// without returns ids minus the ids in skip.
func without(ids, skip []string) []string {
	if len(skip) == 0 {
		return ids
	}
	drop := make(map[string]bool, len(skip))
	for _, s := range skip {
		drop[s] = true
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !drop[id] {
			out = append(out, id)
		}
	}
	return out
}

// PublishCreated delivers stream and mail events for notifications written in a transaction.
func (p *Producers) PublishCreated(ctx context.Context, created []Created) {
	if p != nil {
		p.svc.publishCreated(ctx, created)
	}
}
