import type { ChatEntry, ChatListEntry } from '../../types';
import type { TopicSection } from '../../utils/topicSection';
import { groupHistoryByDay, type HistoryGroup } from './historyGroups';
import type { HistoryItem } from './historyItems';

/** What the sidebar history shows, and how. Remembered per browser (useHistoryFilters). */
export interface HistoryFilters {
  /** Every topic's chats, or only those of the topic that is open. */
  topic: 'all' | 'open';
  /** Only chats whose topic is listed in this overview. */
  section: 'all' | TopicSection;
  /** Only chats active within this window. */
  activity: 'all' | 'today' | 'week' | 'month';
  groupBy: 'day' | 'topic' | 'none';
  sortBy: 'activity' | 'created';
}

export const DEFAULT_HISTORY_FILTERS: HistoryFilters = {
  topic: 'all',
  section: 'all',
  activity: 'all',
  groupBy: 'day',
  sortBy: 'activity',
};

const OPTIONS: { [K in keyof HistoryFilters]: readonly HistoryFilters[K][] } = {
  topic: ['all', 'open'],
  section: ['all', 'my-topics', 'shared-topics', 'discover'],
  activity: ['all', 'today', 'week', 'month'],
  groupBy: ['day', 'topic', 'none'],
  sortBy: ['activity', 'created'],
};

/** The options of one filter, in menu order. */
export function historyFilterOptions<K extends keyof HistoryFilters>(key: K): readonly HistoryFilters[K][] {
  return OPTIONS[key];
}

/** A stored value back into filters: unknown keys and values fall back to the default. */
export function parseHistoryFilters(raw: unknown): HistoryFilters {
  const stored = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const pick = <K extends keyof HistoryFilters>(key: K): HistoryFilters[K] =>
    (OPTIONS[key] as readonly unknown[]).includes(stored[key])
      ? stored[key] as HistoryFilters[K]
      : DEFAULT_HISTORY_FILTERS[key];
  return {
    topic: pick('topic'),
    section: pick('section'),
    activity: pick('activity'),
    groupBy: pick('groupBy'),
    sortBy: pick('sortBy'),
  };
}

/** True while a filter hides chats; grouping and sorting hide none. */
export function historyFiltersNarrow(filters: HistoryFilters): boolean {
  return filters.topic !== 'all' || filters.section !== 'all' || filters.activity !== 'all';
}

export function isDefaultHistoryFilters(filters: HistoryFilters): boolean {
  return (Object.keys(DEFAULT_HISTORY_FILTERS) as (keyof HistoryFilters)[])
    .every(key => filters[key] === DEFAULT_HISTORY_FILTERS[key]);
}

export interface HistoryFilterContext {
  /** The open topic, or null: „only the open topic" then lets no chat through. */
  openTopicId: string | null;
  sectionOf: (chat: ChatListEntry) => TopicSection;
  now?: Date;
}

/** Local midnight, including weeks/months that span a clock change. */
export function activitySince(activity: HistoryFilters['activity'], now = new Date()): number | null {
  if (activity === 'all') return null;
  const daysBack = activity === 'week' ? 6 : activity === 'month' ? 29 : 0;
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() - daysBack).getTime();
}

export function isKeptChat(chat: Pick<ChatEntry, 'pinnedAt' | 'sectionId'>): boolean {
  return !!(chat.pinnedAt || chat.sectionId);
}

/** The server orders by the timestamp (including Postgres microseconds), then UUID descending. */
export function compareHistory(a: ChatListEntry, b: ChatListEntry, sort: HistoryFilters['sortBy']) {
  const field = sort === 'created' ? 'createdAt' : 'updatedAt';
  const x = a[field] ?? a.createdAt;
  const y = b[field] ?? b.createdAt;
  if (x !== y) {
    const ms = Date.parse(y) - Date.parse(x);
    if (ms) return ms;
    const submillis = (date: string) => (date.match(/\.(\d+)/)?.[1] ?? '').slice(3).padEnd(6, '0');
    const fraction = submillis(y).localeCompare(submillis(x));
    if (fraction) return fraction;
  }
  return a.id < b.id ? 1 : a.id > b.id ? -1 : 0;
}

const sortDate = (filters: HistoryFilters) => (item: HistoryItem) =>
  (filters.sortBy === 'created' ? item.createdAt : item.updatedAt);

/** The chats the filters let through, newest first by the chosen date. */
export function filterHistory(chats: ChatListEntry[], filters: HistoryFilters, ctx: HistoryFilterContext, since = activitySince(filters.activity, ctx.now)): ChatListEntry[] {
  return chats.filter(chat => matchesHistory(chat, filters, ctx, since)).sort((a, b) => compareHistory(a, b, filters.sortBy));
}

export function matchesHistory(chat: ChatListEntry, filters: HistoryFilters, ctx: HistoryFilterContext, since: number | null): boolean {
  return (filters.topic !== 'open' || chat.kbId === ctx.openTopicId)
    && (filters.section === 'all' || (!!chat.kbId && ctx.sectionOf(chat) === filters.section))
    && (since === null || Date.parse(chat.updatedAt ?? chat.createdAt) >= since);
}

/**
 * Filtered, sorted items in their groups. By day: one group per calendar day
 * of the sort date. By topic: one group per topic, in the order of each
 * topic's newest chat. None: a single group without a label.
 */
export function groupHistory(
  items: HistoryItem[],
  filters: HistoryFilters,
  t: (key: string) => string,
  language?: string,
  now: Date = new Date(),
): HistoryGroup[] {
  if (items.length === 0) return [];
  if (filters.groupBy === 'day') return groupHistoryByDay(items, t, language, now, sortDate(filters));
  if (filters.groupBy === 'none') return [{ day: 'all', label: '', items }];
  const groups = new Map<string, HistoryGroup>();
  for (const item of items) {
    const chat = item.source as ChatListEntry;
    const group = groups.get(chat.kbId);
    if (group) group.items.push(item);
    else groups.set(chat.kbId, { day: chat.kbId, label: chat.kbName || chat.agentName || '', items: [item] });
  }
  return [...groups.values()];
}
