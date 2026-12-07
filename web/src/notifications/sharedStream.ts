import type { ChatTurnEvent } from '../types';
import type { AppNotification, UnreadState } from './api';
import { runNotificationStream, type StreamHandlers } from './stream';

/*
 * One notification stream per browser, not per tab. Browsers allow only a
 * few connections per site over HTTP/1.1, and the server caps a user's
 * streams, so every tab holding its own would soon run out of both.
 *
 * The tabs of one user take turns: whoever holds the Web Lock `<key>` runs
 * the stream and posts each event on the BroadcastChannel `<key>`; every
 * other tab listens there. When the holding tab closes, logs out or switches
 * account, its lock is released and the next waiting tab takes over and opens
 * its own stream (its `onOpen` refetches). A tab cutting the reconnect wait
 * short (it became visible) asks the holder to do so over the channel.
 *
 * Without Web Locks or BroadcastChannel (old browsers, tests) every tab runs
 * its own stream, as before.
 */

type Message =
  | { kind: 'open' }
  | { kind: 'connect' }
  | { kind: 'unread'; state: UnreadState }
  | { kind: 'notification'; notification: AppNotification }
  | { kind: 'chat.turn'; state: ChatTurnEvent }
  | { kind: 'wake' };

/** The lock and channel name for one user's tabs. */
export function streamKey(userId: string): string {
  return `jlurag-notifications:${userId}`;
}

/**
 * Keeps this browser's stream for `key` open until `signal` aborts, either by
 * holding it or by listening to the tab that does. `wake` cuts a reconnect
 * wait short wherever the stream runs.
 */
export async function runSharedNotificationStream(
  key: string,
  handlers: StreamHandlers,
  signal: AbortSignal,
  wake: { current: (() => void) | null },
  token?: string,
): Promise<void> {
  const locks = typeof navigator !== 'undefined' ? navigator.locks : undefined;
  if (!locks || typeof BroadcastChannel === 'undefined') {
    return runNotificationStream(handlers, signal, wake, token);
  }

  const channel = new BroadcastChannel(key);
  const ownWake: { current: (() => void) | null } = { current: null };
  let holder = false;
  channel.onmessage = (e: MessageEvent<Message>) => {
    const m = e.data;
    if (m.kind === 'wake') {
      if (holder) ownWake.current?.();
      return;
    }
    if (holder) return; // the holder has the events first-hand
    if (m.kind === 'open') handlers.onOpen();
    else if (m.kind === 'connect') handlers.onConnect?.();
    else if (m.kind === 'unread') handlers.onUnread(m.state);
    else if (m.kind === 'notification') handlers.onNotification(m.notification);
    else if (m.kind === 'chat.turn') handlers.onChatTurn?.(m.state);
  };
  wake.current = () => {
    if (holder) ownWake.current?.();
    else channel.postMessage({ kind: 'wake' } satisfies Message);
  };
  const post = (m: Message) => { if (!signal.aborted) channel.postMessage(m); };

  try {
    await locks.request(key, { signal }, async () => {
      holder = true;
      await runNotificationStream({
        onOpen: () => { handlers.onOpen(); post({ kind: 'open' }); },
        onConnect: () => { handlers.onConnect?.(); post({ kind: 'connect' }); },
        onUnread: (state) => { handlers.onUnread(state); post({ kind: 'unread', state }); },
        onNotification: (n) => { handlers.onNotification(n); post({ kind: 'notification', notification: n }); },
        onChatTurn: (state) => { handlers.onChatTurn?.(state); post({ kind: 'chat.turn', state }); },
      }, signal, ownWake, token);
    });
  } catch {
    // The wait for the lock was aborted (logout, token change, unmount).
  } finally {
    holder = false;
    wake.current = null;
    channel.close();
  }
}
