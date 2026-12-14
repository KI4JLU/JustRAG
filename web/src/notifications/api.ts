import axios from 'axios';
import { API_BASE_URL } from '../api';

/*
 * Wire types and calls of the notifications API (docs/api-contracts/notifications.md).
 * The server stores structured data; the copy is rendered client-side from
 * `type` + `data` (notificationCopy.ts).
 */

export const NOTIFICATION_TYPES = [
  'kb_updated', 'source_updated', 'kb_shared', 'kb_role_changed', 'kb_removed', 'chat_shared',
  'ingest_completed', 'ingest_failed', 'research_completed', 'research_failed',
  'feedback_received', 'feedback_resolved', 'rating_requested', 'kb_update_due',
  'tech_report_received', 'tech_report_reviewing', 'tech_report_resolved',
  'publication_proposed', 'publication_review_requested', 'publication_recommendation',
  'publication_review_due', 'publication_accepted', 'publication_declined',
  'announcement', 'release',
] as const;

/** Types only system admins receive: their preference rows are not shown to others. */
export const ADMIN_NOTIFICATION_TYPES: ReadonlySet<string> = new Set(['publication_proposed', 'publication_recommendation']);
export type NotificationType = (typeof NOTIFICATION_TYPES)[number];

export const NOTIFICATION_CATEGORIES = ['topics', 'shares', 'processing', 'announcements'] as const;
export type NotificationCategory = (typeof NOTIFICATION_CATEGORIES)[number];

export type NotificationDelivery = 'in_app' | 'email' | 'off';
export type NotificationFilter = 'all' | 'unread';

export interface AppNotification {
  id: string;
  type: NotificationType | string;
  category: NotificationCategory;
  createdAt: string;
  readAt?: string;
  kbId?: string;
  fileId?: string;
  chatId?: string;
  actor?: { id: string; name: string };
  /** Per type; unknown keys are ignored. */
  data: Record<string, unknown>;
}

/** The unread state: `count` is the badge number, `announcements` the dot. */
export interface UnreadState {
  count: number;
  announcements: number;
}

export type NotificationCounts = { all: number } & Record<NotificationCategory, number>;

export interface NotificationPage {
  items: AppNotification[];
  nextCursor?: string;
  counts: NotificationCounts;
}

export interface NotificationPreference {
  type: NotificationType;
  delivery: NotificationDelivery;
}

export interface NotificationPreferences {
  emailAvailable: boolean;
  /** The account's address, where mail goes; only while `emailAvailable`, absent when it has none. */
  email?: string;
  preferences: NotificationPreference[];
}

const BASE = `${API_BASE_URL}/api/notifications`;

export interface ListParams {
  filter?: NotificationFilter;
  category?: NotificationCategory;
  limit?: number;
  before?: string;
}

export async function fetchNotifications(params: ListParams, signal?: AbortSignal): Promise<NotificationPage> {
  const { data } = await axios.get<NotificationPage>(BASE, { params, signal });
  return { items: data.items ?? [], nextCursor: data.nextCursor, counts: data.counts };
}

export async function fetchUnreadCount(signal?: AbortSignal): Promise<UnreadState> {
  const { data } = await axios.get<UnreadState>(`${BASE}/unread-count`, { signal });
  return data;
}

export async function markNotificationRead(id: string): Promise<UnreadState> {
  const { data } = await axios.post<UnreadState>(`${BASE}/${encodeURIComponent(id)}/read`);
  return data;
}

export async function markNotificationUnread(id: string): Promise<UnreadState> {
  const { data } = await axios.post<UnreadState>(`${BASE}/${encodeURIComponent(id)}/unread`);
  return data;
}

export async function markAllNotificationsRead(category?: NotificationCategory): Promise<UnreadState> {
  // No body, or exactly `{ category }`: the server refuses anything else.
  const { data } = await axios.post<UnreadState>(`${BASE}/read-all`, category ? { category } : undefined);
  return data;
}

export async function deleteNotification(id: string): Promise<void> {
  await axios.delete(`${BASE}/${encodeURIComponent(id)}`);
}

export async function fetchNotificationPreferences(): Promise<NotificationPreferences> {
  const { data } = await axios.get<NotificationPreferences>(`${BASE}/preferences`);
  return data;
}

export async function saveNotificationPreferences(preferences: NotificationPreference[]): Promise<NotificationPreferences> {
  const { data } = await axios.put<NotificationPreferences>(`${BASE}/preferences`, { preferences });
  return data;
}

/** The account's e-mail address (GET /api/user/email): notification mail goes there. */
export interface AccountEmail {
  /** Whose address this is: a confirmation announced to other tabs updates only that account. */
  userId: string;
  /** The server can send mail (and so confirmation links). */
  available: boolean;
  /** The account's address, "" when it has none. */
  email: string;
  /** The address a confirmation link went to that is not confirmed yet. */
  pending?: string;
  /** A local account, which changes its address itself; LDAP and SSO addresses come from the login provider. */
  changeable: boolean;
}

const ACCOUNT_EMAIL = `${API_BASE_URL}/api/user/email`;

export async function fetchAccountEmail(): Promise<AccountEmail> {
  const { data } = await axios.get<AccountEmail>(ACCOUNT_EMAIL);
  return data;
}

/** Mails a confirmation link to `email` (204); it replaces the account's address once opened. */
export async function requestEmailChange(email: string): Promise<void> {
  await axios.post(ACCOUNT_EMAIL, { email });
}

/** Confirms the change with the token of the mailed link; answers the new state. */
export async function confirmEmailChange(token: string): Promise<AccountEmail> {
  const { data } = await axios.post<AccountEmail>(`${ACCOUNT_EMAIL}/confirm`, { token });
  return data;
}

/**
 * Fired on `window`, and posted on the BroadcastChannel of the same name for
 * the other tabs, with the new state after a confirmed change, so an open
 * profile updates.
 */
export const ACCOUNT_EMAIL_CHANGED = 'account-email-changed';

/** Tells this tab and the others that the account address changed. */
export function announceAccountEmail(state: AccountEmail) {
  window.dispatchEvent(new CustomEvent(ACCOUNT_EMAIL_CHANGED, { detail: state }));
  if (typeof BroadcastChannel === 'undefined') return;
  const channel = new BroadcastChannel(ACCOUNT_EMAIL_CHANGED);
  channel.postMessage(state);
  channel.close();
}

const ANNOUNCEMENTS = `${API_BASE_URL}/api/admin/announcements`;

/** One past broadcast in the admin's history (GET /api/admin/announcements). */
export interface PastAnnouncement {
  id: string;
  type: 'announcement' | 'release' | string;
  createdAt: string;
  /** As in the feed; `{}` for an old broadcast whose entries were all removed. */
  data: Record<string, unknown>;
  /** Users the fan-out reached; null when unknown (older than the record's counter). */
  recipients: number | null;
  /** How many of those entries are read — only entries younger than 90 days count. */
  read: number;
  /** Some entries still exist. */
  current: boolean;
  /** Taken out of every feed by an admin; can be published again. */
  withdrawn: boolean;
}

/** An announcement's editable content (PATCH /api/admin/announcements/{id}). */
export interface AnnouncementContent {
  titleEn?: string;
  textEn?: string;
  title: string;
  text: string;
  tone: string;
  linkUrl: string;
  linkLabel: string;
}

/** Corrects an announcement in place in every feed entry (no new notification). */
export async function editAnnouncement(id: string, content: AnnouncementContent): Promise<void> {
  await axios.patch(`${ANNOUNCEMENTS}/${encodeURIComponent(id)}`, content);
}

/** Takes it out of every feed (`withdraw`) or puts a withdrawn one back (`publish`). */
export async function setAnnouncementPublished(id: string, published: boolean): Promise<void> {
  await axios.post(`${ANNOUNCEMENTS}/${encodeURIComponent(id)}/${published ? 'publish' : 'withdraw'}`);
}

export async function deleteAnnouncement(id: string): Promise<void> {
  await axios.delete(`${ANNOUNCEMENTS}/${encodeURIComponent(id)}`);
}

export interface AnnouncementPage {
  items: PastAnnouncement[];
  nextCursor?: string;
}

export async function fetchAnnouncementHistory(before?: string, signal?: AbortSignal): Promise<AnnouncementPage> {
  const { data } = await axios.get<AnnouncementPage>(ANNOUNCEMENTS, {
    params: before ? { before } : undefined,
    signal,
  });
  return { items: data.items ?? [], nextCursor: data.nextCursor };
}

export const NOTIFICATION_STREAM_URL = `${BASE}/stream`;

/** True for the announcement category: never counted in the badge, only the dot. */
export const isAnnouncement = (n: Pick<AppNotification, 'category'>) => n.category === 'announcements';
