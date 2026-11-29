import axios from 'axios';
import { API_BASE_URL } from '../api';

/*
 * Wire types and calls of the notifications API (docs/api-contracts/notifications.md).
 * The server stores structured data; the copy is rendered client-side from
 * `type` + `data` (notificationCopy.ts).
 */

export const NOTIFICATION_TYPES = [
  'kb_updated', 'source_updated', 'kb_shared', 'chat_shared',
  'ingest_completed', 'ingest_failed', 'announcement', 'release',
] as const;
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
  const { data } = await axios.post<UnreadState>(`${BASE}/read-all`, category ? { category } : {});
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

export const NOTIFICATION_STREAM_URL = `${BASE}/stream`;

/** True for the announcement category: never counted in the badge, only the dot. */
export const isAnnouncement = (n: Pick<AppNotification, 'category'>) => n.category === 'announcements';
