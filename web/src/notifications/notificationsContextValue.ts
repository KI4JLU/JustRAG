import { createContext, useContext } from 'react';
import type { AppNotification, NotificationCategory, UnreadState } from './api';

/* The notifications context (provider: NotificationsContext.tsx). */

export type NotificationEvent =
  | { kind: 'added'; notification: AppNotification }
  | { kind: 'read'; id: string; readAt: string }
  | { kind: 'unread'; id: string }
  | { kind: 'read-all'; category?: NotificationCategory; readAt: string }
  | { kind: 'removed'; id: string };

export interface NotificationsContextValue {
  /** Null until the first answer is in. */
  unread: UnreadState | null;
  /** Moves whenever shown lists must refetch their first page. */
  syncKey: number;
  subscribe: (listener: (e: NotificationEvent) => void) => () => void;
  markRead: (id: string) => Promise<void>;
  markUnread: (id: string) => Promise<void>;
  markAllRead: (category?: NotificationCategory) => Promise<void>;
  remove: (id: string) => Promise<void>;
}

export const NotificationsContext = createContext<NotificationsContextValue | null>(null);

/** The provider's actions alone: stable for the session, so list rows that only act don't re-render with the unread state. */
export type NotificationActions = Pick<NotificationsContextValue, 'subscribe' | 'markRead' | 'markUnread' | 'markAllRead' | 'remove'>;

export const NotificationActionsContext = createContext<NotificationActions | null>(null);

export function useNotificationActions(): NotificationActions {
  const ctx = useContext(NotificationActionsContext);
  if (!ctx) throw new Error('useNotificationActions must be used within NotificationsProvider');
  return ctx;
}

export function useNotifications(): NotificationsContextValue {
  const ctx = useContext(NotificationsContext);
  if (!ctx) throw new Error('useNotifications must be used within NotificationsProvider');
  return ctx;
}

/** The context, or null outside a provider (stories and tests of the shell). */
export function useOptionalNotifications(): NotificationsContextValue | null {
  return useContext(NotificationsContext);
}
