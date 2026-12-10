import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { StreamHandlers } from './stream';

/* One stream per browser. Oracles: the Web Locks contract (one holder per
 * name, the next waiter gets it when the holder's callback settles, an
 * aborted wait rejects) and BroadcastChannel's (a post reaches every other
 * instance of the name, not the poster). Node's BroadcastChannel is real; the
 * lock manager is a minimal stand-in, jsdom has none. */

interface Run { handlers: StreamHandlers; wake: { current: (() => void) | null }; signal: AbortSignal }
const runs = vi.hoisted(() => [] as Run[]);
vi.mock('./stream', () => ({
  runNotificationStream: (handlers: StreamHandlers, signal: AbortSignal, wake: Run['wake']) => {
    runs.push({ handlers, wake, signal });
    return new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve()));
  },
}));

import { runSharedNotificationStream, streamKey } from './sharedStream';

function fakeLocks() {
  const held = new Map<string, Promise<void>>();
  return {
    request(name: string, opts: { signal: AbortSignal }, cb: () => Promise<void>) {
      const before = held.get(name) ?? Promise.resolve();
      let release!: () => void;
      const mine = new Promise<void>((r) => { release = r; });
      held.set(name, before.then(() => mine));
      return new Promise<void>((resolve, reject) => {
        if (opts.signal.aborted) { release(); reject(new DOMException('aborted', 'AbortError')); return; }
        let started = false;
        opts.signal.addEventListener('abort', () => {
          if (!started) { release(); reject(new DOMException('aborted', 'AbortError')); }
        });
        void before.then(() => {
          if (opts.signal.aborted) return;
          started = true;
          cb().then(() => { release(); resolve(); }, (e) => { release(); reject(e); });
        });
      });
    },
  };
}

const handlers = () => ({ onOpen: vi.fn(), onConnect: vi.fn(), onUnread: vi.fn(), onNotification: vi.fn() });
const flush = () => new Promise((r) => setTimeout(r, 20));
const key = streamKey('u1');

beforeEach(() => {
  runs.length = 0;
  Object.defineProperty(navigator, 'locks', { value: fakeLocks(), configurable: true });
});
afterEach(() => {
  Object.defineProperty(navigator, 'locks', { value: undefined, configurable: true });
});

describe('runSharedNotificationStream', () => {
  it('runs one stream for two tabs; the other tab gets its events', async () => {
    const a = handlers(), b = handlers();
    const ca = new AbortController(), cb = new AbortController();
    void runSharedNotificationStream(key, a, ca.signal, { current: null });
    void runSharedNotificationStream(key, b, cb.signal, { current: null });
    await flush();
    expect(runs).toHaveLength(1);

    runs[0].handlers.onOpen();
    runs[0].handlers.onConnect?.();
    runs[0].handlers.onUnread({ count: 2, announcements: 0 });
    await flush();
    expect(a.onUnread).toHaveBeenCalledWith({ count: 2, announcements: 0 });
    expect(b.onOpen).toHaveBeenCalledTimes(1);
    expect(a.onConnect).toHaveBeenCalledTimes(1);
    expect(b.onConnect).toHaveBeenCalledTimes(1);
    expect(b.onUnread).toHaveBeenCalledWith({ count: 2, announcements: 0 });
    ca.abort();
    cb.abort();
    await flush();
  });

  it('hands the stream to the next tab when the holder goes', async () => {
    const a = handlers(), b = handlers();
    const ca = new AbortController(), cb = new AbortController();
    void runSharedNotificationStream(key, a, ca.signal, { current: null });
    void runSharedNotificationStream(key, b, cb.signal, { current: null });
    await flush();
    ca.abort();
    await flush();
    expect(runs).toHaveLength(2);
    expect(runs[1].signal).toBe(cb.signal);
    cb.abort();
    await flush();
  });

  it('a waiting tab cuts the holder\'s reconnect wait short', async () => {
    const ca = new AbortController(), cb = new AbortController();
    const wakeB = { current: null as (() => void) | null };
    void runSharedNotificationStream(key, handlers(), ca.signal, { current: null });
    void runSharedNotificationStream(key, handlers(), cb.signal, wakeB);
    await flush();
    const cut = vi.fn();
    runs[0].wake.current = cut;
    wakeB.current?.();
    await flush();
    expect(cut).toHaveBeenCalledTimes(1);
    ca.abort();
    cb.abort();
    await flush();
  });

  it('keeps users apart: another user\'s tab runs its own stream', async () => {
    const ca = new AbortController(), cb = new AbortController();
    void runSharedNotificationStream(key, handlers(), ca.signal, { current: null });
    void runSharedNotificationStream(streamKey('u2'), handlers(), cb.signal, { current: null });
    await flush();
    expect(runs).toHaveLength(2);
    ca.abort();
    cb.abort();
    await flush();
  });

  it('without Web Locks every tab runs its own stream', async () => {
    Object.defineProperty(navigator, 'locks', { value: undefined, configurable: true });
    const ca = new AbortController(), cb = new AbortController();
    void runSharedNotificationStream(key, handlers(), ca.signal, { current: null });
    void runSharedNotificationStream(key, handlers(), cb.signal, { current: null });
    await flush();
    expect(runs).toHaveLength(2);
    ca.abort();
    cb.abort();
  });
});
