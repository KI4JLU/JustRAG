import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act, waitFor } from '@testing-library/react';
import axios from 'axios';
import { createComposerDraftStore } from './composerDraft';
import { useSessionComposerDrafts } from './useSessionComposerDrafts';
import { useChat } from './useChat';
import type { KnowledgeBase, FileEntry, ChatEntry } from '../types';

// handleSelectChat's reload path (GET /api/chats/:id/messages) and the branch
// call (POST /api/chats/:id/branch, which regenerate/edit/fork make before
// they send) are the only places in this file that touch axios directly —
// everything else goes through the mocked useChatStream sub-hook below.
vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);

// The hook pulls in ThemeContext/ModalContext/ToastContext plus the
// useChatStream sub-hook, so a minimal harness mocks all four.
const streamSend = vi.fn();
const toastError = vi.fn();
const showPrompt = vi.fn();
const showConfirm = vi.fn();
vi.mock('../contexts/ThemeContext', () => ({
  useTheme: () => ({ language: 'de', t: (key: string) => key }),
}));
vi.mock('../contexts/ModalContext', () => ({
  useModalContext: () => ({ showConfirm, showPrompt }),
}));
vi.mock('../contexts/ToastContext', () => ({
  useToast: () => ({ success: vi.fn(), error: toastError, warning: vi.fn(), info: vi.fn() }),
}));
// The props useChat handed to the stream: a first send's new chat id arrives
// through its setActiveChatId, not through a handler of the hook.
const streamProps: { current: { setActiveChatId: (id: string | null) => void; onFirstSend?: () => ((id: string) => void) | undefined } | null } = { current: null };
vi.mock('./useChatStream', () => ({
  useChatStream: (props: { setActiveChatId: (id: string | null) => void }) => ({
    ...(streamProps.current = props, {}),
    loading: false,
    handleSendMessage: streamSend,
    cancelStream: vi.fn(),
    leaveChat: vi.fn(),
  }),
}));

const kb = { id: 'kb1', name: 'Handbuch' } as KnowledgeBase;

// One selected file by default: handleSendMessage's own
// "at least one selected file" guard would otherwise block every send.
function renderUseChat(files: FileEntry[] = [{ id: 'f1', selected: true } as FileEntry], userId = 'u1', onReadOnly?: () => void) {
  return renderHook(() => useChat({
    draftStore: useSessionComposerDrafts(userId),
    onReadOnly,
    currentKb: kb,
    files,
    enhance: null,
    reasoningEnabled: false,
    webSearchEnabled: false,
    reasoningLevel: 'low',
  }));
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('history mutation outcomes', () => {
  it('returns only the title that the server saved', async () => {
    const { result } = renderUseChat();
    const pending = vi.fn();
    showPrompt.mockResolvedValueOnce(null).mockResolvedValueOnce('  saved  ').mockResolvedValueOnce('failed');
    mockedAxios.patch.mockResolvedValueOnce({}).mockRejectedValueOnce(new Error('offline'));
    await act(async () => {
      expect(await result.current.handleRenameChat('c', 'old', pending)).toEqual({ status: 'cancelled' });
      expect(pending).not.toHaveBeenCalled();
      expect(await result.current.handleRenameChat('c', 'old', pending)).toEqual({ status: 'renamed', title: 'saved' });
      expect(await result.current.handleRenameChat('c', 'saved', pending)).toEqual({ status: 'failed' });
    });
    expect(mockedAxios.patch.mock.calls.map(([, body]) => body)).toEqual([{ title: 'saved' }, { title: 'failed' }]);
    expect(pending.mock.calls).toEqual([['saved'], ['failed']]);
  });

  it('reports the successful ids after a partially failed confirmed batch', async () => {
    const { result } = renderUseChat();
    const pending = vi.fn();
    showConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    mockedAxios.delete.mockResolvedValueOnce({}).mockRejectedValueOnce(new Error('refused'));
    await act(async () => {
      expect(await result.current.handleDeleteChats(['a', 'b'], pending)).toBeNull();
      expect(pending).not.toHaveBeenCalled();
      expect(await result.current.handleDeleteChats(['a', 'b'], pending)).toEqual(['a']);
    });
    expect(pending).toHaveBeenCalledExactlyOnceWith(['a', 'b']);
  });

  it('keeps the drafts of chats whose deletion failed', async () => {
    const { result } = renderUseChat();
    act(() => {
      result.current.draft.switchTo('chat:a');
      result.current.draft.set('text of a');
      result.current.draft.switchTo('chat:b');
      result.current.draft.set('text of b');
      result.current.draft.switchTo('new:kb:kb1');
    });
    showConfirm.mockResolvedValueOnce(true);
    mockedAxios.delete.mockResolvedValueOnce({}).mockRejectedValueOnce(new Error('refused'));
    await act(async () => { await result.current.handleDeleteChats(['a', 'b']); });
    expect(result.current.draft.entries()).toEqual({ 'chat:b': 'text of b' });
  });
});

/**
 * Every branch is a new chat: regenerate, edit and fork first POST
 * /api/chats/{active}/branch (`{messageId}` to copy the chat up to that
 * message, `{}` for an empty branch), add and select the returned chat (whose
 * messages handleSelectChat then GETs), and only then send — in the branch.
 * The response is a ChatRow plus `copiedMessageId`, the branch's copy of the
 * message named in the request. This mocks that round trip with hand-picked
 * ids so the assertions below can tell the original's ids from the copy's.
 */
const ORIGINAL_CHAT = 'chat-original';
const BRANCH_CHAT = 'chat-branch';
function mockBranch(copiedMessageId: string | undefined, branchMessages: unknown[]) {
  mockedAxios.post.mockResolvedValueOnce({
    data: {
      id: BRANCH_CHAT, kbId: 'kb1', userId: 'u1', title: 'Chat', type: 'chat',
      createdAt: '2026-01-01', updatedAt: '2026-01-01',
      ...(copiedMessageId ? { copiedMessageId } : {}),
    },
  });
  mockedAxios.get.mockResolvedValueOnce({ data: branchMessages });
}

describe('useChat composer draft', () => {
  it.each([
    { edits: [], expected: 'First question' },
    { edits: ['Next question'], expected: 'Next question' },
    { edits: ['Next question', ''], expected: '' },
  ])('restores a refused submission unless the draft was edited ($edits)', async ({ edits, expected }) => {
    const { result } = renderUseChat();
    streamSend.mockResolvedValueOnce(false);
    let send!: Promise<boolean>;
    act(() => {
      result.current.draft.set('First question');
      send = result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent, {
        text: 'First question', revision: result.current.draft.getRevision(),
      });
    });
    expect(result.current.draft.get()).toBe('');
    for (const edit of edits) result.current.draft.set(edit);
    await act(async () => {
      expect(await send).toBe(false);
    });
    expect(result.current.draft.get()).toBe(expected);
  });

  it('keeps the selected follow-up in the composer when sending is blocked', () => {
    const { result } = renderUseChat([{ id: 'f1', selected: false } as FileEntry]);
    act(() => { result.current.handleFollowUpClick('Next question'); });
    expect(streamSend).not.toHaveBeenCalled();
    expect(result.current.draft.get()).toBe('Next question');
  });

  it('sends the selected follow-up once and clears the previous draft', async () => {
    const { result } = renderUseChat();
    streamSend.mockResolvedValueOnce(true);
    await act(async () => {
      result.current.draft.set('An unrelated draft');
      result.current.handleFollowUpClick('Selected suggestion');
    });
    expect(streamSend).toHaveBeenCalledTimes(1);
    expect(streamSend.mock.calls[0][1]).toBe('Selected suggestion');
    expect(result.current.draft.get()).toBe('');
  });
});

// A regenerate must not travel through the composer. The old implementation
// typed the question back into the input and re-sent it, which persisted a
// second copy of the user's prompt — visible as the same question twice in
// one thread whenever the turn was the first of the chat.
describe('useChat.handleRegenerate', () => {
  const U1 = '11111111-1111-4111-8111-111111111111';
  const A1 = '22222222-2222-4222-8222-222222222222';
  // The branch's copy of U1 (copiedMessageId).
  const U1_COPY = '33333333-3333-4333-8333-333333333333';

  function withAnsweredTurn(result: { current: ReturnType<typeof useChat> }) {
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([
        [U1, { id: U1, role: 'user', content: 'Wie funktioniert X?', childIds: [A1] }],
        [A1, { id: A1, role: 'ai', content: 'Antwort 1', parentMessageId: U1, childIds: [] }],
      ]));
      result.current.setActiveLeafId(A1);
    });
  }

  // A new answer is a new branch: the chat is copied up to the question, and
  // the branch then answers ITS copy of the question — so every id in the
  // send is the copy's (U1_COPY), never the original's. The original chat
  // keeps its answer untouched.
  it('sendet die gespeicherte Frage als Regeneration der genannten Antwort', async () => {
    const { result } = renderUseChat();
    withAnsweredTurn(result);
    mockBranch(U1_COPY, [{ id: U1_COPY, role: 'user', content: 'Wie funktioniert X?' }]);

    await act(async () => {
      await result.current.handleRegenerate(A1);
    });

    expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringContaining(`/api/chats/${ORIGINAL_CHAT}/branch`), { messageId: U1 });
    expect(result.current.activeChatId).toBe(BRANCH_CHAT);
    expect(result.current.chats.map(c => c.id)).toContain(BRANCH_CHAT);

    expect(streamSend).toHaveBeenCalledTimes(1);
    const [, message, leafId, editParentId, opts] = streamSend.mock.calls[0];
    expect(message).toBe('Wie funktioniert X?');
    expect(leafId).toBe(U1_COPY);
    expect(opts).toEqual(expect.objectContaining({
      regenerateOf: { aiMessageId: U1_COPY, userMessageId: U1_COPY },
    }));
    expect(editParentId).toBeUndefined();
  });

  it('sendet nichts, wenn das Verzweigen scheitert', async () => {
    const { result } = renderUseChat();
    withAnsweredTurn(result);
    mockedAxios.post.mockRejectedValueOnce(new Error('500'));

    await act(async () => {
      await result.current.handleRegenerate(A1);
    });

    expect(streamSend).not.toHaveBeenCalled();
    expect(toastError).toHaveBeenCalledWith('chatBranchFailed');
    expect(result.current.activeChatId).toBe(ORIGINAL_CHAT);
  });

  it('sendet nichts, wenn der Zweig nicht geladen werden kann', async () => {
    const { result } = renderUseChat();
    withAnsweredTurn(result);
    mockedAxios.post.mockResolvedValueOnce({
      data: { id: BRANCH_CHAT, kbId: 'kb1', userId: 'u1', title: 'Chat', type: 'chat', createdAt: '2026-01-01', updatedAt: '2026-01-01', copiedMessageId: 'copy' },
    });
    mockedAxios.get.mockRejectedValueOnce(new Error('offline'));

    await act(async () => {
      await result.current.handleRegenerate(A1);
    });

    expect(streamSend).not.toHaveBeenCalled();
    expect(toastError).toHaveBeenCalledWith('chatLoadError');
  });

  // The old implementation typed the question into the composer and let the
  // send effect pick it up. When the send was refused — here: no file
  // selected — the question stayed behind in the input box as if the user had
  // typed it. Asserting on an *unblocked* send would not catch that, since
  // handleSendMessage clears the input on its way out either way.
  it('hinterlässt die Frage nicht im Eingabefeld, wenn der Turn abgelehnt wird', async () => {
    const { result } = renderUseChat([{ id: 'f1', selected: false } as FileEntry]);
    withAnsweredTurn(result);

    await act(async () => {
      await result.current.handleRegenerate(A1);
    });

    expect(result.current.draft.get()).toBe('');
  });

  // An enhanced turn renders the rewritten query as a display-only "✨" bubble
  // between question and answer, so the answer's local parent is a
  // `temp-enhanced-*` id. The server never returns that node (it stores
  // `is_enhanced` on the question row instead), so no reload reproduces it —
  // the regenerate has to hop over it to the persisted question.
  it('überspringt den Anzeige-Knoten eines Enhance-Turns', async () => {
    const { result } = renderUseChat();
    mockBranch(U1_COPY, [{ id: U1_COPY, role: 'user', content: 'Wie funktioniert X?' }]);
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([
        [U1, { id: U1, role: 'user', content: 'Wie funktioniert X?', childIds: ['temp-enhanced-1'] }],
        ['temp-enhanced-1', { id: 'temp-enhanced-1', role: 'user', content: '✨ Wie funktioniert X genau?', isEnhanced: true, parentMessageId: U1, childIds: [A1] }],
        [A1, { id: A1, role: 'ai', content: 'Antwort 1', parentMessageId: 'temp-enhanced-1', childIds: [] }],
      ]));
      result.current.setActiveLeafId(A1);
    });

    await act(async () => {
      await result.current.handleRegenerate(A1);
    });

    // The branch is cut at the persisted question U1, not at the display node.
    expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringContaining('/branch'), { messageId: U1 });
    expect(streamSend).toHaveBeenCalledTimes(1);
    const [, message, , , opts] = streamSend.mock.calls[0];
    expect(opts.regenerateOf.userMessageId).toBe(U1_COPY);
    expect(message).toBe('Wie funktioniert X?');
  });

  it('sendet nichts für eine noch nicht gespeicherte Antwort', async () => {
    const { result } = renderUseChat();
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([
        ['temp-user-1', { id: 'temp-user-1', role: 'user', content: 'Frage', childIds: ['temp-ai-1'] }],
        ['temp-ai-1', { id: 'temp-ai-1', role: 'ai', content: 'Antwort', parentMessageId: 'temp-user-1', childIds: [] }],
      ]));
      result.current.setActiveLeafId('temp-ai-1');
    });

    await act(async () => {
      await result.current.handleRegenerate('temp-ai-1');
    });

    // Posting a temp id would hit the uuid `messages` columns (SQLSTATE
    // 22P02) and drop the whole conversation history — neither the branch
    // call nor the send may carry it.
    expect(mockedAxios.post).not.toHaveBeenCalled();
    expect(streamSend).not.toHaveBeenCalled();
  });
});

// Editing the FIRST question of a chat produces a parent of `null` — "this is
// the root" — which must reach useChatStream as null, not be flattened to
// undefined. Flattened, it fell through to the active leaf and appended the
// edited question to the answer it was replacing.
//
// An edit is also a new branch: the chat is copied up to the turn before the
// edited question — for the first question that is an EMPTY branch (POST
// `{}`, no copiedMessageId) — and the edit is sent there.
describe('useChat.handleEditSubmit', () => {
  const U1 = '11111111-1111-4111-8111-111111111111';
  const A0 = '44444444-4444-4444-8444-444444444444';
  const A0_COPY = '55555555-5555-4555-8555-555555555555';

  it('gibt für die erste Frage eines Chats null als Parent weiter', async () => {
    const { result } = renderUseChat();
    mockBranch(undefined, []);
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([
        [U1, { id: U1, role: 'user', content: 'Alte Frage', childIds: [] }],
      ]));
      result.current.setActiveLeafId(U1);
    });

    await act(async () => {
      result.current.handleEditSubmit(U1, 'Neu formulierte Frage');
    });

    await waitFor(() => expect(streamSend).toHaveBeenCalledTimes(1));
    expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringContaining(`/api/chats/${ORIGINAL_CHAT}/branch`), {});
    expect(result.current.activeChatId).toBe(BRANCH_CHAT);
    const [, message, , editParentId] = streamSend.mock.calls[0];
    expect(message).toBe('Neu formulierte Frage');
    expect(editParentId).toBeNull();
  });

  it('turns read-only when a branch is refused because the topic went offline', async () => {
    const onReadOnly = vi.fn();
    const { result } = renderUseChat(undefined, undefined, onReadOnly);
    mockedAxios.isAxiosError.mockReturnValueOnce(true);
    mockedAxios.post.mockRejectedValueOnce(Object.assign(new Error('403'), {
      isAxiosError: true, response: { status: 403, data: { code: 'kb_not_published_readonly' } },
    }));
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([[U1, { id: U1, role: 'user', content: 'Alte Frage', childIds: [] }]]));
      result.current.setActiveLeafId(U1);
    });
    await act(async () => { await result.current.handleEditSubmit(U1, 'Neu formulierte Frage'); });
    expect(onReadOnly).toHaveBeenCalledWith(expect.objectContaining({ id: 'kb1' }));
    expect(toastError).toHaveBeenCalledWith('errorKbNotPublishedReadOnly');
    expect(result.current.draft.get()).toBe('Neu formulierte Frage');
  });

  it('keeps the edited question in the new branch when the branch cannot be loaded', async () => {
    const { result } = renderUseChat();
    mockBranch(undefined, []);
    mockedAxios.get.mockReset();
    mockedAxios.get.mockRejectedValueOnce(new Error('offline'));
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([[U1, { id: U1, role: 'user', content: 'Alte Frage', childIds: [] }]]));
      result.current.setActiveLeafId(U1);
    });
    await act(async () => { await result.current.handleEditSubmit(U1, 'Neu formulierte Frage'); });
    expect(streamSend).not.toHaveBeenCalled();
    expect(result.current.activeChatId).toBe(BRANCH_CHAT);
    expect(result.current.draft.get()).toBe('Neu formulierte Frage');
  });

  // A later question: the branch copies the chat up to the answer before it,
  // and the edit hangs under the branch's COPY of that answer.
  it('hängt eine spätere Frage an die Kopie der vorigen Antwort im neuen Zweig', async () => {
    const { result } = renderUseChat();
    mockBranch(A0_COPY, [{ id: A0_COPY, role: 'ai', content: 'Antwort 0' }]);
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([
        [A0, { id: A0, role: 'ai', content: 'Antwort 0', childIds: [U1] }],
        [U1, { id: U1, role: 'user', content: 'Alte Frage', parentMessageId: A0, childIds: [] }],
      ]));
      result.current.setActiveLeafId(U1);
    });

    await act(async () => {
      result.current.handleEditSubmit(U1, 'Neu formulierte Frage');
    });

    await waitFor(() => expect(streamSend).toHaveBeenCalledTimes(1));
    expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringContaining('/branch'), { messageId: A0 });
    const [, , , editParentId] = streamSend.mock.calls[0];
    expect(editParentId).toBe(A0_COPY);
  });

  // Oracle: the send resolves when the server accepted the turn, not when
  // the answer has finished streaming — PromptInput clears its attachment
  // chips on that resolution.
  it('meldet die Annahme, bevor die Antwort fertig gestreamt ist', async () => {
    const { result } = renderUseChat();
    streamSend.mockImplementationOnce((_e: unknown, _m: unknown, _l: unknown, _p: unknown, opts?: { onAccepted?: () => void }) => {
      opts?.onAccepted?.();
      return new Promise(() => {}); // the answer never finishes in this test
    });
    act(() => {
      result.current.draft.set('Frage');
    });
    let sent: boolean | undefined;
    await act(async () => {
      sent = await result.current.handleSendMessage({ preventDefault: () => {} } as React.FormEvent);
    });
    expect(sent).toBe(true);
  });

  it('acknowledges a stored submission after the selection changes', async () => {
    const { result } = renderUseChat();
    let finish!: () => void;
    streamSend.mockReturnValueOnce(new Promise(resolve => { finish = () => resolve(true); }));
    let submitted!: Promise<boolean>;
    act(() => {
      result.current.draft.set('Question');
      submitted = result.current.handleSendMessage({ preventDefault: vi.fn() } as unknown as React.FormEvent);
      expect(streamSend).toHaveBeenCalledOnce();
    });
    mockedAxios.get.mockResolvedValueOnce({ data: [] });
    await act(async () => { await result.current.handleSelectChat({ id: 'B' } as ChatEntry); });
    finish();
    expect(await submitted).toBe(true);
  });

  // Oracle: an edit is a new question about the same files — the original's
  // attachments go with it, as ids for the request and chips for the bubble.
  it('nimmt die Anhänge der bearbeiteten Frage mit', async () => {
    const { result } = renderUseChat();
    const attachments = [{ userFileId: 'uf-1', name: 'ordnung.pdf', mime: 'application/pdf', size: 3 }];
    mockBranch(undefined, []);
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([
        [U1, { id: U1, role: 'user', content: 'Alte Frage', childIds: [], attachments }],
      ]));
      result.current.setActiveLeafId(U1);
    });

    await act(async () => {
      result.current.handleEditSubmit(U1, 'Neu formulierte Frage');
    });

    await waitFor(() => expect(streamSend).toHaveBeenCalledTimes(1));
    const [, , , , opts] = streamSend.mock.calls[0];
    expect(opts).toMatchObject({ attachmentIds: ['uf-1'], attachments });
  });
});

// „Verzweigen" on an answer opens a branch cut at that answer, ready for a
// different follow-up — it sends nothing by itself.
describe('useChat.handleForkFromMessage', () => {
  const A1 = '22222222-2222-4222-8222-222222222222';

  it('öffnet einen neuen Chat ab der Antwort, ohne etwas zu senden', async () => {
    const { result } = renderUseChat();
    mockBranch('66666666-6666-4666-8666-666666666666', [{ id: '66666666-6666-4666-8666-666666666666', role: 'ai', content: 'Antwort 1' }]);
    act(() => { result.current.setActiveChatId(ORIGINAL_CHAT); });

    await act(async () => {
      await result.current.handleForkFromMessage(A1);
    });

    expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringContaining(`/api/chats/${ORIGINAL_CHAT}/branch`), { messageId: A1 });
    expect(result.current.activeChatId).toBe(BRANCH_CHAT);
    expect(result.current.messageTree.has('66666666-6666-4666-8666-666666666666')).toBe(true);
    expect(streamSend).not.toHaveBeenCalled();
  });

  it('takes the unsent composer text along into the branch', async () => {
    const { result } = renderUseChat();
    mockBranch('66666666-6666-4666-8666-666666666666', [{ id: '66666666-6666-4666-8666-666666666666', role: 'ai', content: 'Antwort 1' }]);
    act(() => { result.current.setActiveChatId(ORIGINAL_CHAT); });
    act(() => { result.current.draft.set('follow-up for the branch'); });

    await act(async () => {
      await result.current.handleForkFromMessage(A1);
    });

    expect(result.current.activeChatId).toBe(BRANCH_CHAT);
    expect(result.current.draft.get()).toBe('follow-up for the branch');
    expect(result.current.draft.entries()).toEqual({ [`chat:${BRANCH_CHAT}`]: 'follow-up for the branch' });
  });
});

// Wave 5 conflict surfacing, reload path: `GET /api/chats/:id/messages`
// carries `conflicts` as a bare array directly on the message row (task-3's
// binding wire shape — no `.conflicts.conflicts` nesting). handleSelectChat
// must map it straight onto Message.conflicts so a reloaded chat shows the
// same badge as a freshly streamed one.
describe('useChat.handleSelectChat — conflicts (reload path)', () => {
  const chat: ChatEntry = {
    id: 'c1', kbId: 'kb1', userId: 'u1', title: 'Chat', type: 'chat',
    createdAt: '2026-01-01', updatedAt: '2026-01-01',
  };

  it('übernimmt conflicts aus der Nachricht auf Message.conflicts', async () => {
    mockedAxios.get.mockResolvedValueOnce({
      data: [
        { id: 'u1', role: 'user', content: 'Wie hoch ist die Beitragshöhe?' },
        {
          id: 'a1', role: 'ai', content: 'Die Quellen widersprechen sich.',
          conflicts: [
            { claim: 'Beitragshöhe', sourceA: 1, sourceB: 2, kind: 'contradiction', newer: 'unknown', fileA: 'alt.md', fileB: 'neu.md' },
          ],
        },
      ],
    });
    const { result } = renderUseChat();

    await act(async () => {
      await result.current.handleSelectChat(chat);
    });

    const aiMsg = result.current.messageTree.get('a1');
    expect(aiMsg?.conflicts).toHaveLength(1);
    expect(aiMsg?.conflicts?.[0].claim).toBe('Beitragshöhe');
    expect(aiMsg?.conflicts?.[0].fileB).toBe('neu.md');
  });

  it('lässt conflicts undefined, wenn der Schlüssel im Response fehlt', async () => {
    mockedAxios.get.mockResolvedValueOnce({
      data: [
        { id: 'u2', role: 'user', content: 'Frage ohne Widerspruch' },
        { id: 'a2', role: 'ai', content: 'Antwort ohne Widerspruch' },
      ],
    });
    const { result } = renderUseChat();

    await act(async () => {
      await result.current.handleSelectChat(chat);
    });

    expect(result.current.messageTree.get('a2')?.conflicts).toBeUndefined();
  });
});

// The agent steps are stored with the answer (messages.trajectory) and come
// back on reload: handleSelectChat must put them on Message.trajectory, in
// the stored order, so the step timeline shows what it showed live.
describe('useChat.handleSelectChat — agent steps (reload path)', () => {
  const chat: ChatEntry = {
    id: 'c1', kbId: 'kb1', userId: 'u1', title: 'Chat', type: 'chat',
    createdAt: '2026-01-01', updatedAt: '2026-01-01',
  };

  it('übernimmt trajectory aus der Nachricht auf Message.trajectory', async () => {
    const trajectory = [
      { stage: 'plan', queries: ['Frist', 'Antrag'] },
      { stage: 'reasoning' },
      { stage: 'answer', decision: 'answered_after_plan' },
    ];
    mockedAxios.get.mockResolvedValueOnce({
      data: [
        { id: 'u1', role: 'user', content: 'Wann ist die Frist?' },
        { id: 'a1', role: 'ai', content: 'Am 1. März.', reasoning: 'Ich prüfe die PO.', trajectory },
      ],
    });
    const { result } = renderUseChat();
    await act(async () => {
      await result.current.handleSelectChat(chat);
    });
    expect(result.current.messageTree.get('a1')?.trajectory).toEqual(trajectory);
  });

  it('lässt trajectory undefined, wenn der Schlüssel fehlt', async () => {
    mockedAxios.get.mockResolvedValueOnce({
      data: [
        { id: 'u2', role: 'user', content: 'Frage' },
        { id: 'a2', role: 'ai', content: 'Antwort' },
      ],
    });
    const { result } = renderUseChat();
    await act(async () => {
      await result.current.handleSelectChat(chat);
    });
    expect(result.current.messageTree.get('a2')?.trajectory).toBeUndefined();
  });
});

/*
 * Opening a chat puts the caret in the prompt field. ORACLE: the convention
 * of chat apps the owner named (2026-11-11) — a new or an old chat opens with
 * the field focused — limited to a fine pointer, because on a touch screen
 * focus raises the on-screen keyboard. `document.activeElement` is the DOM's
 * own answer to where the caret is.
 */
describe('useChat — focus on the prompt field', () => {
  const stubPointer = (fine: boolean) => {
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: fine && query === '(pointer: fine)', media: query }));
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => { cb(0); return 0; });
  };
  const mountField = (result: { current: ReturnType<typeof useChat> }) => {
    const field = document.createElement('textarea');
    document.body.append(field);
    (result.current.textareaRef as { current: HTMLTextAreaElement | null }).current = field;
    return field;
  };
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.replaceChildren();
  });

  it('focuses the field when a new chat starts', () => {
    stubPointer(true);
    const { result } = renderUseChat();
    const field = mountField(result);
    act(() => result.current.handleNewChat());
    expect(document.activeElement).toBe(field);
  });

  it('focuses the field when an existing chat is opened', async () => {
    stubPointer(true);
    mockedAxios.get.mockResolvedValueOnce({ data: [] });
    const { result } = renderUseChat();
    const field = mountField(result);
    await act(async () => {
      await result.current.handleSelectChat({ id: 'c1', title: 'Alt', type: 'chat' } as ChatEntry);
    });
    expect(document.activeElement).toBe(field);
  });

  it('leaves focus alone on a touch screen', () => {
    stubPointer(false);
    const { result } = renderUseChat();
    const field = mountField(result);
    act(() => result.current.handleNewChat());
    expect(document.activeElement).not.toBe(field);
  });
});

// Fast switching (Alt+↓ twice, two quick clicks): the first chat's messages
// arriving last must not land under the second chat's id.
describe('useChat.handleSelectChat — a late response of an earlier selection', () => {
  const entry = (id: string): ChatEntry => ({
    id, kbId: 'kb1', userId: 'u1', title: id, type: 'chat',
    createdAt: '2026-01-01', updatedAt: '2026-01-01',
  });

  it('keeps the newer chat and reports the older load as overtaken', async () => {
    let releaseFirst!: (v: unknown) => void;
    mockedAxios.get
      .mockReturnValueOnce(new Promise(resolve => { releaseFirst = resolve; }) as never)
      .mockResolvedValueOnce({ data: [{ id: 'm2', role: 'user', content: 'zwei' }] });
    const { result } = renderUseChat();

    let first!: Promise<boolean>;
    let second!: boolean;
    await act(async () => {
      first = result.current.handleSelectChat(entry('c1'));
      second = await result.current.handleSelectChat(entry('c2'));
    });
    await act(async () => {
      releaseFirst({ data: [{ id: 'm1', role: 'user', content: 'eins' }] });
      expect(await first).toBe(false);
    });

    expect(second).toBe(true);
    expect(result.current.activeChatId).toBe('c2');
    expect(result.current.messageTree.has('m2')).toBe(true);
    expect(result.current.messageTree.has('m1')).toBe(false);
  });

  it('drops a load that a new chat overtook, and does not keep the send locked', async () => {
    let release!: (v: unknown) => void;
    mockedAxios.get.mockReturnValueOnce(new Promise(resolve => { release = resolve; }) as never);
    const { result } = renderUseChat();

    let load!: Promise<boolean>;
    act(() => { load = result.current.handleSelectChat(entry('c1')); });
    act(() => { result.current.handleNewChat(); });
    act(() => { result.current.draft.set('neu'); });
    await act(async () => {
      await result.current.handleSendMessage({ preventDefault: () => {} } as React.FormEvent);
    });
    expect(streamSend).toHaveBeenCalled();

    await act(async () => {
      release({ data: [{ id: 'm1', role: 'user', content: 'eins' }] });
      expect(await load).toBe(false);
    });
    expect(result.current.activeChatId).toBeNull();
    expect(result.current.messageTree.has('m1')).toBe(false);
  });

  it('keeps a failed chat empty and locked, even after an overtaken load', async () => {
    // A on screen; B requested, then C before B arrives; C fails.
    let releaseB!: (v: unknown) => void;
    mockedAxios.get
      .mockResolvedValueOnce({ data: [{ id: 'm1', role: 'user', content: 'eins' }] })
      .mockReturnValueOnce(new Promise(resolve => { releaseB = resolve; }) as never)
      .mockRejectedValueOnce(new Error('offline'));
    const { result } = renderUseChat();

    await act(async () => { await result.current.handleSelectChat(entry('c1')); });
    let b!: Promise<boolean>;
    let c!: boolean;
    await act(async () => {
      b = result.current.handleSelectChat(entry('c2'));
      c = await result.current.handleSelectChat(entry('c3'));
    });
    await act(async () => {
      releaseB({ data: [{ id: 'm2', role: 'user', content: 'zwei' }] });
      expect(await b).toBe(false);
    });

    expect(c).toBe(false);
    // The URL's chat stays (no history entry is written), with nothing of A's under it.
    expect(result.current.activeChatId).toBe('c3');
    expect(result.current.messageTree.size).toBe(0);
    act(() => { result.current.draft.set('Folgefrage'); });
    // The failed load toasted already: only a toast from the send itself counts.
    toastError.mockClear();
    await act(async () => {
      await result.current.handleSendMessage({ preventDefault: () => {} } as React.FormEvent);
    });
    expect(streamSend).not.toHaveBeenCalled();
    expect(result.current.chatLoadFailed).toBe(true);
    expect(toastError).toHaveBeenCalledWith('chatLoadError');

    // A new chat lifts the lock.
    act(() => { result.current.handleNewChat(); });
    act(() => { result.current.draft.set('Neu'); });
    await act(async () => {
      await result.current.handleSendMessage({ preventDefault: () => {} } as React.FormEvent);
    });
    expect(streamSend).toHaveBeenCalledTimes(1);
  });

  it('forgets an earlier failure as soon as the next load starts', async () => {
    let release!: (v: unknown) => void;
    mockedAxios.get
      .mockRejectedValueOnce(new Error('offline'))
      .mockReturnValueOnce(new Promise(resolve => { release = resolve; }) as never)
      .mockRejectedValueOnce(new Error('offline'));
    const { result } = renderUseChat();

    await act(async () => { await result.current.handleSelectChat(entry('c1')); });
    // Double click on B: the first request is overtaken by the second.
    let first!: Promise<boolean>;
    act(() => { first = result.current.handleSelectChat(entry('c2')); });
    expect(result.current.chatLoadFailed).toBe(false);
    let second!: boolean;
    await act(async () => { second = await result.current.handleSelectChat(entry('c2')); });
    await act(async () => {
      release({ data: [{ id: 'm2', role: 'user', content: 'zwei' }] });
      expect(await first).toBe(false);
    });
    expect(second).toBe(false);
    expect(result.current.chatLoadFailed).toBe(true);
  });

  it('retries the same chat when it is selected again', async () => {
    mockedAxios.get
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ data: [{ id: 'm1', role: 'user', content: 'eins' }] });
    const { result } = renderUseChat();

    await act(async () => { await result.current.handleSelectChat(entry('c1')); });
    expect(result.current.chatLoadFailed).toBe(true);
    let opened!: boolean;
    await act(async () => { opened = await result.current.handleSelectChat(entry('c1')); });

    expect(opened).toBe(true);
    expect(result.current.chatLoadFailed).toBe(false);
    expect(result.current.messageTree.has('m1')).toBe(true);
    act(() => { result.current.draft.set('Folgefrage'); });
    await act(async () => {
      await result.current.handleSendMessage({ preventDefault: () => {} } as React.FormEvent);
    });
    expect(streamSend).toHaveBeenCalledTimes(1);
  });
  const U1 = '11111111-1111-4111-8111-111111111111';
  const A1 = '22222222-2222-4222-8222-222222222222';
  function withAnsweredTurn(result: { current: ReturnType<typeof useChat> }) {
    act(() => {
      result.current.setActiveChatId('chat-original');
      result.current.setMessageTree(new Map([
        [U1, { id: U1, role: 'user', content: 'Frage', childIds: [A1] }],
        [A1, { id: A1, role: 'ai', content: 'Antwort', parentMessageId: U1, childIds: [] }],
      ]));
      result.current.setActiveLeafId(A1);
    });
  }

  it('does not pull the user back into a branch made while they moved on', async () => {
    const { result } = renderUseChat();
    withAnsweredTurn(result);
    let releasePost!: (v: unknown) => void;
    mockedAxios.post.mockReturnValueOnce(new Promise(resolve => { releasePost = resolve; }) as never);
    mockedAxios.get.mockResolvedValueOnce({ data: [{ id: 'm9', role: 'user', content: 'neun' }] });

    let regenerating!: Promise<void>;
    act(() => { regenerating = result.current.handleRegenerate(A1); });
    await act(async () => { await result.current.handleSelectChat(entry('chat-other')); });
    await act(async () => {
      releasePost({ data: { ...entry('chat-branch'), copiedMessageId: 'copy' } });
      await regenerating;
    });

    expect(result.current.activeChatId).toBe('chat-other');
    expect(streamSend).not.toHaveBeenCalled();
  });

  it('branches nothing while a chat is still loading', async () => {
    const { result } = renderUseChat();
    withAnsweredTurn(result);
    mockedAxios.get.mockReturnValueOnce(new Promise(() => {}) as never);

    act(() => { void result.current.handleSelectChat(entry('chat-other')); });
    await act(async () => { await result.current.handleForkFromMessage(A1); });

    expect(mockedAxios.post).not.toHaveBeenCalled();
  });
});

function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() { return data.size; },
    clear: () => data.clear(),
    getItem: (k: string) => data.get(k) ?? null,
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    removeItem: (k: string) => { data.delete(k); },
    setItem: (k: string, v: string) => { data.set(k, v); },
  } as Storage;
}

// The composer shows the draft of the open chat, not one text for all of them.
describe('useChat composer draft per chat', () => {
  const entry = (id: string): ChatEntry => ({
    id, kbId: 'kb1', userId: 'u1', title: id, type: 'chat', createdAt: '2026-01-01', updatedAt: '2026-01-01',
  } as ChatEntry);
  const openChat = async (result: { current: ReturnType<typeof useChat> }, id: string) => {
    mockedAxios.get.mockResolvedValueOnce({ data: [] });
    await act(async () => { await result.current.handleSelectChat(entry(id)); });
  };

  beforeEach(() => { vi.stubGlobal('sessionStorage', memoryStorage()); });
  afterEach(() => { vi.unstubAllGlobals(); });

  it('keeps one draft per chat while switching', async () => {
    const { result } = renderUseChat();
    act(() => { result.current.draft.set('new chat text'); });
    await openChat(result, 'a');
    expect(result.current.draft.get()).toBe('');
    act(() => { result.current.draft.set('text of a'); });
    await openChat(result, 'b');
    expect(result.current.draft.get()).toBe('');
    act(() => { result.current.draft.set('text of b'); });
    await openChat(result, 'a');
    expect(result.current.draft.get()).toBe('text of a');
    act(() => { result.current.handleNewChat(); });
    expect(result.current.draft.get()).toBe('new chat text');
    await openChat(result, 'b');
    expect(result.current.draft.get()).toBe('text of b');
  });

  it('leaves the draft alone when the same chat is opened again', async () => {
    const { result } = renderUseChat();
    await openChat(result, 'a');
    act(() => { result.current.draft.set('typed'); });
    await openChat(result, 'a');
    expect(result.current.draft.get()).toBe('typed');
  });

  it('files text typed while a first send streams under the chat the stream names', async () => {
    const { result } = renderUseChat();
    act(() => { result.current.draft.set('typed while it streams'); });
    act(() => { streamProps.current?.setActiveChatId('created'); });
    expect(result.current.draft.get()).toBe('typed while it streams');
    await openChat(result, 'other');
    expect(result.current.draft.get()).toBe('');
    act(() => { result.current.handleNewChat(); });
    expect(result.current.draft.get()).toBe('');
    await openChat(result, 'created');
    expect(result.current.draft.get()).toBe('typed while it streams');
  });

  it('files text typed after a first send under its chat when the user left before the id came', async () => {
    const { result } = renderUseChat();
    // The stream starts a first send in the new-chat slot.
    const named = streamProps.current?.onFirstSend?.();
    act(() => { result.current.draft.set('typed while it streams'); });
    await openChat(result, 'other');
    act(() => { named?.('created'); });
    act(() => { result.current.handleNewChat(); });
    expect(result.current.draft.get()).toBe('');
    await openChat(result, 'created');
    expect(result.current.draft.get()).toBe('typed while it streams');
  });

  it('leaves the active new-chat draft in place on a hidden admission', () => {
    const { result } = renderUseChat();
    const named = streamProps.current?.onFirstSend?.();
    result.current.draft.set('on screen');
    named?.('created');
    expect(result.current.draft.entries()).toEqual({ 'new:kb:kb1': 'on screen' });
  });

  it('puts a question refused after the user left back into its own chat', async () => {
    const { result } = renderUseChat();
    await openChat(result, 'a');
    let finish!: (accepted: boolean) => void;
    streamSend.mockReturnValueOnce(new Promise<boolean>(resolve => { finish = resolve; }));
    act(() => { result.current.draft.set('question in a'); });
    let send!: Promise<boolean>;
    act(() => { send = result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent); });
    await openChat(result, 'b');
    await act(async () => { finish(false); await send; });
    expect(result.current.draft.get()).toBe('');
    await openChat(result, 'a');
    expect(result.current.draft.get()).toBe('question in a');
  });

  it('gives each of two overlapping first sends only its own follow-up', async () => {
    const { result } = renderUseChat();
    const namedA = streamProps.current?.onFirstSend?.();
    await openChat(result, 'other');
    act(() => { result.current.handleNewChat(); });
    const namedB = streamProps.current?.onFirstSend?.();
    act(() => { result.current.draft.set('follow-up for b'); });
    await openChat(result, 'other');
    act(() => { namedA?.('chat-a'); });
    act(() => { namedB?.('chat-b'); });
    await openChat(result, 'chat-a');
    expect(result.current.draft.get()).toBe('');
    await openChat(result, 'chat-b');
    expect(result.current.draft.get()).toBe('follow-up for b');
  });

  it('excludes a deleted chat from the expiry stash and ignores its late refusal', async () => {
    const { stashLiveDrafts, takeStashedDrafts } = await import('../utils/composerDraftStash');
    const { result } = renderUseChat();
    await openChat(result, 'a');
    let refuse!: (accepted: boolean) => void;
    streamSend.mockReturnValueOnce(new Promise<boolean>(resolve => { refuse = resolve; }));
    let send!: Promise<boolean>;
    act(() => {
      result.current.draft.set('pending question');
      send = result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent);
    });
    expect(result.current.draft.entries()).toEqual({ 'chat:a': 'pending question' });
    showConfirm.mockResolvedValueOnce(true);
    mockedAxios.delete.mockResolvedValueOnce({});
    await act(async () => { await result.current.handleDeleteChats(['a']); });
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toBeNull();
    await act(async () => { refuse(false); expect(await send).toBe(false); });
    expect(result.current.draft.entries()).toEqual({});
  });

  it('forgets the draft of a deleted chat', async () => {
    const { result } = renderUseChat();
    await openChat(result, 'a');
    act(() => { result.current.draft.set('text of a'); });
    await openChat(result, 'b');
    showConfirm.mockResolvedValueOnce(true);
    mockedAxios.delete.mockResolvedValueOnce({});
    await act(async () => { await result.current.handleDeleteChat('a', { stopPropagation() {} } as React.MouseEvent); });
    await openChat(result, 'a');
    expect(result.current.draft.get()).toBe('');
  });

  it('sends an edited question without touching the follow-up in the composer', async () => {
    const U1 = '11111111-1111-4111-8111-111111111111';
    const { result } = renderUseChat();
    streamSend.mockResolvedValueOnce(true);
    mockBranch(undefined, []);
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([[U1, { id: U1, role: 'user', content: 'Alte Frage', childIds: [] }]]));
      result.current.setActiveLeafId(U1);
    });
    act(() => { result.current.draft.set('a follow-up'); });
    await act(async () => { await result.current.handleEditSubmit(U1, 'Neu formulierte Frage'); });
    expect(streamSend).toHaveBeenCalledWith(expect.anything(), 'Neu formulierte Frage', expect.anything(), null, expect.anything());
    expect(result.current.activeChatId).toBe(BRANCH_CHAT);
    expect(result.current.draft.get()).toBe('a follow-up');
    expect(result.current.draft.entries()).toEqual({ [`chat:${BRANCH_CHAT}`]: 'a follow-up' });
  });

  it('keeps the follow-up in the chat when the edit could not branch', async () => {
    const U1 = '11111111-1111-4111-8111-111111111111';
    const { result } = renderUseChat();
    mockedAxios.post.mockRejectedValueOnce(new Error('offline'));
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([[U1, { id: U1, role: 'user', content: 'Alte Frage', childIds: [] }]]));
    });
    act(() => { result.current.draft.set('a follow-up'); });
    await act(async () => { await result.current.handleEditSubmit(U1, 'Neu formulierte Frage'); });
    expect(streamSend).not.toHaveBeenCalled();
    expect(result.current.draft.get()).toBe('a follow-up');
  });

  it('takes the edited text along into its branch and leaves no draft behind', async () => {
    const U1 = '11111111-1111-4111-8111-111111111111';
    const { result } = renderUseChat();
    streamSend.mockResolvedValueOnce(true);
    mockBranch(undefined, []);
    act(() => {
      result.current.setActiveChatId(ORIGINAL_CHAT);
      result.current.setMessageTree(new Map([[U1, { id: U1, role: 'user', content: 'Alte Frage', childIds: [] }]]));
      result.current.setActiveLeafId(U1);
    });
    await act(async () => { await result.current.handleEditSubmit(U1, 'Neu formulierte Frage'); });
    expect(result.current.activeChatId).toBe(BRANCH_CHAT);
    expect(result.current.draft.get()).toBe('');
    expect(result.current.draft.entries()).toEqual({});
  });

  it('puts a refused first question back into the new-chat draft and nowhere else', async () => {
    const { result } = renderUseChat();
    streamSend.mockResolvedValueOnce(false);
    act(() => { result.current.draft.set('First question'); });
    await act(async () => {
      await result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent);
    });
    expect(result.current.draft.get()).toBe('First question');
    expect(result.current.draft.entries()).toEqual({ 'new:kb:kb1': 'First question' });
  });
});

// #200: unsent text must survive the end of a session. The 401 of a send in
// flight reaches the app before the send reports back, so the text of a turn
// not yet accepted has to be part of what is parked.
describe('useChat composer draft across a session end', () => {
  beforeEach(() => { vi.stubGlobal('sessionStorage', memoryStorage()); });
  afterEach(() => { vi.unstubAllGlobals(); });

  it('parks the text of a send that is still in flight', async () => {
    const { stashLiveDrafts } = await import('../utils/composerDraftStash');
    const { result } = renderUseChat(undefined, 'u1');
    let finish!: (accepted: boolean) => void;
    streamSend.mockReturnValueOnce(new Promise<boolean>(resolve => { finish = resolve; }));
    act(() => { result.current.draft.set('The question that was being sent'); });
    let send!: Promise<boolean>;
    act(() => {
      send = result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent);
    });
    expect(result.current.draft.get()).toBe('');

    stashLiveDrafts();
    const { takeStashedDrafts } = await import('../utils/composerDraftStash');
    expect(takeStashedDrafts('u1')).toEqual({ 'new:kb:kb1': 'The question that was being sent' });

    await act(async () => { finish(false); await send; });
  });

  it('parks a submitted question the user already replaced with new typing', async () => {
    const { stashLiveDrafts, takeStashedDrafts } = await import('../utils/composerDraftStash');
    const { result } = renderUseChat(undefined, 'u1');
    let finish!: (accepted: boolean) => void;
    streamSend.mockReturnValueOnce(new Promise<boolean>(resolve => { finish = resolve; }));
    act(() => { result.current.draft.set('submitted question'); });
    const revision = result.current.draft.getRevision();
    // The composer captured its text, then the user typed on (attachments still converting).
    act(() => { result.current.draft.set('next thought'); });
    let send!: Promise<boolean>;
    act(() => {
      send = result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent, { text: 'submitted question', revision });
    });
    expect(result.current.draft.get()).toBe('next thought');
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toEqual({ 'new:kb:kb1': 'submitted question\n\nnext thought' });
    await act(async () => { finish(false); await send; });
    expect(result.current.draft.get()).toBe('next thought');
  });

  it('keeps the composer text when an upload-only start sends the topic\'s instruction', async () => {
    const { result } = renderUseChat();
    streamSend.mockResolvedValueOnce(true);
    act(() => { result.current.draft.set('my own words'); });
    const revision = result.current.draft.getRevision();
    await act(async () => {
      await result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent,
        { text: 'my own words', revision, uploadStart: 'Fasse die Datei zusammen' });
    });
    expect(streamSend).toHaveBeenCalledWith(expect.anything(), 'Fasse die Datei zusammen', null, undefined, expect.anything());
    expect(result.current.draft.get()).toBe('my own words');
  });

  it('parks nothing once the server accepted the turn', async () => {
    const { stashLiveDrafts, takeStashedDrafts } = await import('../utils/composerDraftStash');
    const { result } = renderUseChat(undefined, 'u1');
    streamSend.mockImplementationOnce((_e, _text, _leaf, _parent, opts: { onAccepted: () => void }) => {
      opts.onAccepted();
      return new Promise<boolean>(() => {});
    });
    act(() => { result.current.draft.set('Accepted question'); });
    await act(async () => {
      await result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent);
    });
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toBeNull();
  });

  it('brings every chat\'s text back into the next session of the same user', async () => {
    const { stashLiveDrafts } = await import('../utils/composerDraftStash');
    const first = renderUseChat(undefined, 'u1');
    act(() => { first.result.current.draft.set('new chat text'); });
    await act(async () => {
      mockedAxios.get.mockResolvedValueOnce({ data: [] });
      await first.result.current.handleSelectChat({ id: 'a', kbId: 'kb1', type: 'chat' } as ChatEntry);
    });
    act(() => { first.result.current.draft.set('text of a'); });
    stashLiveDrafts();
    first.unmount();

    const second = renderUseChat(undefined, 'u1');
    expect(second.result.current.draft.get()).toBe('new chat text');
    await act(async () => {
      mockedAxios.get.mockResolvedValueOnce({ data: [] });
      await second.result.current.handleSelectChat({ id: 'a', kbId: 'kb1', type: 'chat' } as ChatEntry);
    });
    expect(second.result.current.draft.get()).toBe('text of a');
  });

  it('shows another user nothing', async () => {
    const { stashLiveDrafts } = await import('../utils/composerDraftStash');
    const first = renderUseChat(undefined, 'u1');
    act(() => { first.result.current.draft.set('private text'); });
    stashLiveDrafts();
    first.unmount();

    const second = renderUseChat(undefined, 'u2');
    expect(second.result.current.draft.get()).toBe('');
    expect(second.result.current.draft.entries()).toEqual({});
  });
});

// An agent chat branches like a topic chat, with three differences the view
// and the server need: the frame is told (it owns the URL), a branch the user
// walked away from is not opened or sent into, and the first question typed
// into a fork names the answer it was forked at.
// Oracle: docs/api-contracts/agent-chat.md, "Branching".
describe('useChat — branching an agent chat', () => {
  const U1 = '11111111-1111-4111-8111-111111111111';
  const A1 = '22222222-2222-4222-8222-222222222222';
  const A1_COPY = '66666666-6666-4666-8666-666666666666';
  const U1_COPY = '33333333-3333-4333-8333-333333333333';
  const onBranched = vi.fn();
  const agent = { agentId: 'atlas', onAdmitted: vi.fn(), onKbMismatch: vi.fn(), onKbUnavailable: vi.fn(), onBranched };
  const renderAgentChat = () => {
    const draftStore = createComposerDraftStore();
    const hook = renderHook(() => useChat({ draftStore, agent, currentKb: null, files: [], enhance: null, reasoningEnabled: false, webSearchEnabled: undefined, reasoningLevel: 'low' }));
    act(() => {
      hook.result.current.setActiveChatId(ORIGINAL_CHAT);
      hook.result.current.setMessageTree(new Map([
        [U1, { id: U1, role: 'user', content: 'Frage', childIds: [A1] }],
        [A1, { id: A1, role: 'ai', content: 'Antwort', parentMessageId: U1, childIds: [] }],
      ]));
      hook.result.current.setActiveLeafId(A1);
    });
    return hook;
  };
  const branchRow = { id: BRANCH_CHAT, kbId: '', userId: 'u1', title: 'Chat', type: 'agent', createdAt: '2026-01-01', updatedAt: '2026-01-01' };
  const send = (result: { current: ReturnType<typeof useChat> }, text: string) =>
    result.current.handleSendMessage({ preventDefault() {} } as React.FormEvent, { text, revision: result.current.draft.getRevision() });

  it('tells the frame, and anchors only the first question of a fork', async () => {
    const { result } = renderAgentChat();
    act(() => {
      result.current.draft.switchTo(`chat:${ORIGINAL_CHAT}`);
      result.current.draft.set('Follow-up for the fork');
    });
    mockedAxios.post.mockResolvedValueOnce({ data: { ...branchRow, copiedMessageId: A1_COPY } });
    mockedAxios.get.mockResolvedValueOnce({ data: [{ id: A1_COPY, role: 'ai', content: 'Antwort' }] });
    await act(async () => { await result.current.handleForkFromMessage(A1); });
    expect(onBranched).toHaveBeenCalledWith(expect.objectContaining({ id: BRANCH_CHAT }), true);
    expect(result.current.draft.entries()).toEqual({ [`chat:${BRANCH_CHAT}`]: 'Follow-up for the fork' });
    expect(streamSend).not.toHaveBeenCalled();

    streamSend.mockResolvedValue(true);
    await act(async () => { await send(result, 'Erste Frage im Fork'); });
    await act(async () => { await send(result, 'Zweite Frage'); });
    expect(streamSend.mock.calls.map(call => call[3])).toEqual([A1_COPY, undefined]);
  });

  it.each(['a new chat', 'leaving the view'])('neither opens nor answers a branch made while %s', async how => {
    const { result, unmount } = renderAgentChat();
    let respond!: (value: unknown) => void;
    mockedAxios.post.mockReturnValueOnce(new Promise(resolve => { respond = resolve; }) as never);
    let regenerate!: Promise<void>;
    act(() => { regenerate = result.current.handleRegenerate(A1); });
    if (how === 'a new chat') act(() => { result.current.handleNewChat(); });
    else unmount();
    await act(async () => {
      respond({ data: { ...branchRow, copiedMessageId: U1_COPY } });
      await regenerate;
    });
    expect(onBranched).toHaveBeenCalledWith(expect.objectContaining({ id: BRANCH_CHAT }), false);
    expect(onBranched).not.toHaveBeenCalledWith(expect.anything(), true);
    expect(mockedAxios.get).not.toHaveBeenCalled();
    expect(streamSend).not.toHaveBeenCalled();
  });
});
