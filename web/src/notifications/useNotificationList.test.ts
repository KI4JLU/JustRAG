import { describe, expect, it } from 'vitest';
import type { AppNotification, NotificationCounts } from './api';
import { adjustCounts, applyEvent } from './useNotificationList';

/* Oracle: the contract's semantics — a coalesced update keeps its id and
 * moves to the top; `counts` are over the filter, ignoring the category. */

const n = (id: string, over: Partial<AppNotification> = {}): AppNotification => ({
  id, type: 'kb_updated', category: 'topics', createdAt: '2026-11-29T10:00:00Z', data: {}, ...over,
});
const counts = (over: Partial<NotificationCounts> = {}): NotificationCounts => ({
  all: 2, topics: 1, shares: 1, processing: 0, announcements: 0, ...over,
});

describe('applyEvent', () => {
  it('prepends a new entry and moves a coalesced one to the top', () => {
    const items = [n('a'), n('b')];
    expect(applyEvent(items, { kind: 'added', notification: n('c') }, { filter: 'all', limit: 5 }).map((x) => x.id)).toEqual(['c', 'a', 'b']);
    expect(applyEvent(items, { kind: 'added', notification: n('b') }, { filter: 'all', limit: 5 }).map((x) => x.id)).toEqual(['b', 'a']);
  });

  it('leaves out an entry of another category', () => {
    const out = applyEvent([n('a')], { kind: 'added', notification: n('s', { category: 'shares' }) }, { filter: 'all', category: 'topics', limit: 5 });
    expect(out.map((x) => x.id)).toEqual(['a']);
  });

  it('marks read, unread, read-all per category, and removes', () => {
    const items = [n('a'), n('b', { category: 'shares' })];
    const read = applyEvent(items, { kind: 'read', id: 'a', readAt: 'T' }, { filter: 'all', limit: 5 });
    expect(read[0].readAt).toBe('T');
    expect(applyEvent(read, { kind: 'unread', id: 'a' }, { filter: 'all', limit: 5 })[0].readAt).toBeUndefined();
    const all = applyEvent(items, { kind: 'read-all', category: 'shares', readAt: 'T' }, { filter: 'all', limit: 5 });
    expect(all.map((x) => x.readAt)).toEqual([undefined, 'T']);
    expect(applyEvent(items, { kind: 'removed', id: 'a' }, { filter: 'all', limit: 5 }).map((x) => x.id)).toEqual(['b']);
  });
});

describe('adjustCounts', () => {
  it('leaves the counts to the server on an added entry: rows cannot tell a new one from a coalesced update', () => {
    expect(adjustCounts(counts(), [n('a')], { kind: 'added', notification: n('c') }, 'all')).toEqual(counts());
    expect(adjustCounts(counts(), [n('a')], { kind: 'added', notification: n('a') }, 'all')).toEqual(counts());
  });

  it('under „Ungelesen" a read entry leaves the counts, under „Alle" it stays', () => {
    expect(adjustCounts(counts(), [n('a')], { kind: 'read', id: 'a', readAt: 'T' }, 'unread')).toMatchObject({ all: 1, topics: 0 });
    expect(adjustCounts(counts(), [n('a')], { kind: 'read', id: 'a', readAt: 'T' }, 'all')).toMatchObject({ all: 2, topics: 1 });
    expect(adjustCounts(counts(), [], { kind: 'read-all', readAt: 'T' }, 'unread')).toMatchObject({ all: 0, topics: 0, shares: 0 });
  });
});
