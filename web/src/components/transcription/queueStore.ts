import { isSpeakerColor, type SpeakerColor } from '@ki4jlu/design-system';
import { errorInfo, type ErrorInfo } from '../../utils/userErrors';
import { defaultSpeakerColor } from './blocks';
import {
  DEFAULT_SETTINGS,
  type Job,
  type JobSettings,
  type SpeakerVoice,
  type TranscriptionApi,
} from './types';
import { checkFile, fileKey } from './validation';

/*
 * The upload queue's state and its work: files are picked and checked, then each one becomes a job
 * on the server (create, upload the bytes, wait while it is transcribed). The store lives outside
 * React so the work goes on while the view re-renders; the view reads it with `useSyncExternalStore`.
 */

/** Where a file is on its way. `waiting`: started, but the server's limit of active jobs is reached. */
export type ItemPhase =
  | 'ready'
  | 'waiting'
  | 'creating'
  | 'uploading'
  | 'queued'
  | 'transcribing'
  | 'completed'
  | 'failed';

/** Phases in which the server has the job on its way: they count against `maxActiveJobs`. */
const ACTIVE_PHASES: readonly ItemPhase[] = ['creating', 'uploading', 'queued', 'transcribing'];

/** The share of the bar the upload takes; the server's work takes the rest. */
const UPLOAD_END = 40;
const CREATED = 2;

/** One transcript of the queue: the files put together under one name (HAWKI's „Transcript 1“). */
export interface QueueGroup {
  /** A uuid, which the server's jobs carry as `groupId`. */
  id: string;
  /**
   * Its name once its files were started („Transkript 1“, sent with each file as `groupName`), or the
   * server's for a restored one; `null` before: the view names it by its place.
   */
  name: string | null;
}

export interface QueueItem {
  id: string;
  groupId: string;
  name: string;
  size: number;
  /** `null` for a job restored from the server: its bytes are not in this browser. */
  file: File | null;
  jobId: string | null;
  phase: ItemPhase;
  /** 0 to 100, for the bar. */
  progress: number;
  error: ErrorInfo | null;
  /**
   * The speaker analysis of a file that is not started yet (`none` where the server offers none, or
   * for a job restored from it). `ready`: `voices` holds what it found, named or not. While it runs
   * again, and when that fails, `voices` keeps what the run before found: the dialog keeps showing it.
   */
  analysis: 'none' | 'processing' | 'ready' | 'failed';
  voices: readonly SpeakerVoice[];
  /** Counts the analyses that found voices: a new one starts the dialog's form anew, also with the same voices. */
  analysisRun: number;
  /** The voices were saved in „Sprecher anpassen“ since the last analysis (ki-chat's green button). */
  voicesSaved: boolean;
}

export interface RefusedFile {
  name: string;
  reason: 'unsupported' | 'tooLarge' | 'duplicate';
}

export interface QueueState {
  /** In the order shown; their names are their places (`Transkript 1`, …), so a deletion renumbers. */
  groups: readonly QueueGroup[];
  items: readonly QueueItem[];
  settings: JobSettings;
}

export interface QueueOptions {
  api: TranscriptionApi;
  maxFileBytes: number;
  /** Jobs the server lets a user have on their way at once. */
  maxActiveJobs: number;
  /** How often the jobs on their way are asked for. */
  pollMs?: number;
  /** Analyse the speakers of each file as it is chosen (the config offers it and the API can). */
  analyzeSpeakers?: boolean;
}

const DEFAULT_POLL_MS = 3000;

/** A uuid for a group the server will know by it. */
function newGroupId(): string {
  const random = globalThis.crypto?.randomUUID?.bind(globalThis.crypto);
  if (random) return random();
  // A browser without it (an old one, an insecure page): 32 random hex digits in the v4 shape.
  return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (char) => {
    const digit = Math.floor(Math.random() * 16);
    return (char === 'x' ? digit : (digit & 0x3) | 0x8).toString(16);
  });
}

function isAbort(err: unknown): boolean {
  if (err instanceof DOMException && err.name === 'AbortError') return true;
  // axios reports a cancelled request with this code.
  return typeof err === 'object' && err !== null && (err as { code?: unknown }).code === 'ERR_CANCELED';
}

/** The bar's share for a job the server reports. */
function serverProgress(job: Job): number {
  if (job.status === 'completed') return 100;
  if (job.status === 'transcribing') {
    const percent = job.progress?.percent;
    if (typeof percent === 'number' && Number.isFinite(percent)) {
      return Math.round(UPLOAD_END + (Math.min(100, Math.max(0, percent)) / 100) * (100 - UPLOAD_END));
    }
    return 50;
  }
  return UPLOAD_END;
}

function phaseOf(job: Job): ItemPhase {
  switch (job.status) {
    case 'completed':
      return 'completed';
    case 'transcribing':
      return 'transcribing';
    case 'queued':
      return 'queued';
    default:
      return 'failed';
  }
}

/**
 * The names the user gave the voices of a file, for its job (nothing when none is named), and every
 * voice's colour (nothing when the file has no voices).
 */
function namesOf(item: QueueItem): { speakerNames?: Record<string, string>; speakerColors?: Record<string, SpeakerColor> } {
  // The voices of a run that is being replaced, or failed to be, are not this file's any more.
  if (item.analysis !== 'ready') return {};
  const named = item.voices.filter((voice) => voice.name !== '');
  const colored = item.voices.flatMap((voice) => (voice.color ? [[voice.id, voice.color] as const] : []));
  return {
    ...(named.length > 0 ? { speakerNames: Object.fromEntries(named.map((voice) => [voice.id, voice.name])) } : {}),
    ...(colored.length > 0 ? { speakerColors: Object.fromEntries(colored) } : {}),
  };
}

export class TranscriptionQueue {
  private state: QueueState = { groups: [], items: [], settings: DEFAULT_SETTINGS };
  private readonly listeners = new Set<() => void>();
  private readonly aborts = new Map<string, AbortController>();
  private timer: ReturnType<typeof setInterval> | null = null;
  private polling = false;
  private disposed = false;
  private counter = 0;
  private readonly api: TranscriptionApi;
  private readonly maxFileBytes: number;
  private readonly maxActiveJobs: number;
  private readonly pollMs: number;
  private readonly analyzeSpeakersOn: boolean;

  constructor(options: QueueOptions) {
    this.api = options.api;
    this.maxFileBytes = options.maxFileBytes;
    this.maxActiveJobs = Math.max(1, options.maxActiveJobs);
    this.pollMs = options.pollMs ?? DEFAULT_POLL_MS;
    this.analyzeSpeakersOn = (options.analyzeSpeakers ?? false) && typeof options.api.analyzeSpeakers === 'function';
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  getSnapshot = (): QueueState => this.state;

  private set(next: Partial<QueueState>): void {
    this.state = { ...this.state, ...next };
    for (const listener of this.listeners) listener();
  }

  private update(id: string, patch: Partial<QueueItem>): void {
    this.set({ items: this.state.items.map((item) => (item.id === id ? { ...item, ...patch } : item)) });
  }

  private item(id: string): QueueItem | undefined {
    return this.state.items.find((item) => item.id === id);
  }

  setSettings(patch: Partial<JobSettings>): void {
    this.set({ settings: { ...this.state.settings, ...patch } });
  }

  /** Adds an empty transcript at the end and answers its id. */
  addGroup(): string {
    const id = newGroupId();
    this.set({ groups: [...this.state.groups, { id, name: null }] });
    return id;
  }

  /**
   * Takes a transcript out of the queue with its files: those that have a job on the server are
   * deleted there first. When one of them cannot be deleted the transcript stays (with what is left)
   * and the answer is `false`.
   */
  async removeGroup(id: string): Promise<boolean> {
    for (const item of this.state.items.filter((one) => one.groupId === id)) {
      if (!(await this.remove(item.id))) return false;
    }
    this.set({ groups: this.state.groups.filter((group) => group.id !== id) });
    return true;
  }

  /**
   * Adds the files that pass the check as ready rows, to `groupId`, else to the last transcript
   * (one is made when there is none). A file the check refuses, or one already in the queue (same
   * name, size and modification time), adds no row and is answered, with the reason.
   */
  addFiles(files: readonly File[], groupId?: string): readonly RefusedFile[] {
    let groups = this.state.groups;
    let target = groups.find((group) => group.id === groupId)?.id ?? groups[groups.length - 1]?.id;
    if (target === undefined) {
      target = newGroupId();
      groups = [...groups, { id: target, name: null }];
    }
    const known = new Set(
      this.state.items.flatMap((item) => (item.file ? [fileKey(item.file)] : [])),
    );
    const added: QueueItem[] = [];
    const refused: RefusedFile[] = [];
    for (const file of files) {
      const check = checkFile(file, this.maxFileBytes);
      if (check !== 'ok') {
        refused.push({ name: file.name, reason: check });
        continue;
      }
      const key = fileKey(file);
      if (known.has(key)) {
        // Said, not skipped in silence: the user chose it and sees no new row.
        refused.push({ name: file.name, reason: 'duplicate' });
        continue;
      }
      known.add(key);
      this.counter += 1;
      added.push({
        id: `file-${this.counter}`,
        groupId: target,
        name: file.name,
        size: file.size,
        file,
        jobId: null,
        phase: 'ready',
        progress: 0,
        error: null,
        analysis: this.analyzeSpeakersOn ? 'processing' : 'none',
        voices: [],
        analysisRun: 0,
        voicesSaved: false,
      });
    }
    this.set({ groups, items: [...this.state.items, ...added] });
    for (const item of added) if (this.analyzeSpeakersOn) void this.analyze(item.id);
    return refused;
  }

  /** Asks the server which voices a ready file has; a failure only means the file has none to name. */
  private async analyze(id: string): Promise<void> {
    const item = this.item(id);
    if (!item?.file || !this.api.analyzeSpeakers) return;
    const controller = new AbortController();
    this.aborts.set(`analysis:${id}`, controller);
    // A voice found again (same id) keeps the colour it had; the others get theirs by the order.
    const colors = new Map(item.voices.flatMap((voice) => (voice.color ? [[voice.id, voice.color] as const] : [])));
    // The voices found before stay while it runs: the dialog shows them, disabled, until the new ones come.
    this.update(id, { analysis: 'processing', voicesSaved: false });
    try {
      const found = await this.api.analyzeSpeakers(item.file, this.state.settings.speakerCount, controller.signal);
      if (this.disposed || !this.item(id)) return;
      const voices = found.map((voice, index) => ({
        ...voice,
        color: colors.get(voice.id) ?? (isSpeakerColor(voice.color) ? voice.color : defaultSpeakerColor(index)),
      }));
      this.update(id, { analysis: 'ready', voices, analysisRun: (this.item(id)?.analysisRun ?? 0) + 1 });
    } catch {
      if (this.disposed || !this.item(id) || controller.signal.aborted) return;
      this.update(id, { analysis: 'failed' });
    } finally {
      this.aborts.delete(`analysis:${id}`);
    }
  }

  /**
   * Runs the analysis of a ready file again: it finds the voices anew, so the names given so far are
   * gone; a voice found again keeps its colour.
   */
  reanalyze(id: string): void {
    if (this.item(id)?.phase !== 'ready') return;
    this.aborts.get(`analysis:${id}`)?.abort();
    void this.analyze(id);
  }

  /** Replaces the voices of a file with the list the user edited (names, voices taken out or put in). */
  setVoices(id: string, voices: readonly SpeakerVoice[]): void {
    if (!this.item(id)) return;
    this.update(id, { voices: voices.map((voice) => ({ ...voice, name: voice.name.trim() })), voicesSaved: true });
  }

  /** Gives voices their names (voice id → name); a voice the map does not name keeps its own. */
  nameVoices(id: string, names: Readonly<Record<string, string>>): void {
    const item = this.item(id);
    if (!item) return;
    this.update(id, {
      voices: item.voices.map((voice) => (voice.id in names ? { ...voice, name: (names[voice.id] ?? '').trim() } : voice)),
    });
  }

  /**
   * Puts the ready files in the order, and under the transcripts, the user dragged them to (`order`
   * names the ready files of each transcript, first to last). A file that has a job stays where it
   * is, ahead of the ready ones; a ready file the order does not name stays last in its transcript.
   */
  arrangeReady(order: Readonly<Record<string, readonly string[]>>): void {
    const ready = new Map(this.state.items.filter((item) => item.phase === 'ready').map((item) => [item.id, item]));
    const fixed = this.state.items.filter((item) => item.phase !== 'ready');
    const named = new Set(Object.values(order).flat());
    const placed = new Set<string>();
    const next: QueueItem[] = [];
    for (const group of this.state.groups) {
      next.push(...fixed.filter((item) => item.groupId === group.id));
      for (const id of order[group.id] ?? []) {
        const item = ready.get(id);
        if (!item || placed.has(id)) continue;
        placed.add(id);
        next.push({ ...item, groupId: group.id });
      }
      // What the order leaves out stays at the end of the transcript it was in.
      next.push(...[...ready.values()].filter((item) => item.groupId === group.id && !named.has(item.id)));
    }
    this.set({ items: next });
  }

  /** Whether a start has something to do. */
  hasReady(): boolean {
    return this.state.items.some((item) => item.phase === 'ready');
  }

  /**
   * Starts every ready file; more than the server's limit wait for a place. `nameOf` names each
   * transcript as the view shows it: a transcript keeps the name it was started under (the server
   * gets it with each file), also when one before it is removed later.
   */
  start(nameOf: (groupId: string, index: number) => string): void {
    this.set({
      groups: this.state.groups.map((group, index) => (group.name ? group : { ...group, name: nameOf(group.id, index) })),
      items: this.state.items.map((item) => (item.phase === 'ready' ? { ...item, phase: 'waiting' as const } : item)),
    });
    this.pump();
  }

  /** Tries a failed file again; one that has no bytes in this browser cannot be. */
  retry(id: string): void {
    const item = this.item(id);
    if (!item || item.phase !== 'failed' || !item.file) return;
    this.update(id, { phase: 'waiting', progress: 0, error: null, jobId: null });
    this.pump();
  }

  /**
   * Takes a file out of the queue. One that has a job on the server is deleted there first; when
   * that fails it stays and the answer is `false`.
   */
  async remove(id: string): Promise<boolean> {
    const item = this.item(id);
    if (!item) return true;
    this.aborts.get(id)?.abort();
    this.aborts.delete(id);
    this.aborts.get(`analysis:${id}`)?.abort();
    this.aborts.delete(`analysis:${id}`);
    if (item.jobId) {
      try {
        await this.api.deleteJob(item.jobId);
      } catch {
        return false;
      }
    }
    this.set({ items: this.state.items.filter((other) => other.id !== id) });
    return true;
  }

  /** Jobs the user has on the server that this tab does not know yet (after a reload). */
  async restore(signal?: AbortSignal): Promise<void> {
    const jobs = await this.api.listJobs(signal);
    if (this.disposed) return;
    const known = new Set(this.state.items.flatMap((item) => (item.jobId ? [item.jobId] : [])));
    const restored: QueueItem[] = [];
    let groups = this.state.groups;
    for (const job of jobs) {
      if (known.has(job.id) || job.status === 'cancelled') continue;
      this.counter += 1;
      const phase = phaseOf(job);
      // A job without a group is a transcript of its own.
      const groupId = job.groupId ?? job.id;
      if (!groups.some((group) => group.id === groupId)) groups = [...groups, { id: groupId, name: job.groupName ?? null }];
      restored.push({
        id: `job-${job.id}`,
        groupId,
        name: job.filename,
        size: job.size,
        file: null,
        jobId: job.id,
        phase,
        progress: serverProgress(job),
        analysis: 'none',
        voices: [],
        analysisRun: 0,
        voicesSaved: false,
        // A job that stopped while its bytes were on their way has nothing to go on with.
        error:
          phase === 'failed'
            ? { status: 0, code: job.status === 'uploading' ? 'upload_interrupted' : job.error?.code }
            : null,
      });
    }
    if (restored.length > 0) this.set({ groups, items: [...this.state.items, ...restored] });
    this.ensurePolling();
  }

  /** Lets the queue work (again): a view that mounts it, also the second time under StrictMode. */
  attach(): void {
    this.disposed = false;
    this.ensurePolling();
  }

  /** Stops what is running, e.g. the view is left: uploads are cancelled, polling stops. */
  dispose(): void {
    this.disposed = true;
    for (const controller of this.aborts.values()) controller.abort();
    this.aborts.clear();
    if (this.timer) clearInterval(this.timer);
    this.timer = null;
  }

  private activeCount(): number {
    return this.state.items.filter((item) => ACTIVE_PHASES.includes(item.phase)).length;
  }

  /** Lets waiting files begin, as many as the server's limit has room for, in queue order. */
  private pump(): void {
    if (this.disposed) return;
    let room = this.maxActiveJobs - this.activeCount();
    for (const item of this.state.items) {
      if (room <= 0) break;
      if (item.phase !== 'waiting') continue;
      room -= 1;
      this.update(item.id, { phase: 'creating', progress: CREATED });
      void this.run(item.id);
    }
  }

  private async run(id: string): Promise<void> {
    const item = this.item(id);
    if (!item?.file) return;
    const file = item.file;
    const controller = new AbortController();
    this.aborts.set(id, controller);
    try {
      const { settings } = this.state;
      // Its place among the files of its transcript, as the queue shows them.
      const groupOrder = this.state.items.filter((one) => one.groupId === item.groupId).findIndex((one) => one.id === id);
      const created = await this.api.createJob(
        {
          groupId: item.groupId,
          groupName: this.state.groups.find((group) => group.id === item.groupId)?.name ?? '',
          groupOrder: Math.max(0, groupOrder),
          filename: file.name,
          size: file.size,
          mimeType: file.type,
          language: settings.language,
          speakerCount: settings.speakerCount,
          llmCorrection: settings.llmCorrection,
          ...namesOf(item),
        },
        controller.signal,
      );
      if (!this.item(id)) return;
      this.update(id, { jobId: created.job.id, phase: 'uploading' });
      await this.api.uploadFile(
        created.upload,
        file,
        (fraction) => {
          const clamped = Math.min(1, Math.max(0, Number.isFinite(fraction) ? fraction : 0));
          if (this.item(id)?.phase === 'uploading') {
            this.update(id, { progress: Math.round(CREATED + clamped * (UPLOAD_END - CREATED)) });
          }
        },
        controller.signal,
      );
      if (!this.item(id)) return;
      this.update(id, { phase: 'queued', progress: UPLOAD_END });
      this.ensurePolling();
    } catch (err) {
      if (isAbort(err) || !this.item(id)) return;
      this.update(id, { phase: 'failed', error: errorInfo(err) });
      this.pump();
    } finally {
      this.aborts.delete(id);
    }
  }

  private ensurePolling(): void {
    if (this.disposed || this.timer) return;
    if (!this.state.items.some((item) => this.isPolled(item))) return;
    this.timer = setInterval(() => void this.poll(), this.pollMs);
  }

  private isPolled(item: QueueItem): boolean {
    return item.jobId !== null && (item.phase === 'queued' || item.phase === 'transcribing');
  }

  /** Asks the server about every job on its way; one that fails to answer is asked again later. */
  private async poll(): Promise<void> {
    if (this.polling || this.disposed) return;
    this.polling = true;
    try {
      const watched = this.state.items.filter((item) => this.isPolled(item));
      await Promise.all(
        watched.map(async (item) => {
          try {
            const job = await this.api.fetchJob(item.jobId as string);
            if (!this.item(item.id) || this.disposed) return;
            this.apply(item.id, job);
          } catch (err) {
            const info = errorInfo(err);
            // The job is gone (deleted elsewhere, expired): nothing to wait for.
            if (info.status === 404 && this.item(item.id)) {
              this.update(item.id, { phase: 'failed', error: info });
            }
          }
        }),
      );
    } finally {
      this.polling = false;
    }
    if (!this.state.items.some((item) => this.isPolled(item)) && this.timer) {
      clearInterval(this.timer);
      this.timer = null;
    }
    this.pump();
  }

  private apply(id: string, job: Job): void {
    if (job.status === 'queued' || job.status === 'transcribing') {
      this.update(id, { phase: job.status, progress: serverProgress(job) });
      return;
    }
    // Still receiving the bytes: this tab is the one sending them, so there is nothing new to show.
    if (job.status === 'uploading') return;
    if (job.status === 'completed') {
      this.update(id, { phase: 'completed', progress: 100, error: null });
      return;
    }
    this.update(id, {
      phase: 'failed',
      error: { status: 0, code: job.error?.code },
    });
  }
}
