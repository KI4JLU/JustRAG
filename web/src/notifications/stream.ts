import { createParser } from 'eventsource-parser';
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
  onUnread: (state: UnreadState) => void;
  onNotification: (n: AppNotification) => void;
}

/** No bytes (not even a ping) for this long: reconnect. */
export const IDLE_MS = 45_000;
/** Backoff bounds for reconnects after an error. */
export const BACKOFF_MIN_MS = 1_000;
export const BACKOFF_MAX_MS = 60_000;

/** The wait before reconnect attempt `attempt` (0-based): exponential, capped, with up to 30 % jitter. */
export function backoffDelay(attempt: number, random: () => number = Math.random): number {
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

/**
 * Reads one stream until the server ends it (resolves) or it fails (rejects).
 * `opened` tells the reconnect loop whether the connection got as far as the
 * response, which resets its backoff.
 */
export async function readNotificationStream(
  handlers: StreamHandlers,
  signal: AbortSignal,
  opened: () => void = () => {},
): Promise<void> {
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
      headers: { Accept: 'text/event-stream' },
      cache: 'no-store',
      signal: local.signal,
    });
    if (!res.ok || !res.body) throw new Error(`notification stream: HTTP ${res.status}`);
    opened();
    handlers.onOpen();
    const parser = createParser({
      onEvent: (event) => {
        if (event.event === 'unread') {
          const state = parseJson<UnreadState>(event.data);
          if (state && typeof state.count === 'number') handlers.onUnread(state);
        } else if (event.event === 'notification') {
          const n = parseJson<AppNotification>(event.data);
          if (n && typeof n.id === 'string') handlers.onNotification(n);
        }
      },
    });
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) return;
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

/**
 * Keeps one stream open until `signal` aborts: reconnects when the server ends
 * it (after a short pause) and after any error (with backoff). `wake` lets the
 * caller cut a backoff short (the tab became visible again).
 */
export async function runNotificationStream(
  handlers: StreamHandlers,
  signal: AbortSignal,
  wake: { current: (() => void) | null },
): Promise<void> {
  let attempt = 0;
  while (!signal.aborted) {
    try {
      await readNotificationStream(handlers, signal, () => { attempt = 0; });
    } catch {
      // Network error, HTTP error or idle watchdog: wait and try again.
    }
    if (signal.aborted) return;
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
