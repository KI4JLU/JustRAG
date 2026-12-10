import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { announceResearchRun, useWebResearch, waitForRunEnd } from './useWebResearch';
import { authFetch } from '../api';
import type { KnowledgeBase } from '../types';

vi.mock('../api', async (importOriginal) => ({
  ...await importOriginal<typeof import('../api')>(),
  authFetch: vi.fn(),
}));

const kb = { id: 'kb-1', name: 'K' } as KnowledgeBase;
const t = (k: string) => k;

function sse(...frames: unknown[]): Response {
  const body = new ReadableStream({
    start(c) {
      for (const f of frames) c.enqueue(new TextEncoder().encode(`data: ${JSON.stringify(f)}\n\n`));
      c.close();
    },
  });
  return new Response(body, { status: 200 });
}

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

type Route = (url: string, init?: RequestInit) => Response | Promise<Response>;

function route(routes: Record<string, Route>) {
  vi.mocked(authFetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const key = Object.keys(routes).find(k => url.includes(k));
    if (!key) throw new Error(`unrouted ${url}`);
    return routes[key](url, init);
  });
}

const RUN = { id: 'run-1', kbId: 'kb-1', goal: 'Klima', status: 'running' as const };

function setup(fetchFiles = vi.fn().mockResolvedValue(undefined), onError = vi.fn()) {
  const hook = renderHook(() => useWebResearch({ currentKb: kb, fetchFiles, language: 'de', t, onError }));
  return { ...hook, fetchFiles, onError };
}

beforeEach(() => {
  vi.mocked(authFetch).mockReset();
});

// Oracle: API.md "Research and export" — POST answers 202 with the run, the
// events stream opens with a snapshot and ends with `saved`; the report is a
// topic source then, so the topic's files are read again.
describe('useWebResearch', () => {
  it('starts a run, follows its progress and refreshes the files once saved', async () => {
    const posted: unknown[] = [];
    route({
      '/research-runs': () => json({ runs: [] }),
      '/web-research': (_u, init) => { posted.push(JSON.parse(String(init?.body))); return json(RUN, 202); },
      '/events': () => sse(
        { type: 'snapshot', run: RUN },
        { type: 'searching', stepNumber: 2, totalSteps: 10 },
        { type: 'complete', report: 'R' },
        { type: 'saved', userFileId: 'uf-1', fileId: 'f-1' },
      ),
    });
    const { result, fetchFiles } = setup();
    let ok = false;
    await act(async () => { ok = await result.current.start('  Klima '); });
    expect(ok).toBe(true);
    expect(posted).toEqual([{ topic: 'Klima', language: 'de', maxSteps: 10 }]);
    await waitFor(() => expect(result.current.status).toBe('researchSaved'));
    expect(result.current.running).toBe(false);
    expect(fetchFiles).toHaveBeenCalledWith('kb-1');
  });

  it('picks up a run still working in the topic after a reload', async () => {
    let listened = 0;
    route({
      '/research-runs': () => json({ runs: [{ ...RUN, progress: { type: 'generating_report', stepNumber: 7, totalSteps: 10 } }] }),
      '/events': () => {
        listened++;
        return sse({ type: 'snapshot', run: { ...RUN, progress: { type: 'generating_report', stepNumber: 7, totalSteps: 10 } } });
      },
      '/status': () => json(RUN),
    });
    const { result } = setup();
    await waitFor(() => expect(result.current.running).toBe(true));
    expect(result.current.status).toBe('researchGenerating');
    expect(result.current.progress).toEqual({ step: 7, total: 10 });
    expect(listened).toBeGreaterThan(0);
  });

  // A snapshot does not say whether the topic got its copy: the neutral line.
  it('shows a run that ended meanwhile as its outcome', async () => {
    route({
      '/research-runs': () => json({ runs: [RUN] }),
      '/events': () => sse({ type: 'snapshot', run: { ...RUN, status: 'complete', userFileId: 'uf-1' } }),
    });
    const { result, fetchFiles } = setup();
    // Not „only in your library": the topic may well have its copy.
    await waitFor(() => expect(result.current.status).toBe('researchComplete'));
    expect(result.current.running).toBe(false);
    expect(fetchFiles).toHaveBeenCalledWith('kb-1');
  });

  // The error frame alone decides nothing (the relay sends one on mere
  // inactivity): the run's status does. Its message is never shown.
  it('shows webResearchFailed once the status confirms the error frame, not its message', async () => {
    route({
      '/research-runs': () => json({ runs: [] }),
      '/web-research': () => json(RUN, 202),
      '/events': () => sse({ type: 'snapshot', run: RUN }, { type: 'error', message: 'upstream: tavily 432' }),
      '/status': () => json({ ...RUN, status: 'failed' }),
    });
    const { result } = setup();
    await act(async () => { await result.current.start('Klima'); });
    await waitFor(() => expect(result.current.status).toBe('webResearchFailed'));
    expect(result.current.running).toBe(false);
  });

  it('maps research_busy to its own message', async () => {
    route({
      '/research-runs': () => json({ runs: [] }),
      '/web-research': () => json({ error: 'at most 3 research runs at a time', code: 'research_busy' }, 429),
    });
    const { result, onError } = setup();
    let ok = true;
    await act(async () => { ok = await result.current.start('Klima'); });
    expect(ok).toBe(false);
    expect(onError).toHaveBeenCalledWith('researchBusy');
    expect(result.current.running).toBe(false);
  });

  it('cancel asks the server to stop the run; the stream reports the end', async () => {
    let aborted = false;
    let releaseStream: (() => void) | undefined;
    route({
      '/research-runs': () => json({ runs: [] }),
      '/web-research': () => json(RUN, 202),
      '/abort': () => { aborted = true; releaseStream?.(); return json({ success: true, status: 'running' }); },
      '/events': () => new Response(new ReadableStream({
        start(c) {
          c.enqueue(new TextEncoder().encode(`data: ${JSON.stringify({ type: 'snapshot', run: RUN })}\n\n`));
          releaseStream = () => {
            c.enqueue(new TextEncoder().encode(`data: ${JSON.stringify({ type: 'cancelled' })}\n\n`));
            c.close();
          };
        },
      }), { status: 200 }),
    });
    const { result } = setup();
    await act(async () => { await result.current.start('Klima'); });
    await waitFor(() => expect(releaseStream).toBeDefined());
    await act(async () => { await result.current.cancel(); });
    expect(aborted).toBe(true);
    await waitFor(() => expect(result.current.status).toBe('researchCancelled'));
    expect(result.current.running).toBe(false);
  });

  // Oracle: API.md — abort answers the run's status (cancelled at once), so
  // the panel ends the run even when its stream is gone.
  it('ends the run from the abort answer when no stream is listening', async () => {
    route({
      '/research-runs': () => json({ runs: [] }),
      '/web-research': () => json(RUN, 202),
      '/events': () => new Response(null, { status: 500 }),
      '/status': () => new Response(null, { status: 500 }),
      '/abort': () => json({ success: true, status: 'cancelled' }),
    });
    const { result } = setup();
    await act(async () => { await result.current.start('Klima'); });
    await act(async () => { await result.current.cancel(); });
    await waitFor(() => expect(result.current.status).toBe('researchCancelled'));
    expect(result.current.running).toBe(false);
  });

  it('says it is too late to cancel once the report is being stored', async () => {
    route({
      '/research-runs': () => json({ runs: [] }),
      '/web-research': () => json(RUN, 202),
      '/events': () => new Response(new ReadableStream({ start() { /* stays open */ } }), { status: 200 }),
      '/abort': () => json({ error: 'the report is being stored', code: 'research_storing' }, 409),
    });
    const { result, onError } = setup();
    await act(async () => { await result.current.start('Klima'); });
    await act(async () => { await result.current.cancel(); });
    expect(onError).toHaveBeenCalledWith('researchCancelTooLate');
    expect(result.current.running).toBe(true);
  });

  // Closing the stream (unmount, another topic) must not stop the run: no
  // abort call, the stream's request is aborted and nothing opens it again.
  it('stops listening on unmount without cancelling the run', async () => {
    const calls: string[] = [];
    const signals: AbortSignal[] = [];
    route({
      '/research-runs': (u) => { calls.push(u); return json({ runs: [RUN] }); },
      '/events': (u, init) => {
        calls.push(u);
        if (init?.signal) signals.push(init.signal);
        return new Response(new ReadableStream({ start() { /* stays open */ } }), { status: 200 });
      },
      '/abort': (u) => { calls.push(u); return json({ success: true }); },
      '/status': (u) => { calls.push(u); return json(RUN); },
    });
    const { result, unmount } = setup();
    await waitFor(() => expect(signals).toHaveLength(1));
    expect(result.current.running).toBe(true);
    vi.useFakeTimers();
    try {
      unmount();
      expect(signals[0].aborted).toBe(true);
      await vi.advanceTimersByTimeAsync(30_000);
    } finally {
      vi.useRealTimers();
    }
    expect(calls.filter(c => c.includes('/events'))).toHaveLength(1);
    expect(calls.some(c => c.includes('/abort') || c.includes('/status'))).toBe(false);
  });

  // A start answered after the topic changed belongs to the old topic: it
  // must not take over the new topic's panel (nor its cancel button).
  it('ignores a start answered after the topic changed', async () => {
    let answer: ((r: Response) => void) | undefined;
    const run2 = { ...RUN, id: 'run-2', kbId: 'kb-2' };
    const events: string[] = [];
    route({
      '/kb/kb-1/research-runs': () => json({ runs: [] }),
      '/kb/kb-2/research-runs': () => json({ runs: [run2] }),
      '/web-research': () => new Promise<Response>(r => { answer = r; }),
      '/events': (u) => {
        events.push(u);
        return new Response(new ReadableStream({ start() { /* stays open */ } }), { status: 200 });
      },
    });
    const fetchFiles = vi.fn().mockResolvedValue(undefined);
    const { result, rerender } = renderHook(
      ({ current }) => useWebResearch({ currentKb: current, fetchFiles, language: 'de', t, onError: vi.fn() }),
      { initialProps: { current: kb } },
    );
    let started: Promise<boolean> = Promise.resolve(false);
    act(() => { started = result.current.start('Klima'); });
    await waitFor(() => expect(answer).toBeDefined());
    expect(result.current.canCancel).toBe(false);
    rerender({ current: { id: 'kb-2', name: 'L' } as KnowledgeBase });
    await waitFor(() => expect(events.some(u => u.includes('/run-2/'))).toBe(true));
    let queued: boolean | undefined;
    await act(async () => { answer?.(json(RUN, 202)); queued = await started; });
    // false: the caller must not clear the input, which is the new topic's now.
    expect(queued).toBe(false);
    expect(events.some(u => u.includes('/run-1/'))).toBe(false);
    expect(result.current.canCancel).toBe(true);
  });

  it('says the report is only in the library when the topic got no copy', async () => {
    route({
      '/research-runs': () => json({ runs: [] }),
      '/web-research': () => json(RUN, 202),
      '/events': () => sse({ type: 'snapshot', run: RUN }, { type: 'saved', userFileId: 'uf-1' }),
    });
    const { result, fetchFiles } = setup();
    await act(async () => { await result.current.start('Klima'); });
    await waitFor(() => expect(result.current.status).toBe('researchSavedLibrary'));
    expect(fetchFiles).not.toHaveBeenCalled();
  });

  it('keeps following when the stream ends but the status says the run still works', async () => {
    let listened = 0;
    route({
      '/research-runs': () => json({ runs: [RUN] }),
      '/events': () => {
        listened++;
        return listened === 1
          ? sse({ type: 'snapshot', run: RUN }, { type: 'error', message: 'Research timed out due to inactivity' })
          : sse({ type: 'snapshot', run: RUN }, { type: 'saved', userFileId: 'uf-1', fileId: 'f-1' });
      },
      '/status': () => json(RUN),
    });
    const { result } = setup();
    await waitFor(() => expect(result.current.status).toBe('researchSaved'), { timeout: 4000 });
    expect(listened).toBe(2);
  });

  it('follows a run the library started for the open topic', async () => {
    route({
      '/research-runs': () => json({ runs: [] }),
      '/events': () => new Response(new ReadableStream({ start() { /* stays open */ } }), { status: 200 }),
    });
    const { result } = setup();
    await waitFor(() => expect(authFetch).toHaveBeenCalled());
    act(() => { announceResearchRun({ ...RUN, id: 'run-9' }); });
    await waitFor(() => expect(result.current.running).toBe(true));
    expect(result.current.canCancel).toBe(true);
    act(() => { announceResearchRun({ ...RUN, id: 'run-other', kbId: 'kb-x' }); });
    expect(vi.mocked(authFetch).mock.calls.some(([u]) => String(u).includes('run-other'))).toBe(false);
  });

  // Oracle: review of PR #302 — a run whose progress cannot be read is still
  // asked for now and then: its end shows, and cancelling it ends too.
  describe('after the progress is lost', () => {
    async function lose(status: () => Response, extra: Record<string, Route> = {}) {
      route({
        '/research-runs': () => json({ runs: [RUN] }),
        '/events': () => json({ error: 'down' }, 500),
        '/status': status,
        ...extra,
      });
      vi.useFakeTimers();
      const hook = setup();
      for (let i = 0; i < 40 && hook.result.current.status !== 'researchDisconnected'; i++) {
        await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
      }
      expect(hook.result.current.status).toBe('researchDisconnected');
      return hook;
    }

    it('shows the run\'s end once its status tells it', async () => {
      let done = false;
      try {
        const { result, fetchFiles } = await lose(() => json(done ? { ...RUN, status: 'complete', userFileId: 'uf-1' } : RUN));
        done = true;
        await act(async () => { await vi.advanceTimersByTimeAsync(31_000); });
        expect(result.current.status).toBe('researchComplete');
        expect(result.current.running).toBe(false);
        expect(fetchFiles).toHaveBeenCalledWith('kb-1');
      } finally {
        vi.useRealTimers();
      }
    });

    it('ends a cancelled run without a stream', async () => {
      let cancelled = false;
      try {
        const { result } = await lose(() => json(cancelled ? { ...RUN, status: 'cancelled' } : RUN), {
          '/abort': () => { cancelled = true; return json({ success: true }); },
        });
        await act(async () => { await result.current.cancel(); });
        await act(async () => { await vi.advanceTimersByTimeAsync(100); });
        expect(result.current.status).toBe('researchCancelled');
        expect(result.current.running).toBe(false);
      } finally {
        vi.useRealTimers();
      }
    });
  });
});

// The library's "run again" has no panel following the run: it polls the
// status until the run ends, then reads the library again.
describe('waitForRunEnd', () => {
  it('resolves true once the status leaves running, false when aborted', async () => {
    vi.useFakeTimers();
    try {
      let status = 'running';
      route({ '/status': () => json({ ...RUN, status }) });
      const done = waitForRunEnd('run-1', new AbortController().signal);
      await vi.advanceTimersByTimeAsync(15_000);
      status = 'complete';
      await vi.advanceTimersByTimeAsync(15_000);
      await expect(done).resolves.toBe(true);

      // Each tick's abort listener goes with the tick: none pile up.
      const signal = new AbortController().signal;
      const add = vi.spyOn(signal, 'addEventListener');
      const remove = vi.spyOn(signal, 'removeEventListener');
      status = 'running';
      const long = waitForRunEnd('run-1', signal);
      await vi.advanceTimersByTimeAsync(45_000);
      status = 'complete';
      await vi.advanceTimersByTimeAsync(15_000);
      await expect(long).resolves.toBe(true);
      expect(remove).toHaveBeenCalledTimes(add.mock.calls.length);

      const ctrl = new AbortController();
      const stopped = waitForRunEnd('run-1', ctrl.signal);
      ctrl.abort();
      await expect(stopped).resolves.toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });
});
