import { describe, it, expect, vi, beforeEach } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import { useState, useRef, useEffect } from 'react';
import { useChatStream } from './useChatStream';
import type { KnowledgeBase, FileEntry, Message } from '../types';

// `authFetch` is mocked to return a tiny fake SSE stream; `parseSseStream`,
// `messageTree` utils and `triggerHaptic` are the real implementations (all
// pure / environment-safe in jsdom).

const authFetchMock = vi.fn();
vi.mock('../api', () => ({
  API_BASE_URL: 'http://test',
  authFetch: (...args: unknown[]) => authFetchMock(...args),
}));

function sseReader(events: unknown[]): ReadableStreamDefaultReader<Uint8Array> {
  const encoder = new TextEncoder();
  const chunks = [...events.map(e => encoder.encode(`data: ${JSON.stringify(e)}\n`)), encoder.encode('data: [DONE]\n')];
  let i = 0;
  return {
    read: async () => (i < chunks.length ? { done: false, value: chunks[i++] } : { done: true, value: undefined }),
    releaseLock: () => {},
    cancel: async () => {},
  } as unknown as ReadableStreamDefaultReader<Uint8Array>;
}

function okResponse(events: unknown[]) {
  return { ok: true, body: { getReader: () => sseReader(events) } } as unknown as Response;
}

const kb = { id: 'kb1', name: 'Handbuch' } as KnowledgeBase;
const files = [{ id: 'f1', selected: true }] as FileEntry[];

/** Minimal stand-in for the tree-state slice `useMessageTree` normally owns,
 * so `result.current.messageTree` reflects what `handleSendMessage` wrote. */
function useHarness(overrides: { webSearchEnabled?: boolean | undefined; kb?: KnowledgeBase; files?: FileEntry[]; fetchChats?: (kbId: string) => Promise<void>; agent?: boolean } = {}) {
  const [messageTree, setMessageTree] = useState<Map<string, Message>>(new Map());
  const messageTreeRef = useRef(messageTree);
  useEffect(() => { messageTreeRef.current = messageTree; }, [messageTree]);
  const activeChatIdRef = useRef<string | null>(null);
  const setActiveChatId = (id: string | null) => { activeChatIdRef.current = id; };

  const fetchChatsTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const stream = useChatStream({
    ...(overrides.agent && { agent: { agentId: 'atlas', onAdmitted: () => {}, onKbMismatch: () => {}, onKbUnavailable: () => {} } }),
    currentKb: overrides.kb ?? kb,
    files: overrides.files ?? files,
    enhance: null,
    reasoningEnabled: false,
    webSearchEnabled: 'webSearchEnabled' in overrides ? overrides.webSearchEnabled : false,
    reasoningLevel: 'low',
    language: 'de',
    setMessageTree, messageTreeRef, setActiveLeafId: () => {},
    activeChatIdRef, currentKbIdRef: { current: (overrides.kb ?? kb).id }, setActiveChatId,
    addChat: () => {}, reconcileAnswer: async () => {}, fetchChats: overrides.fetchChats ?? (async () => {}), fetchChatsTimerRef,
    t: (k: string) => k,
  });

  return { stream, messageTree, setMessageTree };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('useChatStream.handleSendMessage — request body', () => {
  it('refreshes the origin topic after a completed stream even when the chat selection changes', async () => {
    vi.useFakeTimers();
    try {
      const fetchChats = vi.fn(async () => {});
      authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'saved' }]));
      const { result } = renderHook(() => useHarness({ fetchChats }));
      await act(() => result.current.stream.handleSendMessage({} as React.FormEvent, 'Question', null));
      act(() => result.current.stream.leaveChat());
      await vi.advanceTimersByTimeAsync(1000);
      expect(fetchChats).toHaveBeenCalledWith(kb.id);
    } finally {
      vi.useRealTimers();
    }
  });

  it('sends no agent or team', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai1' }]));
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Normale Frage',
        null,
        undefined,
      );
    });

    const [, init] = authFetchMock.mock.calls[0] as [string, RequestInit];
    const body = JSON.parse(init.body as string);
    expect(body).not.toHaveProperty('teamId');
    expect(body).not.toHaveProperty('agentId');
  });
});

// "Antwort neu generieren" used to re-send the question, which put a second
// copy of the user's prompt into the thread. A regenerate now carries no
// question of its own: the new answer hangs under the EXISTING user message
// as a sibling, so the prompt stays on screen exactly once and the ‹1/2›
// switcher lands on the answers.
describe('useChatStream.handleSendMessage — regenerate', () => {
  const regenerateOf = { aiMessageId: 'ai-old', userMessageId: 'u1' };

  /** The answered turn a regenerate starts from: u1 -> ai-old. */
  function seedAnsweredTurn(result: { current: ReturnType<typeof useHarness> }) {
    act(() => {
      result.current.setMessageTree(new Map<string, Message>([
        ['u1', { id: 'u1', role: 'user', content: 'Wie funktioniert X?', childIds: ['ai-old'] }],
        ['ai-old', { id: 'ai-old', role: 'ai', content: 'Antwort 1', parentMessageId: 'u1', childIds: [] }],
      ]));
    });
  }

  it('macht die neue Antwort zu einem Geschwister der alten', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai-new' }]));
    const { result } = renderHook(() => useHarness());
    seedAnsweredTurn(result);

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Wie funktioniert X?',
        'ai-old',
        undefined,
        { regenerateOf },
      );
    });

    // Both answers hang under the one question: no second copy of it.
    expect(result.current.messageTree.get('ai-new')?.parentMessageId).toBe('u1');
    expect(result.current.messageTree.get('u1')?.childIds).toEqual(['ai-old', 'ai-new']);
  });

  it('legt keine zweite Frage im Nachrichtenbaum an', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai-new' }]));
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Wie funktioniert X?',
        'ai-old',
        undefined,
        { regenerateOf },
      );
    });

    const roles = [...result.current.messageTree.values()].map(m => m.role);
    expect(roles).not.toContain('user');
  });

  it('hängt die neue Antwort unter die bestehende Frage', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai-new' }]));
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Wie funktioniert X?',
        'ai-old',
        undefined,
        { regenerateOf },
      );
    });

    expect(result.current.messageTree.get('ai-new')?.parentMessageId).toBe('u1');
  });

  it('schickt regenerateOfMessageId statt eines parentMessageId', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai-new' }]));
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Wie funktioniert X?',
        'ai-old',
        undefined,
        { regenerateOf },
      );
    });

    const [, init] = authFetchMock.mock.calls[0] as [string, RequestInit];
    const body = JSON.parse(init.body as string);
    expect(body.regenerateOfMessageId).toBe('ai-old');
    // Sending the active leaf as a parent is what appended the duplicate
    // prompt: the backend would insert a fresh question under the old answer.
    expect(body.parentMessageId).toBeUndefined();
  });

  it('hängt eine fehlgeschlagene Regeneration an die bestehende Frage, nicht an eine Kopie', async () => {
    authFetchMock.mockResolvedValueOnce({ ok: false, json: async () => ({}) } as unknown as Response);
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Wie funktioniert X?',
        'ai-old',
        undefined,
        { regenerateOf },
      );
    });

    const errorNode = [...result.current.messageTree.values()].find(m => m.id?.startsWith('temp-error-'));
    expect(errorNode?.parentMessageId).toBe('u1');
  });
});

// The edit path shares the parent-resolution code below. `editParentId` used
// to be `string | undefined`, so "this question is the root of the chat"
// (no parent) was indistinguishable from "no parent given" and fell through
// to the active leaf — appending the edited question to the very answer it
// was meant to replace.
describe('useChatStream.handleSendMessage — editing the first question of a chat', () => {
  it('verzweigt an der Wurzel statt an das aktive Blatt anzuhängen', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ userMessageId: 'u-new' }, { aiMessageId: 'ai-new' }]));
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Neu formulierte Frage',
        'ai-old',
        null,
      );
    });

    const [, init] = authFetchMock.mock.calls[0] as [string, RequestInit];
    const body = JSON.parse(init.body as string);
    expect(body.parentMessageId).toBeUndefined();
    expect(result.current.messageTree.get('u-new')?.parentMessageId).toBeUndefined();
  });
});

// Wave 5 conflict surfacing: the backend emits a `conflicts` frame
// immediately after `sources` (see task-3-report.md "SSE frame placement").
// Handled the same way as `verification` above —
// dropped straight onto the streaming AI message so MessageBubble's badge
// gate (`message.conflicts?.length > 0`) sees it without waiting for a
// reload.
describe('useChatStream — conflicts frame', () => {
  const conflicts = [
    { claim: 'Beitragshöhe', sourceA: 1, sourceB: 2, kind: 'contradiction', newer: 'unknown', fileA: 'alt.md', fileB: 'neu.md' },
  ];

  it('legt eine `conflicts`-Frame auf der streamenden Nachricht ab', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([
      { aiMessageId: 'ai-conf' },
      { conflicts },
      { content: 'Die Quellen widersprechen sich.' },
    ]));
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Wie hoch ist die Beitragshöhe?',
        null,
        undefined,
      );
    });

    const aiMsg = result.current.messageTree.get('ai-conf');
    expect(aiMsg?.conflicts).toHaveLength(1);
    expect(aiMsg?.conflicts?.[0].claim).toBe('Beitragshöhe');
    expect(aiMsg?.conflicts?.[0].fileA).toBe('alt.md');
  });

  it('lässt `conflicts` undefined, wenn die Frame nie kommt', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([
      { aiMessageId: 'ai-noconf' },
      { content: 'Keine Widersprüche gefunden.' },
    ]));
    const { result } = renderHook(() => useHarness());

    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent,
        'Wie hoch ist die Beitragshöhe?',
        null,
        undefined,
      );
    });

    expect(result.current.messageTree.get('ai-noconf')?.conflicts).toBeUndefined();
  });
});

/* `webSearch` in the chat request. ORACLE: API.md on `POST /kb/{id}/chat` —
 * the field is optional and its ABSENCE is a third state (answer tools as
 * chat_answer_tools_enabled configures them), distinct from `false`. So the
 * body is checked for the key itself, not just its truthiness. */
describe('useChatStream.handleSendMessage — webSearch field', () => {
  async function sentBody(webSearchEnabled: boolean | undefined) {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai1' }]));
    const { result } = renderHook(() => useHarness({ webSearchEnabled }));
    await act(async () => {
      await result.current.stream.handleSendMessage({ preventDefault: () => {} } as React.FormEvent, 'Frage', null);
    });
    const [, init] = authFetchMock.mock.calls[0] as [string, RequestInit];
    return JSON.parse(init.body as string) as Record<string, unknown>;
  }

  it('omits webSearch entirely when the gate is closed (undefined)', async () => {
    const body = await sentBody(undefined);
    expect(Object.prototype.hasOwnProperty.call(body, 'webSearch')).toBe(false);
  });

  it('sends webSearch: true when the gate is open and the toggle is on', async () => {
    expect((await sentBody(true)).webSearch).toBe(true);
  });

  it('sends webSearch: false when the gate is open and the toggle is off', async () => {
    const body = await sentBody(false);
    expect(Object.prototype.hasOwnProperty.call(body, 'webSearch')).toBe(true);
    expect(body.webSearch).toBe(false);
  });
});

// Oracle: the backend contract of 2026-10-16: selection is no permission of
// its own. A caller who sees the source list (capabilities.seeSources) narrows
// the turn to the selection; one who does not sends no selectedFileIds and is
// answered from the whole KB, whatever the (unloadable) list holds.
describe('useChatStream.handleSendMessage — source selection follows seeSources', () => {
  const caps = (seeSources: boolean) => ({
    seeSources, addSources: false, downloadSources: false, seeCitations: false, manageSources: false,
  });
  const send = async (result: { current: ReturnType<typeof useHarness> }) => {
    await act(async () => {
      await result.current.stream.handleSendMessage({ preventDefault: () => {} } as React.FormEvent, 'Frage', null);
    });
  };

  it('sends no selectedFileIds without the source list — and sends at all with an empty list', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai1' }]));
    const viewerKb = { ...kb, capabilities: caps(false) } as KnowledgeBase;
    const { result } = renderHook(() => useHarness({ kb: viewerKb, files: [] }));
    await send(result);
    expect(authFetchMock).toHaveBeenCalledTimes(1);
    const body = JSON.parse((authFetchMock.mock.calls[0] as [string, RequestInit])[1].body as string);
    expect('selectedFileIds' in body).toBe(false);
  });

  it('still sends the selection with the source list, and refuses an empty one', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ aiMessageId: 'ai1' }]));
    const editorKb = { ...kb, capabilities: caps(true) } as KnowledgeBase;
    const { result } = renderHook(() => useHarness({ kb: editorKb }));
    await send(result);
    const body = JSON.parse((authFetchMock.mock.calls[0] as [string, RequestInit])[1].body as string);
    expect(body.selectedFileIds).toEqual(['f1']);

    authFetchMock.mockClear();
    const { result: empty } = renderHook(() => useHarness({ kb: editorKb, files: [] }));
    await send(empty);
    expect(authFetchMock).not.toHaveBeenCalled();
  });
});

// Oracle: the error-case list in docs/user-error-messages.md. The harness
// translator echoes the key, so the bubble names the message that was chosen.
describe('useChatStream.handleSendMessage — refusal messages', () => {
  const refuse = async (response: unknown) => {
    authFetchMock.mockImplementationOnce(async () => {
      if (response instanceof Error) throw response;
      return response as Response;
    });
    const { result } = renderHook(() => useHarness());
    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent, 'Frage', null, undefined, {});
    });
    return [...result.current.messageTree.values()].find(m => m.id?.startsWith('temp-error-'))?.content;
  };

  it.each([
    ['a file refusal naming the file', { ok: false, status: 422, json: async () => ({ code: 'file_unreadable', fileName: 'a.pdf' }) },
      'errorFileUnreadable chatAttachmentRemoveHint'],
    ['a file refusal without a name', { ok: false, status: 415, json: async () => ({ code: 'unsupported_file_type' }) },
      'chatAttachmentsUnusable'],
    ['join required', { ok: false, status: 403, json: async () => ({ code: 'kb_join_required' }) }, 'errorKbJoinRequired'],
    ['a topic not published', { ok: false, status: 403, json: async () => ({ code: 'kb_not_published_readonly' }) }, 'errorKbNotPublishedReadOnly'],
    ['403', { ok: false, status: 403, json: async () => ({ error: 'access denied' }) }, 'errorForbidden'],
    ['429', { ok: false, status: 429, json: async () => ({}) }, 'errorRateLimited'],
    ['an uncoded 400', { ok: false, status: 400, json: async () => ({ error: 'message is required' }) }, 'chatSendError'],
    ['a network failure', new TypeError('Failed to fetch'), 'errorServiceUnavailable'],
  ])('shows the right message for %s', async (_name, response, want) => {
    expect(await refuse(response)).toBe(want);
  });
});

// A refused send (the server answered 4xx before storing the question) gives
// the text and files back to the composer. The optimistic question and its
// error bubble stay visible so the user sees why, but a retry must replace
// them: left in the tree they were a second, never-stored copy of the
// question in a sibling branch that vanished on reload.
describe('useChatStream.handleSendMessage — retry after a refused send', () => {
  it('ersetzt die abgelehnte Frage beim erneuten Senden, statt eine Kopie daneben zu legen', async () => {
    authFetchMock.mockResolvedValueOnce({
      ok: false,
      status: 422,
      json: async () => ({ error: 'too_large_for_context' }),
    } as unknown as Response);
    authFetchMock.mockResolvedValueOnce(okResponse([{ userMessageId: 'u-real', aiMessageId: 'a-real' }]));
    const { result } = renderHook(() => useHarness());
    const send = (leaf: string | null) => result.current.stream.handleSendMessage(
      { preventDefault: () => {} } as React.FormEvent, 'Fasse die Datei zusammen.', leaf, undefined, {});

    let accepted: boolean | undefined;
    await act(async () => { accepted = await send(null); });
    expect(accepted).toBe(false);
    const errorNode = [...result.current.messageTree.values()].find(m => m.id?.startsWith('temp-error-'));
    expect(errorNode?.content).toBe('chatAttachmentsTooLongTogether');

    await act(async () => { await send(errorNode?.id ?? null); });
    const questions = [...result.current.messageTree.values()].filter(m => m.role === 'user');
    expect(questions.map(q => q.id)).toEqual(['u-real']);
    expect([...result.current.messageTree.keys()].some(id => id.startsWith('temp-error-'))).toBe(false);
  });

  it('lässt eine angenommene Frage stehen, auch wenn ihr Stream danach abbricht', async () => {
    // Accepted, then the stream fails before the userMessageId frame: the
    // question IS stored server-side, so a retry must not hide it.
    // Temp ids carry Date.now(); two sends in one millisecond would share
    // them, so the clock ticks per call here.
    let now = 1_000;
    const clock = vi.spyOn(Date, 'now').mockImplementation(() => ++now);
    authFetchMock.mockResolvedValueOnce({ ok: true, body: { getReader: () => ({
      read: async () => { throw new Error('network'); }, releaseLock: () => {}, cancel: async () => {},
    }) } } as unknown as Response);
    authFetchMock.mockResolvedValueOnce(okResponse([{ userMessageId: 'u-2', aiMessageId: 'a-2' }]));
    const { result } = renderHook(() => useHarness());
    const send = (leaf: string | null) => result.current.stream.handleSendMessage(
      { preventDefault: () => {} } as React.FormEvent, 'Frage', leaf, undefined, {});

    await act(async () => { await send(null); });
    const errorNode = [...result.current.messageTree.values()].find(m => m.id?.startsWith('temp-error-'));
    await act(async () => { await send(errorNode?.id ?? null); });
    expect([...result.current.messageTree.values()].filter(m => m.role === 'user')).toHaveLength(2);
    clock.mockRestore();
  });
});

// Oracle: API.md "Behavior: roles and rules" — roleId starts a NEW chat in a
// role and is refused with a chatId, so the client sends it only while the
// turn opens the chat.
describe('useChatStream.handleSendMessage — roleId', () => {
  it('sends roleId on the turn that opens a chat', async () => {
    authFetchMock.mockResolvedValueOnce(okResponse([{ chatId: 'c1' }, { aiMessageId: 'ai1' }]));
    const { result } = renderHook(() => useHarness());
    await act(async () => {
      await result.current.stream.handleSendMessage(
        { preventDefault: () => {} } as React.FormEvent, 'Erkläre die Elternzeit', null, null, { roleId: 'tutor' },
      );
    });
    const body = JSON.parse((authFetchMock.mock.calls[0] as [string, RequestInit])[1].body as string);
    expect(body.roleId).toBe('tutor');
    expect(body.chatId).toBeNull();
  });

  it('leaves roleId out once the chat exists', async () => {
    authFetchMock.mockResolvedValue(okResponse([{ chatId: 'c1' }, { aiMessageId: 'ai1' }]));
    const { result } = renderHook(() => useHarness());
    await act(async () => {
      await result.current.stream.handleSendMessage({ preventDefault: () => {} } as React.FormEvent, 'Erste Frage', null, null, { roleId: 'tutor' });
    });
    await act(async () => {
      await result.current.stream.handleSendMessage({ preventDefault: () => {} } as React.FormEvent, 'Zweite Frage', 'ai1', undefined, { roleId: 'tutor' });
    });
    const second = JSON.parse((authFetchMock.mock.calls[1] as [string, RequestInit])[1].body as string);
    expect(second.chatId).toBe('c1');
    expect(second.roleId).toBeUndefined();
  });
});

// The thinking is one of the steps, at the point it began: the first
// reasoning frame appends one `reasoning` marker to the streaming message's
// trajectory (the backend stores the same marker), later frames add none.
describe('useChatStream — reasoning marker', () => {
  // Oracle: the server's recorder (trajectory_record.go) — one reasoning step
  // with its text per stretch, where it happened; agent_worked once saved.
  it('records each stretch of thinking as a step with its text, after the steps before it', async () => {
    // aiMessageId first, as in the conflicts test above: the harness reads
    // every frame within one act(), so the tree updates are batched.
    authFetchMock.mockResolvedValueOnce(okResponse([
      { aiMessageId: 'ai-think' },
      { agentTrajectory: { stage: 'plan', queries: ['a', 'b'] } },
      { reasoning: 'Ich prüfe ' },
      { reasoning: 'die Frist.' },
      { agentTrajectory: { stage: 'answer' } },
      { content: 'Antwort' },
    ]));
    const { result } = renderHook(() => useHarness());
    await act(async () => {
      await result.current.stream.handleSendMessage({ preventDefault: () => {} } as React.FormEvent, 'Frage', null, undefined);
    });
    const ai = result.current.messageTree.get('ai-think');
    expect(ai?.reasoning).toBe('Ich prüfe die Frist.');
    const steps = ai?.trajectory ?? [];
    expect(steps.filter(e => e.stage !== 'agent_worked').map(e => [e.stage, e.text ?? ''])).toEqual([
      ['plan', ''], ['reasoning', 'Ich prüfe die Frist.'], ['answer', ''],
    ]);
    // The save frame adds the time worked, once, as the stored answer has it.
    expect(steps.filter(e => e.stage === 'agent_worked')).toEqual([{ stage: 'agent_worked', duration_ms: expect.any(Number) }]);
  });
});

// In a branch of an agent chat the server checks where a turn attaches: a new
// answer names its stored question and sends no message, an edited question
// names the message it follows. An ordinary send names nothing.
// Oracle: docs/api-contracts/agent-chat.md, "Branching".
describe('useChatStream.handleSendMessage — agent chat anchors', () => {
  const send = async (result: { current: ReturnType<typeof useHarness> }, ...args: unknown[]) => {
    authFetchMock.mockResolvedValueOnce({ ok: false, status: 500, json: async () => ({}), text: async () => '' } as unknown as Response);
    await act(async () => {
      await (result.current.stream.handleSendMessage as (...a: unknown[]) => Promise<boolean>)({ preventDefault: () => {} }, ...args);
    });
    const [url, init] = authFetchMock.mock.calls.at(-1) as [string, RequestInit];
    expect(url).toContain('/api/agents/atlas/agui/chat');
    return JSON.parse(init.body as string);
  };
  const seed = (result: { current: ReturnType<typeof useHarness> }) => act(() => {
    result.current.setMessageTree(new Map<string, Message>([
      ['u1', { id: 'u1', role: 'user', content: 'Frage', childIds: ['a1'] }],
      ['a1', { id: 'a1', role: 'ai', content: 'Antwort', parentMessageId: 'u1', childIds: [] }],
    ]));
  });

  it('names the stored question for a new answer and sends no message', async () => {
    const { result } = renderHook(() => useHarness({ agent: true }));
    seed(result);
    const body = await send(result, 'Frage', 'u1', undefined, { regenerateOf: { aiMessageId: 'u1', userMessageId: 'u1' }, regenerateRetry: {} });
    expect(body.forwardedProps.regenerateOfMessageId).toBe('u1');
    expect(body.forwardedProps).not.toHaveProperty('parentId');
    expect(body.messages).toEqual([]);
  });

  it('names the failed answer a retry goes on with', async () => {
    const { result } = renderHook(() => useHarness({ agent: true }));
    seed(result);
    const body = await send(result, 'Frage', 'u1', undefined, { retryOf: { aiMessageId: 'a1', userMessageId: 'u1' }, regenerateRetry: {} });
    expect(body.forwardedProps.retryOfMessageId).toBe('a1');
    expect(body.forwardedProps).not.toHaveProperty('regenerateOfMessageId');
    expect(body.messages).toEqual([]);
  });

  it('names the message an edited question follows', async () => {
    const { result } = renderHook(() => useHarness({ agent: true }));
    seed(result);
    const body = await send(result, 'Neue Frage', 'a1', 'a1');
    expect(body.forwardedProps.parentId).toBe('a1');
    expect(body.messages).toHaveLength(1);
  });

  it('names nothing for an ordinary send and for an edited first question', async () => {
    const { result } = renderHook(() => useHarness({ agent: true }));
    seed(result);
    expect((await send(result, 'Weiter', 'a1')).forwardedProps).not.toHaveProperty('parentId');
    expect((await send(result, 'Erste Frage neu', null, null)).forwardedProps).not.toHaveProperty('parentId');
  });
});
