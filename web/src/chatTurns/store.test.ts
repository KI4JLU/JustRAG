import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import axios from 'axios';
import type { ChatTurnSummary, Message } from '../types';
import { ChatTurnStore } from './store';
import { nextChatRead } from '../utils/chatReadSequence';

const { fetch } = vi.hoisted(() => ({ fetch: vi.fn<typeof globalThis.fetch>() }));
vi.mock('axios');
vi.mock('../api', () => ({ API_BASE_URL: '', authFetch: fetch }));

const summary = (id: string, revision = 0, status: ChatTurnSummary['status'] = 'running'): ChatTurnSummary => ({
  id, status, reason: null, revision,
});
const snapshot = (id: string, completionRevision = 0) => ({
  id, chatId: 'chat', questionMessageId: 'question', answerMessageId: `answer-${id}`,
  status: completionRevision ? 'finished' : 'running', completionRevision, cursor: 9, content: `Text for ${id}`,
});
const question: Message = { id: 'question', role: 'user', content: 'Question' };
const answer = (turnId: string): Message => ({
  id: `answer-${turnId}`, role: 'ai', content: '', parentMessageId: question.id, turnStatus: 'finished',
});
const deferred = <T,>() => {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
};
const liveStream = () => new Response(new ReadableStream());
let store: ChatTurnStore;
const turnEvent = (turn: ChatTurnSummary, unread: boolean) => ({ chatId: 'chat', kbId: 'kb', turn, unread });

beforeEach(() => {
  store = new ChatTurnStore();
  fetch.mockReset();
  vi.mocked(axios.get).mockReset();
});
afterEach(() => {
  store.disconnect();
  vi.useRealTimers();
});

describe('turn reader handoff', () => {
  it('carries optimistic ids from POST headers across a notification reader waiting for its transcript', async () => {
    const rows = deferred<{ data: Message[] }>();
    vi.mocked(axios.get).mockReturnValueOnce(rows.promise);
    fetch.mockResolvedValueOnce(Response.json([snapshot('new')])).mockResolvedValueOnce(liveStream());
    const unsubscribe = store.subscribeAnswers('chat', () => {});
    store.receive(turnEvent(summary('new'), false));
    store.open('chat', 'new');
    await vi.waitFor(() => expect(axios.get).toHaveBeenCalledOnce());
    const controller = new AbortController();
    store.accept('chat', 'new', liveStream(), controller, {
      question: { ...question, id: 'temp-question' }, answer: { ...answer('new'), id: 'temp-answer' },
    });
    expect(controller.signal.aborted).toBe(true);
    rows.resolve({ data: [question, { ...answer('new'), turnStatus: 'running' }] });
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('new')).toMatchObject({
      questionId: 'question', answerId: 'answer-new',
      optimisticQuestion: { id: 'temp-question' }, optimisticAnswer: { id: 'temp-answer' },
    }));
    expect(fetch).toHaveBeenCalledTimes(2);
    unsubscribe();
  });

  it('opens the newer turn while the older snapshot lookup is pending', async () => {
    const older = deferred<Response>();
    fetch.mockReturnValueOnce(older.promise).mockResolvedValueOnce(Response.json([snapshot('new')])).mockResolvedValueOnce(liveStream());
    vi.mocked(axios.get).mockResolvedValue({ data: [question, answer('old'), { ...answer('new'), turnStatus: 'running' }] });
    const unsubscribe = store.subscribeAnswers('chat', () => {});
    store.receive(turnEvent(summary('old', 1, 'finished'), true));
    store.open('chat', 'old');
    store.receive(turnEvent(summary('new', 1), true));
    store.open('chat', 'new');
    store.open('chat', 'new');
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('new')?.answerId).toBe('answer-new'));
    older.resolve(Response.json([snapshot('old', 1)]));
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('old')?.saved).toBe(true));
    expect(store.marker('chat')?.turn?.id).toBe('new');
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([
      '/api/chats/chat/turns?turnId=old', '/api/chats/chat/turns?turnId=new', '/api/chats/chat/turns/new/stream',
    ]);
    unsubscribe();
  });
});

describe('turn read state', () => {
  it('never treats a running snapshot carrying an earlier completion as a read', async () => {
    fetch.mockResolvedValueOnce(Response.json([snapshot('new'), snapshot('old', 4)])).mockResolvedValueOnce(liveStream());
    vi.mocked(axios.get).mockResolvedValueOnce({ data: [question, answer('old'), { ...answer('new'), turnStatus: 'running' }] });
    store.open('chat');
    await vi.waitFor(() => expect(store.marker('chat')?.turn?.revision).toBe(4));
    store.receive(turnEvent(summary('new', 4), true));
    expect(store.marker('chat')?.unread).toBe(true);
    expect(store.revisionShown('chat', [question, answer('old')])).toBe(4);
  });

  it('acknowledges a completed AG-UI snapshot when its saved answer is displayed', async () => {
    fetch.mockResolvedValueOnce(Response.json([{ ...snapshot('agent', 4), stateSnapshot: { type: 'STATE_SNAPSHOT' } }]))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    store.receive(turnEvent(summary('agent', 4, 'finished'), true));
    store.open('chat', 'agent', [question, answer('agent')]);
    await vi.waitFor(() => expect(store.revisionShown('chat', [question, answer('agent')])).toBe(4));
    await store.markRead('chat', 4);
    expect(fetch.mock.calls[1]).toEqual(['/api/chats/chat/read', expect.objectContaining({ body: '{"revision":4,"manual_unread_revision":0}' })]);
    expect(store.marker('chat')?.unread).toBe(false);
  });

  it('writes a manual mark after an acknowledgement already sent for the same answer', async () => {
    const turn = summary('old', 4, 'finished');
    const row = { id: 'chat', turn, unread: true } as Parameters<ChatTurnStore['setUnread']>[0];
    store.receive({ ...turnEvent(turn, true), seq: 8 });
    const receipt = deferred<Response>();
    fetch.mockReturnValueOnce(receipt.promise).mockResolvedValue(new Response(null, { status: 204 }));
    const acknowledgement = store.markRead('chat', 4);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
    const manualMark = store.setUnread(row, true);
    expect(store.marker('chat')).toMatchObject({ unread: true, manualUnread: true });
    expect(fetch).toHaveBeenCalledOnce();
    receipt.resolve(new Response(null, { status: 204 }));
    await Promise.all([acknowledgement, manualMark]);
    expect(fetch.mock.calls.map(([url]) => url)).toEqual(['/api/chats/chat/read', '/api/chats/chat/unread']);
    expect(store.marker('chat')).toMatchObject({ unread: true, manualUnread: true });
    await store.setUnread(row, false);
    expect(fetch).toHaveBeenLastCalledWith('/api/chats/chat/read', expect.objectContaining({ body: '{"revision":4}' }));
    expect(store.marker('chat')).toMatchObject({ unread: false, manualUnread: false });
  });

  it('ignores reversed and duplicate sequenced notifications and respects history sequence', () => {
    const running = summary('new', 4);
    store.receive({ ...turnEvent(running, true), seq: 11 });
    store.receive({ ...turnEvent(summary('old', 4, 'finished'), true), seq: 10 });
    expect(store.marker('chat')?.turn?.id).toBe('new');

    // The sequence takes precedence over conflicting payload fields in a
    // delayed or duplicate notification, even if those fields look newer.
    const conflicting = turnEvent(summary('unexpected', 6, 'finished'), true);
    store.receive({ ...conflicting, seq: 9 });
    store.receive({ ...conflicting, seq: 11 });
    expect(store.marker('chat')?.turn?.id).toBe('new');

    const finished = summary('new', 5, 'finished');
    store.observeRows([{ id: 'chat', turn: { ...finished, seq: 13 }, unread: true }] as Parameters<ChatTurnStore['observeRows']>[0], nextChatRead());
    store.receive({ ...conflicting, seq: 12 });
    expect(store.marker('chat')).toMatchObject({ turn: finished, unread: true });
    store.receive(turnEvent(finished, false));
    expect(store.marker('chat')?.unread).toBe(false);
  });

  // Oracle: the contract — an agent's open question closes without a sequence
  // step (expiry, a legacy answer); the next same-seq state clears it, and a
  // delayed earlier state that still shows it never brings it back.
  it('drops an expired agent question on a same-sequence row, never raises it again', () => {
    const paused = { ...summary('agent', 4, 'finished'), approvalPending: true };
    type Rows = Parameters<ChatTurnStore['observeRows']>[0];
    store.observeRows([{ id: 'chat', turn: paused, unread: false, seq: 8 }] as Rows, nextChatRead());
    expect(store.marker('chat')?.turn?.approvalPending).toBe(true);
    store.observeRows([{ id: 'chat', turn: { ...paused, approvalPending: undefined }, unread: false, seq: 8 }] as Rows, nextChatRead());
    expect(store.marker('chat')?.turn?.approvalPending).toBeFalsy();
    store.receive({ ...turnEvent(paused, false), seq: 8 });
    store.observeRows([{ id: 'chat', turn: paused, unread: false, seq: 8 }] as Rows, nextChatRead());
    expect(store.marker('chat')?.turn?.approvalPending).toBeFalsy();
    // A later state of the same turn still showing it (a turn snapshot
    // fetched before the close, applied after it) does not reopen it either.
    store.receive({ ...turnEvent(paused, false), seq: 9 });
    expect(store.marker('chat')?.turn?.approvalPending).toBeFalsy();
    // A live event closes it the same way (an answer on the legacy stream).
    const next = { ...summary('agent-2', 6, 'finished'), approvalPending: true };
    store.receive({ ...turnEvent(next, false), seq: 10 });
    expect(store.marker('chat')?.turn?.approvalPending).toBe(true);
    store.receive({ ...turnEvent({ ...next, approvalPending: undefined }, false), seq: 10 });
    expect(store.marker('chat')?.turn?.approvalPending).toBeFalsy();
  });

  // Oracle: a rejected stale state is no evidence that the question closed.
  it('keeps a live agent question when a stale running state of its turn arrives late', () => {
    const paused = { ...summary('agent', 4, 'finished'), approvalPending: true };
    store.receive({ ...turnEvent(paused, true), seq: 5 });
    const stale = nextChatRead();
    store.observeRows([{ id: 'chat', turn: { ...summary('agent', 0, 'running') }, unread: false }] as Parameters<ChatTurnStore['observeRows']>[0], stale);
    expect(store.marker('chat')?.turn).toMatchObject({ status: 'finished', approvalPending: true });
    store.receive({ ...turnEvent(paused, false), seq: 6 });
    expect(store.marker('chat')?.turn?.approvalPending).toBe(true);
  });

  it('keeps a newer manual mark after an older menu read response', async () => {
    const row = { id: 'chat', turn: null, unread: true, manualUnread: true, manualUnreadRevision: 1, seq: 1 } as Parameters<ChatTurnStore['setUnread']>[0];
    store.observeRows([row], nextChatRead());
    const response = deferred<Response>();
    fetch.mockReturnValueOnce(response.promise).mockResolvedValue(new Response(null, { status: 204 }));
    const read = store.setUnread(row, false);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());

    const event = { chatId: row.id, kbId: 'kb', turn: null };
    store.receive({ ...event, seq: 2, unread: false, manualUnread: false, manualUnreadRevision: 2 });
    store.receive({ ...event, seq: 3, unread: true, manualUnread: true, manualUnreadRevision: 3 });
    response.resolve(new Response(null, { status: 204, headers: { 'X-Chat-Manual-Unread-Revision': '2' } }));
    await read;

    expect(store.marker(row.id)).toMatchObject({ unread: true, manualUnread: true });
    expect(store.revisionShown(row.id, [])).toBeUndefined();
    await store.markRead(row.id, 0);
    expect(fetch).toHaveBeenCalledOnce();
  });

  it('refreshes history when an automatic receipt finds a newer manual revision', async () => {
    const row = { id: 'chat', turn: null, unread: true, manualUnread: true, manualUnreadRevision: 1, seq: 1 } as Parameters<ChatTurnStore['observeRows']>[0][number];
    store.observeRows([row], nextChatRead());
    const refresh = vi.fn();
    const unsubscribe = store.subscribeHistory(refresh);
    fetch.mockResolvedValue(new Response(null, { status: 204, headers: { 'X-Chat-Manual-Unread-Revision': '3' } }));

    await store.markRead(row.id, 0);

    expect(fetch).toHaveBeenCalledWith('/api/chats/chat/read', expect.objectContaining({ body: '{"revision":0,"manual_unread_revision":1}' }));
    expect(store.marker(row.id)).toMatchObject({ unread: true, manualUnread: true });
    expect(refresh).toHaveBeenCalledOnce();
    unsubscribe();
  });
});

it('evicts the transcript after the last answer subscriber and reader leave, keeping completion metadata', async () => {
  const close = deferred<void>();
  const stream = new ReadableStream<Uint8Array>({
    start: async controller => {
      controller.enqueue(new TextEncoder().encode('event: admitted\ndata: {"chatId":"chat","turnId":"turn","questionMessageId":"question","answerMessageId":"answer-turn"}\n\nevent: terminal\ndata: {"status":"finished","completionRevision":1}\n\n'));
      await close.promise;
      controller.enqueue(new TextEncoder().encode('data: [DONE]\n\n'));
      controller.close();
    },
  });
  const unsubscribe = store.subscribeAnswers('chat', () => {});
  const another = store.subscribeAnswers('chat', () => {});
  store.accept('chat', 'turn', new Response(stream), new AbortController(), { answer: answer('turn') });
  await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('turn')?.saved).toBe(true));
  unsubscribe();
  expect(store.chatAnswers('chat')?.get('turn')).toBeDefined();
  another();
  expect(store.chatAnswers('chat')?.get('turn')).toBeDefined();
  close.resolve();
  await vi.waitFor(() => expect(store.chatAnswers('chat')).toBeUndefined());
  expect(store.revisionShown('chat', [question, answer('turn')])).toBe(1);
});

describe('queued turns', () => {
  const sse = (...events: string[]) => {
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new TextEncoder().encode(events.join('')));
      },
    });
    return new Response(body);
  };
  const admitted = `: open\n\nevent: admitted\ndata: ${JSON.stringify({
    chatId: 'chat', turnId: 'new', questionMessageId: 'question', answerMessageId: 'answer-new', status: 'running', queued: true,
  })}\n\n`;
  const queuedEvent = (value: boolean) => `event: queued\ndata: {"queued":${value}}\n\n`;

  it('marks the answer queued from admission and clears it at the start event', async () => {
    // Oracle: the admitted control and the queued event are the only inputs.
    const unsubscribe = store.subscribeAnswers('chat', () => {});
    const body = new TransformStream<Uint8Array, Uint8Array>();
    const writer = body.writable.getWriter();
    store.accept('chat', 'new', new Response(body.readable), new AbortController(), { answer: { ...answer('new'), id: 'temp-answer' } });
    await writer.write(new TextEncoder().encode(admitted + queuedEvent(true)));
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('new')?.patch.turnQueued).toBe(true));
    await writer.write(new TextEncoder().encode(queuedEvent(false)));
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('new')?.patch.turnQueued).toBe(false));
    unsubscribe();
  });

  it('treats the first work frame as the start when the start event was missed', async () => {
    // Oracle: a numbered frame can only come from started work.
    const unsubscribe = store.subscribeAnswers('chat', () => {});
    const body = new TransformStream<Uint8Array, Uint8Array>();
    const writer = body.writable.getWriter();
    store.accept('chat', 'new', new Response(body.readable), new AbortController(), { answer: { ...answer('new'), id: 'temp-answer' } });
    await writer.write(new TextEncoder().encode(admitted));
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('new')?.patch.turnQueued).toBe(true));
    await writer.write(new TextEncoder().encode('id: 1\ndata: {"content":"Hi"}\n\n'));
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('new')?.patch).toMatchObject({ turnQueued: false, content: 'Hi' }));
    unsubscribe();
  });

  it('reads the queued flag from a snapshot', async () => {
    fetch.mockResolvedValueOnce(Response.json([{ ...snapshot('new'), queued: true, cursor: 0, content: '' }])).mockResolvedValueOnce(sse());
    vi.mocked(axios.get).mockResolvedValue({ data: [question, { ...answer('new'), turnStatus: 'running' }] });
    const unsubscribe = store.subscribeAnswers('chat', () => {});
    store.open('chat', 'new');
    await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('new')?.patch.turnQueued).toBe(true));
    unsubscribe();
  });
});

describe('queued agent turns', () => {
  it('reads the queue from the POST header, which AG-UI streams carry instead of an event', () => {
    // Oracle: the X-Chat-Turn-Queued header alone.
    const unsubscribe = store.subscribeAnswers('chat', () => {});
    const response = new Response(new ReadableStream(), { headers: { 'X-Chat-Turn-Queued': 'true' } });
    store.accept('chat', 'agent', response, new AbortController(), { answer: { ...answer('agent'), id: 'temp-answer' } });
    expect(store.chatAnswers('chat')?.get('agent')?.patch.turnQueued).toBe(true);
    unsubscribe();
  });
});

it('applies agent file, automatic approval and step-limit frames to their chat and answer', async () => {
  fetch.mockResolvedValueOnce(Response.json([{ ...snapshot('agent'), stateSnapshot: { snapshot: { runId: 'original-run' } } }]));
  vi.mocked(axios.get).mockResolvedValue({ data: [question, { ...answer('agent'), turnStatus: 'running' }] });
  const unsubscribe = store.subscribeAnswers('chat', () => {});
  const events = [
    { name: 'justrag.files.v1', value: [{ id: 'output', name: 'chart.png', mime: 'image/png', size: 100 }] },
    { name: 'justrag.tool_approval.v1', value: { automatic: true, toolCallId: 'call', tool: 'code_exec', scope: 'chat' } },
    { name: 'justrag.step_limit_reached.v1', value: { limit: 3 } },
  ];
  const response = new Response(new ReadableStream({ start(controller) {
    for (const [i, event] of events.entries()) {
      controller.enqueue(new TextEncoder().encode(`id: ${10 + i}\ndata: ${JSON.stringify({ type: 'CUSTOM', ...event })}\n\n`));
    }
  } }));
  store.accept('chat', 'agent', response, new AbortController(), { answer: answer('agent') }, true);
  const approval = { runId: 'original-run', toolCallId: 'call', tool: 'code_exec', approved: true, scope: 'chat', automatic: true };
  const display = { ...approval, questionId: 'question' };
  await vi.waitFor(() => expect(store.agentActivity('chat')).toMatchObject({ stepLimit: 3, approvals: [], pending: [display] }));
  vi.mocked(axios.get).mockResolvedValueOnce({ data: [{ ...question, toolApprovals: [approval] }] });
  await store.readAgentMessages('chat');
  expect(store.agentActivity('chat')).toMatchObject({ stepLimit: 3, approvals: [display], pending: [] });
  expect(store.chatAnswers('chat')?.get('agent')?.patch.attachments).toEqual([
    { userFileId: 'output', name: 'chart.png', mime: 'image/png', size: 100 },
  ]);
  unsubscribe();
});

it('keeps output aliases through terminal reconciliation with deduplicated message history', async () => {
  const file = { id: 'output', name: 'chart.png', mime: 'image/png', size: 12 };
  const files = [file, { ...file, name: 'alias.png' }];
  const stored = { userFileId: file.id, name: file.name, size: file.size, mime: file.mime };
  const expected = [stored, { ...stored, name: 'alias.png' }];
  fetch.mockResolvedValueOnce(Response.json([{ ...snapshot('agent'), stateSnapshot: { snapshot: {} } }]))
    .mockResolvedValueOnce(Response.json([{ ...snapshot('agent', 1), stateSnapshot: { snapshot: { files } } }]));
  vi.mocked(axios.get).mockResolvedValueOnce({ data: [question, { ...answer('agent'), turnStatus: 'running' }] })
    .mockResolvedValue({ data: [question, { ...answer('agent'), attachments: [stored] }] });
  const unsubscribe = store.subscribeAnswers('chat', () => {});
  const body = new TransformStream<Uint8Array>();
  const writer = body.writable.getWriter();
  store.accept('chat', 'agent', new Response(body.readable), new AbortController(), { answer: answer('agent') }, true);
  await writer.write(new TextEncoder().encode(`id: 10\ndata: ${JSON.stringify({ type: 'CUSTOM', name: 'justrag.files.v1', value: files })}\n\n`));
  await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('agent')?.patch.attachments).toEqual(expected));
  await writer.write(new TextEncoder().encode('id: 11\ndata: {"type":"RUN_FINISHED"}\n\n'));
  await vi.waitFor(() => expect(store.chatAnswers('chat')?.get('agent')).toMatchObject({
    reconciled: true, patch: { attachments: expected },
  }));
  unsubscribe();
});

// The oracle is the view that came back: it shares the pending resume's outcome, never posts a second one.
describe('agent resume', () => {
  const choices = [{ interruptId: 'i', status: 'resolved' as const }];
  const resume = (admitted: () => void) => store.resume('chat', 'agent', 'key', choices, 'de', undefined, [], undefined, admitted);

  it('lets a second resume share the pending one\'s failure', async () => {
    const post = deferred<Response>();
    fetch.mockReturnValueOnce(post.promise);
    const first = vi.fn();
    const second = vi.fn();
    const left = resume(first);
    const back = resume(second);
    post.resolve(Response.json({ code: 'chat_send_failed' }, { status: 500 }));
    await expect(left).rejects.toThrow();
    await expect(back).rejects.toThrow();
    expect(fetch).toHaveBeenCalledOnce();
    expect(first).not.toHaveBeenCalled();
    expect(second).not.toHaveBeenCalled();
  });

  it('refuses other decisions while a resume is pending and reports it pending', async () => {
    const post = deferred<Response>();
    fetch.mockReturnValueOnce(post.promise);
    const left = resume(() => {});
    expect(store.resumePending('chat')).toBe(true);
    const other = store.resume('chat', 'agent', 'key2', [{ interruptId: 'j', status: 'resolved' }], 'de', undefined, [], undefined, () => {});
    await expect(other).rejects.toThrow('resume_pending');
    post.resolve(Response.json({ code: 'chat_send_failed' }, { status: 500 }));
    await expect(left).rejects.toThrow();
    expect(store.resumePending('chat')).toBe(false);
    expect(fetch).toHaveBeenCalledOnce();
  });

  it('selects the resumed answer for the second caller too once admitted', async () => {
    const post = deferred<Response>();
    fetch.mockReturnValueOnce(post.promise).mockResolvedValue(liveStream());
    const first = vi.fn();
    const second = vi.fn();
    const left = resume(first);
    const back = resume(second);
    post.resolve(new Response(new ReadableStream(), { headers: { 'X-Chat-Turn-Id': 'resumed', 'X-Chat-Id': 'chat' } }));
    await Promise.all([left, back]);
    expect(first).toHaveBeenCalledOnce();
    expect(second).toHaveBeenCalledOnce();
    expect(store.chatAnswers('chat')?.get('resumed')).toBeDefined();
  });
});
