import { createParser } from 'eventsource-parser';
import type { ChatTurnEvent } from '../types';
import { authFetch } from '../api';
import { NOTIFICATION_STREAM_URL, type AppNotification, type UnreadState } from './api';

/*
 * The live channel of the notifications API: `GET /api/notifications/stream`,
 * Server-Sent Events read with `fetch` + `eventsource-parser`, because the
 * native EventSource cannot send our `Authorization: Bearer` header.
 * `authFetch` reads the stored token on every call, so each reconnect goes out
 * with the current one.
 *
 * The stream carries no replay: after every (re)connect the caller refetches
 * what it shows (`onOpen`). The server ends a stream after 30 minutes and
 * pings about every 15 s; silence for IDLE_MS counts as a dead connection.
 */

export interface StreamHandlers {
  /** The response is in and the stream is open — refetch now. */
  onOpen: () => void;
  /** A new connection only, not an admin `refresh`: events may have been missed. */
  onConnect?: () => void;
  onUnread: (state: UnreadState) => void;
  onNotification: (n: AppNotification) => void;
  onChatTurn?: (state: ChatTurnEvent) => void;
}

/** No bytes (not even a ping) for this long: reconnect. */
export const IDLE_MS = 45_000;
/** Backoff bounds for reconnects after an error. */
export const BACKOFF_MIN_MS = 1_000;
export const BACKOFF_MAX_MS = 60_000;

/**
 * The first reconnect is spread over this window. After a deploy drains a
 * server, every client's stream ends at once; a narrow first wait would bring
 * them all back (and refetching) within a few hundred milliseconds.
 */
export const FIRST_RETRY_SPREAD_MS = 5_000;

/**
 * The wait before reconnect attempt `attempt` (0-based): the first one spread
 * evenly over 0.5 s to FIRST_RETRY_SPREAD_MS, the later ones exponential,
 * capped, with up to 30 % jitter.
 */
export function backoffDelay(attempt: number, random: () => number = Math.random): number {
  if (attempt === 0) {
    const min = BACKOFF_MIN_MS / 2;
    return Math.round(min + (FIRST_RETRY_SPREAD_MS - min) * random());
  }
  const base = Math.min(BACKOFF_MAX_MS, BACKOFF_MIN_MS * 2 ** attempt);
  return Math.round(base * (0.7 + 0.3 * random()));
}

function parseJson<T>(raw: string): T | null {
  try {
    return JSON.parse(raw) as T;
  } catch {
    return null;
  }
}

/** How a stream ended: on its own, or replaced by a newer one (`evicted`). */
export type StreamEnd = 'ended' | 'evicted';

/**
 * Reads one stream until the server ends it (resolves) or it fails (rejects).
 * `opened` tells the reconnect loop whether the connection got as far as the
 * response, which resets its backoff.
 */
export async function readNotificationStream(
  handlers: StreamHandlers,
  signal: AbortSignal,
  opened: () => void = () => {},
  token?: string,
): Promise<StreamEnd> {
  let end: StreamEnd = 'ended';
  const local = new AbortController();
  const abort = () => local.abort();
  signal.addEventListener('abort', abort);
  let idle: ReturnType<typeof setTimeout> | undefined;
  const armIdle = () => {
    clearTimeout(idle);
    idle = setTimeout(() => local.abort(), IDLE_MS);
  };
  try {
    armIdle();
    const res = await authFetch(NOTIFICATION_STREAM_URL, {
      // The caller's session token, explicitly: `authFetch` alone would read
      // the shared storage, which another tab may have switched to another account.
      headers: { Accept: 'text/event-stream', ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      cache: 'no-store',
      signal: local.signal,
    });
    if (!res.ok || !res.body) throw new Error(`notification stream: HTTP ${res.status}`);
    opened();
    handlers.onOpen();
    handlers.onConnect?.();
    const parser = createParser({
      onEvent: (event) => {
        if (event.event === 'unread') {
          const state = parseJson<UnreadState>(event.data);
          if (state && typeof state.count === 'number') handlers.onUnread(state);
        } else if (event.event === 'notification') {
          const n = parseJson<AppNotification>(event.data);
          if (n && typeof n.id === 'string') handlers.onNotification(n);
        } else if (event.event === 'chat.turn') {
          const state = parseJson<ChatTurnEvent>(event.data);
          if (state && typeof state.chatId === 'string' && typeof state.unread === 'boolean'
            && (state.turn === null || (typeof state.turn?.id === 'string' && typeof state.turn.revision === 'number'))) {
            handlers.onChatTurn?.(state);
          }
        } else if (event.event === 'refresh') {
          // An admin changed entries everyone has (an announcement withdrawn,
          // published again, edited or deleted): refetch like after a (re)open.
          handlers.onOpen();
        } else if (event.event === 'evicted') {
          end = 'evicted';
        }
      },
    });
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) return end;
        armIdle();
        parser.feed(value);
      }
    } finally {
      reader.cancel().catch(() => {});
    }
  } finally {
    clearTimeout(idle);
    signal.removeEventListener('abort', abort);
  }
}

function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) return resolve();
    const timer = setTimeout(done, ms);
    function done() {
      clearTimeout(timer);
      signal.removeEventListener('abort', done);
      resolve();
    }
    signal.addEventListener('abort', done);
  });
}

/** A stream that lived at least this long resets the backoff when it ends. */
export const STABLE_MS = 10_000;

/**
 * Keeps one stream open until `signal` aborts. Every end is treated alike —
 * the server's 30-minute cut, an expired token, a shutdown, a stream that
 * fell behind, a network error: wait, reconnect (a fresh token, `onOpen`
 * refetches). The wait backs off unless the last stream lived STABLE_MS, so
 * a server that keeps closing at once is not hammered. `wake` lets the caller
 * cut a wait short (the tab became visible again). An `evicted` end (the
 * user is over the server's stream cap) always waits the full backoff.
 */
export async function runNotificationStream(
  handlers: StreamHandlers,
  signal: AbortSignal,
  wake: { current: (() => void) | null },
  token?: string,
): Promise<void> {
  let attempt = 0;
  while (!signal.aborted) {
    let openedAt = 0;
    let end: StreamEnd = 'ended';
    try {
      end = await readNotificationStream(handlers, signal, () => { openedAt = Date.now(); }, token);
    } catch {
      // Network error, HTTP error or idle watchdog: like a normal end, wait and try again.
    }
    if (openedAt && Date.now() - openedAt >= STABLE_MS) attempt = 0;
    if (signal.aborted) return;
    if (end === 'evicted') {
      // Too many streams for this user: wait the longest backoff, and let no
      // visible tab cut it short, or two clients keep replacing each other.
      await sleep(backoffDelay(Number.MAX_SAFE_INTEGER), signal);
      continue;
    }
    const pause = new AbortController();
    const stop = () => pause.abort();
    signal.addEventListener('abort', stop);
    wake.current = stop;
    await sleep(backoffDelay(attempt), pause.signal);
    wake.current = null;
    signal.removeEventListener('abort', stop);
    attempt += 1;
  }
}
