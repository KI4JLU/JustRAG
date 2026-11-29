import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useTheme } from '../contexts/ThemeContext';
import { useAuth } from '../contexts/AuthContext';
import { appNameFrom } from '../utils/appName';
import {
  deleteNotification, fetchUnreadCount, markAllNotificationsRead, markNotificationRead, markNotificationUnread,
  type NotificationCategory, type UnreadState,
} from './api';
import { NotificationsContext, type NotificationEvent, type NotificationsContextValue } from './notificationsContextValue';
import { runNotificationStream } from './stream';
import { applyOutsideBadges } from './appBadge';
import { notificationCopy } from './notificationCopy';

/*
 * One notification channel per tab, shared by the bell and the page: the
 * unread state, the live stream (stream.ts) and the actions that change read
 * state. Lists (useNotificationList) subscribe to its events and refetch when
 * `syncKey` moves — after every (re)connect, when the tab becomes visible
 * again, and when another device changed the unread state.
 *
 * The provider also owns what the unread state shows outside the app (title,
 * favicon, app badge — appBadge.ts) and the polite live region that announces
 * a new entry.
 */



/** A `notification` event is followed by the `unread` event it causes; that one needs no refetch. */
const FOLLOW_UP_MS = 2_000;

export function NotificationsProvider({ children }: { children: ReactNode }) {
  const { t } = useTheme();
  const { siteConfigs } = useAuth();
  const [unread, setUnread] = useState<UnreadState | null>(null);
  const [syncKey, setSyncKey] = useState(0);
  const [announcement, setAnnouncement] = useState('');
  const listeners = useRef(new Set<(e: NotificationEvent) => void>());
  const unreadRef = useRef<UnreadState | null>(null);
  const lastAddedAt = useRef(0);
  const appName = appNameFrom(siteConfigs).product;
  const tRef = useRef(t);
  const appNameRef = useRef(appName);
  useEffect(() => {
    tRef.current = t;
    appNameRef.current = appName;
  }, [t, appName]);

  const emit = useCallback((e: NotificationEvent) => {
    listeners.current.forEach((l) => l(e));
  }, []);

  const applyUnread = useCallback((next: UnreadState) => {
    unreadRef.current = next;
    setUnread(next);
  }, []);

  const refreshUnread = useCallback(async () => {
    try {
      applyUnread(await fetchUnreadCount());
    } catch {
      // Keep the last state; the stream's `unread` event or the next sync corrects it.
    }
  }, [applyUnread]);

  const sync = useCallback(() => {
    void refreshUnread();
    setSyncKey((k) => k + 1);
  }, [refreshUnread]);

  // The stream: one per mount (= per tab while signed in).
  const wake = useRef<(() => void) | null>(null);
  useEffect(() => {
    const ctrl = new AbortController();
    void refreshUnread();
    void runNotificationStream({
      onOpen: () => setSyncKey((k) => k + 1),
      onUnread: (state) => {
        const prev = unreadRef.current;
        applyUnread(state);
        const changed = !prev || prev.count !== state.count || prev.announcements !== state.announcements;
        // A change we did not cause (another tab, another device): the shown lists are stale.
        if (changed && Date.now() - lastAddedAt.current > FOLLOW_UP_MS) setSyncKey((k) => k + 1);
      },
      onNotification: (n) => {
        lastAddedAt.current = Date.now();
        emit({ kind: 'added', notification: n });
        const { title } = notificationCopy(n, tRef.current, appNameRef.current);
        setAnnouncement(tRef.current('notifNewAnnounce').replace('{title}', title));
      },
    }, ctrl.signal, wake);
    return () => ctrl.abort();
  }, [applyUnread, emit, refreshUnread]);

  // Back to a visible tab: refetch, and cut a running reconnect backoff short.
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState !== 'visible') return;
      wake.current?.();
      sync();
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, [sync]);

  // Title, favicon and app badge follow the unread state; cleared when signed out.
  useEffect(() => {
    applyOutsideBadges(unread);
  }, [unread]);
  useEffect(() => () => applyOutsideBadges(null), []);

  // Each action updates the shown lists at once; a failed request resyncs
  // them from the server and rethrows, so the caller can say so.
  const guarded = useCallback(async (run: () => Promise<void>) => {
    try {
      await run();
    } catch (err) {
      sync();
      throw err;
    }
  }, [sync]);

  const markRead = useCallback((id: string) => guarded(async () => {
    emit({ kind: 'read', id, readAt: new Date().toISOString() });
    applyUnread(await markNotificationRead(id));
  }), [applyUnread, emit, guarded]);

  const markUnread = useCallback((id: string) => guarded(async () => {
    emit({ kind: 'unread', id });
    applyUnread(await markNotificationUnread(id));
  }), [applyUnread, emit, guarded]);

  const markAllRead = useCallback((category?: NotificationCategory) => guarded(async () => {
    emit({ kind: 'read-all', category, readAt: new Date().toISOString() });
    applyUnread(await markAllNotificationsRead(category));
  }), [applyUnread, emit, guarded]);

  const remove = useCallback((id: string) => guarded(async () => {
    await deleteNotification(id);
    emit({ kind: 'removed', id });
    void refreshUnread();
  }), [emit, guarded, refreshUnread]);

  const subscribe = useCallback((listener: (e: NotificationEvent) => void) => {
    listeners.current.add(listener);
    return () => { listeners.current.delete(listener); };
  }, []);

  const value = useMemo<NotificationsContextValue>(() => ({
    unread, syncKey, subscribe, markRead, markUnread, markAllRead, remove,
  }), [unread, syncKey, subscribe, markRead, markUnread, markAllRead, remove]);

  return (
    <NotificationsContext.Provider value={value}>
      {children}
      {/* New entries, announced politely; the region exists before its first message. */}
      <div className="sr-only" role="status" aria-live="polite" aria-atomic="true" data-testid="notifications-live">
        {announcement}
      </div>
    </NotificationsContext.Provider>
  );
}
