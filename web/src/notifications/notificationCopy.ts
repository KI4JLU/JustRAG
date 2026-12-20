import type { AppNotification, NotificationCategory, NotificationType } from './api';
import { isSafeNoticeHref } from '../utils/systemNotice';
import { changelogHead } from '../changelog/heads';

/*
 * A notification's copy, rendered client-side from `type` + `data` (the
 * server stores no display text). Pure: `t` is the session's translator.
 * Unknown types and missing data keys fall back to neutral text rather than
 * breaking the row.
 */

type T = (key: string) => string;

export type NotificationAction =
  | { kind: 'open-topic'; kbId: string }
  | { kind: 'rate-topic'; kbId: string; kbName: string }
  | { kind: 'open-topic-settings'; kbId: string; section: 'feedback' | 'publication' }
  | { kind: 'open-admin'; section: 'approvals' }
  | { kind: 'open-chat'; chatId: string }
  /** The changelog page, at this release's entry when it has one. */
  | { kind: 'open-changelog'; version?: string }
  | { kind: 'link'; href: string; label: string };

export interface NotificationCopy {
  title: string;
  body?: string;
  action?: { label: string; target: NotificationAction };
}

/** Replaces `{key}` placeholders; values are inserted literally (no `$` patterns). */
export const fill = (text: string, values: Record<string, string | number>) =>
  text.replace(/\{(\w+)\}/g, (m, k: string) => (k in values ? String(values[k]) : m));

const str = (v: unknown): string | undefined => (typeof v === 'string' && v.trim() !== '' ? v : undefined);
const num = (v: unknown): number | undefined => (typeof v === 'number' && Number.isFinite(v) ? v : undefined);

/** `data.linkUrl` is admin text: the system notice's rule (http(s), mailto:, an app path) decides. */
export function safeLink(url: string | undefined): string | undefined {
  return url && isSafeNoticeHref(url) ? url : undefined;
}

const RECOMMENDATION_KEYS: Record<string, string> = {
  recommend: 'notifRecRecommend', recommend_with_changes: 'notifRecWithChanges', not_recommend: 'notifRecNotRecommend',
};

/** A date of `data` (RFC 3339) as the session's short date, or '' when missing. */
function shortDate(iso: string | undefined, lang: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleDateString(lang === 'en' ? 'en-GB' : 'de-DE', { day: '2-digit', month: '2-digit', year: 'numeric' });
}

const SOURCE_KEYS: Record<string, string> = {
  rss: 'notifSourceRss', crawl: 'notifSourceCrawl', confluence: 'notifSourceConfluence', git: 'notifSourceGit',
};

export function notificationCopy(n: AppNotification, t: T, appName = 'Atlas', lang = 'de'): NotificationCopy {
  const d = n.data ?? {};
  const kb = str(d.kbTitle);
  const count = num(d.count) ?? 1;
  const actor = n.actor?.name;
  const openTopic = n.kbId ? { label: t('notifActionOpenTopic'), target: { kind: 'open-topic', kbId: n.kbId } as const } : undefined;

  switch (n.type as NotificationType) {
    case 'kb_updated':
      return {
        title: fill(t('notifKbUpdatedTitle'), { kb: kb ?? '' }),
        body: count === 1 ? t('notifKbUpdatedBodyOne') : fill(t('notifKbUpdatedBodyMany'), { n: count }),
        action: openTopic,
      };
    case 'source_updated': {
      const source = t(SOURCE_KEYS[str(d.sourceType) ?? ''] ?? 'notifSourceOther');
      // `sourceName` is optional: without it the source kind alone names it.
      const name = str(d.sourceName);
      const titleKey = name
        ? (count === 1 ? 'notifSourceUpdatedTitleOne' : 'notifSourceUpdatedTitleMany')
        : (count === 1 ? 'notifSourceUpdatedTitleOneNoName' : 'notifSourceUpdatedTitleManyNoName');
      return {
        title: fill(t(titleKey), { source, name: name ?? '', n: count }),
        body: kb ? fill(t('notifSourceUpdatedBody'), { kb }) : undefined,
        action: openTopic,
      };
    }
    case 'kb_shared': {
      const role = str(d.role);
      const bodyKey = role === 'admin' ? 'notifKbSharedAdmin' : role === 'edit' ? 'notifKbSharedEdit' : 'notifKbSharedView';
      return {
        title: actor
          ? fill(t('notifKbSharedTitle'), { actor, kb: kb ?? '' })
          : fill(t('notifKbSharedTitleNoActor'), { kb: kb ?? '' }),
        body: t(bodyKey),
        action: openTopic,
      };
    }
    case 'kb_role_changed': {
      // A handover: the owner shows as „Verwalten" too, so „role changed to Verwalten" would say
      // nothing — name the handover instead (the one who handed over gets no notification).
      if (str(d.role) === 'owner' || str(d.previousRole) === 'owner') {
        const key = str(d.role) === 'owner' ? 'notifKbHandedTo' : 'notifKbHandedAway';
        return {
          title: actor
            ? fill(t(`${key}Title`), { actor, kb: kb ?? '' })
            : fill(t(`${key}TitleNoActor`), { kb: kb ?? '' }),
          body: key === 'notifKbHandedAway' ? t('notifKbHandedAwayBody') : undefined,
          action: openTopic,
        };
      }
      const roleKey = ROLE_LABEL_KEYS[str(d.role) ?? ''];
      const role = roleKey ? t(roleKey) : (str(d.role) ?? '');
      return {
        title: actor
          ? fill(t('notifKbRoleChangedTitle'), { actor, kb: kb ?? '', role })
          : fill(t('notifKbRoleChangedTitleNoActor'), { kb: kb ?? '', role }),
        body: ROLE_BODY_KEYS[str(d.role) ?? ''] ? t(ROLE_BODY_KEYS[str(d.role) ?? '']) : undefined,
        action: openTopic,
      };
    }
    case 'kb_removed':
      // No kbId and no action: the user can no longer open the topic.
      return {
        title: actor
          ? fill(t('notifKbRemovedTitle'), { actor, kb: kb ?? '' })
          : fill(t('notifKbRemovedTitleNoActor'), { kb: kb ?? '' }),
        body: t('notifKbRemovedBody'),
      };
    case 'chat_shared': {
      const chatTitle = str(d.chatTitle);
      return {
        title: actor ? fill(t('notifChatSharedTitle'), { actor }) : t('notifChatSharedTitleNoActor'),
        body: chatTitle ? fill(t('notifQuoted'), { text: chatTitle }) : undefined,
        action: n.chatId ? { label: t('notifActionOpenChat'), target: { kind: 'open-chat', chatId: n.chatId } } : undefined,
      };
    }
    case 'ingest_completed': {
      const file = str(d.fileName);
      const one = count === 1;
      return {
        // `fileName` is left out while count > 1, and when the uploader may not see the sources.
        title: one && file
          ? fill(t('notifIngestDoneTitleFile'), { file })
          : kb
            ? fill(t(one ? 'notifIngestDoneTitleKbOne' : 'notifIngestDoneTitleKbMany'), { kb, n: count })
            : fill(t('notifIngestDoneTitleMany'), { n: count }),
        body: t(one ? 'notifIngestDoneBodyOne' : 'notifIngestDoneBodyMany'),
        action: openTopic,
      };
    }
    case 'ingest_failed': {
      const file = str(d.fileName);
      const reason = str(d.reason);
      return {
        // Without `fileName` (the uploader may not see the sources) a generic title.
        title: file
          ? fill(t('notifIngestFailedTitle'), { file })
          : kb ? fill(t('notifIngestFailedTitleKb'), { kb }) : t('notifIngestFailedTitleNoFile'),
        body: reason ? `${fill(t('notifIngestFailedReason'), { reason })} ${t('notifIngestFailedBody')}` : t('notifIngestFailedBody'),
        // The file is replaced in its topic's sources: the action opens the topic.
        action: openTopic,
      };
    }
    case 'research_completed': {
      const goal = str(d.goal);
      return {
        title: goal ? fill(t('notifResearchDoneTitle'), { goal }) : t('notifResearchDoneTitleNoGoal'),
        body: kb ? fill(t('notifResearchDoneBody'), { kb }) : t('notifResearchDoneBodyNoKb'),
        action: openTopic,
      };
    }
    case 'research_failed': {
      const goal = str(d.goal);
      const reason = str(d.reason);
      return {
        title: goal ? fill(t('notifResearchFailedTitle'), { goal }) : t('notifResearchFailedTitleNoGoal'),
        body: reason ? `${fill(t('notifIngestFailedReason'), { reason })} ${t('notifResearchFailedBody')}` : t('notifResearchFailedBody'),
        action: openTopic,
      };
    }
    case 'feedback_received':
      return {
        title: fill(t(count === 1 ? 'notifFeedbackReceivedTitleOne' : 'notifFeedbackReceivedTitleMany'), { kb: kb ?? '', n: count }),
        body: t('notifFeedbackReceivedBody'),
        action: n.kbId ? { label: t('notifActionOpenFeedback'), target: { kind: 'open-topic-settings', kbId: n.kbId, section: 'feedback' } } : undefined,
      };
    case 'feedback_resolved':
      return {
        title: fill(t('notifFeedbackResolvedTitle'), { kb: kb ?? '' }),
        body: str(d.note) ? fill(t('notifQuoted'), { text: str(d.note) ?? '' }) : t('notifFeedbackResolvedBody'),
        action: openTopic,
      };
    case 'kb_update_due':
      return {
        title: fill(t('notifKbUpdateDueTitle'), { kb: kb ?? '' }),
        body: fill(t('notifKbUpdateDueBody'), { n: Number(d.months) }),
        action: openTopic,
      };
    case 'tech_report_received':
      return { title: t('notifTechReportReceived') };
    case 'tech_report_reviewing':
      return { title: t('notifTechReportReviewing') };
    case 'tech_report_resolved':
      return { title: t('notifTechReportResolved') };
    case 'rating_requested':
      return {
        title: fill(t('notifRatingRequestedTitle'), { kb: kb ?? '' }),
        body: t('notifRatingRequestedBody'),
        // The rating dialog itself: the chat's rating card only shows after a
        // few chats, so opening the topic alone could leave nothing to rate.
        action: n.kbId ? { label: t('notifActionRate'), target: { kind: 'rate-topic', kbId: n.kbId, kbName: kb ?? '' } } : undefined,
      };
    case 'publication_proposed':
      return {
        title: fill(t('notifPubProposedTitle'), { kb: kb ?? '' }),
        body: actor ? fill(t('notifPubProposedBody'), { actor }) : undefined,
        action: { label: t('notifActionOpenApprovals'), target: { kind: 'open-admin', section: 'approvals' } },
      };
    case 'publication_review_requested':
      return {
        title: fill(t('notifPubReviewRequestedTitle'), { kb: kb ?? '' }),
        body: fill(t('notifPubReviewRequestedBody'), { date: shortDate(str(d.dueAt), lang) }),
        action: openTopic,
      };
    case 'publication_recommendation': {
      const rec = RECOMMENDATION_KEYS[str(d.recommendation) ?? ''];
      return {
        title: fill(t('notifPubRecommendationTitle'), { kb: kb ?? '' }),
        body: actor && rec ? fill(t('notifPubRecommendationBody'), { actor, rec: t(rec) }) : undefined,
        action: { label: t('notifActionOpenApprovals'), target: { kind: 'open-admin', section: 'approvals' } },
      };
    }
    case 'publication_review_due':
      return {
        title: fill(t('notifPubReviewDueTitle'), { kb: kb ?? '' }),
        body: fill(t('notifPubReviewDueBody'), { date: shortDate(str(d.dueAt), lang) }),
        action: openTopic,
      };
    case 'publication_accepted':
      return {
        title: fill(t('notifPubAcceptedTitle'), { kb: kb ?? '' }),
        body: t('notifPubAcceptedBody'),
        action: openTopic,
      };
    case 'publication_declined':
      return {
        title: fill(t('notifPubDeclinedTitle'), { kb: kb ?? '' }),
        body: str(d.reason) ? fill(t('notifPubDeclinedBody'), { reason: str(d.reason) ?? '' }) : undefined,
        action: n.kbId ? { label: t('notifActionOpenPublication'), target: { kind: 'open-topic-settings', kbId: n.kbId, section: 'publication' } } : undefined,
      };
    case 'announcement': {
      const text = str(d.text);
      const href = safeLink(str(d.linkUrl));
      return {
        title: str(d.title) ?? text ?? t('notifAnnouncementTitle'),
        body: str(d.title) ? text : undefined,
        action: href ? { label: str(d.linkLabel) ?? href, target: { kind: 'link', href, label: str(d.linkLabel) ?? href } } : undefined,
      };
    }
    case 'release': {
      const version = str(d.version);
      // The release's own headline when the changelog has its notes.
      const entry = changelogHead(version);
      return {
        title: fill(t('notifReleaseTitle'), { app: appName, version: version ?? '' }),
        body: entry ? entry.title[lang === 'en' ? 'en' : 'de'] : t('notifReleaseBody'),
        action: { label: t('notifActionWhatsNew'), target: { kind: 'open-changelog', version: entry?.version } },
      };
    }
    default:
      return { title: t('notifUnknownTitle') };
  }
}

/** Translation key of a category's label. */
export const CATEGORY_LABEL_KEYS: Record<NotificationCategory, string> = {
  topics: 'notifCategoryTopics',
  shares: 'notifCategoryShares',
  processing: 'notifCategoryProcessing',
  announcements: 'notifCategoryAnnouncements',
};

/** A topic role's label and what it allows (kb_role_changed). */
const ROLE_LABEL_KEYS: Record<string, string> = {
  view: 'notifRoleView', edit: 'notifRoleEdit', admin: 'notifRoleAdmin', owner: 'notifRoleOwner',
};
const ROLE_BODY_KEYS: Record<string, string> = {
  view: 'notifKbSharedView', edit: 'notifKbSharedEdit', admin: 'notifKbSharedAdmin',
};

/** Translation key of a type's label in the preferences. */
export const TYPE_PREF_LABEL_KEYS: Record<NotificationType, string> = {
  kb_updated: 'notifPrefKbUpdated',
  source_updated: 'notifPrefSourceUpdated',
  kb_shared: 'notifPrefKbShared',
  kb_role_changed: 'notifPrefKbRoleChanged',
  kb_removed: 'notifPrefKbRemoved',
  chat_shared: 'notifPrefChatShared',
  ingest_completed: 'notifPrefIngestCompleted',
  ingest_failed: 'notifPrefIngestFailed',
  research_completed: 'notifPrefResearchCompleted',
  research_failed: 'notifPrefResearchFailed',
  feedback_received: 'notifPrefFeedbackReceived',
  feedback_resolved: 'notifPrefFeedbackResolved',
  rating_requested: 'notifPrefRatingRequested',
  kb_update_due: 'notifPrefKbUpdateDue',
  tech_report_received: 'notifTechReportReceived',
  tech_report_reviewing: 'notifPrefTechReportReviewing',
  tech_report_resolved: 'notifPrefTechReportResolved',
  publication_proposed: 'notifPrefPubProposed',
  publication_review_requested: 'notifPrefPubReviewRequested',
  publication_recommendation: 'notifPrefPubRecommendation',
  publication_review_due: 'notifPrefPubReviewDue',
  publication_accepted: 'notifPrefPubAccepted',
  publication_declined: 'notifPrefPubDeclined',
  announcement: 'notifPrefAnnouncement',
  release: 'notifPrefRelease',
};

/* Dates: the page groups by day („Heute", „Gestern", a date) and shows a
   relative time today, the clock time before; the popover has no groups and
   shows „gestern" or a short date instead. */

type Lang = 'de' | 'en';
const locale = (lang: Lang) => (lang === 'en' ? 'en-GB' : 'de-DE');

function dayIndex(d: Date): number {
  // From the local calendar date via UTC: a local midnight is not 24 h after the last across DST.
  return Math.floor(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86_400_000);
}

/** 0 today, 1 yesterday, … (local calendar days). */
export function daysAgo(iso: string, now: Date = new Date()): number {
  return dayIndex(now) - dayIndex(new Date(iso));
}

/** The day group's heading. */
export function dayGroupLabel(iso: string, t: T, lang: Lang, now: Date = new Date()): string {
  const ago = daysAgo(iso, now);
  if (ago <= 0) return t('notifToday');
  if (ago === 1) return t('notifYesterday');
  return new Date(iso).toLocaleDateString(locale(lang), { day: 'numeric', month: 'long', year: 'numeric' });
}

/** „vor 12 Min." / "12 min. ago". */
export function relativeShort(iso: string, lang: Lang, now: Date = new Date()): string {
  const diff = new Date(iso).getTime() - now.getTime();
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'auto', style: 'short' });
  const min = Math.round(diff / 60_000);
  if (Math.abs(min) < 1) return rtf.format(0, 'minute');
  if (Math.abs(min) < 60) return rtf.format(min, 'minute');
  return rtf.format(Math.round(diff / 3_600_000), 'hour');
}

const clock = (iso: string, lang: Lang) =>
  new Date(iso).toLocaleTimeString(locale(lang), { hour: '2-digit', minute: '2-digit', hour12: false });

/** A row's time on the page: relative today, the clock time in older groups. */
export function pageTime(iso: string, lang: Lang, now: Date = new Date()): string {
  return daysAgo(iso, now) <= 0 ? relativeShort(iso, lang, now) : clock(iso, lang);
}

/** A row's time in the popover: relative today, „gestern", else a short date. */
export function popoverTime(iso: string, t: T, lang: Lang, now: Date = new Date()): string {
  const ago = daysAgo(iso, now);
  if (ago <= 0) return relativeShort(iso, lang, now);
  if (ago === 1) return t('notifYesterdayShort');
  return new Date(iso).toLocaleDateString(locale(lang), { day: 'numeric', month: 'short' });
}

/** The bell's accessible name: with the count, or the announcements hint. */
export function bellLabel(t: (k: string) => string, count: number, announcements: number): string {
  if (count > 0) return t('notifBellUnread').replace('{n}', count > 99 ? '99+' : String(count));
  if (announcements > 0) return t('notifBellAnnouncements');
  return t('notifications');
}

/** Entries grouped by local day, today first (the page's sections). */
export interface DayGroup {
  key: number;
  label: string;
  items: AppNotification[];
}

export function groupByDay(items: AppNotification[], label: (iso: string) => string, now: Date = new Date()): DayGroup[] {
  const groups: DayGroup[] = [];
  for (const n of items) {
    const key = daysAgo(n.createdAt, now);
    let group = groups.find((g) => g.key === key);
    if (!group) {
      group = { key, label: label(n.createdAt), items: [] };
      groups.push(group);
    }
    group.items.push(n);
  }
  return groups.sort((a, b) => a.key - b.key);
}
