import { useCallback, useEffect, useRef, useState } from 'react';
import { API_BASE_URL, authFetch } from '../api';
import type { KnowledgeBase } from '../types';
import { parseSseStream } from '../utils/sseParser';
import { HttpError, httpErrorFrom, userErrorMessage } from '../utils/userErrors';

/**
 * Web research (the thorough mode of the Sources panel's web search) as a
 * run the server keeps going on its own (API.md "Research and export"):
 * POST starts it, GET …/events listens, POST …/abort is the cancel button.
 * Closing the tab or switching the topic only stops listening; on return the
 * hook finds the topic's running run again and listens anew. A finished run
 * is a library file and a source of the topic, so the topic's files are read
 * again when it is saved.
 */

type Translator = (key: string) => string;

/** A research run as the server reports it (`research_runs`). */
export interface ResearchRun {
  id: string;
  kbId?: string;
  goal: string;
  status: 'running' | 'complete' | 'cancelled' | 'failed';
  progress?: ResearchEvent;
  userFileId?: string;
  createdAt?: string;
}

/** One event of the run's stream (the worker's ProgressEvent and the server's frames). */
interface ResearchEvent {
  type: string;
  stepNumber?: number;
  totalSteps?: number;
  run?: ResearchRun;
  userFileId?: string;
  fileId?: string;
}

interface UseWebResearchParams {
  currentKb: KnowledgeBase | null;
  fetchFiles: (kbId: string) => Promise<void>;
  language: string;
  t: Translator;
  onError: (message: string) => void;
}

/** How long the last status stays after a run ended. */
const STATUS_LINGER_MS = 3000;
const SAVED_LINGER_MS = 8000;
/** A stream that ends while the run may still work is checked and opened again after this. */
const RECONNECT_MS = 2000;
/** Failed tries in a row before the panel says it lost the run's progress. */
const MAX_RECONNECTS = 5;
/** After that the run's status is still asked now and then, so its end shows. */
const DISCONNECTED_POLL_MS = 30000;

/**
 * Runs started elsewhere in the app (the library's "Research again") are
 * announced here, so the topic's Sources panel shows them at once.
 */
const runStarted = new EventTarget();

export function announceResearchRun(run: ResearchRun): void {
  runStarted.dispatchEvent(new CustomEvent<ResearchRun>('run', { detail: run }));
}

/** The status line for a progress event; null keeps the current one. */
function statusKeyOf(type: string): string | null {
  switch (type) {
    case 'started':
    case 'planning':
    case 'searching':
      return 'researchSearching';
    case 'web_fetching':
    case 'reading':
      return 'researchReading';
    case 'synthesizing':
    case 'finding':
      return 'researchSynthesizing';
    case 'generating_report':
      return 'researchGenerating';
    case 'complete':
    case 'storing':
      return 'researchSaving';
    default:
      return null;
  }
}

/** How often waitForRunEnd asks a run's status. */
const RUN_END_POLL_MS = 15_000;

/**
 * Resolves true once run id ended (any status but running), false when it
 * cannot be followed (gone, not ours, or signal aborted). For a view that
 * started a run without showing it (the library's "run again").
 */
export async function waitForRunEnd(id: string, signal: AbortSignal): Promise<boolean> {
  while (!signal.aborted) {
    await new Promise<void>(resolve => {
      // One listener per wait, removed when the timer fires: a long run
      // would otherwise pile one up on the signal every tick.
      const onAbort = () => { clearTimeout(timer); resolve(); };
      const timer = setTimeout(() => { signal.removeEventListener('abort', onAbort); resolve(); }, RUN_END_POLL_MS);
      signal.addEventListener('abort', onAbort, { once: true });
    });
    if (signal.aborted) return false;
    try {
      const res = await authFetch(`${API_BASE_URL}/api/research/${id}/status`, { signal });
      if (res.status === 403 || res.status === 404) return false;
      if (!res.ok) continue;
      const run = await res.json() as ResearchRun;
      if (run.status !== 'running') return true;
    } catch {
      // A failed read is tried again at the next tick.
    }
  }
  return false;
}

/** The HTTP status of a failed request; undefined for a network failure. */
function statusOf(err: unknown): number | undefined {
  return err instanceof HttpError ? err.info.status : undefined;
}

export function useWebResearch({ currentKb, fetchFiles, language, t, onError }: UseWebResearchParams) {
  const [running, setRunning] = useState(false);
  const [status, setStatus] = useState<string | null>(null);
  const [progress, setProgress] = useState<{ step: number; total: number }>({ step: 0, total: 10 });
  const [runId, setRunId] = useState<string | null>(null);

  // The stream being listened to; aborting it never stops the run.
  const streamRef = useRef<AbortController | null>(null);
  const lingerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const retryRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // The run shown, read by async callbacks; the state copy renders.
  const runIdRef = useRef<string | null>(null);
  // Bumped on every topic change and on unmount: an answer that arrives for
  // an older generation belongs to a topic no longer shown and is dropped.
  const genRef = useRef(0);
  // A start request in flight: nothing else attaches meanwhile.
  const startingRef = useRef(false);
  // Runs this hook saw end: a list read just before their end may still
  // name them as running, and they must not be followed again.
  const endedRef = useRef(new Set<string>());
  // Read inside the stream callbacks without re-creating them.
  const latest = useRef({ fetchFiles, t, onError });
  useEffect(() => { latest.current = { fetchFiles, t, onError }; });

  const stopListening = useCallback(() => {
    streamRef.current?.abort();
    streamRef.current = null;
    clearTimeout(retryRef.current);
  }, []);

  const setRun = useCallback((id: string | null) => {
    runIdRef.current = id;
    setRunId(id);
  }, []);

  // Set below; finish calls it to pick up the topic's next running run.
  const lookForRunsRef = useRef<(kbId: string) => void>(() => {});

  /** The run ended: show its last word for a moment, then clear the line. */
  const finish = useCallback((kbId: string, key: string | null, linger = STATUS_LINGER_MS) => {
    if (runIdRef.current) endedRef.current.add(runIdRef.current);
    stopListening();
    setRunning(false);
    setRun(null);
    if (key) setStatus(latest.current.t(key));
    clearTimeout(lingerRef.current);
    lingerRef.current = setTimeout(() => {
      setStatus(null);
      lingerRef.current = undefined;
    }, linger);
    // Another run of this topic (from the library or another tab) may still work.
    lookForRunsRef.current(kbId);
  }, [stopListening, setRun]);

  /**
   * A run's end as the server reports it. copied says whether the report
   * reached the topic: true from the worker's saved frame with a fileId,
   * false without one, undefined from a status that does not say.
   */
  const finishWith = useCallback((run: ResearchRun, kbId: string, copied?: boolean) => {
    switch (run.status) {
      case 'complete':
        if (copied !== false) void latest.current.fetchFiles(kbId);
        // A status that does not say where the report went gets the neutral line.
        finish(kbId, copied === undefined ? 'researchComplete' : copied ? 'researchSaved' : 'researchSavedLibrary', SAVED_LINGER_MS);
        break;
      case 'cancelled':
        finish(kbId, 'researchCancelled');
        break;
      default:
        finish(kbId, 'webResearchFailed');
    }
  }, [finish]);

  const applyProgress = useCallback((ev: ResearchEvent) => {
    if (ev.stepNumber !== undefined && ev.totalSteps !== undefined && ev.totalSteps > 0) {
      setProgress({ step: ev.stepNumber, total: ev.totalSteps });
    }
    const key = statusKeyOf(ev.type);
    if (key) setStatus(latest.current.t(key));
  }, []);

  // listen and reconcile call each other through these refs.
  const listenRef = useRef<(id: string, kbId: string, attempt: number) => void>(() => {});
  const reconcileRef = useRef<(id: string, kbId: string, attempt: number) => void>(() => {});

  /** Runs fn later if the run is still the one shown in the same topic. */
  const later = useCallback((id: string, fn: () => void, delay = RECONNECT_MS) => {
    const gen = genRef.current;
    clearTimeout(retryRef.current);
    retryRef.current = setTimeout(() => {
      if (genRef.current === gen && runIdRef.current === id) fn();
    }, delay);
  }, []);

  /**
   * The run still works but its progress cannot be read: keep it, so it can
   * be cancelled, and ask its status now and then, so its end still shows
   * (and a stream that works again takes over).
   */
  const disconnected = useCallback((id: string, kbId: string) => {
    stopListening();
    setStatus(latest.current.t('researchDisconnected'));
    later(id, () => reconcileRef.current(id, kbId, 0), DISCONNECTED_POLL_MS);
  }, [stopListening, later]);

  /**
   * The stream ended without the run's end (a dropped connection, the
   * relay's inactivity limit, an error frame): ask the run's status and
   * either report its end or listen again.
   */
  const reconcile = useCallback((id: string, kbId: string, attempt: number) => {
    const gen = genRef.current;
    const stale = () => genRef.current !== gen || runIdRef.current !== id;
    void (async () => {
      try {
        const res = await authFetch(`${API_BASE_URL}/api/research/${id}/status`);
        if (!res.ok) throw await httpErrorFrom(res);
        const run = await res.json() as ResearchRun;
        if (stale()) return;
        if (run.status !== 'running') {
          finishWith(run, kbId);
          return;
        }
        later(id, () => listenRef.current(id, kbId, attempt));
      } catch (err) {
        if (stale()) return;
        const code = statusOf(err);
        if (code === 403 || code === 404) {
          // Gone or no longer ours: there is nothing left to follow.
          finish(kbId, 'webResearchFailed');
          return;
        }
        if (attempt >= MAX_RECONNECTS) {
          disconnected(id, kbId);
          return;
        }
        later(id, () => reconcileRef.current(id, kbId, attempt + 1));
      }
    })();
  }, [finish, finishWith, disconnected, later]);

  /** Listens to run's events until it ends (or listening is stopped). */
  const listen = useCallback((id: string, kbId: string, attempt: number) => {
    stopListening();
    const controller = new AbortController();
    streamRef.current = controller;
    let ended = false;
    let heard = false;
    void (async () => {
      try {
        const res = await authFetch(`${API_BASE_URL}/api/research/${id}/events`, { signal: controller.signal });
        if (!res.ok) throw await httpErrorFrom(res);
        const reader = res.body?.getReader();
        if (!reader) throw new Error('No response body');
        await parseSseStream(reader, {
          isStale: () => controller.signal.aborted,
          onEvent: (data: unknown) => {
            if (ended) return;
            const ev = data as ResearchEvent;
            heard = true;
            switch (ev.type) {
              case 'snapshot':
                if (!ev.run) return;
                if (ev.run.status !== 'running') {
                  ended = true;
                  finishWith(ev.run, kbId);
                } else if (ev.run.progress) {
                  applyProgress(ev.run.progress);
                }
                return;
              case 'saved':
                ended = true;
                finishWith({ id, goal: '', status: 'complete', userFileId: ev.userFileId }, kbId, !!ev.fileId);
                return;
              case 'cancelled':
                ended = true;
                finish(kbId, 'researchCancelled');
                return;
              case 'error':
                // Either the worker's end or only the relay's inactivity
                // limit: the run's status tells, once the stream closed.
                // The frame's message is the backend's own text: never shown.
                return;
              case 'heartbeat':
                return;
              default:
                applyProgress(ev);
            }
          },
        });
      } catch (err) {
        if (controller.signal.aborted) return;
        console.error('Web research stream failed:', err);
      }
      if (ended || controller.signal.aborted) return;
      // A stream that delivered something worked: count only failures in a row.
      const next = heard ? 0 : attempt + 1;
      if (next > MAX_RECONNECTS) {
        disconnected(id, kbId);
        return;
      }
      // After a stream that worked the status is asked at once (it may tell
      // the end); a failing one is given a moment first.
      if (heard) reconcileRef.current(id, kbId, next);
      else later(id, () => reconcileRef.current(id, kbId, next));
    })();
  }, [stopListening, finish, finishWith, applyProgress, disconnected, later]);
  useEffect(() => {
    listenRef.current = listen;
    reconcileRef.current = reconcile;
  }, [listen, reconcile]);

  const attach = useCallback((run: ResearchRun, kbId: string) => {
    clearTimeout(lingerRef.current);
    setRun(run.id);
    setRunning(true);
    setProgress({ step: 0, total: 10 });
    setStatus(latest.current.t('researchSearching'));
    if (run.progress) applyProgress(run.progress);
    listen(run.id, kbId, 0);
  }, [listen, applyProgress, setRun]);

  /** Picks up the newest run still working in kbId, unless one is shown already. */
  const lookForRuns = useCallback((kbId: string) => {
    const gen = genRef.current;
    void (async () => {
      try {
        const res = await authFetch(`${API_BASE_URL}/api/kb/${kbId}/research-runs`);
        if (!res.ok) return;
        const body = await res.json() as { runs?: ResearchRun[] };
        const runs = (body.runs ?? []).filter(r => !endedRef.current.has(r.id));
        if (genRef.current !== gen || runIdRef.current || startingRef.current || runs.length === 0) return;
        attach(runs[runs.length - 1], kbId);
      } catch {
        // Not knowing about a running run only hides its progress.
      }
    })();
  }, [attach]);
  useEffect(() => { lookForRunsRef.current = lookForRuns; }, [lookForRuns]);

  // Per topic: stop listening to the last one's run, then pick up a run
  // still working in this one (started before a reload or in another tab).
  const kbId = currentKb?.id;
  useEffect(() => {
    if (!kbId) return undefined;
    lookForRuns(kbId);
    const onStarted = (e: Event) => {
      const run = (e as CustomEvent<ResearchRun>).detail;
      if (run.kbId !== kbId || runIdRef.current || startingRef.current || endedRef.current.has(run.id)) return;
      attach(run, kbId);
    };
    runStarted.addEventListener('run', onStarted);
    // Leaving the topic (or unmounting) drops its run from the panel and
    // makes every answer still under way for it stale.
    return () => {
      runStarted.removeEventListener('run', onStarted);
      genRef.current += 1;
      startingRef.current = false;
      stopListening();
      clearTimeout(lingerRef.current);
      setRunning(false);
      setRun(null);
      setStatus(null);
    };
  }, [kbId, attach, lookForRuns, stopListening, setRun]);

  useEffect(() => () => {
    clearTimeout(lingerRef.current);
    clearTimeout(retryRef.current);
  }, []);

  /**
   * Starts a run on topic; true once it is queued while its topic is still
   * open (the caller may then clear its input: after a topic switch the
   * input is the new topic's).
   */
  const start = useCallback(async (topic: string): Promise<boolean> => {
    if (!currentKb || !topic.trim()) return false;
    const id = currentKb.id;
    const gen = genRef.current;
    startingRef.current = true;
    clearTimeout(lingerRef.current);
    setRunning(true);
    setStatus(latest.current.t('researchSearching'));
    setProgress({ step: 0, total: 10 });
    try {
      const res = await authFetch(`${API_BASE_URL}/api/kb/${id}/web-research`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ topic: topic.trim(), language, maxSteps: 10 }),
      });
      if (!res.ok) throw await httpErrorFrom(res);
      const run = await res.json() as ResearchRun;
      // The topic changed meanwhile: the run works on in its own topic
      // and shows there when that topic is opened again.
      if (genRef.current !== gen) return false;
      startingRef.current = false;
      attach(run, id);
      return true;
    } catch (err) {
      console.error('Web research failed:', err);
      const msg = userErrorMessage(err, latest.current.t, { fallbackKey: 'webResearchFailed' });
      latest.current.onError(msg);
      if (genRef.current !== gen) return false;
      startingRef.current = false;
      setRunning(false);
      setStatus(msg);
      clearTimeout(lingerRef.current);
      lingerRef.current = setTimeout(() => setStatus(null), STATUS_LINGER_MS);
      return false;
    }
  }, [currentKb, language, attach]);

  /**
   * The cancel button: the server ends the run at once and answers its
   * status, which ends it here too (also when its stream was lost). Too
   * late once the report is being stored (409 research_storing).
   */
  const cancel = useCallback(async () => {
    if (!runId || !kbId) return;
    const kb = kbId;
    const gen = genRef.current;
    const before = status;
    setStatus(latest.current.t('researchCancelling'));
    try {
      const res = await authFetch(`${API_BASE_URL}/api/research/${runId}/abort`, { method: 'POST' });
      if (!res.ok) throw await httpErrorFrom(res);
      const body = await res.json().catch(() => ({})) as { status?: ResearchRun['status'] };
      if (genRef.current !== gen || runIdRef.current !== runId) return;
      if (body.status && body.status !== 'running') {
        finishWith({ id: runId, goal: '', status: body.status }, kb);
      } else if (!streamRef.current) {
        reconcileRef.current(runId, kb, 0);
      }
    } catch (err) {
      if (runIdRef.current === runId) setStatus(before);
      latest.current.onError(userErrorMessage(err, latest.current.t, { fallbackKey: 'webResearchCancelFailed' }));
    }
  }, [runId, status, kbId, finishWith]);

  return { running, status, progress, start, cancel, canCancel: runId !== null };
}
