import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ProgressRing, SegmentedMeter } from '@ki4jlu/design-system';
import type { ReactNode } from 'react';
import { createComposerDraftStore } from '../../hooks/composerDraft';
import type { AgentContextSnapshot, ContextCompaction } from '../../hooks/useAgentContext';
import { ChatTurnStore } from '../../chatTurns/store';
import { ChatTurnContext } from '../../chatTurns/context';
import { setKbPreview, PREVIEW_ROLE_HEADER } from '../../preview/kbPreview';
import { translations } from '../../i18n/translations';
import type { ChatEntry, KnowledgeBase, Message } from '../../types';
import { AgentChatView } from './AgentChatView';
import { AgentCompactionNote } from './AgentContextIndicator';

vi.mock(import('@ki4jlu/design-system'), async importOriginal => {
  const ds = await importOriginal();
  return { ...ds, ProgressRing: vi.fn(ds.ProgressRing), SegmentedMeter: vi.fn(ds.SegmentedMeter) };
});

const { request } = vi.hoisted(() => ({ request: vi.fn<typeof fetch>() }));
vi.mock('../../api', () => ({ API_BASE_URL: '', authFetch: request }));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({
  language, t: (key: string) => translations[key as keyof typeof translations]?.[language] ?? key,
}) }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'u1', role: 'user' } }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }) }));
vi.mock('../../chatTurns/messages', () => ({ fetchChatMessages: async () => messages }));
vi.mock('../../hooks/useChat', () => ({ useChat: () => ({
  draft, activeChatId: 'chat', chatLoadStatus: 'idle', messages: answering ?? messages, messageTree: new Map(), loading: !!answering, transcriptKey: 'chat',
  handleSelectChat: vi.fn(), textareaRef: { current: null },
}) }));
vi.mock('../../hooks/useChatSuggestionPrefs', () => ({ useChatWidth: () => ['standard'], useAutoScrollEnabled: () => [false] }));
vi.mock('./ChatContentPanel', () => ({ ChatContentPanel: ({ children }: { children: ReactNode }) => children }));
vi.mock('../files/useLibraryPreview', () => ({ useLibraryPreview: () => ({}) }));
vi.mock('../history/ChatSwitchShortcut', () => ({ ChatSwitchShortcut: () => null }));
vi.mock('./MessageBubble', () => ({ default: ({ message, isStreaming, literalBrackets }: { message: Message; isStreaming?: boolean; literalBrackets?: boolean }) =>
  <p data-testid={`bubble-${message.id}`} data-streaming={isStreaming ? 'true' : undefined} data-literal={literalBrackets ? 'true' : undefined}>{message.content}</p> }));

const draftStore = createComposerDraftStore();
const draft = draftStore.createCursor();
const entry: ChatEntry = { id: 'chat', agentId: 'atlas', userId: 'u', kbId: '', title: '', createdAt: '', updatedAt: '' };
const messages: Message[] = [
  { id: 'question', role: 'user', content: 'Erste Nachricht', createdAt: '2026-12-07T10:00:00Z' },
  { id: 'answer', role: 'ai', content: 'Zweite Nachricht', createdAt: '2026-12-07T10:02:00.001100Z', turnStatus: 'running' },
  { id: 'next', role: 'user', content: 'Dritte Nachricht', createdAt: '2026-12-07T10:02:00.001200Z' },
];
const card: ContextCompaction = {
  id: 'summary', at: '2026-12-07T11:00:00Z', through: messages[1].createdAt!,
  summary: '<b>Protokoll [1]</b>\n\n*Betont*', counts: { messages: 2, files: 1, sources: 2, tokensBefore: 12400, tokensAfter: 610 },
};
const initial: AgentContextSnapshot = { enabled: true, usedPercent: 62, thresholdPercent: 80,
  messageCount: 38, toolCallCount: 4, shares: { instructions: 6, history: 31, kb: 15, tools: 10, free: 38 }, compactions: [] };
let language: 'de' | 'en';
// The transcript of a turn the agent is answering; null when no turn runs.
let answering: Message[] | null;
let store: ChatTurnStore;
const refreshTopic = vi.fn();
const onJoinTopic = vi.fn(async () => undefined);
function mount(chat = entry, topics: ReadonlyMap<string, KnowledgeBase> = new Map(), reloadTopics: () => Promise<boolean> = vi.fn(async () => true)) {
  return render(<ChatTurnContext.Provider value={store}>
    <AgentChatView draftStore={draftStore} agent={{ id: 'atlas', name: 'Atlas' }} entry={chat} topics={topics}
      topicsStatus="loaded" reloadTopics={reloadTopics} onJoinTopic={onJoinTopic} refreshTopic={refreshTopic} resolveTopic={async () => null} onEntry={vi.fn()} onBranch={vi.fn()} onNewChat={vi.fn()} />
  </ChatTurnContext.Provider>);
}
const action = () => screen.getByRole('button', { name: 'Jetzt zusammenfassen' });
const open = async () => fireEvent.click(await screen.findByRole('button', { name: /Kontext: .* % belegt/ }));
const note = 'Fasse ältere Nachrichten zusammen, damit der Chat weiterlaufen kann …';
beforeEach(() => {
  language = 'de';
  answering = null;
  store = new ChatTurnStore();
  request.mockReset();
  refreshTopic.mockClear();
  onJoinTopic.mockClear();
  vi.mocked(ProgressRing).mockClear();
  vi.mocked(SegmentedMeter).mockClear();
});
afterEach(() => store.disconnect());

describe('agent chat context', () => {
  it.each([[true, 29], [true, 30], [false, 81]] as const)('hides the ring when enabled=%s and used=%d', async (enabled, usedPercent) => {
    request.mockResolvedValue(Response.json({ ...initial, enabled, usedPercent }));
    mount();
    await waitFor(() => expect(screen.queryByLabelText(translations.loading.de)).not.toBeInTheDocument());
    expect(screen.queryByRole('button', { name: /^Kontext:/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
  });

  it.each([[31, 80, 'default'], [72, 73, 'default'], [73, 73, 'warning'], [81, 80, 'warning']] as const)(
    'shows %i percent with a threshold of %i and %s tone', async (usedPercent, thresholdPercent, tone) => {
      request.mockResolvedValue(Response.json({
        ...initial, usedPercent, thresholdPercent,
        shares: { ...initial.shares, history: usedPercent - 31, free: 100 - usedPercent },
      }));
      mount();
      const name = `Kontext: ${usedPercent} % belegt`;
      const trigger = await screen.findByRole('button', { name });
      expect(within(trigger).getByRole('progressbar', { name })).toHaveAttribute('aria-valuenow', String(usedPercent));
      expect(vi.mocked(ProgressRing).mock.lastCall?.[0]).toMatchObject({ tone });
      // The ring shows usage only; the threshold is marked on the meter in the popover.
      expect(vi.mocked(ProgressRing).mock.lastCall?.[0].threshold).toBeUndefined();
      fireEvent.click(trigger);
      const label = `Zusammenfassen ab ${thresholdPercent} %`;
      expect(screen.getByText(label)).toBeVisible();
      expect(vi.mocked(SegmentedMeter).mock.lastCall?.[0].threshold).toEqual({ value: thresholdPercent, label });
    },
  );

  it('opens the context breakdown from the keyboard and returns focus on Escape', async () => {
    const keyboard = userEvent.setup();
    request.mockResolvedValue(Response.json(initial));
    mount();
    const ring = await screen.findByRole('button', { name: 'Kontext: 62 % belegt' });
    ring.focus();
    await keyboard.keyboard('{Enter}');
    const panel = within(screen.getByRole('dialog', { name: 'Kontext dieses Chats' }));
    const rows = within(panel.getByRole('list')).getAllByRole('listitem');
    expect(rows).toHaveLength(5);
    for (const [label, share] of [['Anweisungen und Plugins', 6], ['Chatverlauf', 31], ['Ausschnitte aus Themen', 15], ['Ergebnisse von Werkzeugen', 10], ['Frei', 38]] as const) {
      const row = rows.find(item => within(item).queryByText(label));
      expect(row).toHaveTextContent(`${share} %`);
    }
    for (const label of ['62 % belegt', '38 Nachrichten', '4 Aufrufe', 'Zusammenfassen ab 80 %']) expect(panel.getByText(label)).toBeVisible();
    expect(panel.getByRole('img', { name: /Anweisungen und Plugins.*Frei/ })).toBeVisible();
    // The explanation waits behind the info button and does not open with the panel.
    expect(screen.queryByText(/Bei langen Chats/)).not.toBeInTheDocument();
    const info = panel.getByRole('button', { name: 'Erklärung zum Kontext' });
    await keyboard.tab();
    expect(info).toHaveFocus();
    await waitFor(() => expect(info).toHaveAccessibleDescription(/Bei langen Chats/));
    await keyboard.tab();
    expect(action()).toBeEnabled();
    await keyboard.keyboard('{Escape}');
    await waitFor(() => expect(ring).toHaveFocus());
  });

  it('keeps the zero free share and formats the full context and singular counts in English', async () => {
    language = 'en';
    request.mockResolvedValue(Response.json({
      ...initial, usedPercent: 100, messageCount: 1, toolCallCount: 1,
      shares: { ...initial.shares, history: 69, free: 0 },
    }));
    mount();
    const name = 'Context: 100% used';
    const trigger = await screen.findByRole('button', { name });
    expect(within(trigger).getByRole('progressbar', { name })).toHaveAttribute('aria-valuenow', '100');
    fireEvent.click(trigger);
    const legend = within(screen.getByRole('list'));
    expect(legend.getAllByRole('listitem')).toHaveLength(5);
    for (const text of ['Chat history', '69%', '1 message', 'Tool results', '1 call', 'Free', '0%']) {
      expect(legend.getByText(text)).toBeVisible();
    }
    expect(screen.getByText('Summarize at 80%')).toBeVisible();
  });

  it('shows saved context without a compaction action when the agent is unavailable', async () => {
    request.mockResolvedValue(Response.json({ ...initial, compactions: [card] }));
    mount({ ...entry, canSend: false, sendDisabledReason: 'agent_unavailable' });
    expect(screen.getByText('Erste Nachricht')).toBeVisible();
    expect(screen.getByText(translations.agentHistoricalReadOnly.de)).toBeVisible();
    await open();
    expect(screen.getByRole('progressbar', { name: 'Kontext: 62 % belegt' })).toHaveAttribute('aria-valuenow', '62');
    expect(screen.getByRole('list')).toHaveTextContent('Chatverlauf');
    expect(screen.queryByRole('button', { name: 'Jetzt zusammenfassen' })).toBeNull();
    expect(request.mock.calls.every(([, options]) => options?.method === 'GET')).toBe(true);
  });

  it('offers compaction when only the answer-step limit was reached', async () => {
    request.mockResolvedValue(Response.json(initial));
    mount({ ...entry, canSend: false, sendDisabledReason: 'step_limit_reached' });
    await open();
    expect(action()).toBeEnabled();
  });

  // The answer's own work log (MessageBubble → WorkLog) is the one progress line from the first second.
  it('renders the answer being written from the first second, and no second indicator', async () => {
    request.mockResolvedValue(Response.json(initial));
    answering = [messages[0], { id: 'temp-ai', role: 'ai', content: '', parentMessageId: 'question' }];
    mount();
    expect(screen.getByTestId('bubble-temp-ai')).toHaveAttribute('data-streaming', 'true');
    expect(screen.queryByTestId('agent-working')).not.toBeInTheDocument();
    expect(screen.queryByTestId('chat-status-line')).not.toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText(translations.loading.de)).not.toBeInTheDocument());
  });

  it('keeps brackets literal only until an answer of the chat cited sources', async () => {
    request.mockResolvedValue(Response.json(initial));
    answering = [messages[0], { id: 'plain', role: 'ai', content: 'Liste [1, 2, 3]', parentMessageId: 'question' }];
    const { unmount } = mount();
    expect(screen.getByTestId('bubble-plain')).toHaveAttribute('data-literal', 'true');
    unmount();
    // A later answer without its own sources: its [1][3] are stale citations of the earlier one.
    answering = [
      messages[0],
      { id: 'early', role: 'ai', content: 'Liste [1, 2, 3]', parentMessageId: 'question' },
      { id: 'cited', role: 'ai', content: 'Trocken [1]', parentMessageId: 'question', sources: [{ title: 'Wetter', url: 'https://example.org' } as never] },
      { id: 'q2', role: 'user', content: 'Und Mainz?' },
      { id: 'stale', role: 'ai', content: 'Wie in Darmstadt [1][3].', parentMessageId: 'q2' },
    ];
    mount();
    expect(screen.getByTestId('bubble-stale')).not.toHaveAttribute('data-literal');
    // An answer before the first cited one keeps its literal brackets.
    expect(screen.getByTestId('bubble-early')).toHaveAttribute('data-literal', 'true');
    await waitFor(() => expect(screen.queryByLabelText(translations.loading.de)).not.toBeInTheDocument());
  });

  // Oracle: kbaccess.StagedReadOnly / kbaccess.RequiresJoin and the copy
  // agreed for them. Only the topic payload differs between the cases.
  it.each([
    ['offline for a self-joined reader', { myRole: 'view', isPublished: false, chatReadOnly: true }, 'topicWithdrawn'],
    ['offline for an explicit member', { myRole: 'view', isPublished: false }, null],
    ['released again since the last message', { myRole: 'view', isPublished: true, republishedAt: '2026-12-08T00:00:00Z' }, 'topicReleasedAgain'],
    ['released again before the last message', { myRole: 'view', isPublished: true, republishedAt: '2026-12-01T00:00:00Z' }, null],
    ['the caller has not joined', { isPublished: true, republishedAt: '2026-12-08T00:00:00Z' }, 'topicNotJoined'],
  ] as const)('a chat on a topic %s', async (_name, overrides, text) => {
    request.mockResolvedValue(Response.json({ ...initial, enabled: false }));
    const kb = { id: 'kb', name: 'Mensa', visibility: 'public', isGlobal: true, ...overrides } as KnowledgeBase;
    mount({ ...entry, kbId: 'kb' }, new Map([['kb', kb]]));
    expect(await screen.findByText('Dritte Nachricht')).toBeVisible();
    for (const key of ['topicWithdrawn', 'topicReleasedAgain', 'topicNotJoined'] as const) {
      expect(screen.queryByText(translations[key].de.replace('{agent}', 'Atlas')) !== null, key).toBe(key === text);
    }
    expect(screen.getByRole('textbox')).toBeEnabled();
    expect(refreshTopic.mock.calls).toEqual([['kb', 5000]]);
    fireEvent(document, new Event('visibilitychange'));
    expect(refreshTopic.mock.calls).toEqual([['kb', 5000], ['kb', 0]]);
  });

  it('joins an unjoined topic from its notice', async () => {
    request.mockResolvedValue(Response.json({ ...initial, enabled: false }));
    const kb = { id: 'kb', name: 'Mensa', visibility: 'public', isGlobal: true, isPublished: true } as KnowledgeBase;
    mount({ ...entry, kbId: 'kb' }, new Map([['kb', kb]]));
    fireEvent.click(await screen.findByRole('button', { name: translations.joinTopic.de }));
    expect(onJoinTopic).toHaveBeenCalledWith('kb');
  });

  it('disables the action for a short tool-free thread and during a running turn', async () => {
    request.mockImplementation(async () => Response.json({ ...initial, messageCount: 2, toolCallCount: 0 }));
    mount();
    await open();
    expect(action()).toBeDisabled();
    expect(action()).toHaveAccessibleDescription(translations.contextNothing.de);
    act(() => store.receive({ chatId: 'chat', kbId: '', unread: false, turn: { id: 'turn', status: 'running', revision: 0, reason: null } }));
    expect(action()).toHaveAccessibleDescription(translations.contextBusy.de);
  });

  it('uses the POST snapshot, removes the ring, and inserts one expandable card after the inclusive boundary', async () => {
    let finish!: (result: Response) => void;
    request.mockResolvedValueOnce(Response.json(initial)).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
    mount();
    await open();
    fireEvent.click(action());
    expect(await screen.findByText(note)).toBeInTheDocument();
    expect(request.mock.calls[1][0]).toBe('/api/chats/chat/context/compact');
    expect(request.mock.calls[1][1]?.method).toBe('POST');
    expect(request.mock.calls[1][1]?.body).toBeUndefined();
    await act(async () => finish(Response.json({ ...initial, usedPercent: 22, compactions: [card, card] })));
    expect(screen.queryByRole('button', { name: /^Kontext:/ })).not.toBeInTheDocument();
    expect(screen.queryByText(note)).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Atlas fragen' })).toHaveFocus());
    // The separator line is the only trace; its text opens the summary.
    const divider = screen.getByRole('button', { name: /2 ältere Nachrichten zusammengefasst/ });
    const time = new Intl.DateTimeFormat('de', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(new Date(card.at));
    expect(divider).toHaveTextContent(`· ${time}`);
    const size = new Intl.NumberFormat('de', { notation: 'compact', maximumFractionDigits: 1 });
    expect(within(divider).getByLabelText(`von ${size.format(12400)} auf ${size.format(610)} Token verkleinert`)).toBeInTheDocument();
    expect(screen.getByText('Zweite Nachricht').compareDocumentPosition(divider) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(divider.compareDocumentPosition(screen.getByText('Dritte Nachricht')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The summary made just now is open.
    expect(divider).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText(translations.contextContinues.de)).toBeVisible();
    // Markdown only: raw HTML in a summary is dropped, its text stays.
    expect(screen.getByText('Protokoll [1]')).toBeVisible();
    expect(screen.getByText('Protokoll [1]').closest('b')).toBeNull();
    expect(screen.getByText('Betont').tagName).toBe('EM');
    expect(screen.getByText('1 Datei')).toBeVisible();
    expect(screen.getByText(translations.contextOriginals.de)).toBeVisible();
  });

  it('removes the note in browsers whose scrollIntoView returns a promise', () => {
    const original = Element.prototype.scrollIntoView;
    const scroll = vi.fn(() => Promise.resolve());
    Element.prototype.scrollIntoView = scroll;
    try {
      const { unmount } = render(<AgentCompactionNote />);
      expect(scroll).toHaveBeenCalled();
      expect(unmount).not.toThrow();
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  it('keeps the restricted divider and omits retained counts', async () => {
    request.mockResolvedValue(Response.json({ ...initial, enabled: false, compactions: [
      { ...card, summary: undefined, counts: { messages: 2, files: 0, sources: 0 } },
    ] }));
    mount();
    fireEvent.click(await screen.findByRole('button', { name: /2 ältere Nachrichten zusammengefasst/ }));
    expect(screen.getByText(translations.contextRestricted.de)).toBeVisible();
    expect(screen.queryByText(/Erhalten:/)).not.toBeInTheDocument();
  });

  it.each([
    ['context_busy', 'contextBusy', false], ['context_nothing_to_compact', 'contextNothing', true],
    ['context_compaction_disabled', 'contextDisabled', true], ['not_available_in_preview', 'agentPreviewUnavailable', true],
  ] as const)('explains a %s refusal from the manual POST', async (error, key, blocked) => {
    request.mockResolvedValueOnce(Response.json(initial)).mockResolvedValueOnce(Response.json({ error }, { status: 409 }));
    mount();
    await open();
    fireEvent.click(action());
    expect(await screen.findByRole('alert')).toHaveTextContent(translations[key].de);
    // The popover closes for the request and reopens with the refusal.
    await waitFor(() => expect(action().hasAttribute('disabled')).toBe(blocked));
    expect(screen.queryByText(note)).not.toBeInTheDocument();
  });

  it('scopes delayed context results and manual requests to the attached topic preview', async () => {
    let finish!: (result: Response) => void;
    request.mockReturnValueOnce(new Promise(resolve => { finish = resolve; }))
      .mockResolvedValueOnce(Response.json({ ...initial, usedPercent: 51 }))
      .mockResolvedValueOnce(Response.json({ error: 'not_available_in_preview' }, { status: 409 }));
    const view = mount({ ...entry, kbId: 'topic' });
    try {
      act(() => setKbPreview({ kbId: 'topic', role: 'view', ownRole: 'owner' }));
      await screen.findByRole('button', { name: 'Kontext: 51 % belegt' });
      await act(async () => finish(Response.json({ ...initial, compactions: [card] })));
      expect(screen.queryByRole('button', { name: /zusammengefasst/ })).not.toBeInTheDocument();
      await open();
      fireEvent.click(action());
      expect(await screen.findByRole('alert')).toHaveTextContent(translations.agentPreviewUnavailable.de);
      expect(request.mock.calls.slice(1).map(([, init]) => new Headers(init?.headers).get(PREVIEW_ROLE_HEADER))).toEqual(['view', 'view']);
    } finally {
      view.unmount();
      setKbPreview(null);
    }
  });

  it('restores the note from a running checkpoint, follows live events and refreshes on settlement', async () => {
    let stream!: ReadableStreamDefaultController<Uint8Array>;
    let contextReads = 0;
    request.mockImplementation(async url => {
      if (url === '/api/chats/chat/context') {
        contextReads++;
        return Response.json(initial);
      }
      if (url === '/api/chats/chat/turns?turnId=turn') return Response.json([{
        id: 'turn', chatId: 'chat', status: 'running', cursor: 9, completionRevision: 0, content: '',
        answerMessageId: 'answer', questionMessageId: 'question', stateSnapshot: { type: 'STATE_SNAPSHOT', snapshot: { contextCompacting: true } },
      }]);
      if (url === '/api/chats/chat/turns/turn/stream') return new Response(new ReadableStream({ start(c) { stream = c; } }));
      throw new Error(`Unexpected request ${url}`);
    });
    mount();
    act(() => store.open('chat', 'turn', messages));
    expect(await screen.findByText(note)).toBeVisible();
    const before = contextReads;
    const event = async (id: number, name: string, value: unknown) => act(async () => {
      stream.enqueue(new TextEncoder().encode(`id: ${id}\ndata: ${JSON.stringify({ type: 'CUSTOM', name: `justrag.context_compaction_${name}.v1`, value })}\n\n`));
    });
    await event(10, 'finished', { compacted: false });
    expect(screen.queryByText(note)).not.toBeInTheDocument();
    expect(contextReads).toBe(before);
    await event(11, 'started', {});
    expect(screen.getByText(note)).toBeVisible();
    await event(12, 'finished', { compacted: true, id: 'summary' });
    await waitFor(() => expect(contextReads).toBe(before + 1));
    expect(screen.queryByText(note)).not.toBeInTheDocument();
    await event(13, 'started', {});
    act(() => store.receive({ chatId: 'chat', kbId: '', unread: true, turn: { id: 'turn', revision: 1, status: 'stopped', reason: null } }));
    await waitFor(() => expect(contextReads).toBe(before + 2));
    expect(screen.queryByText(note)).not.toBeInTheDocument();
  });

  // Oracle: what the picker offers. A topic list read before it opened may be
  // stale (a topic withdrawn or left since), so nothing can be picked until
  // the read it starts is back; a failed read offers the retry.
  it('lets a topic be picked only once the picker read the topics again', async () => {
    const topics = new Map([['kb', { id: 'kb', name: 'Mensa', myRole: 'view' } as KnowledgeBase]]);
    let finish!: (ok: boolean) => void;
    const reloadTopics = vi.fn(() => new Promise<boolean>(resolve => { finish = resolve; }));
    Element.prototype.scrollIntoView ??= vi.fn(); // cmdk scrolls the active option
    mount(entry, topics, reloadTopics);
    await userEvent.click(screen.getByRole('button', { name: translations.attachFiles.de }));
    await userEvent.click(await screen.findByRole('menuitemcheckbox', { name: translations.agentTopic.de }));
    const dialog = await screen.findByRole('dialog');
    expect(reloadTopics).toHaveBeenCalledTimes(1);
    expect(within(dialog).queryByRole('option', { name: 'Mensa' })).toBeNull();
    await act(async () => finish(false));
    expect(within(dialog).queryByRole('option', { name: 'Mensa' })).toBeNull();
    await userEvent.click(within(dialog).getByRole('button', { name: translations.topicsLoadRetry.de }));
    expect(reloadTopics).toHaveBeenCalledTimes(2);
    await act(async () => finish(true));
    expect(within(dialog).getByRole('option', { name: 'Mensa' })).toBeInTheDocument();
  });

  // Oracle: the join buttons shown. The last answer recommends one topic the
  // user has not joined and one they have: only the first gets a button, and
  // it joins that topic.
  it('offers to join a topic the last answer recommends', async () => {
    const topics = new Map([
      ['open', { id: 'open', name: 'Mensa Speiseplan', visibility: 'public', isPublished: true, isGlobal: true } as KnowledgeBase],
      ['mine', { id: 'mine', name: 'Mensa intern', myRole: 'view' } as KnowledgeBase],
    ]);
    answering = [...messages, { id: 'reply', role: 'ai', content: 'Tritt bei.', createdAt: '2026-12-07T10:03:00Z',
      trajectory: [{ stage: 'decision', decision: 'agent_tool_call', reason: 'recommend_topic', topics: ['open', 'mine'] }] }];
    mount(entry, topics);
    const notices = screen.getAllByText(/empfiehlt das Thema/);
    expect(notices).toHaveLength(1);
    expect(notices[0]).toHaveTextContent('Atlas empfiehlt das Thema „Mensa Speiseplan“.');
    await userEvent.click(screen.getByRole('button', { name: 'Beitreten' }));
    expect(onJoinTopic).toHaveBeenCalledWith('open');
  });
});
