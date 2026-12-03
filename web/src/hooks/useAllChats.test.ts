import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import axios from 'axios';
import type { ChatEntry, ChatListEntry, KnowledgeBase } from '../types';
import { DEFAULT_HISTORY_FILTERS } from '../components/history/historyFilters';
import { nextChatRead } from '../utils/chatReadSequence';
import { useAllChats } from './useAllChats';

vi.mock('axios');
const mockedGet = vi.mocked(axios.get);

const row = (id: string, kbId: string, title: string): ChatListEntry => ({
  id, kbId, userId: 'u1', title, createdAt: '2026-08-10T00:00:00Z', updatedAt: '2026-08-10T00:00:00Z',
  kbName: `Topic ${kbId}`, kbVisibility: 'private', kbRole: 'view',
});
const live = (id: string, kbId: string, title: string): ChatEntry => ({
  id, kbId, userId: 'u1', title, createdAt: '2026-08-11T00:00:00Z', updatedAt: '2026-08-11T00:00:00Z',
});
const kb1 = { id: 'kb1', name: 'Haushalt', myRole: 'owner', visibility: 'private' } as KnowledgeBase;

beforeEach(() => {
  vi.clearAllMocks();
  sectionRows = [];
  answerChats([row('a', 'kb1', 'old title'), row('b', 'kb2', 'elsewhere')]);
});

const onPinError = vi.fn();
const onPinOrderError = vi.fn();
const onSectionError = vi.fn();
const base = { topicRevision: 0, subscribedKey: '', filters: DEFAULT_HISTORY_FILTERS, openTopicId: null, sectionOf: () => 'my-topics' as const, onPinError, onPinOrderError, onSectionError };

/** GET /api/chats answers `chats`, GET /api/chat-sections `sections`. */
let sectionRows: { id: string; name: string; createdAt: string }[] = [];
const answerChats = (chats: ChatListEntry[]) => mockedGet.mockImplementation((url: string) =>
  Promise.resolve({ data: String(url).endsWith('/api/chat-sections') ? sectionRows : { chats: chats.filter(c => !c.pinnedAt && !c.sectionId), kept: chats.filter(c => c.pinnedAt || c.sectionId), nextCursor: null } }));
const chatReads = () => mockedGet.mock.calls.filter(([url]) => String(url).endsWith('/api/chats')).length;

const ids = (chats: ChatListEntry[]) => chats.map(c => c.id).sort();

describe('useAllChats', () => {
  it('lists what GET /api/chats returns while no topic is open', async () => {
    const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
    await waitFor(() => expect(ids(result.current.chats)).toEqual(['a', 'b']));
    expect(chatReads()).toBe(1);
  });

  it('merges newer activity by id, keeps remote inserts and applies pending local changes', async () => {
    const remote = { ...row('a', 'kb1', 'updated in another tab'), updatedAt: '2026-08-12T00:00:00Z' };
    answerChats([remote, row('remote', 'kb1', 'new in another tab'), row('new', 'kb1', 'remote-only')]);
    const liveChats = [live('a', 'kb1', 'old title'), live('b', 'kb1', 'second'),
      { ...live('remote', 'kb1', 'provisional'), userId: '', updatedAt: '2026-09-01T00:00:00Z' }];
    const { result, rerender } = renderHook(({ currentKb }: { currentKb: KnowledgeBase | null }) =>
      useAllChats({ ...base, liveChats, currentKb }), { initialProps: { currentKb: kb1 as KnowledgeBase | null } });
    await waitFor(() => expect(result.current.status).toBe('ready'));
    expect(result.current.chats.map(c => c.id)).toEqual(['a', 'b', 'remote', 'new']);
    expect(result.current.chats[2].title).toBe('new in another tab');
    expect(result.current.chats[0]).toEqual(remote);
    act(() => result.current.pendingTitle('a', 'editing'));
    expect(result.current.chats[0].title).toBe('editing');
    act(() => result.current.finishRename('a', null));
    expect(result.current.chats[0].title).toBe(remote.title);
    act(() => result.current.pendingDelete(['a', 'remote', 'new']));
    expect(ids(result.current.chats)).toEqual(['b']);
    act(() => result.current.finishDelete(['a', 'remote', 'new'], ['remote', 'new']));
    expect(ids(result.current.chats)).toEqual(['a', 'b']);
    act(() => result.current.insertChat(row('local', 'kb1', 'just started')));
    rerender({ currentKb: null });
    expect(ids(result.current.chats)).toEqual(['a', 'local']);
  });

  it('retains observed activity and promoted rows across topics at the loaded depth', async () => {
    const rows = Array.from({ length: 60 }, (_, i) => ({
      ...row(String(100 - i), i === 39 || i === 55 ? 'kb1' : 'kb2', 'plain'),
      updatedAt: new Date(Date.UTC(2026, 8, 1, 0, 0, 60 - i)).toISOString(),
    }));
    mockedGet.mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      const offset = Number((config?.params as { cursor?: string }).cursor ?? 0);
      return { data: { chats: rows.slice(offset, offset + 20), nextCursor: offset < 40 ? String(offset + 20) : null } };
    });
    const kb2 = { ...kb1, id: 'kb2' };
    const props = { currentKb: kb1, liveChats: [] as ChatEntry[], topicRevision: 0 };
    const { result, rerender } = renderHook(props => useAllChats({ ...base, ...props }), { initialProps: props });
    await waitFor(() => expect(result.current.status).toBe('ready'));
    await act(async () => result.current.loadMore());
    const bumped = [rows[39], rows[55]].map((chat, i) => ({
      ...chat, updatedAt: new Date(Date.UTC(2026, 9, 2 - i)).toISOString(),
    }));
    rerender({ currentKb: kb1, liveChats: bumped, topicRevision: nextChatRead() });
    const expected = [...bumped, ...rows.slice(0, 38)].map(c => [c.id, c.updatedAt]);
    const shown = () => result.current.chats.map(c => [c.id, c.updatedAt]);
    expect(shown()).toEqual(expected);
    rerender({ currentKb: kb2, liveChats: [], topicRevision: nextChatRead() });
    expect(shown()).toEqual(expected);
    await act(async () => result.current.loadMore());
    expect(shown()).toEqual([...bumped, ...rows.filter(c => !bumped.some(b => b.id === c.id))].map(c => [c.id, c.updatedAt]));
    expect(mockedGet.mock.calls.filter(([url]) => url.endsWith('/api/chats')).map(([, config]) => (config?.params as { cursor?: string }).cursor))
      .toEqual([undefined, '20', '40']);
  });

  it('evicts a removed topic from kept and plain history and refills its loaded range', async () => {
    const page = Array.from({ length: 20 }, (_, i) => row(String(120 - i), i === 1 ? 'kb1' : 'kb2', 'plain'));
    const tail = row('100', 'kb2', 'next page');
    const kept = { ...row('kept', 'kb1', 'filed'), sectionId: 's1' };
    mockedGet.mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      return { data: (config?.params as { cursor?: string }).cursor ? { chats: [tail], nextCursor: null }
        : { chats: page, kept: [kept], nextCursor: 'next' } };
    });
    const { result, rerender } = renderHook(({ liveChats, topicRevision }) => useAllChats({
      ...base, liveChats, topicRevision, currentKb: kb1,
    }), { initialProps: { liveChats: [page[1], kept], topicRevision: nextChatRead() } });
    const inFlight = nextChatRead();
    await waitFor(() => expect(result.current.chats).toHaveLength(21));
    act(() => result.current.removeTopicChats('kb1'));
    await waitFor(() => expect(result.current.chats).toContainEqual(tail));
    expect(result.current.chats).toHaveLength(20);
    rerender({ liveChats: [row('late', 'kb1', 'late topic snapshot')], topicRevision: inFlight });
    expect(result.current.chats.every(c => c.kbId === 'kb2')).toBe(true);
  });

  it('uses the newest read for a remote rename even with equal activity', async () => {
    const original = row('a', 'kb1', 'Original');
    answerChats([original]);
    const props = { liveChats: [] as ChatEntry[], currentKb: kb1 as KnowledgeBase | null, topicRevision: 0 };
    const { result, rerender } = renderHook(props => useAllChats({ ...base, ...props }), { initialProps: props });
    await waitFor(() => expect(result.current.status).toBe('ready'));
    const snapshot = { liveChats: [{ ...original, title: 'Topic rename', roleId: 'new-role' }], currentKb: kb1, topicRevision: nextChatRead() };
    rerender(snapshot);
    expect(result.current.chats[0]).toMatchObject({ title: 'Topic rename', roleId: 'new-role', updatedAt: original.updatedAt });
    rerender(props);
    expect(result.current.chats[0].title).toBe('Topic rename');
    answerChats([{ ...original, title: 'Later history rename' }]);
    await act(async () => result.current.refresh());
    rerender(snapshot);
    expect(result.current.chats[0]).toMatchObject({ title: 'Later history rename', updatedAt: original.updatedAt });
    expect(result.current.chats[0].roleId).toBeUndefined();
  });

  it('keeps a section-only first-page row when a new topic filter is loading and after it settles', async () => {
    const filed = { ...row('a', 'kb1', 'Filed'), sectionId: 'work', pinnedAt: null, pinPosition: 2 };
    let finish!: (value: { data: unknown }) => void;
    const pending = new Promise(resolve => { finish = resolve; });
    mockedGet.mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      if ((config?.params as { kbId?: string }).kbId) return pending;
      return { data: { chats: [row('b', 'kb2', 'Plain')], kept: [filed], nextCursor: null } };
    });
    const { result, rerender } = renderHook(({ filters }) => useAllChats({
      ...base, filters, liveChats: [], currentKb: null, openTopicId: 'kb2',
    }), { initialProps: { filters: DEFAULT_HISTORY_FILTERS } });
    await waitFor(() => expect(result.current.status).toBe('ready'));
    rerender({ filters: { ...base.filters, topic: 'open' } });
    expect(result.current.chats).toEqual([filed]);
    await act(async () => finish({ data: { chats: [], kept: [filed], nextCursor: null } }));
    expect(result.current.chats).toEqual([filed]);
    vi.mocked(axios.put).mockResolvedValue({});
    await act(async () => result.current.setPinnedOrder(['a'], 'work'));
    expect(result.current.chats[0].pinPosition).toBe(1);
  });

  it('keeps the stored copy of a provisional insert after leaving its topic', async () => {
    answerChats([]);
    const props = { currentKb: kb1 as KnowledgeBase | null, liveChats: [] as ChatEntry[] };
    const { result, rerender } = renderHook(props => useAllChats({ ...base, ...props }), { initialProps: props });
    await waitFor(() => expect(result.current.status).toBe('ready'));
    const provisional = { ...live('new', 'kb1', 'first words'), userId: '', kbName: kb1.name, kbRole: 'owner', kbVisibility: 'private' } as const;
    act(() => result.current.insertChat(provisional));
    const confirmed = row('new', 'kb1', 'Server title');
    rerender({ currentKb: kb1, liveChats: [confirmed] });
    rerender({ currentKb: null, liveChats: [] });
    expect(result.current.chats[0]).toMatchObject({ title: confirmed.title, updatedAt: confirmed.updatedAt });
  });

  it('ignores a live list that still belongs to the previous topic', async () => {
    const liveChats = [live('z', 'kb9', 'previous topic')];
    const { result } = renderHook(() => useAllChats({ ...base, liveChats, currentKb: kb1 }));
    await waitFor(() => expect(ids(result.current.chats)).toEqual(['a', 'b']));
  });

  it('restarts Shared topics at page one after subscribing and discards the old cursor', async () => {
    let subscribed = false;
    mockedGet.mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      const cursor = (config?.params as { cursor?: string }).cursor;
      return { data: { chats: [row(cursor ? 'second' : subscribed ? 'subscribed' : 'first', 'kb1', 'shared')],
        nextCursor: cursor ? null : subscribed ? 'new membership' : 'old membership' } };
    });
    const { result, rerender } = renderHook(({ subscribedKey }) => useAllChats({
      ...base, filters: { ...base.filters, section: 'shared-topics' }, sectionOf: () => 'shared-topics',
      subscribedKey, currentKb: null, liveChats: [],
    }), { initialProps: { subscribedKey: '' } });
    await waitFor(() => expect(ids(result.current.chats)).toEqual(['first']));
    await act(async () => result.current.loadMore());
    subscribed = true;
    rerender({ subscribedKey: 'kb1' });
    await waitFor(() => expect(ids(result.current.chats)).toEqual(['subscribed']));
    await act(async () => result.current.loadMore());
    expect(mockedGet.mock.calls.filter(([url]) => url.endsWith('/api/chats')).map(([, config]) => (config?.params as { cursor?: string }).cursor))
      .toEqual([undefined, 'old membership', undefined, 'new membership']);
  });

  it.each(['midnight', 'visibility'])('renews the local activity cutoff on %s', async trigger => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date(2026, 9, 24, 23, 59, 59));
      const yesterday = { ...row('old', 'kb1', 'old'), updatedAt: new Date().toISOString() };
      answerChats([yesterday]);
      const { result, unmount } = renderHook(() => useAllChats({
        ...base, filters: { ...base.filters, activity: 'today' }, currentKb: null, liveChats: [],
      }));
      await act(async () => {});
      expect(ids(result.current.chats)).toEqual(['old']);
      if (trigger === 'midnight') await act(() => vi.advanceTimersByTimeAsync(1000));
      else {
        vi.setSystemTime(new Date(2026, 9, 25, 9));
        await act(async () => { document.dispatchEvent(new Event('visibilitychange')); });
      }
      expect(chatReads()).toBe(2);
      expect((mockedGet.mock.calls.at(-1)?.[1]?.params as { since: string }).since).toBe(new Date(2026, 9, 25).toISOString());
      expect(result.current.chats).toEqual([]);
      unmount();
    } finally { vi.useRealTimers(); }
  });

  it('keeps the list it has when an explicit refresh fails', async () => {
    const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
    await waitFor(() => expect(ids(result.current.chats)).toEqual(['a', 'b']));
    mockedGet.mockRejectedValueOnce(new Error('offline'));
    await act(() => result.current.refresh());
    expect(result.current.status).toBe('error');
    expect(ids(result.current.chats)).toEqual(['a', 'b']);
  });

  // ORACLE: the API contract — PUT /api/chats/{id}/pin pins, DELETE lets go —
  // and the list shows the pin before the request has answered.
  describe('pinning', () => {
    const mockedPut = vi.mocked(axios.put);
    const mockedDelete = vi.mocked(axios.delete);
    const pinOf = (chats: ChatListEntry[], id: string) => chats.find(c => c.id === id)?.pinnedAt ?? null;

    it('pins at once, with PUT', async () => {
      mockedPut.mockResolvedValue({ data: null });
      const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
      await waitFor(() => expect(ids(result.current.chats)).toEqual(['a', 'b']));

      await act(() => result.current.setPinned('b', true));

      expect(pinOf(result.current.chats, 'b')).not.toBeNull();
      expect(pinOf(result.current.chats, 'a')).toBeNull();
      expect(String(mockedPut.mock.calls[0][0])).toMatch(/\/api\/chats\/b\/pin$/);
      expect(onPinError).not.toHaveBeenCalled();
    });

    // ORACLE: the order of events — a list read before the pin answers after
    // it. It must not put the chat back as unpinned, and the list is read anew.
    it('drops a read that was on its way when a pin started', async () => {
      mockedPut.mockResolvedValue({ data: null });
      const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
      await waitFor(() => expect(ids(result.current.chats)).toEqual(['a', 'b']));

      let answerStale: (value: { data: unknown }) => void = () => {};
      mockedGet.mockImplementationOnce(() => new Promise((resolve) => { answerStale = resolve; }));
      act(() => { void result.current.refresh(); });
      const reads = chatReads();
      // What the server answers once the pin is saved.
      answerChats([row('a', 'kb1', 'one'), { ...row('b', 'kb2', 'two'), pinnedAt: '2026-08-20T00:00:00Z' }]);
      await act(() => result.current.setPinned('b', true));
      await act(async () => { answerStale({ data: [row('a', 'kb1', 'one'), row('b', 'kb2', 'two')] }); });

      expect(pinOf(result.current.chats, 'b')).not.toBeNull();
      await waitFor(() => expect(chatReads()).toBe(reads + 1));
      expect(pinOf(result.current.chats, 'b')).not.toBeNull();
    });

    it('unpins with DELETE', async () => {
      answerChats([{ ...row('a', 'kb1', 'pinned'), pinnedAt: '2026-08-01T00:00:00Z' }]);
      mockedDelete.mockResolvedValue({ data: null });
      const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
      await waitFor(() => expect(pinOf(result.current.chats, 'a')).not.toBeNull());

      await act(() => result.current.setPinned('a', false));

      expect(pinOf(result.current.chats, 'a')).toBeNull();
      expect(String(mockedDelete.mock.calls[0][0])).toMatch(/\/api\/chats\/a\/pin$/);
    });

    // ORACLE: the order handed in — the first id is place 1 — and the API
    // contract: the body is the whole order.
    it('saves the order of the pinned chats and shows it at once', async () => {
      answerChats([
        { ...row('a', 'kb1', 'one'), pinnedAt: '2026-08-01T00:00:00Z' },
        { ...row('b', 'kb2', 'two'), pinnedAt: '2026-08-02T00:00:00Z' },
        row('c', 'kb2', 'not pinned'),
      ]);
      mockedPut.mockResolvedValue({ data: null });
      const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
      await waitFor(() => expect(ids(result.current.chats)).toEqual(['a', 'b', 'c']));

      await act(() => result.current.setPinnedOrder(['b', 'a']));

      const place = Object.fromEntries(result.current.chats.map(c => [c.id, c.pinPosition ?? null]));
      expect(place).toEqual({ a: 2, b: 1, c: null });
      expect(String(mockedPut.mock.calls[0][0])).toMatch(/\/api\/chats\/pin-order$/);
      expect(mockedPut.mock.calls[0][1]).toEqual({ chatIds: ['b', 'a'] });
    });

    it('reads the stored order again and reports it when the save is refused', async () => {
      mockedPut.mockRejectedValue(new Error('offline'));
      const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
      await waitFor(() => expect(chatReads()).toBe(1));

      await act(() => result.current.setPinnedOrder(['b', 'a']));

      expect(onPinOrderError).toHaveBeenCalledTimes(1);
      await waitFor(() => expect(chatReads()).toBe(2));
    });

    it('puts the pin back and reports it when the request is refused', async () => {
      mockedPut.mockRejectedValue(new Error('offline'));
      const { result } = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
      await waitFor(() => expect(ids(result.current.chats)).toEqual(['a', 'b']));

      await act(() => result.current.setPinned('b', true));

      expect(pinOf(result.current.chats, 'b')).toBeNull();
      expect(onPinError).toHaveBeenCalledExactlyOnceWith(true);
    });
  });

  // ORACLE: the API contract of /api/chat-sections and of a pin with a
  // sectionId; the fixture rows for what moves.
  describe('sections', () => {
    const mockedPut = vi.mocked(axios.put);
    const mockedPost = vi.mocked(axios.post);
    const mockedPatch = vi.mocked(axios.patch);
    const mockedDelete = vi.mocked(axios.delete);
    const work = { id: 's1', name: 'Arbeit', createdAt: '2026-08-01T00:00:00Z' };
    const start = async () => {
      const hook = renderHook(() => useAllChats({ ...base, liveChats: [], currentKb: null }));
      await waitFor(() => expect(ids(hook.result.current.chats)).toEqual(['a', 'b']));
      return hook.result;
    };

    it('reads the user\'s sections', async () => {
      sectionRows = [work];
      const result = await start();
      await waitFor(() => expect(result.current.sections).toEqual([work]));
    });

    it('creates, renames and deletes one', async () => {
      mockedPost.mockResolvedValue({ data: work });
      mockedPatch.mockResolvedValue({ data: null });
      mockedDelete.mockResolvedValue({ data: null });
      const result = await start();

      await act(async () => { expect(await result.current.createSection('Arbeit')).toEqual(work); });
      expect(mockedPost.mock.calls[0][1]).toEqual({ name: 'Arbeit' });
      expect(result.current.sections).toEqual([work]);

      await act(async () => { await result.current.renameSection('s1', 'Beruf'); });
      expect(String(mockedPatch.mock.calls[0][0])).toMatch(/\/api\/chat-sections\/s1$/);
      expect(result.current.sections[0].name).toBe('Beruf');

      await act(async () => { await result.current.deleteSection('s1'); });
      expect(result.current.sections).toEqual([]);
    });

    it('keeps the sections and reports it when a write is refused', async () => {
      mockedPost.mockRejectedValue(new Error('offline'));
      const result = await start();
      await act(async () => { expect(await result.current.createSection('Arbeit')).toBeNull(); });
      expect(result.current.sections).toEqual([]);
      expect(onSectionError).toHaveBeenCalledExactlyOnceWith('create');
    });

    it('files a chat in a section, and lets a deleted section\'s chats go', async () => {
      sectionRows = [work];
      mockedPut.mockResolvedValue({ data: null });
      mockedDelete.mockResolvedValue({ data: null });
      const result = await start();
      const chat = (id: string) => result.current.chats.find(c => c.id === id);

      await act(() => result.current.setPinned('a', true, 's1'));
      expect(mockedPut.mock.calls[0][1]).toEqual({ sectionId: 's1' });
      expect(chat('a')).toMatchObject({ sectionId: 's1' });
      expect(chat('a')?.pinnedAt).toBeTruthy();

      await act(async () => { await result.current.deleteSection('s1'); });
      expect(chat('a')).toMatchObject({ pinnedAt: null, sectionId: null, pinPosition: null });
    });

    // ORACLE: the API — PUT /api/chat-sections/order takes all ids, front to back.
    it('orders the sections at once and saves the order', async () => {
      const home = { id: 's2', name: 'Privat', createdAt: '2026-08-02T00:00:00Z' };
      sectionRows = [work, home];
      mockedPut.mockResolvedValue({ data: null });
      const result = await start();
      await waitFor(() => expect(result.current.sections).toHaveLength(2));

      await act(() => result.current.setSectionOrder(['s2', 's1']));
      expect(String(mockedPut.mock.calls[0][0])).toMatch(/\/api\/chat-sections\/order$/);
      expect(mockedPut.mock.calls[0][1]).toEqual({ sectionIds: ['s2', 's1'] });
      expect(result.current.sections.map(s => s.id)).toEqual(['s2', 's1']);
    });

    it('reads the sections again when the order is refused', async () => {
      const home = { id: 's2', name: 'Privat', createdAt: '2026-08-02T00:00:00Z' };
      sectionRows = [work, home];
      mockedPut.mockRejectedValue(new Error('offline'));
      const result = await start();
      await waitFor(() => expect(result.current.sections).toHaveLength(2));

      await act(() => result.current.setSectionOrder(['s2', 's1']));
      expect(onPinOrderError).toHaveBeenCalledTimes(1);
      expect(result.current.sections.map(s => s.id)).toEqual(['s1', 's2']);
    });

    // ORACLE: the API — the pin is saved first, then the section's order
    // (the server orders only chats that are in the section).
    it('files a chat at a place: pins it, then saves the section\'s order', async () => {
      sectionRows = [work];
      answerChats([
        { ...row('a', 'kb1', 'filed'), pinnedAt: '2026-08-01T00:00:00Z', sectionId: 's1', pinPosition: 1 },
        row('b', 'kb2', 'loose'),
      ]);
      mockedPut.mockResolvedValue({ data: null });
      const result = await start();

      await act(() => result.current.fileAt('b', 's1', ['b', 'a']));
      expect(mockedPut.mock.calls.map(c => String(c[0]).replace(/^.*\/api/, ''))).toEqual(['/chats/b/pin', '/chats/pin-order']);
      expect(mockedPut.mock.calls[1][1]).toEqual({ chatIds: ['b', 'a'], sectionId: 's1' });
      const placed = Object.fromEntries(result.current.chats.map(c => [c.id, [c.sectionId, c.pinPosition]]));
      expect(placed).toEqual({ a: ['s1', 2], b: ['s1', 1] });
    });

    it('saves no order when the pin is refused, and puts the chat back', async () => {
      sectionRows = [work];
      answerChats([row('a', 'kb1', 'other'), row('b', 'kb2', 'loose')]);
      mockedPut.mockRejectedValue(new Error('offline'));
      const result = await start();

      await act(() => result.current.fileAt('b', 's1', ['b']));
      expect(mockedPut).toHaveBeenCalledTimes(1);
      expect(result.current.chats.find(c => c.id === 'b')).toMatchObject({ pinnedAt: null, sectionId: null });
    });

    it('orders one section and leaves the pinned chats of another alone', async () => {
      answerChats([
        { ...row('a', 'kb1', 'filed'), pinnedAt: '2026-08-01T00:00:00Z', sectionId: 's1' },
        { ...row('b', 'kb2', 'pinned'), pinnedAt: '2026-08-02T00:00:00Z', pinPosition: 4 },
      ]);
      mockedPut.mockResolvedValue({ data: null });
      const result = await start();

      await act(() => result.current.setPinnedOrder(['a'], 's1'));

      expect(mockedPut.mock.calls[0][1]).toEqual({ chatIds: ['a'], sectionId: 's1' });
      const place = Object.fromEntries(result.current.chats.map(c => [c.id, c.pinPosition ?? null]));
      expect(place).toEqual({ a: 1, b: 4 });
    });
  });
});

describe('paged queries', () => {
  it('restarts on a filter/sort change, ignores a stale next page and groups without fetching', async () => {
    let answerOld!: (value: { data: unknown }) => void;
    const old = new Promise<{ data: unknown }>(resolve => { answerOld = resolve; });
    mockedGet.mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      const params = config?.params as { cursor?: string; section?: string };
      if (params.cursor) return old;
      const title = params.section ? 'filtered' : 'first';
      return { data: { chats: [{ ...row(title, 'kb1', title), updatedAt: new Date().toISOString() }], kept: [], nextCursor: 'opaque' } };
    });
    const { result, rerender } = renderHook(({ filters }) => useAllChats({
      ...base, liveChats: [], currentKb: null, openTopicId: 'kb1', filters,
    }), { initialProps: { filters: DEFAULT_HISTORY_FILTERS } });
    await waitFor(() => expect(ids(result.current.chats)).toEqual(['first']));
    act(() => result.current.loadMore());
    const filters = { ...DEFAULT_HISTORY_FILTERS, topic: 'open', section: 'my-topics', sortBy: 'created', activity: 'week' } as const;
    rerender({ filters });
    const now = new Date();
    const since = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 6).toISOString();
    await waitFor(() => expect(result.current.status).toBe('ready'));
    expect(mockedGet.mock.calls.at(-1)?.[1]?.params).toEqual({ kbId: 'kb1', section: 'my-topics', since, sort: 'created', limit: 20 });
    expect(ids(result.current.chats)).toEqual(['filtered']);
    const before = result.current.chats;
    await act(async () => answerOld({ data: { chats: [row('stale', 'kb1', 'stale')], nextCursor: null } }));
    expect(result.current.chats).toBe(before);
    rerender({ filters: { ...filters, groupBy: 'topic' } });
    expect(chatReads()).toBe(3);
  });

  it('unpinned and live chats respect the cursor boundary and displace rows without losing them', async () => {
    const rows = Array.from({ length: 40 }, (_, i) => row(String(80 - i), 'kb2', 'plain'));
    const pins = ['90', '10'].map(id => ({ ...row(id, 'kb2', 'kept'), pinnedAt: '2026-09-01T00:00:00Z' }));
    mockedGet.mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      if ((config?.params as { cursor?: string }).cursor) return { data: { chats: rows.slice(20), nextCursor: null } };
      return { data: { chats: rows.slice(0, 20), kept: pins, nextCursor: 'page-two' } };
    });
    vi.mocked(axios.delete).mockResolvedValue({});
    const liveChats = [live('99', 'kb1', 'new chat'), ...rows.map(c => ({ ...c, kbId: 'kb1', id: '0' + c.id }))];
    const { result } = renderHook(() => useAllChats({ ...base, liveChats, currentKb: kb1 }));
    await waitFor(() => expect(result.current.status).toBe('ready'));
    await act(() => result.current.setPinned('90', false));
    await act(() => result.current.setPinned('10', false));
    expect(result.current.chats.map(c => c.id)).toEqual(['99', '90', ...rows.slice(0, 18).map(c => c.id)]);
    await act(async () => result.current.loadMore());
    expect(result.current.chats.map(c => c.id)).toEqual(['99', '90', ...rows.slice(0, 38).map(c => c.id)]);
    expect(result.current.hasMore).toBe(true);
    await act(async () => result.current.loadMore());
    expect(result.current.chats.map(c => c.id)).toContain(rows[39].id);
    expect(chatReads()).toBe(2);
  });
});
