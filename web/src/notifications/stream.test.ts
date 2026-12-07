import { afterEach, describe, expect, it, vi } from 'vitest';
import { backoffDelay, readNotificationStream, BACKOFF_MAX_MS, FIRST_RETRY_SPREAD_MS } from './stream';

/* Oracle: the SSE format (WHATWG HTML § server-sent events: `event:` /
 * `data:` lines, a blank line ends an event, `:` lines are comments) and the
 * contract's event names `unread` and `notification`. */

const authFetch = vi.hoisted(() => vi.fn());
vi.mock('../api', () => ({ API_BASE_URL: '', authFetch }));

function sseResponse(chunks: string[]): Response {
  const enc = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const c of chunks) controller.enqueue(enc.encode(c));
      controller.close();
    },
  });
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

afterEach(() => authFetch.mockReset());

describe('readNotificationStream', () => {
  it('parses unread and notification events across chunk boundaries, ignoring pings', async () => {
    authFetch.mockResolvedValue(sseResponse([
      'event: unread\ndata: {"count":2,"announcements":1}\n\n: ping\n\n',
      'event: notification\ndata: {"id":"n1","type":"kb_updated","category":"top',
      'ics","createdAt":"2026-11-29T10:00:00Z","data":{}}\n\n',
    ]));
    const onOpen = vi.fn();
    const onUnread = vi.fn();
    const onNotification = vi.fn();
    await readNotificationStream({ onOpen, onUnread, onNotification }, new AbortController().signal);
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onUnread).toHaveBeenCalledWith({ count: 2, announcements: 1 });
    expect(onNotification).toHaveBeenCalledWith(expect.objectContaining({ id: 'n1', category: 'topics' }));
    expect(authFetch.mock.calls[0][0]).toBe('/api/notifications/stream');
  });

  it.each([
    { chatId: 'c', kbId: null, seq: 5, turn: { id: 't', status: 'failed', reason: 'interrupted', revision: 2 }, unread: true },
    { chatId: 'c', kbId: null, seq: 1, turn: null, unread: true, manualUnread: true },
  ])('delivers chat history events outside the notification and unread callbacks (seq $seq)', async state => {
    authFetch.mockResolvedValue(sseResponse([`event: chat.turn\ndata: ${JSON.stringify(state)}\n\n`]));
    const handlers = { onOpen: vi.fn(), onUnread: vi.fn(), onNotification: vi.fn(), onChatTurn: vi.fn() };
    await readNotificationStream(handlers, new AbortController().signal);
    expect(handlers.onChatTurn).toHaveBeenCalledExactlyOnceWith(state);
    expect(handlers.onNotification).not.toHaveBeenCalled();
    expect(handlers.onUnread).not.toHaveBeenCalled();
  });

  it("sends the caller's session token, not the shared storage's", async () => {
    authFetch.mockResolvedValue(sseResponse([]));
    await readNotificationStream({ onOpen: vi.fn(), onUnread: vi.fn(), onNotification: vi.fn() }, new AbortController().signal, () => {}, 'tab-token');
    expect(authFetch.mock.calls[0][1].headers.Authorization).toBe('Bearer tab-token');
  });

  it('rejects on an HTTP error, without opening', async () => {
    authFetch.mockResolvedValue(new Response('no', { status: 503 }));
    const onOpen = vi.fn();
    await expect(readNotificationStream({ onOpen, onUnread: vi.fn(), onNotification: vi.fn() }, new AbortController().signal))
      .rejects.toThrow('503');
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("reports an end by eviction (the server's per-user cap), else a plain end", async () => {
    const h = { onOpen: vi.fn(), onUnread: vi.fn(), onNotification: vi.fn() };
    authFetch.mockResolvedValueOnce(sseResponse(['event: unread\ndata: {"count":0,"announcements":0}\n\nevent: evicted\ndata: {}\n\n']));
    await expect(readNotificationStream(h, new AbortController().signal)).resolves.toBe('evicted');
    authFetch.mockResolvedValueOnce(sseResponse([]));
    await expect(readNotificationStream(h, new AbortController().signal)).resolves.toBe('ended');
  });

  it('refetches on a refresh event (an admin changed everyone\'s entries)', async () => {
    const h = { onOpen: vi.fn(), onConnect: vi.fn(), onUnread: vi.fn(), onNotification: vi.fn() };
    authFetch.mockResolvedValueOnce(sseResponse(['event: refresh\ndata: {}\n\nevent: unread\ndata: {"count":0,"announcements":0}\n\n']));
    await readNotificationStream(h, new AbortController().signal);
    // Once for the open, once for the refresh.
    expect(h.onOpen).toHaveBeenCalledTimes(2);
    // The chat history reloads on this one, so not for an admin's change.
    expect(h.onConnect).toHaveBeenCalledTimes(1);
    expect(h.onUnread).toHaveBeenCalledTimes(1);
  });

  it('skips malformed data instead of failing the stream', async () => {
    authFetch.mockResolvedValue(sseResponse(['event: unread\ndata: {nope\n\nevent: unread\ndata: {"count":1,"announcements":0}\n\n']));
    const onUnread = vi.fn();
    await readNotificationStream({ onOpen: vi.fn(), onUnread, onNotification: vi.fn() }, new AbortController().signal);
    expect(onUnread).toHaveBeenCalledTimes(1);
  });
});

describe('backoffDelay', () => {
  it('spreads the first retry, then doubles from 1 s with jitter, capped', () => {
    expect(backoffDelay(0, () => 0)).toBe(500);
    expect(backoffDelay(0, () => 1)).toBe(FIRST_RETRY_SPREAD_MS);
    expect(backoffDelay(1, () => 1)).toBe(2000);
    expect(backoffDelay(3, () => 1)).toBe(8000);
    expect(backoffDelay(3, () => 0)).toBe(5600);
    expect(backoffDelay(20, () => 1)).toBe(BACKOFF_MAX_MS);
  });
});

describe('runNotificationStream', () => {
  it('reconnects after a normal end and refetches on every open', async () => {
    vi.useFakeTimers();
    try {
      const { runNotificationStream } = await import('./stream');
      authFetch.mockImplementation(() => Promise.resolve(sseResponse(['event: unread\ndata: {"count":0,"announcements":0}\n\n'])));
      const onOpen = vi.fn();
      const ctrl = new AbortController();
      const done = runNotificationStream({ onOpen, onUnread: vi.fn(), onNotification: vi.fn() }, ctrl.signal, { current: null });
      await vi.advanceTimersByTimeAsync(5_000);
      expect(onOpen.mock.calls.length).toBeGreaterThanOrEqual(2);
      ctrl.abort();
      await vi.advanceTimersByTimeAsync(BACKOFF_MAX_MS);
      await done;
    } finally {
      vi.useRealTimers();
    }
  });
});
