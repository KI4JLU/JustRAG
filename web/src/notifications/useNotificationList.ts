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

export interface NotificationListState {
  items: AppNotification[];
  counts: NotificationCounts | null;
  status: ListStatus;
  hasMore: boolean;
  loadingMore: boolean;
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
      if (!before.some((n) => n.id === e.notification.id)) bump(e.notification.category, 1);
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
  const [retryKey, setRetryKey] = useState(0);
  const queryKey = `${filter}|${category ?? ''}|${limit}`;
  const shownKey = useRef<string | null>(null);
  const optsRef = useRef<ListOptions>(opts);
  useEffect(() => { optsRef.current = { filter, category, limit }; }, [filter, category, limit]);

  // First page. A new query shows the skeleton; a refetch of the same query keeps the rows.
  useEffect(() => {
    const ctrl = new AbortController();
    if (shownKey.current !== queryKey) setStatus('loading');
    fetchNotifications({ filter, category, limit }, ctrl.signal).then((page) => {
      shownKey.current = queryKey;
      setItems(page.items);
      setCounts(page.counts);
      setCursor(page.nextCursor);
      setStatus('ready');
    }, () => {
      if (ctrl.signal.aborted) return;
      if (shownKey.current !== queryKey) setStatus('error');
    });
    return () => ctrl.abort();
  }, [queryKey, filter, category, limit, syncKey, retryKey]);

  const itemsRef = useRef(items);
  useEffect(() => { itemsRef.current = items; }, [items]);

  useEffect(() => subscribe((e) => {
    const before = itemsRef.current;
    const next = applyEvent(before, e, optsRef.current);
    itemsRef.current = next;
    setItems(next);
    setCounts((c) => (c ? adjustCounts(c, before, e, optsRef.current.filter) : c));
  }), [subscribe]);

  const loadMore = useCallback(() => {
    if (!cursor || loadingMore) return;
    setLoadingMore(true);
    fetchNotifications({ filter, category, limit, before: cursor }).then((page) => {
      setItems((prev) => {
        const seen = new Set(prev.map((n) => n.id));
        return [...prev, ...page.items.filter((n) => !seen.has(n.id))];
      });
      setCursor(page.nextCursor);
    }, () => {}).finally(() => setLoadingMore(false));
  }, [cursor, loadingMore, filter, category, limit]);

  const retry = useCallback(() => setRetryKey((k) => k + 1), []);

  return { items, counts, status, hasMore: !!cursor, loadingMore, loadMore, retry };
}
