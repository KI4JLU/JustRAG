import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { Button } from '@ki4jlu/design-system';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ChatTurnContext } from '../../chatTurns/context';
import { ChatTurnStore } from '../../chatTurns/store';
import { useChatHistory } from '../../contexts/ChatHistoryContext';
import { translations } from '../../i18n/translations';
import { HISTORY_FILTERS_KEY } from '../../hooks/useHistoryFilters';
import type { ChatListEntry } from '../../types';
import { ChatHistoryStore, type ChatHistoryHost } from './ChatHistoryStore';
import { HistoryPanel } from './HistoryPanel';
import { HistoryPreview } from './HistoryRow';
import { createComposerDraft, draftKeyFor } from '../../hooks/composerDraft';
import { ComposerDraftsProvider } from '../../contexts/ComposerDraftsContext';
import { chatHistoryItem } from './historyItems';
import { splitLeadingEmoji } from './leadingEmoji';

const { authFetch, toastError } = vi.hoisted(() => ({ authFetch: vi.fn<typeof fetch>(), toastError: vi.fn() }));
vi.mock('axios');
vi.mock('../../api', () => ({ authFetch, API_BASE_URL: '' }));
vi.mock('./leadingEmoji', { spy: true });
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ language: 'en', t: (key: string) => key }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ error: toastError }) }));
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
function mount(turns: ChatTurnStore | null = null) {
  render(<ChatTurnContext.Provider value={turns}>
    <ChatHistoryStore host={host} liveChats={[]} topicRevision={0} currentKb={null} joinedKey=""><MutationControls /><HistoryPanel /></ChatHistoryStore>
  </ChatTurnContext.Provider>);
}

const more = () => fireEvent.click(screen.getByRole('button', { name: 'historyLoadMore' }));
beforeEach(() => {
  vi.clearAllMocks();
  authFetch.mockReset();
  const storage = new Map<string, string>();
  vi.stubGlobal('localStorage', { getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => storage.set(k, v) });
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
});
afterEach(() => vi.unstubAllGlobals());

/** The row's state glyph (in place of its icon) and the description it gives the title. */
function marker(row: HTMLElement): [string | null, string] {
  const status = row.querySelector('[data-slot=sidebar-card-icon]')?.getAttribute('data-status') ?? null;
  const title = within(row).getByTestId('history-item-title');
  const id = title.getAttribute('aria-describedby');
  return [status, id ? document.getElementById(id)?.textContent ?? '' : ''];
}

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

  it('coalesces reconnects during pagination and refreshes the depth that just settled', async () => {
    const turns = new ChatTurnStore();
    let finishPage!: (value: { data: ReturnType<typeof page> }) => void;
    const pending = new Promise<{ data: ReturnType<typeof page> }>(resolve => { finishPage = resolve; });
    let requestsStarted = 0;
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      requestsStarted++;
      const cursor = cursorOf(config?.params);
      if (requestsStarted === 2) return pending;
      const response = page(cursor ? 20 : 0);
      if (!cursor && requestsStarted > 2) response.chats[0] = { ...rows[0], title: 'Updated while offline' };
      return { data: response };
    });
    mount(turns);
    await screen.findByText('Chat 20');
    more();
    const signal = vi.mocked(axios.get).mock.calls.at(-1)?.[1]?.signal;
    act(() => {
      turns.notificationStreamOpened();
      turns.notificationStreamOpened();
    });
    expect(signal?.aborted).toBe(false);
    expect(requests().map(cursorOf)).toEqual([undefined, 'next/20']);
    await act(async () => finishPage({ data: page(20) }));
    expect(await screen.findByText('Updated while offline')).toBeVisible();
    expect(screen.getByText('Chat 40')).toBeVisible();
    expect(requests().map(cursorOf)).toEqual([undefined, 'next/20', undefined, 'next/20']);
  });

  it('loads the next page asked for during a background refresh once that settles', async () => {
    const turns = new ChatTurnStore();
    let finishRefresh!: (value: { data: ReturnType<typeof page> }) => void;
    const pending = new Promise<{ data: ReturnType<typeof page> }>(resolve => { finishRefresh = resolve; });
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      if (requests().length === 2) return pending;
      return { data: page(cursorOf(config?.params) ? 20 : 0) };
    });
    mount(turns);
    await screen.findByText('Chat 20');
    act(() => turns.notificationStreamOpened());
    more();
    expect(requests()).toHaveLength(2);
    await act(async () => finishRefresh({ data: page(0) }));
    expect(await screen.findByText('Chat 40')).toBeVisible();
    expect(requests().map(cursorOf)).toEqual([undefined, undefined, 'next/20']);
  });

  it('keeps the loaded list without an error when a background refresh fails', async () => {
    const turns = new ChatTurnStore();
    vi.mocked(axios.get).mockImplementation(async url => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      if (requests().length === 2) throw new Error('offline');
      return { data: page(0) };
    });
    mount(turns);
    await screen.findByText('Chat 20');
    await act(async () => turns.notificationStreamOpened());
    expect(requests()).toHaveLength(2);
    expect(screen.getByText('Chat 20')).toBeVisible();
    expect(screen.queryByText('historyLoadError')).toBeNull();
    expect(screen.getByRole('button', { name: 'historyLoadMore' })).toBeVisible();
  });

  it('uses the server title and activity order at admission and settlement of a detached send', async () => {
    const turns = new ChatTurnStore();
    let serverRows = [rows[0], rows[1], rows[2]];
    vi.mocked(axios.get).mockImplementation(async url => ({
      data: url.endsWith('/chat-sections') ? [] : { chats: serverRows, nextCursor: null },
    }));
    mount(turns);
    await screen.findByText(rows[2].title);
    expect(titles()).toEqual(serverRows.map(row => row.title));

    let writer!: ReadableStreamDefaultController<Uint8Array>;
    const stream = new ReadableStream<Uint8Array>({ start(controller) { writer = controller; } });
    const write = (raw: string) => writer.enqueue(new TextEncoder().encode(raw));
    const admitted = { ...rows[2], title: 'Title assigned by the server', updatedAt: '2026-09-01T12:05:00Z' };
    serverRows = [admitted, rows[0], rows[1]];
    act(() => {
      turns.accept(admitted.id, 'turn', new Response(stream), new AbortController(), { answer: { role: 'ai', content: '' } });
    });
    await screen.findByText(admitted.title);
    expect(titles()).toEqual([admitted.title, rows[0].title, rows[1].title]);

    const settled = { ...admitted, title: 'Final server title', updatedAt: '2026-09-01T12:07:00Z' };
    const concurrent = { ...rows[1], updatedAt: '2026-09-01T12:06:00Z' };
    serverRows = [settled, concurrent, rows[0]];
    await act(async () => {
      write(`event: admitted\ndata: {"chatId":"${admitted.id}","turnId":"turn","questionMessageId":"q","answerMessageId":"a"}\n\n`);
      write('event: terminal\ndata: {"status":"finished","completionRevision":1}\n\ndata: [DONE]\n\n');
      writer.close();
    });
    expect(await screen.findByText(settled.title)).toBeVisible();
    expect(titles()).toEqual([settled.title, concurrent.title, rows[0].title]);
    expect(requests()).toHaveLength(3);
  });

  it('updates only the targeted row as a turn settles and is read in a 100-chat history', async () => {
    const turns = new ChatTurnStore();
    const longHistory = Array.from({ length: 100 }, (_, i) => ({
      ...rows[0], id: String(i), title: `History ${i + 1}`,
      updatedAt: new Date(Date.UTC(2026, 8, 1, 0, 0, 100 - i)).toISOString(),
    }));
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      const offset = Number(cursorOf(config?.params) ?? 0);
      return { data: { chats: longHistory.slice(offset, offset + 20), nextCursor: offset < 80 ? String(offset + 20) : null } };
    });
    mount(turns);
    for (const count of [20, 40, 60, 80, 100]) {
      await screen.findByText(`History ${count}`);
      if (count < 100) more();
    }
    const row = screen.getByText('History 51').closest('li')!;
    const event = { chatId: '50', kbId: 'kb', turn: { id: 'turn', status: 'running' as const, reason: null, revision: 0 }, unread: false };
    vi.mocked(splitLeadingEmoji).mockClear();
    act(() => turns.receive(event));
    expect(marker(row)).toEqual(['running', 'chatTurnRunning']);
    expect(vi.mocked(splitLeadingEmoji)).toHaveBeenCalledExactlyOnceWith('History 51');
    act(() => turns.receive({ ...event, turn: { ...event.turn, status: 'finished', revision: 1 }, unread: true }));
    expect(marker(row)).toEqual(['unread', 'chatTurnUnread']);
    const nextTurn = { id: 'next-turn', status: 'running' as const, reason: null, revision: 1 };
    act(() => turns.receive({ ...event, turn: nextTurn, unread: true }));
    act(() => turns.receive({ ...event, turn: { ...nextTurn, status: 'failed', reason: 'interrupted', revision: 2 }, unread: true }));
    expect(marker(row)).toEqual(['failed', 'chatTurnFailedUnread']);
    act(() => turns.receive({ ...event, turn: { ...nextTurn, status: 'failed', reason: 'interrupted', revision: 2 }, unread: true, manualUnread: true }));
    expect(marker(row)).toEqual(['unread', 'chatMarkedUnread']);
    act(() => turns.receive({ ...event, turn: { ...nextTurn, status: 'failed', reason: 'interrupted', revision: 2 }, unread: false }));
    // A read chat shows its icon again: nothing is left to report.
    expect(marker(row)).toEqual([null, '']);
    // An agent's open question stays on the row after the chat was read.
    const paused = { id: 'paused', status: 'finished' as const, reason: null, revision: 3, approvalPending: true };
    act(() => turns.receive({ ...event, turn: paused, unread: false }));
    expect(marker(row)).toEqual(['attention', 'chatTurnNeedsInput']);
    act(() => turns.receive({ ...event, turn: { ...paused, id: 'resumed', status: 'running', approvalPending: undefined }, unread: false }));
    expect(marker(row)).toEqual(['running', 'chatTurnRunning']);
    expect(titles()).toEqual(longHistory.map(chat => chat.title));
    expect(requests()).toHaveLength(5);
  });

  it('toggles a chat with no turns in place and applies newer read-state events from another tab', async () => {
    const turns = new ChatTurnStore();
    const legacy = { ...rows[0], turn: null, unread: false, manualUnread: false, seq: 0 };
    vi.mocked(axios.get).mockImplementation(async url => ({
      data: url.endsWith('/chat-sections') ? [] : { chats: [legacy, rows[1]], nextCursor: null },
    }));
    let finish!: (response: Response) => void;
    authFetch.mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
    mount(turns);
    const row = (await screen.findByText(legacy.title)).closest('li')!;
    const choose = async (label: string) => {
      await userEvent.click(screen.getByRole('button', { name: `chatActions ${legacy.title}` }));
      vi.mocked(splitLeadingEmoji).mockClear();
      await userEvent.click(await screen.findByRole('menuitem', { name: label }));
    };
    const dot = () => marker(row)[1] === 'chatMarkedUnread';
    await choose('markChatUnread');
    expect(dot()).toBe(true);
    expect(vi.mocked(splitLeadingEmoji)).toHaveBeenCalledExactlyOnceWith(legacy.title);
    expect(authFetch).toHaveBeenLastCalledWith('/api/chats/0/unread', expect.objectContaining({ method: 'POST' }));
    expect(authFetch.mock.lastCall?.[1]?.body).toBeUndefined();
    await act(async () => finish(new Response(null, { status: 204 })));
    authFetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await choose('markChatRead');
    expect(dot()).toBe(false);
    expect(authFetch).toHaveBeenLastCalledWith('/api/chats/0/read', expect.objectContaining({ body: '{"revision":0}' }));

    act(() => {
      const remote = { chatId: legacy.id, kbId: legacy.kbId, turn: null, unread: true, manualUnread: true };
      turns.receive({ ...remote, seq: 3 });
      turns.receive({ ...remote, seq: 2, unread: false, manualUnread: false });
    });
    expect(dot()).toBe(true);
    expect(titles()).toEqual([legacy.title, rows[1].title]);
    expect(requests()).toHaveLength(1);
  });

  it.each([false, true])('restores a row after the toggle fails (previously unread = %s)', async unread => {
    const turns = new ChatTurnStore();
    const legacy = { ...rows[0], turn: null, unread, manualUnread: unread, seq: 1 };
    vi.mocked(axios.get).mockImplementation(async url => ({
      data: url.endsWith('/chat-sections') ? [] : { chats: [legacy], nextCursor: null },
    }));
    let finish!: (response: Response) => void;
    authFetch.mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
    mount(turns);
    const row = (await screen.findByText(legacy.title)).closest('li')!;
    const dot = () => marker(row)[1] === 'chatMarkedUnread';
    await userEvent.click(screen.getByRole('button', { name: `chatActions ${legacy.title}` }));
    await userEvent.click(await screen.findByRole('menuitem', { name: unread ? 'markChatRead' : 'markChatUnread' }));
    expect(Boolean(dot())).toBe(!unread);
    await act(async () => finish(new Response(null, { status: 500 })));
    expect(Boolean(dot())).toBe(unread);
    expect(toastError).toHaveBeenCalledExactlyOnceWith('chatReadStateError');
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
    // Each step settles inside `act`: waiting for it by the clock ran out on a busy CI runner.
    await act(async () => { mount(); });
    await act(async () => { more(); });
    expect(screen.getByText('Chat 40')).toBeInTheDocument();
    await act(async () => { fireEvent.click(screen.getByText('Delete first two')); });
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'historyRetry' })); });
    expect(titles()).toEqual([kept.title, ...rows.slice(1, 41).map(c => c.title)]);
    expect(requests().map(cursorOf)).toEqual([undefined, 'next/20', 'next/40', 'next/40']);
    await act(async () => { more(); });
    expect(screen.getByText('Chat 60')).toBeInTheDocument();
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

  it('retries only the failed page when clicked the moment the button appears', async () => {
    let failPage!: (err: Error) => void;
    const next = new Promise<never>((_, reject) => { failPage = reject; });
    vi.mocked(axios.get).mockImplementation(async (url, config) => {
      if (url.endsWith('/chat-sections')) return { data: [] };
      if (!cursorOf(config?.params)) return { data: page(0) };
      return requests().length === 2 ? next : { data: page(20) };
    });
    await act(async () => { mount(); });
    await act(async () => { more(); });
    // A mutation observer runs right after React's commit, before its passive effects.
    const observer = new MutationObserver(() => {
      const retry = screen.queryByText('historyRetry');
      if (!retry) return;
      observer.disconnect();
      retry.click();
    });
    observer.observe(document.body, { childList: true, subtree: true });
    // Outside `act`, which would run those effects before the click.
    failPage(new Error('offline'));
    await waitFor(() => expect(requests()).toHaveLength(3));
    observer.disconnect();
    expect(requests().map(cursorOf)).toEqual([undefined, 'next/20', 'next/20']);
    await act(async () => {});
    expect(titles()).toHaveLength(41);
  });
});

it.each([
  ['stopped', null, 'chatTurnStopped'],
  ['failed', 'interrupted', 'chatTurnInterrupted'],
  ['failed', 'timeout', 'chatTurnTimeout'],
  ['failed', 'error', 'chatTurnError'],
] as const)('shows the shared answer notice in a %s %s history preview', (status, reason, notice) => {
  const item = chatHistoryItem({ ...rows[0], turn: { id: 'turn', status, reason, revision: 1 }, unread: true });
  render(<HistoryPreview item={item} overview="my-topics" open={false} />);
  expect(screen.getByText(notice)).toBeVisible();
});

it('names both the stopped answer and the unsent draft in the preview', () => {
  const item = chatHistoryItem({ ...rows[0], turn: { id: 'turn', status: 'stopped', reason: null, revision: 1 }, unread: false });
  const draft = createComposerDraft(draftKeyFor(null, 'other'));
  draft.restore(draftKeyFor(null, item.id), 'Und weiter?');
  render(<ComposerDraftsProvider value={draft}><HistoryPreview item={item} overview="my-topics" open={false} /></ComposerDraftsProvider>);
  expect(screen.getByText('chatTurnStopped · chatDraftUnsent')).toBeVisible();
});
