import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import axios from 'axios';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ChatTurnContext } from '../chatTurns/context';
import { turnNoticeKey } from '../chatTurns/notice';
import { ChatTurnStore } from '../chatTurns/store';
import type { ChatEntry, FileEntry, KnowledgeBase, Message } from '../types';
import { createComposerDraftStore } from './composerDraft';
import { useChat } from './useChat';
import type { AgentChatTarget } from './useChatAgent';

const { fetch, errorToast } = vi.hoisted(() => ({ fetch: vi.fn<typeof globalThis.fetch>(), errorToast: vi.fn() }));
vi.mock('axios');
vi.mock('../api', () => ({ API_BASE_URL: '', authFetch: fetch }));
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => ({ language: 'de', t: (key: string) => key }) }));
vi.mock('../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm: vi.fn(), showPrompt: vi.fn() }) }));
vi.mock('../contexts/ToastContext', () => ({ useToast: () => ({ error: errorToast }) }));

const files = [{ id: 'file', selected: true }] as FileEntry[];
const chats = (id: string, kbId = 'kb-a'): ChatEntry => ({
  id, kbId, title: id, userId: 'owner', createdAt: '2026-01-01', updatedAt: '2026-01-01',
});
const transcript = (id: string): Message[] => [
  { id: `${id}-question`, role: 'user', content: `Question in ${id}` },
  { id: `${id}-answer`, parentMessageId: `${id}-question`, role: 'ai', content: `Answer in ${id}` },
];

function attachment(chatId?: string, turnId?: string) {
  let stream!: ReadableStreamDefaultController<Uint8Array>;
  const cancel = vi.fn();
  const body = new ReadableStream<Uint8Array>({ start(controller) { stream = controller; }, cancel });
  const encoder = new TextEncoder();
  const write = (raw: string) => stream.enqueue(encoder.encode(raw));
  return {
    response: new Response(body, {
      headers: chatId && turnId ? { 'X-Chat-Id': chatId, 'X-Chat-Turn-Id': turnId } : undefined,
    }),
    event: (data: unknown, id?: number, event?: string) => write(
      `${id === undefined ? '' : `id: ${id}\n`}${event ? `event: ${event}\n` : ''}data: ${JSON.stringify(data)}\n\n`,
    ),
    close: () => stream.close(),
    done: () => { write('data: [DONE]\n\n'); stream.close(); },
    cancel,
  };
}

const event = { preventDefault() {} } as React.FormEvent;
const stores: ChatTurnStore[] = [];
function mount(kbId = 'kb-a', onOpenRunningTurn?: (chatId: string) => void, agent?: AgentChatTarget) {
  const store = new ChatTurnStore();
  stores.push(store);
  const wrapper = ({ children }: { children: ReactNode }) => <ChatTurnContext.Provider value={store}>{children}</ChatTurnContext.Provider>;
  const draftStore = createComposerDraftStore();
  const hook = renderHook(({ kbId, visible }) => useChat({
    draftStore, agent,
    currentKb: { id: kbId, name: kbId } as KnowledgeBase, files, enhance: null,
    reasoningEnabled: false, webSearchEnabled: undefined, reasoningLevel: 'low', chatVisible: visible, onOpenRunningTurn,
  }), { wrapper, initialProps: { kbId, visible: true } });
  const send = async (text: string) => {
    await act(async () => {
      hook.result.current.draft.set(text);
      expect(await hook.result.current.handleSendMessage(event)).toBe(true);
    });
  };
  return { ...hook, store, draftStore, send };
}

function postBody(index: number) {
  return JSON.parse(fetch.mock.calls[index]?.[1]?.body as string);
}

beforeEach(() => {
  fetch.mockReset();
  errorToast.mockClear();
  vi.mocked(axios.post).mockReset();
  vi.mocked(axios.get).mockReset();
  vi.mocked(axios.get).mockImplementation(async url => ({ data: transcript(url.split('/').at(-2)!) }));
});
afterEach(() => {
  cleanup();
  stores.splice(0).forEach(store => store.disconnect());
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('chat turn isolation', () => {
  it('keeps chat B and its next parent intact when the legacy save frame for A arrives late', async () => {
    const a = attachment();
    const b = attachment();
    fetch.mockResolvedValueOnce(a.response).mockResolvedValueOnce(b.response);
    const { result, send } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await send('Follow-up in A');
    await act(async () => { await result.current.handleSelectChat(chats('b')); });
    await act(async () => {
      a.event({ userMessageId: 'a-late-question', content: 'Late text in A' });
      a.event({ aiMessageId: 'a-late-answer' });
      a.done();
    });
    expect(result.current.messages).toEqual(expect.arrayContaining([expect.objectContaining({ id: 'b-answer' })]));
    expect(result.current.activeLeafId).toBe('b-answer');
    expect(result.current.messageTree.has('a-late-answer')).toBe(false);
    await send('Follow-up in B');
    expect(postBody(1)).toMatchObject({ chatId: 'b', parentMessageId: 'b-answer' });
    await act(async () => { b.done(); });
  });

  it('runs two topics independently, stays attached across views, and stops only the selected turn', async () => {
    const a = attachment('a', 'turn-a');
    const b = attachment('b', 'turn-b');
    fetch.mockResolvedValueOnce(a.response).mockResolvedValueOnce(b.response)
      .mockResolvedValueOnce(Response.json({ status: 'running', cancelRequestedAt: '2026-01-01' }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    const { result, store, rerender, send } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await send('Follow-up in A');
    await act(async () => {
      a.event({ chatId: 'a', turnId: 'turn-a', questionMessageId: 'a-new-q', answerMessageId: 'a-new-a' }, undefined, 'admitted');
      a.event({ content: 'A is working' }, 1);
    });
    expect(result.current.messages.at(-1)).toMatchObject({ id: 'a-new-a', content: 'A is working' });

    rerender({ kbId: 'kb-a', visible: false });
    expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(false);
    rerender({ kbId: 'kb-b', visible: true });
    await act(async () => { await result.current.handleSelectChat(chats('b', 'kb-b')); });
    await send('Follow-up in B');
    await act(async () => {
      b.event({ chatId: 'b', turnId: 'turn-b', questionMessageId: 'b-new-q', answerMessageId: 'b-new-a' }, undefined, 'admitted');
      b.event({ content: 'B is working' }, 1);
      a.event({ content: ' and finished.' }, 2);
      a.event({ aiMessageId: 'a-new-a' }, 3);
      a.event({ status: 'finished', completionRevision: 1 }, undefined, 'terminal');
      a.done();
    });
    expect(store.marker('a')).toMatchObject({ turn: { status: 'finished', revision: 1 }, unread: true });
    expect(result.current.messages.at(-1)).toMatchObject({ id: 'b-new-a', content: 'B is working' });
    expect(result.current.messageTree.has('a-new-a')).toBe(false);
    expect(result.current.canStopTurn).toBe(true);
    await act(async () => result.current.stopTurn());
    expect(fetch.mock.calls[2]).toEqual(['/api/chats/b/turns/turn-b/cancel', expect.objectContaining({ method: 'POST' })]);
    expect(fetch.mock.calls[1][1]?.signal?.aborted).toBe(false);
    expect(result.current.stoppingTurn).toBe(true);

    await act(async () => {
      b.event({ status: 'stopped', completionRevision: 1 }, undefined, 'terminal');
      b.done();
    });
    expect(result.current.messages.at(-1)).toMatchObject({ content: 'B is working', turnStatus: 'stopped' });
    expect(store.marker('b')?.unread).toBe(true);
    await act(async () => result.current.markShownTurnRead());
    expect(fetch.mock.calls[3]).toEqual(['/api/chats/b/read', expect.objectContaining({ method: 'POST', body: '{"revision":1,"manual_unread_revision":0}' })]);
    expect(store.marker('b')?.unread).toBe(false);
    expect(store.marker('a')?.unread).toBe(true);
  });

  it.each(['navigated', 'revisited', 'signed out'])('handles a late agent admission after the user %s', async action => {
    const agent = { agentId: 'atlas', onAdmitted: vi.fn(), onKbMismatch: vi.fn(), onKbUnavailable: vi.fn() };
    let admit!: (response: Response) => void;
    fetch.mockReturnValueOnce(new Promise<Response>(resolve => { admit = resolve; }));
    const { result, unmount, draftStore, store } = mount(undefined, undefined, agent);
    let send!: Promise<boolean>;
    act(() => {
      result.current.draft.set('first question');
      send = result.current.handleSendMessage(event);
      result.current.draft.set('follow-up');
    });
    unmount();
    expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(false);
    if (action === 'signed out') {
      store.disconnect();
      expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(true);
    }
    if (action === 'revisited') draftStore.createCursor('new:agent:atlas').set('later visit');
    const response = attachment('created', 'turn');
    await act(async () => {
      admit(response.response);
      expect(await send).toBe(action !== 'signed out');
    });
    expect(agent.onAdmitted).not.toHaveBeenCalled();
    if (action === 'navigated') expect(draftStore.entries()).toEqual({ 'chat:created': 'follow-up' });
    else expect(draftStore.entries()).toEqual({ 'new:agent:atlas': action === 'revisited' ? 'later visit' : 'follow-up' });
  });

  it('does not hand a sent agent question back when its chat is left before the admission', async () => {
    const agent = { agentId: 'atlas', onAdmitted: vi.fn(), onKbMismatch: vi.fn(), onKbUnavailable: vi.fn() };
    vi.mocked(axios.get).mockResolvedValue({ data: [] });
    const { result, unmount, draftStore } = mount(undefined, undefined, agent);
    await act(async () => { await result.current.handleSelectChat({ ...chats('a', ''), type: 'agent', agentId: 'atlas' }); });
    let admit!: (response: Response) => void;
    fetch.mockReturnValueOnce(new Promise<Response>(resolve => { admit = resolve; }));
    const posts = fetch.mock.calls.length;
    let send!: Promise<boolean>;
    act(() => {
      result.current.draft.set('sent question');
      send = result.current.handleSendMessage(event);
    });
    unmount();
    expect(fetch.mock.calls[posts][1]?.signal?.aborted).toBe(false);
    await act(async () => {
      admit(attachment('a', 'turn').response);
      expect(await send).toBe(true);
    });
    expect(draftStore.entries()).toEqual({});
  });

  it('detaches with the app session and leaves the server turn alone', async () => {
    const active = attachment('a', 'turn-a');
    fetch.mockResolvedValueOnce(active.response);
    const { result, store, send, unmount } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await send('Follow-up in A');
    unmount();
    expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(false);
    active.event({ chatId: 'a', turnId: 'turn-a', questionMessageId: 'question', answerMessageId: 'answer' }, undefined, 'admitted');
    active.event({ content: 'Background text' }, 1);
    await waitFor(() => expect(store.chatAnswers('a')?.get('turn-a')?.patch.content).toBe('Background text'));
    store.disconnect();
    expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(true);
    expect(active.cancel).toHaveBeenCalledOnce();
    expect(fetch).toHaveBeenCalledOnce();
  });

});

describe('resuming a saved turn', () => {
  it('opens at the durable cursor, resumes after a dropped reader, and rolls back lost text on a gap', async () => {
    const first = attachment();
    const second = attachment();
    const snapshot = {
      id: 'turn-a', chatId: 'a', questionMessageId: 'a-question', answerMessageId: 'a-answer',
      status: 'running', completionRevision: 0, cursor: 9, content: 'Saved',
    };
    vi.mocked(axios.get).mockResolvedValue({
      data: [transcript('a')[0], { ...transcript('a')[1], content: 'Saved', turnStatus: 'running' }],
    });
    fetch.mockResolvedValueOnce(Response.json([snapshot])).mockResolvedValueOnce(first.response)
      .mockResolvedValueOnce(second.response)
      .mockResolvedValueOnce(Response.json([{ ...snapshot, status: 'failed', reason: 'interrupted', completionRevision: 3 }]));
    const { result, store } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await waitFor(() => expect(fetch.mock.calls[1]).toEqual(['/api/chats/a/turns/turn-a/stream',
      expect.objectContaining({ headers: expect.objectContaining({ 'Last-Event-ID': '9' }) })]));
    await act(async () => {
      first.event({ content: ' duplicate' }, 9);
      first.event({ content: ' and uncommitted' }, 10);
      first.event({ replaceText: 'Replaced' }, 12);
      first.close();
    });
    expect(result.current.messages.at(-1)?.content).toBe('Replaced');
    await waitFor(() => expect(fetch.mock.calls[2]?.[1]?.headers).toMatchObject({ 'Last-Event-ID': '12' }), { timeout: 1500 });
    await act(async () => {
      second.event({ reloadSnapshot: true }, undefined, 'gap');
      second.event({ content: ' ignore after gap' }, 13);
      second.close();
    });
    await waitFor(() => expect(result.current.messages.at(-1)).toMatchObject({
      turnStatus: 'failed', turnReason: 'interrupted', content: 'Saved',
    }), { timeout: 2500 });
    expect(store.marker('a')).toMatchObject({ turn: { status: 'failed', revision: 3 }, unread: true });
    expect(fetch.mock.calls[3]?.[0]).toBe('/api/chats/a/turns?turnId=turn-a');
    expect(fetch).toHaveBeenCalledTimes(4);
  });

  it('resumes a running snapshot after a gap with the replacement cursor', async () => {
    const beforeGap = attachment();
    const afterGap = attachment();
    const snapshot = { id: 'turn', chatId: 'a', questionMessageId: 'a-question', answerMessageId: 'a-answer', status: 'running', completionRevision: 0, cursor: 4, content: 'Snapshot' };
    vi.mocked(axios.get).mockResolvedValue({ data: [transcript('a')[0], { ...transcript('a')[1], turnStatus: 'running' }] });
    fetch.mockResolvedValueOnce(Response.json([snapshot])).mockResolvedValueOnce(beforeGap.response)
      .mockResolvedValueOnce(Response.json([{ ...snapshot, cursor: 8, content: 'New checkpoint' }]))
      .mockResolvedValueOnce(afterGap.response);
    const { result } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    await act(async () => { beforeGap.event({ reloadSnapshot: true }, undefined, 'gap'); });
    await waitFor(() => expect(fetch.mock.calls[3]?.[1]?.headers).toMatchObject({ 'Last-Event-ID': '8' }));
    expect(result.current.messages.at(-1)?.content).toBe('New checkpoint');
    await act(async () => {
      afterGap.event({ content: ' + replay' }, 9);
      afterGap.event({ status: 'finished', completionRevision: 1 }, undefined, 'terminal');
      afterGap.done();
    });
    expect(result.current.messages.at(-1)).toMatchObject({ content: 'New checkpoint + replay', turnStatus: 'finished' });
  });

  it.each(['terminal', 'notification'])('recovers checkpointed answer metadata at %s without losing later frames', async settlement => {
    const stream = attachment();
    const running = { ...transcript('a')[1], content: '', turnStatus: 'running' as const };
    const snapshot = {
      id: 'turn-a', chatId: 'a', questionMessageId: 'a-question', answerMessageId: running.id,
      status: 'running', completionRevision: 0, cursor: 9, content: 'Checkpoint',
    };
    const committed: Message = {
      ...running, content: 'Checkpoint answer', turnStatus: 'finished',
      sources: [{ fileName: 'notes.pdf', content: 'Source text', score: 1 }],
      reasoning: 'Reasoning before the checkpoint', trajectory: [{ stage: 'plan' }],
      structured_table: { columns: [], rows: [], totalFiles: 0, truncated: false },
      conflicts: [{ claim: 'Date', sourceA: 1, sourceB: 2, kind: 'contradiction', newer: 'unknown', fileA: 'a', fileB: 'b' }],
      verification: { verified: true, score: 81, issues: [] },
    };
    let deliverCommitted!: (rows: { data: Message[] }) => void;
    const committedRows = new Promise<{ data: Message[] }>(resolve => { deliverCommitted = resolve; });
    vi.mocked(axios.get).mockResolvedValueOnce({ data: [transcript('a')[0], running] }).mockReturnValue(committedRows);
    fetch.mockResolvedValueOnce(Response.json([snapshot])).mockResolvedValueOnce(stream.response);
    const { result, store } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await waitFor(() => expect(result.current.messages.at(-1)?.content).toBe('Checkpoint'));
    expect(result.current.messages.at(-1)?.sources).toBeUndefined();
    await act(async () => {
      if (settlement === 'notification') {
        store.receive({ chatId: 'a', kbId: 'kb-a', turn: { id: 'turn-a', status: 'finished', reason: null, revision: 1 }, unread: true });
      }
      stream.event({ content: ' answer' }, 10);
      stream.event({ aiMessageId: running.id }, 11);
      stream.event({ followUpQuestions: ['What next?'] }, 12);
      stream.event({ agentTrajectory: { stage: 'refine_complete', refined_text: 'Refined answer' } }, 13);
      if (settlement === 'terminal') {
        stream.event({ status: 'finished', completionRevision: 1 }, undefined, 'terminal');
        stream.done();
      }
    });
    expect(result.current.messages.at(-1)?.content).toBe('Refined answer');
    await act(async () => deliverCommitted({ data: [transcript('a')[0], committed] }));
    await waitFor(() => expect(result.current.messages.at(-1)).toMatchObject({
      ...committed, content: 'Refined answer', followUpQuestions: ['What next?'],
      trajectory: [{ stage: 'plan' }, { stage: 'refine_complete', refined_text: 'Refined answer' }],
    }));
    if (settlement === 'notification') {
      const verification = { verified: true, score: 95, issues: [] };
      await act(async () => {
        stream.event({ verification }, 14);
        stream.event({ status: 'finished', completionRevision: 1 }, undefined, 'terminal');
        stream.done();
      });
      expect(result.current.messages.at(-1)).toMatchObject({ verification, content: 'Refined answer', sources: committed.sources });
    }
  });

  it.each(['notification', 'terminal'])('shows interruption and enables Retry on AG-UI %s', async settlement => {
    const stream = attachment();
    const running = { ...transcript('a')[1], content: '', turnStatus: 'running' as const };
    const snapshot = {
      id: 'agent', chatId: 'a', questionMessageId: 'a-question', answerMessageId: running.id,
      status: 'running', completionRevision: 0, cursor: 9, content: 'Agent checkpoint',
      stateSnapshot: { type: 'STATE_SNAPSHOT' },
    };
    const failed = { ...running, content: 'Agent checkpoint', turnStatus: 'failed' as const, turnReason: 'interrupted' as const };
    vi.mocked(axios.get).mockResolvedValueOnce({ data: [transcript('a')[0], running] })
      .mockResolvedValue({ data: [transcript('a')[0], failed] });
    fetch.mockResolvedValueOnce(Response.json([snapshot])).mockResolvedValueOnce(stream.response);
    if (settlement === 'terminal') {
      fetch.mockResolvedValueOnce(Response.json([{ ...snapshot, status: 'failed', reason: 'interrupted', completionRevision: 2 }]));
    }
    const { result, store } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await waitFor(() => expect(result.current.messages.at(-1)).toMatchObject({ content: 'Agent checkpoint', turnStatus: 'running' }));
    await act(async () => stream.event({ type: 'TEXT_MESSAGE_CONTENT', messageId: running.id, delta: ' + live' }, 10));
    expect(result.current.messages.at(-1)?.content).toBe('Agent checkpoint + live');
    await act(async () => {
      if (settlement === 'terminal') {
        stream.event({ type: 'RUN_ERROR', code: 'interrupted', message: 'run failed' }, 1000);
        stream.close();
      } else {
        store.receive({
          chatId: 'a', kbId: 'kb-a', turn: { id: 'agent', status: 'failed', reason: 'interrupted', revision: 2 }, unread: true,
        });
      }
    });
    await waitFor(() => {
      const answer = result.current.messages.at(-1);
      expect(answer).toMatchObject(failed);
      expect(turnNoticeKey(answer?.turnStatus, answer?.turnReason)).toBe('chatTurnInterrupted');
      expect(result.current.detachedTurnPending).toBe(false);
    });
  });

  it('leaves the open legacy chat unread until it is reselected, without replacing its transcript', async () => {
    const { result, store } = mount();
    const legacy = { ...chats('a'), turn: null, unread: false, manualUnread: false, seq: 0 };
    fetch.mockImplementation(async () => new Response(null, { status: 204 }));
    await act(async () => { await result.current.handleSelectChat(legacy); });
    const transcriptKey = result.current.transcriptKey;
    await act(async () => store.setUnread(legacy, true));
    act(() => store.receive({ ...legacy, chatId: legacy.id, unread: true, manualUnread: true, manualUnreadRevision: 1, seq: 1 }));
    await act(async () => result.current.markShownTurnRead());
    expect(store.marker('a')?.unread).toBe(true);
    expect(fetch).toHaveBeenCalledOnce();

    // This is the same-chat path used by the history host.
    act(() => store.resumeRead(legacy.id));
    await act(async () => result.current.markShownTurnRead());
    expect(fetch).toHaveBeenLastCalledWith('/api/chats/a/read', expect.objectContaining({ body: '{"revision":0,"manual_unread_revision":1}' }));
    expect(store.marker('a')?.unread).toBe(false);
    expect(result.current.transcriptKey).toBe(transcriptKey);
  });

  it('acknowledges a new visible answer after manually marking the open chat unread', async () => {
    const { result, store } = mount();
    const legacy = { ...chats('a'), turn: null, unread: false, manualUnread: false, seq: 0 };
    await act(async () => { await result.current.handleSelectChat(legacy); });
    const answer: Message = { id: 'remote-answer', role: 'ai', content: 'New answer', turnStatus: 'finished', parentMessageId: 'remote-question' };
    vi.mocked(axios.get).mockResolvedValueOnce({ data: [
      ...transcript('a'), { id: 'remote-question', role: 'user', content: 'New question', parentMessageId: 'a-answer' }, answer,
    ] });
    fetch.mockImplementation(async url => String(url).includes('/turns?') ? Response.json([{
      id: 'remote', chatId: 'a', questionMessageId: 'remote-question', answerMessageId: answer.id,
      status: 'finished', completionRevision: 1, cursor: 9, content: answer.content,
    }]) : new Response(null, { status: 204 }));
    await act(async () => store.setUnread(legacy, true));
    await act(async () => result.current.markShownTurnRead());
    expect(fetch).toHaveBeenCalledOnce();
    act(() => store.receive({
      chatId: 'a', kbId: 'kb-a', seq: 3, unread: true, manualUnread: true, manualUnreadRevision: 1,
      turn: { id: 'remote', status: 'finished', reason: null, revision: 1 },
    }));
    await waitFor(() => expect(result.current.messages.at(-1)).toMatchObject(answer));
    await act(async () => result.current.markShownTurnRead());
    expect(fetch).toHaveBeenLastCalledWith('/api/chats/a/read', expect.objectContaining({ body: '{"revision":1,"manual_unread_revision":1}' }));
    expect(store.marker('a')?.unread).toBe(false);
  });

  it('acknowledges a manually unread chat when a flag-off follow-up is saved and displayed', async () => {
    const { result, store, send } = mount();
    const legacy = { ...chats('a'), turn: null, unread: false, manualUnread: false, seq: 0 };
    const stream = attachment();
    fetch.mockImplementation(async url => {
      if (String(url).includes('/chat?')) return stream.response;
      return new Response(null, { status: 204, headers: {
        'X-Chat-Manual-Unread-Revision': String(url).endsWith('/unread') ? '1' : '2',
      } });
    });
    await act(async () => { await result.current.handleSelectChat(legacy); });
    await act(async () => store.setUnread(legacy, true));

    await send('Follow-up');
    await act(async () => stream.event({ content: 'New legacy answer' }));
    await act(async () => result.current.markShownTurnRead());
    expect(fetch.mock.calls.filter(([url]) => String(url).endsWith('/read'))).toHaveLength(0);

    await act(async () => {
      stream.event({ userMessageId: 'next-q', aiMessageId: 'next-a' });
      stream.done();
    });
    expect(result.current.messages.at(-1)).toMatchObject({ id: 'next-a', content: 'New legacy answer' });
    await act(async () => result.current.markShownTurnRead());
    expect(fetch).toHaveBeenLastCalledWith('/api/chats/a/read', expect.objectContaining({ body: '{"revision":0,"manual_unread_revision":1}' }));
    expect(store.marker('a')?.unread).toBe(false);
  });

  it.each(['notification first', 'save frame first'])('acknowledges the visible saved answer with %s and no terminal frame', async order => {
    const stream = attachment('a', 'turn-a');
    fetch.mockImplementation(async url => String(url).endsWith('/read') ? new Response(null, { status: 204 }) : stream.response);
    const { result, store, send } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await send('Follow-up');
    await act(async () => {
      stream.event({ chatId: 'a', turnId: 'turn-a', questionMessageId: 'next-q', answerMessageId: 'next-a' }, undefined, 'admitted');
      stream.event({ content: 'Visible answer' }, 1);
    });
    const notify = () => store.receive({
      chatId: 'a', kbId: 'kb-a', turn: { id: 'turn-a', status: 'finished', reason: null, revision: 7 }, unread: true,
    });
    const save = () => stream.event({ aiMessageId: 'next-a' }, 2);
    const [first, second] = order === 'notification first' ? [notify, save] : [save, notify];
    await act(async () => first());
    await act(async () => result.current.markShownTurnRead());
    const acks = () => fetch.mock.calls.filter(([url]) => String(url).endsWith('/read'));
    expect(acks()).toHaveLength(0);
    await act(async () => second());
    expect(result.current.messages.at(-1)).toMatchObject({ id: 'next-a', content: 'Visible answer' });
    await act(async () => result.current.markShownTurnRead());
    expect(acks()).toEqual([['/api/chats/a/read', expect.objectContaining({ body: '{"revision":7,"manual_unread_revision":0}' })]]);
  });

  it('loads a remote failure even if its revision was already read on another device', async () => {
    const { result, store } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    const rows: Message[] = [
      ...transcript('a'),
      { id: 'remote-question', role: 'user', content: 'Remote question', parentMessageId: 'a-answer' },
      { id: 'remote-answer', role: 'ai', content: 'Saved partial text', parentMessageId: 'remote-question', turnStatus: 'failed', turnReason: 'interrupted' },
    ];
    vi.mocked(axios.get).mockResolvedValueOnce({ data: rows });
    fetch.mockResolvedValueOnce(Response.json([{
      id: 'remote', chatId: 'a', questionMessageId: 'remote-question', answerMessageId: 'remote-answer',
      status: 'failed', reason: 'interrupted', completionRevision: 4, cursor: 9, content: 'Saved partial text',
    }]));
    act(() => store.receive({
      chatId: 'a', kbId: 'kb-a', turn: { id: 'remote', status: 'failed', reason: 'interrupted', revision: 4 }, unread: false,
    }));
    await waitFor(() => expect(result.current.messages.at(-1)).toMatchObject({
      id: 'remote-answer', content: 'Saved partial text', turnStatus: 'failed', turnReason: 'interrupted',
    }));
    await act(async () => result.current.markShownTurnRead());
    expect(fetch).toHaveBeenCalledOnce();
  });

});

describe('send admission errors', () => {
  it('reuses the idempotency key after a retryable failure and changes it for a new send', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const next = attachment();
    const another = attachment();
    fetch.mockResolvedValueOnce(Response.json({ code: 'chat_turn_config_unavailable' }, { status: 503 }))
      .mockResolvedValueOnce(next.response).mockResolvedValueOnce(another.response);
    const { result, send } = mount();
    await act(async () => {
      result.current.draft.set('Same question');
      expect(await result.current.handleSendMessage(event)).toBe(false);
    });
    expect(result.current.messages.at(-1)?.content).toBe('chatTurnConfigUnavailable');
    await send('Same question');
    await act(async () => { next.event({ userMessageId: 'new-question', aiMessageId: 'new-answer' }); next.done(); });
    await send('Next question');
    await act(async () => another.done());
    const keys = fetch.mock.calls.map(([, options]) => new Headers(options?.headers).get('Idempotency-Key'));
    expect(keys[0]).toMatch(/^"[0-9a-f-]+"$/);
    expect(keys[1]).toBe(keys[0]);
    expect(keys[2]).not.toBe(keys[1]);
  });

  it('shows the wait message for the per-user turn limit', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    fetch.mockResolvedValueOnce(Response.json({ code: 'chat_turn_limit' }, { status: 429 }));
    const { result } = mount();
    await act(async () => {
      result.current.draft.set('Try to send');
      expect(await result.current.handleSendMessage(event)).toBe(false);
    });
    expect(result.current.messages.at(-1)?.content).toBe('chatTurnLimit');
    expect(result.current.draft.get()).toBe('Try to send');
  });

  it('offers to open the existing turn on a conflict', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const remote = attachment();
    const turn = { id: 'running-turn', chatId: 'a', questionMessageId: 'a-question', answerMessageId: 'a-answer', status: 'running', completionRevision: 0, cursor: 5, content: 'Remote answer' };
    fetch.mockResolvedValueOnce(Response.json({ code: 'chat_turn_busy', runningTurnId: turn.id }, { status: 409 }))
      .mockResolvedValueOnce(Response.json([turn])).mockResolvedValueOnce(remote.response);
    const { result } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await act(async () => {
      result.current.draft.set('Conflicting question');
      expect(await result.current.handleSendMessage(event)).toBe(false);
    });
    expect(errorToast).toHaveBeenCalledWith('chatTurnBusy', { action: { label: 'chatTurnOpenRunning', onClick: expect.any(Function) } });
    await act(async () => errorToast.mock.calls[0][1].action.onClick());
    await waitFor(() => expect(result.current.messages.at(-1)?.content).toBe('Remote answer'));
    expect(fetch.mock.calls[1]?.[0]).toBe('/api/chats/a/turns?turnId=running-turn');
  });
});

it('keys read acks to the displayed revision and backs off failures while later tokens arrive', async () => {
  const running = attachment();
  const prior = { ...transcript('a')[1], turnStatus: 'finished' as const };
  const question: Message = { id: 'later-q', parentMessageId: prior.id, role: 'user', content: 'Next?' };
  const answer: Message = { id: 'later-a', parentMessageId: question.id, role: 'ai', content: 'Running', turnStatus: 'running' };
  const snapshots = [
    { id: 'later', chatId: 'a', questionMessageId: question.id, answerMessageId: answer.id, status: 'running', completionRevision: 0, cursor: 9, content: 'Running' },
    { id: 'prior', chatId: 'a', questionMessageId: 'a-question', answerMessageId: prior.id, status: 'finished', completionRevision: 4, cursor: 3, content: prior.content },
  ];
  vi.mocked(axios.get).mockResolvedValue({ data: [transcript('a')[0], prior, question, answer] });
  fetch.mockImplementation(async url => {
    const path = String(url);
    if (path.endsWith('/read')) return new Response(null, { status: 503 });
    if (path.endsWith('/stream')) return running.response;
    return Response.json(snapshots);
  });
  const acks = () => fetch.mock.calls.filter(([url]) => String(url).endsWith('/read'));
  const { result, store } = mount();
  act(() => store.receive({
    chatId: 'a', kbId: 'kb-a', turn: { id: 'later', status: 'running', reason: null, revision: 4 }, unread: true,
  }));
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await waitFor(() => expect(fetch.mock.calls.some(([url]) => String(url).endsWith('/stream'))).toBe(true));
  expect(result.current.messages).toContainEqual(expect.objectContaining({ id: prior.id, turnStatus: 'finished' }));
  vi.useFakeTimers();
  const markRead = result.current.markShownTurnRead;
  await act(async () => markRead());
  for (const id of [10, 11, 12]) {
    await act(async () => running.event({ content: ' token' }, id));
    expect(result.current.markShownTurnRead).toBe(markRead);
  }
  expect(acks()).toHaveLength(1);
  await act(async () => { await vi.advanceTimersByTimeAsync(399); });
  expect(acks()).toHaveLength(1);
  fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
  await act(async () => { await vi.advanceTimersByTimeAsync(102); });
  expect(acks()).toHaveLength(2);
  expect(acks().every(([, options]) => options?.body === '{"revision":4,"manual_unread_revision":0}')).toBe(true);
});

it('navigates from another view and selects the conflict target from an existing reader', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  const navigate = vi.fn();
  const remote = attachment();
  const target = { id: 'running', chatId: 'a', questionMessageId: 'other-q', answerMessageId: 'other-answer', status: 'running', completionRevision: 0, cursor: 2, content: 'Answer on another branch' };
  fetch.mockResolvedValueOnce(Response.json({ code: 'chat_turn_busy', runningTurnId: target.id }, { status: 409 }))
    .mockResolvedValueOnce(Response.json([target])).mockResolvedValueOnce(remote.response);
  const { result, store, rerender } = mount('kb-a', navigate);
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await act(async () => {
    result.current.draft.set('Conflicting question');
    expect(await result.current.handleSendMessage(event)).toBe(false);
  });
  act(() => result.current.setActiveLeafId('a-answer'));
  rerender({ kbId: 'kb-a', visible: false });
  vi.mocked(axios.get).mockResolvedValueOnce({
    data: [...transcript('a'),
      { id: target.questionMessageId, role: 'user', content: 'Other branch' },
      { id: target.answerMessageId, parentMessageId: target.questionMessageId, role: 'ai', turnStatus: 'running', content: '' }],
  });
  store.open('a', target.id);
  await waitFor(() => expect(store.chatAnswers('a')?.get(target.id)?.answerId).toBe(target.answerMessageId));
  await act(async () => errorToast.mock.calls[0][1].action.onClick());
  expect(navigate).toHaveBeenCalledExactlyOnceWith('a');
  rerender({ kbId: 'kb-a', visible: true });
  await waitFor(() => expect(result.current.activeLeafId).toBe(target.answerMessageId));
  expect(result.current.messages.at(-1)?.content).toBe(target.content);
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    '/api/kb/kb-a/chat?stream=true', '/api/chats/a/turns?turnId=running', '/api/chats/a/turns/running/stream',
  ]);
});

it('retries an ambiguous regenerate from the branch error with the same branch and request', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  const accepted = attachment('branch', 'regenerated');
  fetch.mockRejectedValueOnce(new TypeError('Connection dropped before response headers')).mockResolvedValueOnce(accepted.response);
  vi.mocked(axios.post).mockResolvedValue({ data: { ...chats('branch'), copiedMessageId: 'copied-question' } });
  vi.mocked(axios.get).mockImplementation(async url => ({
    data: url.includes('/branch/messages')
      ? [{ id: 'copied-question', role: 'user', content: 'Question in a' }]
      : transcript('a'),
  }));
  const { result } = mount();
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await act(async () => result.current.handleRegenerate('a-answer'));
  expect(result.current.activeChatId).toBe('branch');
  const error = result.current.messages.at(-1);
  expect(error).toMatchObject({ retryRegenerate: true, parentMessageId: 'copied-question' });
  await act(async () => result.current.handleRegenerate(error!.id!));
  expect(axios.post).toHaveBeenCalledOnce();
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch.mock.calls[1][1]?.body).toBe(fetch.mock.calls[0][1]?.body);
  expect(postBody(1)).toMatchObject({ chatId: 'branch', regenerateOfMessageId: 'copied-question' });
  const keys = fetch.mock.calls.map(([, options]) => new Headers(options?.headers).get('Idempotency-Key'));
  expect(keys[0]).toMatch(/^"[0-9a-f]+"$/);
  expect(keys[1]).toBe(keys[0]);
});

it('regenerates an earlier answer during a legacy stream without a turn id', async () => {
  const legacy = attachment();
  const regenerated = attachment();
  fetch.mockResolvedValueOnce(legacy.response).mockResolvedValueOnce(regenerated.response);
  vi.mocked(axios.post).mockResolvedValue({ data: { ...chats('branch'), copiedMessageId: 'copied-question' } });
  const { result, send } = mount();
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await send('Second question');
  expect(result.current.loading).toBe(true);
  await act(async () => {
    const regen = result.current.handleRegenerate('a-answer');
    regenerated.done();
    await regen;
  });
  expect(axios.post).toHaveBeenCalledExactlyOnceWith('/api/chats/a/branch', { messageId: 'a-question' });
  expect(postBody(1)).toMatchObject({ chatId: 'branch', regenerateOfMessageId: 'copied-question' });
});

const branchInto = (...ids: string[]) => ids.forEach(id => vi.mocked(axios.post)
  .mockResolvedValueOnce({ data: { ...chats(id), copiedMessageId: `${id}-question` } }));

it('branches anew from the original answer after a refused regenerate, with a new key', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  branchInto('first', 'second');
  fetch.mockResolvedValueOnce(Response.json({}, { status: 503 })).mockResolvedValueOnce(attachment('second', 'turn').response);
  const { result } = mount();
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await act(async () => result.current.handleRegenerate('a-answer'));
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await act(async () => result.current.handleRegenerate('a-answer'));
  expect(postBody(1)).toMatchObject({ chatId: 'second', regenerateOfMessageId: 'second-question' });
  const keys = fetch.mock.calls.map(([, options]) => new Headers(options?.headers).get('Idempotency-Key'));
  expect(keys[1]).not.toBe(keys[0]);
});

it.each(['another send in the branch', 'leaving the deleted branch'])('forgets a refused regenerate after %s', async reason => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  branchInto('branch');
  const next = attachment();
  fetch.mockResolvedValueOnce(Response.json({}, { status: 503 })).mockResolvedValueOnce(next.response);
  const { result, send } = mount();
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await act(async () => result.current.handleRegenerate('a-answer'));
  const bubble = result.current.messages.at(-1)!.id!;
  if (reason.startsWith('another')) {
    await send('Something else');
    await act(async () => next.done());
  } else act(() => result.current.handleNewChat());
  const sends = fetch.mock.calls.length;
  await act(async () => result.current.handleRegenerate(bubble));
  expect(fetch).toHaveBeenCalledTimes(sends);
});

it('regenerates the same answer again while the first legacy stream is still open', async () => {
  branchInto('first', 'second');
  const first = attachment();
  const second = attachment();
  fetch.mockResolvedValueOnce(first.response).mockResolvedValueOnce(second.response);
  const { result } = mount();
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await act(async () => { void result.current.handleRegenerate('a-answer'); });
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  await act(async () => { void result.current.handleRegenerate('a-answer'); });
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(postBody(1).chatId).toBe('second');
  await act(async () => { first.done(); second.done(); });
});

describe('a chat whose last turn is finished and read', () => {
  const read = { ...chats('a'), seq: 3, unread: false, turn: { id: 'turn', status: 'finished' as const, reason: null, revision: 1 } };
  beforeEach(() => {
    vi.mocked(axios.get).mockResolvedValue({ data: [transcript('a')[0], { ...transcript('a')[1], turnStatus: 'finished' }] });
  });

  it('loads its transcript once, and still loads a later completion', async () => {
    const { result, store } = mount();
    await act(async () => { await result.current.handleSelectChat(read); });
    expect(axios.get).toHaveBeenCalledOnce();
    expect(fetch).not.toHaveBeenCalled();
    fetch.mockResolvedValue(Response.json([]));
    await act(async () => store.receive({ chatId: 'a', kbId: 'kb-a', seq: 5, unread: true, turn: { ...read.turn, id: 'next', revision: 2 } }));
    expect(fetch.mock.calls[0]?.[0]).toBe('/api/chats/a/turns?turnId=next');
  });

  it('unlocks the composer when the turn settled and was read elsewhere', async () => {
    vi.mocked(axios.get).mockResolvedValueOnce({ data: transcript('a') });
    fetch.mockResolvedValueOnce(attachment('a', 'turn').response);
    const { result, store, send } = mount();
    await act(async () => { await result.current.handleSelectChat(chats('a')); });
    await send('Follow-up');
    act(() => result.current.handleNewChat());
    act(() => store.receive({ ...read, chatId: 'a' }));
    store.disconnect();
    await act(async () => { await result.current.handleSelectChat(read); });
    expect(result.current.loading).toBe(false);
  });
});

it('refreshes the topic chat list after a detached send', async () => {
  fetch.mockResolvedValueOnce(attachment('a', 'turn').response);
  const { result, send } = mount();
  await act(async () => { await result.current.handleSelectChat(chats('a')); });
  vi.useFakeTimers();
  await send('Follow-up');
  vi.mocked(axios.get).mockResolvedValue({ data: [{ ...chats('a'), updatedAt: '2026-02-02' }] });
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(result.current.chats).toEqual([expect.objectContaining({ id: 'a', updatedAt: '2026-02-02' })]);
});

describe('leaving a chat', () => {
  const rows: Message[] = [
    { id: 'q', role: 'user', content: 'Question' },
    { id: 'answer', role: 'ai', content: '', parentMessageId: 'q', turnStatus: 'running' },
  ];
  const snapshot = {
    id: 'turn', chatId: 'new', questionMessageId: 'q', answerMessageId: 'answer',
    status: 'running', completionRevision: 0, cursor: 2, content: 'Hello wor',
  };

  it('closes the POST stream after the grace and resumes the same answer on return', async () => {
    const post = attachment('new', 'turn');
    const resumed = attachment();
    fetch.mockResolvedValueOnce(post.response).mockResolvedValueOnce(Response.json([snapshot])).mockResolvedValueOnce(resumed.response);
    vi.mocked(axios.get).mockResolvedValue({ data: rows });
    const { result, store, rerender, send } = mount();
    vi.useFakeTimers();
    await send('Question');
    // Left before the stream named the saved messages: the transcript keeps its temporary ones.
    rerender({ kbId: 'kb-a', visible: false });
    await act(async () => {
      post.event({ chatId: 'new', turnId: 'turn', questionMessageId: 'q', answerMessageId: 'answer' }, undefined, 'admitted');
      post.event({ content: 'Hello world' }, 3);
      await vi.advanceTimersByTimeAsync(4000);
    });
    expect(post.cancel).not.toHaveBeenCalled();
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    expect(post.cancel).toHaveBeenCalledOnce();
    expect(store.marker('new')?.turn?.status).toBe('running');
    expect(fetch).toHaveBeenCalledOnce();

    rerender({ kbId: 'kb-a', visible: true });
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    await act(async () => resumed.event({ content: 'ld' }, 3));
    expect(result.current.messages.map(m => [m.id, m.content])).toEqual([['q', 'Question'], ['answer', 'Hello world']]);
    expect(result.current.canStopTurn).toBe(true);
  });

  it('keeps the stream of a chat reopened within the grace', async () => {
    const post = attachment('new', 'turn');
    fetch.mockResolvedValueOnce(post.response);
    const { rerender, send } = mount();
    vi.useFakeTimers();
    await send('Question');
    rerender({ kbId: 'kb-a', visible: false });
    await act(async () => { await vi.advanceTimersByTimeAsync(3000); });
    rerender({ kbId: 'kb-a', visible: true });
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(post.cancel).not.toHaveBeenCalled();
  });

  it('never closes a legacy stream', async () => {
    const legacy = attachment();
    fetch.mockResolvedValueOnce(legacy.response);
    const { result, send } = mount();
    vi.useFakeTimers();
    await send('Question');
    act(() => result.current.handleNewChat());
    await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
    expect(legacy.cancel).not.toHaveBeenCalled();
    expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(false);
    await act(async () => legacy.done());
  });

  it('refreshes the history when a turn left behind settles', async () => {
    fetch.mockResolvedValueOnce(attachment('new', 'turn').response);
    const { result, store, send } = mount();
    vi.useFakeTimers();
    await send('Question');
    act(() => result.current.handleNewChat());
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    const refresh = vi.fn();
    store.subscribeHistory(refresh);
    act(() => store.receive({ chatId: 'new', kbId: 'kb-a', unread: true, turn: { id: 'turn', status: 'finished', reason: null, revision: 1 } }));
    expect(store.marker('new')).toMatchObject({ turn: { status: 'finished' }, unread: true });
    expect(refresh).toHaveBeenCalledOnce();
  });
});

// A failed answer is retried where it is: never in a branch, and it only goes once the retry runs.
describe('retrying a failed answer', () => {
  const failed = () => [
    { id: 'a-question', role: 'user', content: 'Question in a' },
    { id: 'a-answer', parentMessageId: 'a-question', role: 'ai', content: 'Half an ans', turnStatus: 'failed', turnReason: 'timeout' },
  ];
  const open = async () => {
    vi.mocked(axios.get).mockResolvedValue({ data: failed() });
    const view = mount();
    await act(async () => { await view.result.current.handleSelectChat(chats('a')); });
    vi.mocked(axios.post).mockClear();
    return view.result;
  };
  // Only the sends: opening a chat also reads its turns.
  const replies = (...queue: (() => Promise<Response>)[]) => {
    fetch.mockImplementation(async url => String(url).includes('/chat?') ? queue.shift()!() : Response.json([]));
  };
  const sends = () => fetch.mock.calls.filter(([url]) => String(url).includes('/chat?'));
  const keys = () => sends().map(([, options]) => new Headers(options?.headers).get('Idempotency-Key'));
  const answers = (result: Awaited<ReturnType<typeof open>>) => [...result.current.messageTree.values()].filter(m => m.role === 'ai');

  it('puts the new answer in its place, in the same chat', async () => {
    const result = await open();
    replies(async () => attachment('a', 'retried').response);
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(axios.post).not.toHaveBeenCalled();
    expect(JSON.parse(sends()[0][1]?.body as string)).toMatchObject({ chatId: 'a', regenerateOfMessageId: 'a-answer' });
    expect(result.current.activeChatId).toBe('a');
    expect(answers(result)).toHaveLength(1);
    expect(result.current.messageTree.has('a-answer')).toBe(false);
  });

  // ORACLE: the server retries only the last answer of a chat, by its own turn (claimFailedRun).
  it.each([
    ['the chat went on after it', { ...chats('a') }, [...failed(),
      { id: 'b-question', parentMessageId: 'a-answer', role: 'user', content: 'Next' },
      { id: 'b-answer', parentMessageId: 'b-question', role: 'ai', content: 'Fine' }]],
    ['it was copied into a branch', { ...chats('a'), branchedFromChatId: 'origin', createdAt: '2026-01-02T00:00:00Z' },
      failed().map(message => ({ ...message, createdAt: '2026-01-01T00:00:00Z' }))],
  ])('answers the question anew in a branch when %s', async (_name, chat, messages) => {
    vi.mocked(axios.get).mockResolvedValue({ data: messages });
    const { result } = mount();
    await act(async () => { await result.current.handleSelectChat(chat); });
    vi.mocked(axios.post).mockClear();
    vi.mocked(axios.post).mockResolvedValue({ data: { ...chats('branch'), copiedMessageId: 'copied-question' } });
    vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'copied-question', role: 'user', content: 'Question in a' }] });
    replies(async () => attachment('branch', 'anew').response);
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(axios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/chats\/a\/branch$/), { messageId: 'a-question' });
    expect(JSON.parse(sends()[0][1]?.body as string)).toMatchObject({ chatId: 'branch', regenerateOfMessageId: 'copied-question' });
  });

  // ORACLE: an answer of this session has the browser's clock, which can be behind the
  // server's, and a follow-up the server refused is not in the chat.
  it.each([
    ['the browser clock is behind', { renderKey: 'temp-1' }, null],
    ['a follow-up was refused', { createdAt: '2026-01-03T00:00:00Z' }, { id: 'temp-user-9', parentMessageId: 'a-answer', role: 'user' as const, content: 'Refused' }],
  ])('retries in place in a branch although %s', async (_name, patch, extra) => {
    vi.mocked(axios.get).mockResolvedValue({ data: failed().map(message => ({ ...message, createdAt: '2026-01-01T00:00:00Z' })) });
    const { result } = mount();
    await act(async () => { await result.current.handleSelectChat({ ...chats('a'), branchedFromChatId: 'origin', createdAt: '2026-01-02T00:00:00Z' }); });
    act(() => result.current.setMessageTree(prev => {
      const next = new Map(prev);
      next.set('a-answer', { ...next.get('a-answer')!, ...patch });
      if (extra) next.set(extra.id, extra);
      return next;
    }));
    vi.mocked(axios.post).mockClear();
    replies(async () => attachment('a', 'retried').response);
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(axios.post).not.toHaveBeenCalled();
    expect(JSON.parse(sends()[0][1]?.body as string)).toMatchObject({ chatId: 'a', regenerateOfMessageId: 'a-answer' });
  });

  it('still retries in place an answer that failed in the branch itself', async () => {
    vi.mocked(axios.get).mockResolvedValue({ data: failed().map(message => ({ ...message, createdAt: '2026-01-03T00:00:00Z' })) });
    const { result } = mount();
    await act(async () => { await result.current.handleSelectChat({ ...chats('a'), branchedFromChatId: 'origin', createdAt: '2026-01-02T00:00:00Z' }); });
    vi.mocked(axios.post).mockClear();
    replies(async () => attachment('a', 'retried').response);
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(axios.post).not.toHaveBeenCalled();
    expect(JSON.parse(sends()[0][1]?.body as string)).toMatchObject({ chatId: 'a', regenerateOfMessageId: 'a-answer' });
  });

  it('keeps the failed answer when the server refuses, and asks anew on the next click', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const result = await open();
    replies(async () => Response.json({ code: 'chat_turn_limit' }, { status: 429 }), async () => attachment('a', 'retried').response);
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(answers(result)).toEqual([expect.objectContaining({ id: 'a-answer', content: 'Half an ans', turnStatus: 'failed' })]);
    expect(result.current.activeLeafId).toBe('a-answer');
    expect(errorToast).toHaveBeenCalled();
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(keys()[1]).not.toBe(keys()[0]);
    expect(result.current.messageTree.has('a-answer')).toBe(false);
    expect(axios.post).not.toHaveBeenCalled();
  });

  it('repeats the same request when the connection broke before an answer', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const result = await open();
    replies(async () => { throw new TypeError('dropped'); }, async () => attachment('a', 'retried').response);
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(result.current.messageTree.has('a-answer')).toBe(true);
    await act(async () => result.current.handleRegenerate('a-answer'));
    expect(keys()[1]).toBe(keys()[0]);
  });
});
