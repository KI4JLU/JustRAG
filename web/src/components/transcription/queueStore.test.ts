import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TranscriptionQueue } from './queueStore';
import { createFakeApi, type FakeApiOptions } from './fakeApi';
import type { Job } from './types';

const MB = 1024 * 1024;

function file(name: string, size = 1000, lastModified = 1, type = ''): File {
  const made = new File([new Uint8Array(1)], name, { type, lastModified });
  Object.defineProperty(made, 'size', { value: size });
  return made;
}

function queue(options: { fake?: FakeApiOptions; maxActiveJobs?: number; maxFileBytes?: number } = {}) {
  const api = createFakeApi({ stepMs: 10, answersPerStage: 2, ...options.fake });
  const store = new TranscriptionQueue({
    api,
    maxFileBytes: options.maxFileBytes ?? 10 * MB,
    maxActiveJobs: options.maxActiveJobs ?? 3,
    pollMs: 100,
  });
  return { api, store };
}

const phases = (store: TranscriptionQueue) => store.getSnapshot().items.map((item) => item.phase);

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

// ORACLES: the file names, sizes and numbers written out in each case; the contract's statuses and
// the upload's share of the bar (2 % at the start, 40 % with the last byte, 100 % when done).
describe('TranscriptionQueue: choosing files', () => {
  it('adds supported files as ready rows and names the refused ones', () => {
    const { store } = queue();
    store.addFiles([file('a.mp3'), file('notes.txt'), file('big.wav', 11 * MB)]);
    const state = store.getSnapshot();
    expect(state.items.map((item) => [item.name, item.phase])).toEqual([['a.mp3', 'ready']]);
    expect(state.refused).toEqual([
      { name: 'notes.txt', reason: 'unsupported' },
      { name: 'big.wav', reason: 'tooLarge' },
    ]);
  });

  it('adds no row for a file already in the queue, names it, and keeps the others of the choice', () => {
    const { store } = queue();
    store.addFiles([file('a.mp3', 1000, 5)]);
    store.addFiles([file('a.mp3', 1000, 5), file('a.mp3', 1000, 6), file('b.mp3')]);
    expect(store.getSnapshot().items.map((item) => item.name)).toEqual(['a.mp3', 'a.mp3', 'b.mp3']);
    // Only the copy with the same modification time is the same file; it is named, not left out in silence.
    expect(store.getSnapshot().refused).toEqual([{ name: 'a.mp3', reason: 'duplicate' }]);
  });

  it('forgets the refused files when they are dismissed', () => {
    const { store } = queue();
    store.addFiles([file('notes.txt')]);
    store.dismissRefused();
    expect(store.getSnapshot().refused).toEqual([]);
  });
});

describe('TranscriptionQueue: the work of a file', () => {
  it('creates the job, uploads with progress, waits for the server and completes', async () => {
    const { store } = queue();
    store.addFiles([file('a.mp3')]);
    expect(store.hasReady()).toBe(true);
    store.start();
    expect(phases(store)).toEqual(['creating']);
    expect(store.getSnapshot().items[0]?.progress).toBe(2);

    await vi.advanceTimersByTimeAsync(0);
    expect(phases(store)).toEqual(['uploading']);

    // Four of eight steps: half of the upload's span, 2 + 0.5 * 38 = 21.
    await vi.advanceTimersByTimeAsync(40);
    expect(store.getSnapshot().items[0]?.progress).toBe(21);

    await vi.advanceTimersByTimeAsync(40);
    expect(phases(store)).toEqual(['queued']);
    expect(store.getSnapshot().items[0]?.progress).toBe(40);

    await vi.advanceTimersByTimeAsync(1000);
    expect(phases(store)).toEqual(['completed']);
    expect(store.getSnapshot().items[0]?.progress).toBe(100);
    expect(store.hasReady()).toBe(false);
  });

  it('shows the server’s own share while it transcribes', async () => {
    const { store } = queue({ fake: { answersPerStage: 4 } });
    store.addFiles([file('a.mp3')]);
    store.start();
    // Upload (90 ms) and then: queued answers 1 to 3, transcribing from the 4th.
    await vi.advanceTimersByTimeAsync(90 + 400);
    expect(phases(store)).toEqual(['transcribing']);
    // The first transcribing answer moves the job by 100 / 4 / 2 = 12.5 %: 40 + 0.125 * 60 = 47.5.
    await vi.advanceTimersByTimeAsync(100);
    expect(store.getSnapshot().items[0]?.progress).toBe(Math.round(40 + 0.125 * 60));
  });

  it('keeps the error of a file the server refuses on upload and goes on with the others', async () => {
    const { store } = queue();
    store.addFiles([file('zu-gross.mp3'), file('b.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(1500);
    const [first, second] = store.getSnapshot().items;
    expect(first?.phase).toBe('failed');
    expect(first?.error).toMatchObject({ status: 413, code: 'file_too_large' });
    expect(second?.phase).toBe('completed');
  });

  it('shows the job’s failure with its code', async () => {
    const { store } = queue();
    store.addFiles([file('kaputt.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(2000);
    const item = store.getSnapshot().items[0];
    expect(item?.phase).toBe('failed');
    expect(item?.error).toEqual({ status: 0, code: 'transcription_failed' });
  });

  it('retries a failed file as a new job', async () => {
    const { store } = queue();
    store.addFiles([file('zu-gross.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(500);
    expect(phases(store)).toEqual(['failed']);
    store.retry(store.getSnapshot().items[0]!.id);
    expect(phases(store)).toEqual(['creating']);
    expect(store.getSnapshot().items[0]?.error).toBeNull();
  });
});

describe('TranscriptionQueue: transcripts (groups)', () => {
  it('makes a transcript when the first file comes, and puts later files in the last one', () => {
    const { store } = queue();
    expect(store.getSnapshot().groups).toEqual([]);
    store.addFiles([file('a.mp3')]);
    store.addFiles([file('b.mp3')]);
    const { groups, items } = store.getSnapshot();
    expect(groups).toHaveLength(1);
    expect(items.map((item) => item.groupId)).toEqual([groups[0]!.id, groups[0]!.id]);
  });

  it('adds an empty transcript at the end, and files go where they are sent', () => {
    const { store } = queue();
    store.addFiles([file('a.mp3')]);
    const first = store.getSnapshot().groups[0]!.id;
    const second = store.addGroup();
    expect(store.getSnapshot().groups.map((group) => group.id)).toEqual([first, second]);
    // Without a target the last transcript takes them, with one that transcript.
    store.addFiles([file('b.mp3')]);
    store.addFiles([file('c.mp3')], first);
    expect(store.getSnapshot().items.map((item) => [item.name, item.groupId === first ? 1 : 2])).toEqual([
      ['a.mp3', 1],
      ['b.mp3', 2],
      ['c.mp3', 1],
    ]);
  });

  it('sends the transcript and the place of each file in it with its job', async () => {
    const { store, api } = queue();
    const createJob = vi.spyOn(api, 'createJob');
    store.addFiles([file('a.mp3'), file('b.mp3')]);
    const other = store.addGroup();
    store.addFiles([file('c.mp3')], other);
    store.start();
    await vi.advanceTimersByTimeAsync(0);
    const sent = createJob.mock.calls.map(([input]) => [input.filename, input.groupId === other ? 'other' : 'first', input.groupOrder]);
    expect(sent).toEqual([
      ['a.mp3', 'first', 0],
      ['b.mp3', 'first', 1],
      ['c.mp3', 'other', 0],
    ]);
  });

  it('takes a transcript out with its files, the jobs on the server too', async () => {
    const { store, api } = queue();
    const deleteJob = vi.spyOn(api, 'deleteJob');
    store.addFiles([file('a.mp3')]);
    const second = store.addGroup();
    store.addFiles([file('b.mp3')], second);
    store.start();
    await vi.advanceTimersByTimeAsync(30);
    expect(await store.removeGroup(second)).toBe(true);
    expect(store.getSnapshot().groups).toHaveLength(1);
    expect(store.getSnapshot().items.map((item) => item.name)).toEqual(['a.mp3']);
    expect(deleteJob).toHaveBeenCalledTimes(1);
  });

  it('keeps a transcript when one of its files cannot be deleted', async () => {
    const { store, api } = queue();
    store.addFiles([file('a.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(30);
    vi.spyOn(api, 'deleteJob').mockRejectedValue(new Error('down'));
    const id = store.getSnapshot().groups[0]!.id;
    expect(await store.removeGroup(id)).toBe(false);
    expect(store.getSnapshot().groups).toHaveLength(1);
    expect(store.getSnapshot().items).toHaveLength(1);
  });
});

describe('TranscriptionQueue: the limit of active jobs', () => {
  it('lets only that many files go at once and starts the next as one finishes', async () => {
    const { store } = queue({ maxActiveJobs: 2 });
    store.addFiles([file('a.mp3'), file('b.mp3'), file('c.mp3')]);
    store.start();
    expect(phases(store)).toEqual(['creating', 'creating', 'waiting']);
    await vi.advanceTimersByTimeAsync(3000);
    expect(phases(store)).toEqual(['completed', 'completed', 'completed']);
  });
});

describe('TranscriptionQueue: removing', () => {
  it('drops a file that has no job at once', async () => {
    const { store } = queue();
    store.addFiles([file('a.mp3')]);
    expect(await store.remove(store.getSnapshot().items[0]!.id)).toBe(true);
    expect(store.getSnapshot().items).toEqual([]);
  });

  it('deletes the job on the server before it drops the row, and stops its upload', async () => {
    const { store, api } = queue();
    const deleteJob = vi.spyOn(api, 'deleteJob');
    store.addFiles([file('a.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(30);
    expect(phases(store)).toEqual(['uploading']);
    const removed = store.remove(store.getSnapshot().items[0]!.id);
    await vi.advanceTimersByTimeAsync(0);
    expect(await removed).toBe(true);
    expect(deleteJob).toHaveBeenCalledWith('fake-job-1');
    expect(store.getSnapshot().items).toEqual([]);
    // The stopped upload does not bring the row back.
    await vi.advanceTimersByTimeAsync(500);
    expect(store.getSnapshot().items).toEqual([]);
  });

  it('keeps the row when the server cannot delete the job', async () => {
    const { store, api } = queue();
    store.addFiles([file('a.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(30);
    vi.spyOn(api, 'deleteJob').mockRejectedValue(new Error('down'));
    expect(await store.remove(store.getSnapshot().items[0]!.id)).toBe(false);
    expect(store.getSnapshot().items).toHaveLength(1);
  });
});

describe('TranscriptionQueue: restoring jobs', () => {
  const job = (patch: Partial<Job>): Job => ({
    id: 'j1',
    filename: 'alt.mp3',
    size: 5000,
    mimeType: 'audio/mpeg',
    duration: null,
    status: 'transcribing',
    progress: { percent: 50 },
    error: null,
    createdAt: '2026-12-01T10:00:00Z',
    updatedAt: '2026-12-01T10:00:00Z',
    expiresAt: null,
    ...patch,
  });

  it('shows the jobs the server has, without bytes, and follows the running ones', async () => {
    const { store } = queue({
      fake: {
        jobs: [
          job({ id: 'j1' }),
          job({ id: 'j2', filename: 'fertig.mp3', status: 'completed' }),
          job({ id: 'j3', filename: 'weg.mp3', status: 'cancelled' }),
          job({ id: 'j4', filename: 'abbruch.mp3', status: 'uploading' }),
        ],
      },
    });
    await store.restore();
    const items = store.getSnapshot().items;
    expect(items.map((item) => [item.name, item.phase, item.file])).toEqual([
      ['alt.mp3', 'transcribing', null],
      ['fertig.mp3', 'completed', null],
      ['abbruch.mp3', 'failed', null],
    ]);
    // 40 + 0.5 * 60 = 70 for the running one.
    expect(items[0]?.progress).toBe(70);
    expect(items[2]?.error).toEqual({ status: 0, code: 'upload_interrupted' });

    await vi.advanceTimersByTimeAsync(1000);
    expect(store.getSnapshot().items[0]?.phase).toBe('completed');
  });

  it('cannot retry a restored job: its bytes are not here', async () => {
    const { store } = queue({ fake: { jobs: [job({ status: 'failed', error: { code: 'x', message: '' } })] } });
    await store.restore();
    store.retry(store.getSnapshot().items[0]!.id);
    expect(phases(store)).toEqual(['failed']);
  });

  it('puts restored jobs of one transcript together, and a job without one in a transcript of its own', async () => {
    const { store } = queue({
      fake: {
        jobs: [
          job({ id: 'j1', groupId: 'g-1', filename: 'eins.mp3', status: 'completed' }),
          job({ id: 'j2', groupId: 'g-1', filename: 'zwei.mp3', status: 'completed' }),
          job({ id: 'j3', filename: 'allein.mp3', status: 'completed' }),
        ],
      },
    });
    await store.restore();
    const { groups, items } = store.getSnapshot();
    expect(groups.map((group) => group.id)).toEqual(['g-1', 'j3']);
    expect(items.map((item) => [item.name, item.groupId])).toEqual([
      ['eins.mp3', 'g-1'],
      ['zwei.mp3', 'g-1'],
      ['allein.mp3', 'j3'],
    ]);
  });

  it('does not add a job twice', async () => {
    const { store } = queue({ fake: { jobs: [job({})] } });
    await store.restore();
    await store.restore();
    expect(store.getSnapshot().items).toHaveLength(1);
  });
});

describe('TranscriptionQueue: settings and disposal', () => {
  it('sends the settings chosen before the start with the job', async () => {
    const { store, api } = queue();
    const createJob = vi.spyOn(api, 'createJob');
    store.setSettings({ language: 'de', speakerCount: 'multi', llmCorrection: false });
    store.addFiles([file('a.mp3', 1234, 1, 'audio/mpeg')]);
    store.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(createJob).toHaveBeenCalledWith(
      {
        groupId: store.getSnapshot().groups[0]!.id,
        groupOrder: 0,
        filename: 'a.mp3',
        size: 1234,
        mimeType: 'audio/mpeg',
        language: 'de',
        speakerCount: 'multi',
        llmCorrection: false,
      },
      expect.any(AbortSignal),
    );
  });

  it('has the AI optimisation on until it is turned off', async () => {
    const { store, api } = queue();
    const createJob = vi.spyOn(api, 'createJob');
    expect(store.getSnapshot().settings.llmCorrection).toBe(true);
    store.addFiles([file('a.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(createJob).toHaveBeenCalledWith(expect.objectContaining({ llmCorrection: true }), expect.any(AbortSignal));
  });

  it('stops asking the server once disposed', async () => {
    const { store, api } = queue();
    const fetchJob = vi.spyOn(api, 'fetchJob');
    store.addFiles([file('a.mp3')]);
    store.start();
    await vi.advanceTimersByTimeAsync(100);
    store.dispose();
    fetchJob.mockClear();
    await vi.advanceTimersByTimeAsync(2000);
    expect(fetchJob).not.toHaveBeenCalled();
  });
});
