package notifications

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
)

// Producers turns domain events into notifications. It reads what it needs
// (file, topic, subscribers) itself, so the callers only pass ids. Every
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
}

// FileFinished reports a file whose ingest task ended for good (see
// worker.NotifyOnFinish):
//
//   - an upload (uploaded_by set): the uploader gets ingest_completed,
//     coalesced per topic, or ingest_failed with the file and the reason;
//   - a file a sync source added (RSS, Confluence, git, crawl) without an
//     uploader: the topic's owners and admins get source_updated, coalesced
//     per topic; a failed sync file reports nothing (the source's own status
//     shows it);
//   - any completed file: the topic's subscribers who can still open it get
//     kb_updated, coalesced per topic — except the users already told above.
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
	told := map[string]bool{}
	switch {
	case f.uploadedBy != "" && completed:
		p.svc.Notify(ctx, Event{
			Type: TypeIngestCompleted, KBID: f.kbID, FileID: fileID,
			CoalesceKey: "ingest:" + f.kbID,
			Data:        map[string]any{"kbTitle": f.kbTitle, "fileName": f.name},
		}, f.uploadedBy)
		told[f.uploadedBy] = true
	case f.uploadedBy != "" && failed:
		data := map[string]any{"kbTitle": f.kbTitle, "fileName": f.name}
		if f.errMsg != "" {
			data["reason"] = f.errMsg
		}
		p.svc.Notify(ctx, Event{Type: TypeIngestFailed, KBID: f.kbID, FileID: fileID, Data: data}, f.uploadedBy)
		return
	case f.sourceType != "" && completed:
		admins, err := p.topicAdmins(ctx, f.kbID)
		if err != nil {
			log.Warn("notifications.topic_admins_failed", "kb_id", f.kbID, "error", err)
		}
		data := map[string]any{"kbTitle": f.kbTitle, "sourceType": f.sourceType}
		if f.sourceName != "" {
			data["sourceName"] = f.sourceName
		}
		p.svc.Notify(ctx, Event{
			Type: TypeSourceUpdated, KBID: f.kbID,
			CoalesceKey: "source:" + f.kbID, Data: data,
		}, admins...)
		for _, id := range admins {
			told[id] = true
		}
	}
	if !completed {
		return
	}
	subs, err := p.visibleSubscribers(ctx, f.kbID)
	if err != nil {
		log.Warn("notifications.subscribers_failed", "kb_id", f.kbID, "error", err)
		return
	}
	recipients := subs[:0]
	for _, id := range subs {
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
	)
	err := p.pool.QueryRow(ctx, `
		SELECT f.kb_id::text, kb.name, f.name, f.status, COALESCE(f.error_message, ''),
		       COALESCE(f.uploaded_by::text, ''), COALESCE(f.origin, ''),
		       CASE WHEN f.rss_feed_id IS NOT NULL THEN COALESCE(NULLIF(rf.title, ''), rf.url, '') END,
		       CASE WHEN f.confluence_source_id IS NOT NULL THEN COALESCE(cs.root_page_title, '') END,
		       CASE WHEN f.git_repo_source_id IS NOT NULL THEN COALESCE(gr.repo_url, '') END
		FROM files f
		JOIN knowledge_bases kb ON kb.id = f.kb_id
		LEFT JOIN rss_feeds rf ON rf.id = f.rss_feed_id
		LEFT JOIN confluence_sources cs ON cs.id = f.confluence_source_id
		LEFT JOIN git_repo_sources gr ON gr.id = f.git_repo_source_id
		WHERE f.id = $1::uuid`, fileID).Scan(&f.kbID, &f.kbTitle, &f.name, &f.status, &f.errMsg,
		&f.uploadedBy, &f.origin, &rss, &confluence, &repo)
	if err != nil {
		return fileInfo{}, err
	}
	switch {
	case rss != nil:
		f.sourceType, f.sourceName = "rss", *rss
	case confluence != nil:
		f.sourceType, f.sourceName = "confluence", *confluence
	case repo != nil:
		f.sourceType, f.sourceName = "git", *repo
	case f.origin == "crawl":
		f.sourceType = "crawl"
	}
	return f, nil
}

// candidate is one user with the raw inputs of the access ladder.
type candidate struct {
	id, sysRole, memberRole string
}

// visibleSubscribers returns the topic's subscribers whose effective role
// (kbaccess.EffectiveRole, the one ladder) still lets them open it. The
// query only loads the ladder's inputs; the decision is made in Go.
func (p *Producers) visibleSubscribers(ctx context.Context, kbID string) ([]string, error) {
	return p.filterVisible(ctx, kbID, `
		SELECT u.id::text, u.role, COALESCE(m.role, '')
		FROM kb_subscriptions s
		JOIN users u ON u.id = s.user_id
		LEFT JOIN kb_members m ON m.kb_id = s.kb_id AND m.user_id = s.user_id
		WHERE s.kb_id = $1::uuid AND s.state = 'subscribed'`, kbaccess.RoleView)
}

// topicAdmins returns the topic's members with role admin or owner.
func (p *Producers) topicAdmins(ctx context.Context, kbID string) ([]string, error) {
	return p.filterVisible(ctx, kbID, `
		SELECT u.id::text, u.role, m.role
		FROM kb_members m
		JOIN users u ON u.id = m.user_id
		WHERE m.kb_id = $1::uuid AND m.role IN ('`+kbaccess.RoleAdmin+`', '`+kbaccess.RoleOwner+`')`,
		kbaccess.RoleAdmin)
}

// filterVisible runs a candidate query ($1 = kb id; columns: user id,
// system role, member role) and keeps the users whose effective role is at
// least minRole.
func (p *Producers) filterVisible(ctx context.Context, kbID, query, minRole string) ([]string, error) {
	kb, err := p.kbs.GetKBByID(ctx, kbID)
	if err != nil {
		return nil, fmt.Errorf("load topic: %w", err)
	}
	if kb == nil {
		return nil, nil
	}
	rows, err := p.pool.Query(ctx, query, kbID)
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
	Title, Text, Tone, LinkURL, LinkLabel string
}

// Announce mirrors a system notice into everyone's feed, once per content:
// the broadcast key is a hash of the notice, so saving the same notice again
// (or from two replicas) adds nothing, and a changed text is a new entry.
// An empty text announces nothing.
func (p *Producers) Announce(ctx context.Context, a Announcement) {
	if p == nil || p.svc == nil || strings.TrimSpace(a.Text) == "" {
		return
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{a.Title, a.Text, a.Tone, a.LinkURL, a.LinkLabel}, "\x00")))
	data := map[string]any{"text": a.Text, "tone": a.Tone}
	for k, v := range map[string]string{"title": a.Title, "linkUrl": a.LinkURL, "linkLabel": a.LinkLabel} {
		if v != "" {
			data[k] = v
		}
	}
	p.svc.Broadcast(ctx, "announcement:"+hex.EncodeToString(sum[:]), TypeAnnouncement, data)
}

// releaseVersion matches a released CalVer tag (vYY.M.N). Release
// candidates, branch builds ("development", a commit hash) and "dev" are
// not announced.
var releaseVersion = regexp.MustCompile(`^v\d{2}\.\d{1,2}\.\d+$`)

// AnnounceRelease puts a "Neu in …" entry for version into everyone's feed,
// once per version across all replicas and restarts. Not a released tag:
// nothing.
func (p *Producers) AnnounceRelease(ctx context.Context, version string) {
	if p == nil || p.svc == nil || !releaseVersion.MatchString(version) {
		return
	}
	p.svc.Broadcast(ctx, "release:"+version, TypeRelease, map[string]any{"version": version})
}
