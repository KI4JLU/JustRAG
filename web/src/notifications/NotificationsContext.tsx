import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useTheme } from '../contexts/ThemeContext';
import { useChatTurns } from '../chatTurns/context';
import { useAuth } from '../contexts/AuthContext';
import { appNameFrom } from '../utils/appName';
import {
  deleteNotification, fetchUnreadCount, markAllNotificationsRead, markNotificationRead, markNotificationUnread,
  type NotificationCategory, type UnreadState,
} from './api';
import {
  NotificationActionsContext, NotificationsContext, type NotificationActions, type NotificationEvent, type NotificationsContextValue,
} from './notificationsContextValue';
import { runSharedNotificationStream, streamKey } from './sharedStream';
import { applyOutsideBadges } from './appBadge';
import { fill, notificationCopy } from './notificationCopy';

/*
 * One notification channel per tab, shared by the bell and the page: the
 * unread state, the live stream (one per browser: sharedStream.ts) and the actions that change read
 * state. Lists (useNotificationList) subscribe to its events and refetch when
 * `syncKey` moves — after every (re)connect, when the tab becomes visible
 * again, and when another device changed the unread state.
 *
 * The provider also owns what the unread state shows outside the app (title,
 * favicon, app badge — appBadge.ts) and the polite live region that announces
 * a new entry.
 */



/**
 * An `unread` event we expect as the echo of something this tab already
 * applied (a `notification` event, or our own action) needs no refetch; one
 * not expected came from elsewhere (another tab or device) and makes the
 * shown lists refetch — even when the totals did not change (a read entry
 * removed elsewhere). An expected echo that never came stops counting after
 * ECHO_MS.
 */
const ECHO_MS = 5_000;

export function NotificationsProvider({ children }: { children: ReactNode }) {
  const { t, language } = useTheme();
  const turns = useChatTurns();
  const { siteConfigs, token, user } = useAuth();
  const userId = user?.id;
  const [unread, setUnread] = useState<UnreadState | null>(null);
  const [syncKey, setSyncKey] = useState(0);
  const [announcement, setAnnouncement] = useState({ text: '', n: 0 });
  const listeners = useRef(new Set<(e: NotificationEvent) => void>());
  const echoes = useRef<number[]>([]);
  const expectEcho = useCallback(() => { echoes.current.push(Date.now()); }, []);
  // Bumped by every stream `unread` event: an HTTP answer that started before
  // one is older than what is shown and must not roll it back.
  const streamVersion = useRef(0);
  const appName = appNameFrom(siteConfigs).product;
  const copyContext = useRef({ t, appName, language });
  useEffect(() => {
    copyContext.current = { t, appName, language };
  }, [t, appName, language]);

  const emit = useCallback((e: NotificationEvent) => {
    listeners.current.forEach((l) => l(e));
  }, []);

  const applyUnread = useCallback((next: UnreadState) => setUnread(next), []);

  /** Applies an HTTP answer unless the stream reported a newer state since `since`. */
  const applySnapshot = useCallback((since: number, next: UnreadState) => {
    if (streamVersion.current === since) applyUnread(next);
  }, [applyUnread]);

  const refreshUnread = useCallback(async () => {
    const since = streamVersion.current;
    try {
      applySnapshot(since, await fetchUnreadCount());
    } catch {
      // Keep the last state; the stream's `unread` event or the next sync corrects it.
    }
  }, [applySnapshot]);

  const sync = useCallback(() => {
    void refreshUnread();
    setSyncKey((k) => k + 1);
  }, [refreshUnread]);

  // The stream: one per browser and user (sharedStream.ts) — this tab runs
  // it or listens to the tab that does. It carries THIS session's token (not
  // whatever another tab last stored), and a new token restarts it.
  const wake = useRef<(() => void) | null>(null);
  useEffect(() => {
    if (!token || !userId) return undefined;
    const ctrl = new AbortController();
    void refreshUnread();
    void runSharedNotificationStream(streamKey(userId), {
      onOpen: () => setSyncKey((k) => k + 1),
      onConnect: () => turns?.notificationStreamOpened(),
      onChatTurn: (event) => turns?.receive(event),
      onUnread: (state) => {
        streamVersion.current += 1;
        applyUnread(state);
        const now = Date.now();
        echoes.current = echoes.current.filter((at) => now - at < ECHO_MS);
        if (echoes.current.length > 0) echoes.current.shift();
        else setSyncKey((k) => k + 1);
      },
      onNotification: (n) => {
        expectEcho();
        emit({ kind: 'added', notification: n });
        const { t, appName, language } = copyContext.current;
        const { title } = notificationCopy(n, t, appName, language);
        // A new `n` remounts the text, so the same title twice is announced twice.
        setAnnouncement((a) => ({ text: fill(t('notifNewAnnounce'), { title }), n: a.n + 1 }));
      },
    }, ctrl.signal, wake, token);
    return () => ctrl.abort();
  }, [applyUnread, emit, expectEcho, refreshUnread, token, userId, turns]);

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

  // Each action expects its own `unread` echo on the stream.
  const markRead = useCallback((id: string) => guarded(async () => {
    emit({ kind: 'read', id, readAt: new Date().toISOString() });
    const since = streamVersion.current;
    expectEcho();
    applySnapshot(since, await markNotificationRead(id));
  }), [applySnapshot, emit, expectEcho, guarded]);

  const markUnread = useCallback((id: string) => guarded(async () => {
    emit({ kind: 'unread', id });
    const since = streamVersion.current;
    expectEcho();
    applySnapshot(since, await markNotificationUnread(id));
  }), [applySnapshot, emit, expectEcho, guarded]);

  const markAllRead = useCallback((category?: NotificationCategory) => guarded(async () => {
    emit({ kind: 'read-all', category, readAt: new Date().toISOString() });
    const since = streamVersion.current;
    expectEcho();
    applySnapshot(since, await markAllNotificationsRead(category));
  }), [applySnapshot, emit, expectEcho, guarded]);

  const remove = useCallback((id: string) => guarded(async () => {
    expectEcho();
    await deleteNotification(id);
    emit({ kind: 'removed', id });
    void refreshUnread();
  }), [emit, expectEcho, guarded, refreshUnread]);

  const subscribe = useCallback((listener: (e: NotificationEvent) => void) => {
    listeners.current.add(listener);
    return () => { listeners.current.delete(listener); };
  }, []);

  const actions = useMemo<NotificationActions>(() => ({
    subscribe, markRead, markUnread, markAllRead, remove,
  }), [subscribe, markRead, markUnread, markAllRead, remove]);
  const value = useMemo<NotificationsContextValue>(() => ({ unread, syncKey, ...actions }), [unread, syncKey, actions]);

  return (
    <NotificationActionsContext.Provider value={actions}>
    <NotificationsContext.Provider value={value}>
      {children}
      {/* New entries, announced politely; the region exists before its first message. */}
      <div className="sr-only" role="status" aria-live="polite" aria-atomic="true" data-testid="notifications-live">
        <span key={announcement.n}>{announcement.text}</span>
      </div>
    </NotificationsContext.Provider>
    </NotificationActionsContext.Provider>
  );
}
