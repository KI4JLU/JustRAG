import { useCallback, useEffect, useRef, useState } from 'react';
import {
  fetchNotifications, type AppNotification, type NotificationCategory, type NotificationCounts, type NotificationFilter,
} from './api';
import { useNotifications, type NotificationEvent } from './notificationsContextValue';

/*
 * One shown list of notifications (the popover's five newest, the page's
 * cursor-paged list). Fetches its first page on mount, when its filter
 * changes and when the provider's `syncKey` moves; applies the provider's
 * events in place (a new entry is prepended, a coalesced one moves to the
 * top, read state and removals update the row) so the list does not jump
 * while the user works in it. A row read under „Ungelesen" stays until the
 * next refetch, so it can be marked unread again.
 */

export type ListStatus = 'loading' | 'ready' | 'error';

/** The server's largest page (`limit` is clamped to 1..100). */
const REFETCH_MAX_LIMIT = 100;

export interface NotificationListState {
  items: AppNotification[];
  counts: NotificationCounts | null;
  status: ListStatus;
  hasMore: boolean;
  loadingMore: boolean;
  /** The last "load more" failed; the next call retries from the same cursor. */
  loadMoreFailed: boolean;
  loadMore: () => void;
  retry: () => void;
}

export interface ListOptions {
  filter: NotificationFilter;
  category?: NotificationCategory;
  limit: number;
}

function matches(n: AppNotification, opts: ListOptions): boolean {
  if (opts.filter === 'unread' && n.readAt) return false;
  return !opts.category || n.category === opts.category;
}

export function applyEvent(items: AppNotification[], e: NotificationEvent, opts: ListOptions): AppNotification[] {
  switch (e.kind) {
    case 'added': {
      const rest = items.filter((n) => n.id !== e.notification.id);
      return matches(e.notification, opts) ? [e.notification, ...rest] : rest;
    }
    case 'read':
      return items.map((n) => (n.id === e.id ? { ...n, readAt: n.readAt ?? e.readAt } : n));
    case 'unread':
      return items.map((n) => (n.id === e.id ? { ...n, readAt: undefined } : n));
    case 'read-all':
      return items.map((n) => (!e.category || n.category === e.category ? { ...n, readAt: n.readAt ?? e.readAt } : n));
    case 'removed':
      return items.filter((n) => n.id !== e.id);
  }
}

/**
 * The chip counts after an event, as far as the loaded rows tell (`counts` is
 * over the filter, ignoring the category). The next refetch replaces them.
 */
export function adjustCounts(
  counts: NotificationCounts, before: AppNotification[], e: NotificationEvent, filter: NotificationFilter,
): NotificationCounts {
  const next = { ...counts };
  const bump = (category: NotificationCategory, by: number) => {
    next.all = Math.max(0, next.all + by);
    next[category] = Math.max(0, next[category] + by);
  };
  const row = 'id' in e ? before.find((n) => n.id === e.id) : undefined;
  switch (e.kind) {
    case 'added':
      // Not decidable from the loaded rows: an entry not loaded may be a
      // coalesced update (same row) or a new one. The hook refetches the counts.
      break;
    case 'read':
      if (filter === 'unread' && row && !row.readAt) bump(row.category, -1);
      break;
    case 'unread':
      if (filter === 'unread' && row?.readAt) bump(row.category, 1);
      break;
    case 'read-all':
      if (filter === 'unread') {
        for (const key of ['topics', 'shares', 'processing', 'announcements'] as const) {
          if (!e.category || e.category === key) bump(key, -next[key]);
        }
      }
      break;
    case 'removed':
      if (row && (filter === 'all' || !row.readAt)) bump(row.category, -1);
      break;
  }
  return next;
}

export function useNotificationList(opts: ListOptions): NotificationListState {
  const { syncKey, subscribe } = useNotifications();
  const { filter, category, limit } = opts;
  const [items, setItems] = useState<AppNotification[]>([]);
  const [counts, setCounts] = useState<NotificationCounts | null>(null);
  const [status, setStatus] = useState<ListStatus>('loading');
  const [cursor, setCursor] = useState<string | undefined>();
  const [loadingMore, setLoadingMore] = useState(false);
  const [loadMoreFailed, setLoadMoreFailed] = useState(false);
  const [retryKey, setRetryKey] = useState(0);
  const queryKey = `${filter}|${category ?? ''}|${limit}`;
  const shownKey = useRef<string | null>(null);
  // Bumped by every first-page request: an older page answer of an earlier
  // query or snapshot is dropped instead of appended.
  const generation = useRef(0);
  // Events that arrived while a first-page request was in flight, replayed
  // onto its answer so a snapshot taken before them does not erase them.
  const inFlight = useRef<NotificationEvent[] | null>(null);
  const optsRef = useRef<ListOptions>(opts);
  const itemsRef = useRef<AppNotification[]>([]);
  useEffect(() => { optsRef.current = { filter, category, limit }; }, [filter, category, limit]);

  // First page. A new query shows the skeleton; a refetch of the same query keeps the rows.
  useEffect(() => {
    const ctrl = new AbortController();
    generation.current += 1;
    setLoadingMore(false);
    setLoadMoreFailed(false);
    const sameQuery = shownKey.current === queryKey;
    if (!sameQuery) setStatus('loading');
    // A refetch of the same query (tab visible again, stream reconnect,
    // change on another device) reloads as many rows as are shown, so pages
    // the user already loaded do not collapse back to the first one. The
    // server caps a page at REFETCH_MAX_LIMIT rows.
    const depth = sameQuery ? Math.min(Math.max(limit, itemsRef.current.length), REFETCH_MAX_LIMIT) : limit;
    const opts = { filter, category, limit: depth };
    const events: NotificationEvent[] = [];
    inFlight.current = events;
    fetchNotifications(opts, ctrl.signal).then((page) => {
      if (inFlight.current === events) inFlight.current = null;
      shownKey.current = queryKey;
      const items = events.reduce((acc, e) => applyEvent(acc, e, opts), page.items);
      itemsRef.current = items;
      setItems(items);
      setCounts(page.counts);
      setCursor(page.nextCursor);
      setStatus('ready');
    }, () => {
      if (inFlight.current === events) inFlight.current = null;
      if (ctrl.signal.aborted) return;
      if (shownKey.current !== queryKey) setStatus('error');
    });
    return () => ctrl.abort();
  }, [queryKey, filter, category, limit, syncKey, retryKey]);

  // The counts alone, from the server: after an entry the loaded rows cannot place.
  const refreshCounts = useCallback(() => {
    const gen = generation.current;
    const { filter: f } = optsRef.current;
    fetchNotifications({ filter: f, limit: 1 }).then((page) => {
      if (generation.current === gen) setCounts(page.counts);
    }, () => {});
  }, []);

  useEffect(() => subscribe((e) => {
    inFlight.current?.push(e);
    const before = itemsRef.current;
    const next = applyEvent(before, e, optsRef.current);
    itemsRef.current = next;
    setItems(next);
    setCounts((c) => (c ? adjustCounts(c, before, e, optsRef.current.filter) : c));
    if (e.kind === 'added' && !before.some((n) => n.id === e.notification.id)) refreshCounts();
  }), [subscribe, refreshCounts]);

  const loadMore = useCallback(() => {
    if (!cursor || loadingMore) return;
    const gen = generation.current;
    setLoadingMore(true);
    setLoadMoreFailed(false);
    fetchNotifications({ filter, category, limit, before: cursor }).then((page) => {
      if (generation.current !== gen) return;
      const seen = new Set(itemsRef.current.map((n) => n.id));
      const next = [...itemsRef.current, ...page.items.filter((n) => !seen.has(n.id))];
      itemsRef.current = next;
      setItems(next);
      setCursor(page.nextCursor);
    }, () => {
      if (generation.current === gen) setLoadMoreFailed(true);
    }).finally(() => {
      if (generation.current === gen) setLoadingMore(false);
    });
  }, [cursor, loadingMore, filter, category, limit]);

  const retry = useCallback(() => setRetryKey((k) => k + 1), []);

  return { items, counts, status, hasMore: !!cursor, loadingMore, loadMoreFailed, loadMore, retry };
}
