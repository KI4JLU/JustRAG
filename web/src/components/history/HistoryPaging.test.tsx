import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { Button } from '@ki4jlu/design-system';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useChatHistory } from '../../contexts/ChatHistoryContext';
import { translations } from '../../i18n/translations';
import { HISTORY_FILTERS_KEY } from '../../hooks/useHistoryFilters';
import type { ChatListEntry } from '../../types';
import { ChatHistoryStore, type ChatHistoryHost } from './ChatHistoryStore';
import { HistoryPanel } from './HistoryPanel';
import { splitLeadingEmoji } from './leadingEmoji';

vi.mock('axios');
vi.mock('./leadingEmoji', { spy: true });
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: string) => key }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ error: vi.fn() }) }));
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm: vi.fn() }) }));

const host: ChatHistoryHost = {
  activeChatId: null, openTopicId: null, openTopicPending: false, sectionOf: () => 'my-topics',
  openChat: vi.fn(), deleteChats: vi.fn(), renameChat: vi.fn(), newChat: null, newTopic: null,
};
const rows: ChatListEntry[] = Array.from({ length: 60 }, (_, i) => {
  const date = new Date(Date.UTC(2026, 8, 1, 12, 0, 60 - i)).toISOString();
  return { id: String(i), kbId: 'kb', userId: 'u', kbName: 'Topic', kbRole: 'owner', kbVisibility: 'private',
    title: `Chat ${i + 1}`, createdAt: date, updatedAt: date };
});
const kept = { ...rows[0], id: 'kept', title: 'Pinned chat', pinnedAt: rows[0].createdAt };
const page = (offset: number) => ({
  chats: rows.slice(offset, offset + 20), ...(offset === 0 && { kept: [kept] }),
  nextCursor: offset < 40 ? `next/${offset + 20}` : null,
});
const titles = () => screen.queryAllByTestId('history-item-title').map(el => el.textContent);
const cursorOf = (params: unknown) => (params as { cursor?: string } | undefined)?.cursor;
const requests = () => vi.mocked(axios.get).mock.calls.filter(([url]) => url.endsWith('/api/chats')).map(([, config]) => config?.params);
function MutationControls() {
  const { renameChat, deleteChats } = useChatHistory();
  return <><Button onClick={() => renameChat('0', rows[0].title)}>Rename first</Button>
    <Button onClick={() => void deleteChats(['0', '1'])}>Delete first two</Button></>;
}
function mount() {
  render(<ChatHistoryStore host={host} liveChats={[]} topicRevision={0} currentKb={null} subscribedKey=""><MutationControls /><HistoryPanel /></ChatHistoryStore>);
}

const more = () => fireEvent.click(screen.getByRole('button', { name: 'historyLoadMore' }));
beforeEach(() => {
  vi.clearAllMocks();
  const storage = new Map<string, string>();
  vi.stubGlobal('localStorage', { getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => storage.set(k, v) });
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(() => vi.unstubAllGlobals());

describe('paged sidebar history', () => {
  it('mounts 20 plain rows per page and keeps the first page’s pinned chats', async () => {
    vi.mocked(axios.get).mockImplementation(async (url, config) => ({
      data: url.endsWith('/chat-sections') ? [] : page(Number(cursorOf(config?.params)?.split('/')[1] ?? 0)),
    }));
    mount();
    for (const count of [20, 40, 60]) {
      await waitFor(() => expect(titles()).toEqual([kept.title, ...rows.slice(0, count).map(c => c.title)]));
      if (count < 60) await act(async () => { more(); });
    }
    expect(requests()).toEqual([
      { limit: 20, sort: 'activity' },
      { limit: 20, sort: 'activity', cursor: 'next/20' },
      { limit: 20, sort: 'activity', cursor: 'next/40' },
    ]);
    expect(screen.queryByRole('button', { name: 'historyLoadMore' })).toBeNull();

    // splitLeadingEmoji runs inside each HistoryRow render. Renaming a chat
    // on page three should render only that row and preserve all three pages.
    const renamed = 'Renamed chat';
    vi.mocked(host.renameChat).mockResolvedValueOnce({ status: 'renamed', title: renamed });
    await userEvent.click(screen.getByRole('button', { name: 'chatActions Chat 60' }));
    vi.mocked(splitLeadingEmoji).mockClear();
    await userEvent.click(await screen.findByRole('menuitem', { name: 'renameChat' }));
    await screen.findByText(renamed);
    expect(splitLeadingEmoji).toHaveBeenCalledExactlyOnceWith(renamed);
    expect(requests()).toHaveLength(3);
    expect(titles()).toEqual([kept.title, ...rows.slice(0, 59).map(c => c.title), renamed]);
  });

  it('files a first-page kept row with a section and null pin date outside plain pagination', async () => {
    const section = { id: 'work', name: 'Work', createdAt: rows[0].createdAt };
    const filed = { ...rows[0], kbId: 'another-topic', id: 'filed', sectionId: section.id, pinnedAt: null, title: 'Filed chat' };
    vi.mocked(axios.get).mockImplementation(async url => ({
      data: url.endsWith('/chat-sections') ? [section] : { ...page(0), kept: [filed] },
    }));
    mount();
    await waitFor(() => expect(titles()).toEqual([filed.title, ...rows.slice(0, 20).map(c => c.title)]));
    await userEvent.click(screen.getByRole('button', { name: section.name }));
    expect(titles()).toEqual(rows.slice(0, 20).map(c => c.title));
  });

  it.each([null, 'Saved title'])('preserves the in-flight next page after a rename resolves to %s', async saved => {
    let finish!: (value: { data: ReturnType<typeof page> }) => void;
    const pending = new Promise<{ data: ReturnType<typeof page> }>(resolve => { finish = resolve; });
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      return cursorOf(config?.params) ? pending : { data: page(0) };
    });
    vi.mocked(host.renameChat).mockResolvedValueOnce(saved === null ? { status: 'cancelled' } : { status: 'renamed', title: saved });
    mount();
    await screen.findByText('Chat 20');
    more();
    const signal = vi.mocked(axios.get).mock.calls.at(-1)?.[1]?.signal;
    await act(async () => { fireEvent.click(screen.getByText('Rename first')); });
    expect(signal?.aborted).toBe(false);
    expect(requests().map(cursorOf)).toEqual([undefined, 'next/20']);
    // A row can move across a keyset boundary during paging. This pending
    // response contains the pre-rename copy of the same id.
    await act(async () => { finish({ data: { ...page(20), chats: [rows[0], ...rows.slice(20, 39)] } }); });
    expect(titles()).toEqual([kept.title, saved ?? rows[0].title, ...rows.slice(1, 39).map(c => c.title)]);
  });

  it('removes only successful deletes and refills from the tail at the loaded depth', async () => {
    let failTail = true;
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      const offset = Number(cursorOf(config?.params)?.split('/')[1] ?? 0);
      if (offset === 40 && failTail) { failTail = false; throw new Error('offline'); }
      return { data: page(offset) };
    });
    vi.mocked(host.deleteChats).mockImplementationOnce(async (ids, pending) => { pending(ids); return ['0']; });
    mount();
    await screen.findByText('Chat 20');
    more();
    await screen.findByText('Chat 40');
    fireEvent.click(screen.getByText('Delete first two'));
    fireEvent.click(await screen.findByRole('button', { name: 'historyRetry' }));
    await screen.findByText('Chat 41');
    expect(titles()).toEqual([kept.title, ...rows.slice(1, 41).map(c => c.title)]);
    expect(requests().map(cursorOf)).toEqual([undefined, 'next/20', 'next/40', 'next/40']);
    more();
    await screen.findByText('Chat 60');
    expect(requests()).toHaveLength(4);
  });

  it.each([false, true])('shows an empty result only after page one succeeds (filtered=%s)', async filtered => {
    if (filtered) localStorage.setItem(HISTORY_FILTERS_KEY, JSON.stringify({ section: 'discover' }));
    let failPage!: (err: Error) => void;
    const pending = new Promise<never>((_, reject) => { failPage = reject; });
    let attempts = 0;
    vi.mocked(axios.get).mockImplementation(async url => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      if (++attempts === 1) return pending;
      return { data: { chats: [], kept: [], nextCursor: null } };
    });
    mount();
    expect(screen.getByRole('status', { name: 'historyLoading' })).toBeInTheDocument();
    expect(screen.queryByText('noHistory')).toBeNull();
    await act(async () => { failPage(new Error('offline')); });
    expect(screen.queryByText('noHistory')).toBeNull();
    expect(screen.getByText('historyLoadError')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'historyRetry' }));
    await screen.findByText(filtered ? 'historyFilterEmpty' : 'noHistory');
    expect(requests().map(cursorOf)).toEqual([undefined, undefined]);
  });

  it('retries the failed page at its cursor and keeps loaded rows visible', async () => {
    let failPage!: (err: Error) => void;
    const next = new Promise<never>((_, reject) => { failPage = reject; });
    let attempts = 0;
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      if (!cursorOf(config?.params)) return { data: page(0) };
      if (++attempts === 1) return next;
      return { data: page(20) };
    });
    mount();
    await screen.findByText('Chat 20');
    act(() => { more(); });
    expect(screen.getByRole('status', { name: 'historyLoading' })).toBeInTheDocument();
    await act(async () => { failPage(new Error('offline')); });
    expect(screen.getByText('historyLoadMoreError')).toBeInTheDocument();
    expect(translations.historyLoadMoreError).toEqual({ de: 'Weitere Chats konnten nicht geladen werden.', en: 'Could not load more chats.' });
    expect(titles()).toHaveLength(21);
    fireEvent.click(screen.getByRole('button', { name: 'historyRetry' }));
    await screen.findByText('Chat 40');
    expect(requests().map(cursorOf)).toEqual([undefined, 'next/20', 'next/20']);
  });
});
