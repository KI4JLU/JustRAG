import { createComposerDraft } from '../../hooks/composerDraft';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { translations } from '../../i18n/translations';
import { ChatView } from './ChatView';
import type { Message, KnowledgeBase, KbCapabilities } from '../../types';

// The real ChatView with the real MessageBubble, mocked to the minimum —
// the same harness as ChatView.sourceRights.test.tsx. What is under test is
// the wiring: which answer ChatView marks as the latest and which one as
// streaming.

vi.mock('../../contexts/ThemeContext', () => ({
  useTheme: () => ({
    t: (key: string) => key === 'chatTurnInterrupted' ? translations.chatTurnInterrupted.de : key,
    language: 'en' as const,
    theme: 'light' as const,
    toggleTheme: vi.fn(),
    setLanguage: vi.fn(),
  }),
}));
let systemRole = 'user';
vi.mock('../../contexts/AuthContext', () => ({
  useAuth: () => ({ user: { id: 'u1', role: systemRole }, siteConfigs: {} }),
}));
vi.mock('../../contexts/ToastContext', () => ({
  useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }),
}));
vi.mock('../../contexts/MobileContext', () => ({
  // isMobile=true collapses most of ChatView's desktop-only chrome (theme/
  // language toggles, …) that this test has no reason to
  // exercise or mock further.
  useIsMobileContext: () => true,
}));
vi.mock('../../hooks/useReducedMotion', () => ({
  useReducedMotion: () => false,
  getMotionProps: () => ({}),
}));
let capabilities: KbCapabilities | undefined;
let files: Array<{ id: string; selected?: boolean }> = [{ id: 'f1', selected: true }];
let hasFiles = true;
let kbOverrides: Partial<KnowledgeBase> = {};
const currentKb = (): KnowledgeBase => ({
  id: 'kb1', name: 'Handbuch', description: null, userId: 'someone-else',
  createdAt: '2026-01-01', isPro: false, isGlobal: false,
  
  capabilities,
  ...kbOverrides,
});
const handlePdfSourceOpen = vi.fn();

vi.mock('../../contexts/KbCoreContext', () => ({
  useKbCore: () => ({
    currentKb: currentKb(),
    availableConfigs: [],
    handleUpdateKBSettings: vi.fn(),
    scopedMindmapMessageId: undefined,
    onViewGraphForMessage: vi.fn(),
    onCloseMindmap: vi.fn(),
    onShowWholeKb: vi.fn(),
    kbMgmt: { handleRenameKB: vi.fn(), refreshKb: vi.fn() },
  }),
}));

const answer: Message = {
  id: 'ai1',
  role: 'ai',
  content: 'Der Beitrag beträgt 50 EUR [1].',
  sources: [{ index: 1, fileName: 'satzung.pdf', fileId: 'f1', content: 'Beitrag 50 EUR', score: 1, pages: [2] }],
};
let messages: Message[] = [answer];
let loading = false;
let canStopTurn = false;
let stoppingTurn = false;
const stopTurn = vi.fn();
const regenerate = vi.fn();

const draft = createComposerDraft();
// A chat opened by its address; unset shows a topic without one.
let routeChatId: string | undefined;
vi.mock('../../contexts/KbChatContext', () => ({
  useKbChat: () => ({
    routeChatId,
    chat: {
      activeChatId: 'c1',
      messageTree: new Map(),
      messages,
      activeLeafId: null,
      setActiveLeafId: vi.fn(),
      editingMessageId: null,
      setEditingMessageId: vi.fn(),
      setForkPointId: vi.fn(),
      draft,
      loading, canStopTurn, stoppingTurn, stopTurn,
      textareaRef: { current: null },
      handleFollowUpClick: vi.fn(),
      handleStartEdit: vi.fn(),
      handleEditSubmit: vi.fn(),
      handleForkFromMessage: vi.fn(),
      handleRegenerate: regenerate,
      handleFeedback: vi.fn(),
      handleSendMessage: (e: { preventDefault: () => void }) => e.preventDefault(),
      fetchChats: vi.fn(),
    },
    enhance: null,
    setEnhance: vi.fn(),
    reasoningEnabled: false,
    setReasoningEnabled: vi.fn(),
  }),
}));

vi.mock('../../contexts/KbDataContext', () => ({
  useKbData: () => ({
    fileMgmt: {
      hasFiles, filesLoaded: true, selectedFileCount: 1, fileInputRef: { current: null },
      isDragging: false, handleDragOver: vi.fn(), handleDragEnter: vi.fn(),
      handleDragLeave: vi.fn(), handleDrop: vi.fn(), files,
    },
    webTools: {
      handlePreviewSource: vi.fn(), handlePdfSourceOpen, setToolTab: vi.fn(),
      toolLoading: false, webResearchRunning: false,
    },
    rssLoading: false,
    confluenceLoading: false,
    confluenceSources: [],
  }),
}));

let systemPromptOpen = false;
vi.mock('../../contexts/KbLayoutContext', () => ({
  useKbLayout: () => ({
    sidebar: { setIsRightSidebarOpen: vi.fn(), setIsLeftSidebarOpen: vi.fn() },
    systemPromptOpen,
    setSystemPromptOpen: vi.fn(),
    setSystemPromptSection: vi.fn(),
  }),
}));
// Stand-ins: what is under test is which of the two modals ChatView mounts.
vi.mock('../topics/TopicJoinGate', () => ({ TopicJoinGate: () => <div data-testid="join-gate" /> }));
vi.mock('../topics/KbSettingsDialog', () => ({ KbSettingsDialog: () => <div data-testid="topic-settings" /> }));

beforeEach(() => {
  kbOverrides = {};
  routeChatId = undefined;
  systemRole = 'user';
  systemPromptOpen = false;
  capabilities = undefined;
  files = [{ id: 'f1', selected: true }];
  hasFiles = true;
  loading = false;
  regenerate.mockClear();
});

/* Oracle: the owner's decisions for the message footer (2026-10-22, revised)
 * — footers show on hover, focus inside or a tap; on desktop the last message
 * keeps its row at rest, on touch (this harness is mobile) nothing does, and
 * the actions open from a long-press menu instead of the footer. */
describe('ChatView — message footer', () => {
  const older: Message = { ...answer, id: 'ai0' };
  const question: Message = { id: 'u1', role: 'user', content: 'Und der Beitrag?' };

  it.each([
    { turnStatus: 'failed', turnReason: 'timeout', notice: 'chatTurnTimeout', action: 'chatTurnRetry', handler: regenerate },
    { turnStatus: 'failed', turnReason: 'error', notice: 'chatTurnError', action: 'chatTurnRetry', handler: regenerate },
    { turnStatus: 'failed', turnReason: 'interrupted', notice: 'Die Antwort wurde unterbrochen, weil die Verbindung zum Server unterbrochen wurde.', action: 'chatTurnRetry', handler: regenerate },
  ] as const)('shows a persistent notice with its action for $turnStatus $turnReason', ({ turnStatus, notice, action, handler, ...reason }) => {
    messages = [{ ...answer, turnStatus, ...reason }];
    render(<ChatView />);
    expect(screen.getByText(notice)).toBeVisible();
    expect(screen.getByText(/Der Beitrag beträgt 50 EUR/)).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: action }));
    expect(handler).toHaveBeenLastCalledWith(answer.id);
  });

  // Oracle: Sten's decision (2026-12-07) — a stopped answer gets no
  // "Continue" action; the user writes a follow-up.
  // Oracle: KI4JLU/Atlas#361 point 8 — a stop is the work log's header state, not a separate notice.
  it('says stopped in the work log, without a notice or an action', () => {
    messages = [{ ...answer, turnStatus: 'stopped' }];
    render(<ChatView />);
    expect(screen.getByTestId('work-log')).toHaveAttribute('data-state', 'stopped');
    expect(screen.getByTestId('work-log-header')).toHaveTextContent('workStateStopped');
    expect(screen.queryByText('chatTurnStopped')).toBeNull();
    expect(screen.queryByRole('button', { name: 'chatTurnContinue' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'chatTurnRetry' })).toBeNull();
  });

  // Oracle: Sten's decision (2026-12-06) — a stopped or failed answer's notice
  // says why it ended; "no matching sources" under it only confuses.
  it.each([
    [undefined, undefined, true],
    ['stopped', undefined, false],
    ['failed', 'interrupted', false],
  ] as const)('shows "no matching sources" under a %s answer without citations: %s', (turnStatus, turnReason, shown) => {
    messages = [{ id: 'ai2', role: 'ai', content: 'Teilantwort', turnStatus, turnReason }];
    render(<ChatView />);
    expect(screen.queryByTestId('no-sources') !== null).toBe(shown);
  });

  it('keeps Regenerate on an earlier saved answer during a legacy stream', async () => {
    loading = true;
    messages = [older, question, { id: 'temp-ai-pending', role: 'ai', content: 'Streaming reply' }];
    render(<ChatView />);
    fireEvent.contextMenu(screen.getByText(/Der Beitrag beträgt 50 EUR/));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'regenerateResponse' }));
    expect(regenerate).toHaveBeenCalledExactlyOnceWith(older.id);
  });

  it('offers Retry on the branch after an ambiguous regenerate send', () => {
    const error: Message = { id: 'temp-error-branch-send', role: 'ai', content: 'Could not reach the server', retryRegenerate: true };
    messages = [question, error];
    render(<ChatView />);
    fireEvent.click(screen.getByRole('button', { name: 'chatTurnRetry' }));
    expect(regenerate).toHaveBeenCalledExactlyOnceWith(error.id);
  });

  it('touch: hides every answer footer at rest, the last one included', () => {
    messages = [older, question, answer];
    render(<ChatView />);
    const footers = screen.getAllByTestId('answer-footer');
    expect(footers).toHaveLength(2);
    for (const footer of footers) expect(footer).toHaveAttribute('data-revealed', 'false');
  });

  // The source list and the actions wait for the saved answer: while the
  // latest answer's text streams (temp id), its footer has neither the
  // sources pill nor a menu — the earlier, saved answer keeps both.
  it('while the latest answer streams: no sources pill in its footer, no menu yet', () => {
    loading = true;
    messages = [older, question, { ...answer, id: 'temp-ai-1' }];
    render(<ChatView />);
    const footers = screen.getAllByTestId('answer-footer');
    expect(within(footers[0]).getByRole('button', { name: /answerSourcesToggle · 1/ })).toBeInTheDocument();
    expect(within(footers[1]).queryByRole('button', { name: /answerSourcesToggle/ })).toBeNull();
    fireEvent.contextMenu(screen.getAllByText(/Der Beitrag beträgt/).at(-1)!);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('touch: no action rows; a long-press on a question offers copy and edit', () => {
    messages = [question, answer];
    render(<ChatView />);
    expect(screen.queryByTestId('question-actions')).toBeNull();
    expect(screen.queryByTestId('answer-actions')).toBeNull();
    fireEvent.contextMenu(screen.getByText('Und der Beitrag?'));
    const menu = screen.getByRole('menu');
    expect(within(menu).getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['copy', 'editMessage']);
  });

  // Oracle: owner feedback (2026-10-22) — before the first token a spinner,
  // not a shimmering „Denke nach …" that reads like the reasoning trigger.
  it('puts Stop in the composer while an async answer is running', () => {
    loading = true;
    canStopTurn = true;
    try {
      const { rerender } = render(<ChatView />);
      fireEvent.click(screen.getByRole('button', { name: 'chatTurnStop' }));
      expect(stopTurn).toHaveBeenCalledOnce();
      stoppingTurn = true;
      rerender(<ChatView key="stopping" />);
      expect(screen.getByRole('button', { name: 'chatTurnStopping' })).toBeDisabled();
    } finally {
      canStopTurn = false;
      stoppingTurn = false;
    }
  });

  // Oracle: KI4JLU/Atlas#361 — the answer's work log header is the one
  // progress line from the first second; no separate dots row.
  it('marks the wait for the first token with the answer\'s work log header, not a separate status line', () => {
    loading = true;
    messages = [question, { id: 'temp-ai-1', role: 'ai', content: '' }];
    render(<ChatView />);
    expect(screen.getAllByTestId('work-log-header')).toHaveLength(1);
    expect(screen.getByTestId('work-log')).toHaveAttribute('data-state', 'working');
    expect(screen.queryByTestId('chat-status-line')).not.toBeInTheDocument();
  });

  // Oracle: Sten's request (2026-12-07) — a send over the limit waits in the
  // queue, and the chat says so instead of showing the typing dots.
  it('shows a queued answer as waiting, without the loading dots', () => {
    loading = true;
    messages = [question, { id: 'temp-ai-1', role: 'ai', content: '', turnStatus: 'running', turnQueued: true }];
    render(<ChatView />);
    expect(screen.getByRole('status')).toHaveTextContent('chatTurnQueued');
    expect(screen.getByTestId('work-log')).toHaveAttribute('data-state', 'queued');
  });

  /* Oracle: the server's use rule (POST /api/chats/{id}/branch answers
   * kb_join_required after leaving a public topic) — the fork action is
   * offered only where chatting is, and goes with the composer while
   * rejoining is required. */
  it('offers forking an earlier answer only while the topic can be used', () => {
    messages = [older, question, answer];
    const forkOffered = () => {
      fireEvent.contextMenu(screen.getAllByText(/Der Beitrag beträgt/)[0]);
      const items = within(screen.getByRole('menu')).getAllByRole('menuitem').map(i => i.textContent);
      return items.includes('forkFromHere');
    };
    const { unmount } = render(<ChatView />);
    expect(forkOffered()).toBe(true);
    unmount();

    kbOverrides = { isGlobal: true, visibility: 'public', isPublished: true, myRole: undefined, roleOrigin: 'public' };
    render(<ChatView />);
    expect(forkOffered()).toBe(false);
  });

  /* Oracle: the server's use rule — kbUseChain refuses answer feedback with
   * kb_join_required after leaving a public topic, and every write with
   * kb_not_published_readonly while a self-joined reader's topic is not
   * published (chatReadOnly). Retained chats then offer reading actions
   * (copy) but no feedback, regeneration, fork or edit, and the composer
   * gives way to the read-only notice. An explicit member keeps them all. */
  it.each([
    ['a member', {}, true],
    ['after leaving a public topic', { isGlobal: true, visibility: 'public' as const, isPublished: true, myRole: undefined, roleOrigin: 'public' as const }, false],
    ['while the joined topic is not published', { isGlobal: true, visibility: 'public' as const, isPublished: false, myRole: 'view' as const, roleOrigin: 'member' as const, chatReadOnly: true }, false],
  ])('offers write actions on retained chats only to %s who may use the topic', (_name, overrides, writable) => {
    // An earlier answer (fork) and the latest one (regenerate).
    messages = [older, question, answer];
    kbOverrides = overrides;
    render(<ChatView />);
    const items = new Set<string | null>();
    for (const bubble of screen.getAllByText(/Der Beitrag beträgt/)) {
      fireEvent.contextMenu(bubble);
      const menu = screen.getByRole('menu');
      for (const item of [...within(menu).getAllByRole('menuitem'), ...within(menu).queryAllByRole('menuitemcheckbox')]) {
        items.add(item.textContent);
      }
      fireEvent.keyDown(menu, { key: 'Escape' });
    }
    expect(items).toContain('copy');
    for (const action of ['helpfulAnswer', 'unhelpfulAnswer', 'regenerateResponse', 'forkFromHere']) {
      expect(items.has(action), action).toBe(writable);
    }
    expect(screen.queryByText('topicReadOnlyTitle') !== null).toBe('chatReadOnly' in overrides);
  });

  it.each([['2026-12-18T00:00:00Z', true], ['2026-12-16T00:00:00Z', false]])(
    'says that a topic released again at %s may have changed: %s', (republishedAt, shown) => {
      messages = [question, { ...answer, createdAt: '2026-12-17T00:00:00Z' }];
      kbOverrides = { isPublished: true, republishedAt };
      render(<ChatView />);
      expect(screen.queryByText('topicReleasedAgain') !== null).toBe(shown);
      expect(document.getElementById('chat-composer')).not.toBeNull();
    });

  /* Oracle: routes.go — POST /api/kb/{id}/export/docx is on kbUseChain, so a
   * retained chat of a left or read-only topic offers no Word export; the
   * client-side exports (Markdown, PDF) stay. */
  it.each([
    ['a member', {}, true],
    ['after leaving a public topic', { isGlobal: true, visibility: 'public' as const, isPublished: true, myRole: undefined, roleOrigin: 'public' as const }, false],
    ['while the joined topic is not published', { isGlobal: true, visibility: 'public' as const, isPublished: false, myRole: 'view' as const, roleOrigin: 'member' as const, chatReadOnly: true }, false],
  ])('offers the Word export to %s: %s', async (_name, overrides, offered) => {
    messages = [question, answer];
    kbOverrides = overrides;
    routeChatId = 'c1';
    render(<ChatView />);
    fireEvent.contextMenu(screen.getByText(/Der Beitrag beträgt/));
    fireEvent.keyDown(await screen.findByRole('menuitem', { name: 'exportAnswer' }), { key: 'ArrowRight' });
    expect(await screen.findByRole('menuitem', { name: 'exportMarkdown' })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'exportDocx' }) !== null).toBe(offered);
  });
});

/* Oracle: the review of PR #270 — a system admin opens an unjoined public
 * topic's settings (?topic=, e.g. from a notification): the settings show
 * alone, the join card does not stack under them. */
describe('ChatView — join card', () => {
  const unjoined = { isGlobal: true, visibility: 'public' as const, isPublished: true, myRole: undefined, roleOrigin: 'public' as const };

  it('shows the join card on an unjoined topic without a chat', () => {
    messages = [];
    kbOverrides = unjoined;
    render(<ChatView />);
    expect(screen.getByTestId('join-gate')).toBeInTheDocument();
  });

  it('leaves the join card out while the topic settings are open', () => {
    messages = [];
    kbOverrides = unjoined;
    systemRole = 'admin';
    systemPromptOpen = true;
    render(<ChatView />);
    expect(screen.getByTestId('topic-settings')).toBeInTheDocument();
    expect(screen.queryByTestId('join-gate')).toBeNull();
  });
});
