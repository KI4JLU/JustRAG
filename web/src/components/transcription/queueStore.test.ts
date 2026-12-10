import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TranscriptionQueue } from './queueStore';
import { createFakeApi, type FakeApiOptions } from './fakeApi';
import type { Job } from './types';

/** Names a transcript by its place, as the view does („Transkript 1“). */
const nameByPlace = (_id: string, index: number): string => `Transkript ${index + 1}`;

const MB = 1024 * 1024;

function file(name: string, size = 1000, lastModified = 1, type = ''): File {
  const made = new File([new Uint8Array(1)], name, { type, lastModified });
  Object.defineProperty(made, 'size', { value: size });
  return made;
}

function queue(options: { fake?: FakeApiOptions; maxActiveJobs?: number; maxFileBytes?: number; analyzeSpeakers?: boolean } = {}) {
  const api = createFakeApi({ stepMs: 10, answersPerStage: 2, ...options.fake });
  const store = new TranscriptionQueue({
    api,
    maxFileBytes: options.maxFileBytes ?? 10 * MB,
    maxActiveJobs: options.maxActiveJobs ?? 3,
    pollMs: 100,
    analyzeSpeakers: options.analyzeSpeakers,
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
    const refused = store.addFiles([file('a.mp3'), file('notes.txt'), file('big.wav', 11 * MB)]);
    expect(store.getSnapshot().items.map((item) => [item.name, item.phase])).toEqual([['a.mp3', 'ready']]);
    expect(refused).toEqual([
      { name: 'notes.txt', reason: 'unsupported' },
      { name: 'big.wav', reason: 'tooLarge' },
    ]);
  });

  it('adds no row for a file already in the queue, names it, and keeps the others of the choice', () => {
    const { store } = queue();
    store.addFiles([file('a.mp3', 1000, 5)]);
    const refused = store.addFiles([file('a.mp3', 1000, 5), file('a.mp3', 1000, 6), file('b.mp3')]);
    expect(store.getSnapshot().items.map((item) => item.name)).toEqual(['a.mp3', 'a.mp3', 'b.mp3']);
    // Only the copy with the same modification time is the same file; it is named, not left out in silence.
    expect(refused).toEqual([{ name: 'a.mp3', reason: 'duplicate' }]);
  });
});

describe('TranscriptionQueue: the work of a file', () => {
  it('creates the job, uploads with progress, waits for the server and completes', async () => {
    const { store } = queue();
    store.addFiles([file('a.mp3')]);
    expect(store.hasReady()).toBe(true);
    store.start(nameByPlace);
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
    store.start(nameByPlace);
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
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(1500);
    const [first, second] = store.getSnapshot().items;
    expect(first?.phase).toBe('failed');
    expect(first?.error).toMatchObject({ status: 413, code: 'file_too_large' });
    expect(second?.phase).toBe('completed');
  });

  it('shows the job’s failure with its code', async () => {
    const { store } = queue();
    store.addFiles([file('kaputt.mp3')]);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(2000);
    const item = store.getSnapshot().items[0];
    expect(item?.phase).toBe('failed');
    expect(item?.error).toEqual({ status: 0, code: 'transcription_failed' });
  });

  it('retries a failed file as a new job', async () => {
    const { store } = queue();
    store.addFiles([file('zu-gross.mp3')]);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(500);
    expect(phases(store)).toEqual(['failed']);
    store.retry(store.getSnapshot().items[0]!.id);
    expect(phases(store)).toEqual(['creating']);
    expect(store.getSnapshot().items[0]?.error).toBeNull();
  });
});

// ORACLES: ki-chat's page (read 3.12.2026): a chosen file is analysed for its voices before it is
// started, the badge counts the voices without a name, and the names go with the job. The fake
// server finds two voices (one when the user said there is one), each with five stretches to hear.
describe('TranscriptionQueue: speaker analysis', () => {
  it('analyses a chosen file for its voices, and finds one voice when the user said there is one', async () => {
    const { store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    store.addFiles([file('a.mp3')]);
    expect(store.getSnapshot().items[0]).toMatchObject({ analysis: 'processing', voices: [] });
    await vi.advanceTimersByTimeAsync(60);
    const [item] = store.getSnapshot().items;
    expect(item?.analysis).toBe('ready');
    expect(item?.voices.map((voice) => voice.name)).toEqual(['', '']);
    expect(item?.voices[0]?.samples).toHaveLength(5);

    store.setSettings({ speakerCount: 'single' });
    store.addFiles([file('b.mp3', 1000, 2)]);
    await vi.advanceTimersByTimeAsync(60);
    expect(store.getSnapshot().items[1]?.voices).toHaveLength(1);
  });

  it('does not analyse where the config offers no analysis', () => {
    const { store } = queue({ analyzeSpeakers: false });
    store.addFiles([file('a.mp3')]);
    expect(store.getSnapshot().items[0]).toMatchObject({ analysis: 'none', voices: [] });
  });

  it('names voices (trimmed), sends only the named ones with the job, and forgets them on a new analysis', async () => {
    const { api, store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    const createJob = vi.spyOn(api, 'createJob');
    store.addFiles([file('a.mp3')]);
    await vi.advanceTimersByTimeAsync(60);
    const [first] = store.getSnapshot().items[0]!.voices;
    const id = store.getSnapshot().items[0]!.id;
    store.nameVoices(id, { [first!.id]: '  Frau Becker ' });
    expect(store.getSnapshot().items[0]!.voices.map((voice) => voice.name)).toEqual(['Frau Becker', '']);

    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(20);
    expect(createJob).toHaveBeenCalledWith(
      expect.objectContaining({ speakerNames: { [first!.id]: 'Frau Becker' } }),
      expect.anything(),
    );

    const other = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    other.store.addFiles([file('b.mp3')]);
    await vi.advanceTimersByTimeAsync(60);
    const otherId = other.store.getSnapshot().items[0]!.id;
    const old = other.store.getSnapshot().items[0]!.voices[0]!;
    other.store.nameVoices(otherId, { [old.id]: 'Herr Aydin' });
    other.store.reanalyze(otherId);
    // While it runs, the voices found before stay (the dialog shows them, disabled); their names go with the
    // next run's voices, not before.
    expect(other.store.getSnapshot().items[0]).toMatchObject({ analysis: 'processing' });
    expect(other.store.getSnapshot().items[0]!.voices[0]!.name).toBe('Herr Aydin');
    await vi.advanceTimersByTimeAsync(60);
    const again = other.store.getSnapshot().items[0]!.voices;
    expect(again.map((voice) => voice.name)).toEqual(['', '']);
    expect(again[0]!.id).not.toBe(old.id);
  });

  it('replaces the voices with the list the user edited: a voice out, one put in, names trimmed', async () => {
    const { api, store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    const createJob = vi.spyOn(api, 'createJob');
    store.addFiles([file('a.mp3')]);
    await vi.advanceTimersByTimeAsync(60);
    const id = store.getSnapshot().items[0]!.id;
    const [first] = store.getSnapshot().items[0]!.voices;
    store.setVoices(id, [
      { ...first!, name: ' Frau Becker ' },
      { id: 'voice-added-1', name: 'Herr Aydin', samples: [] },
    ]);
    expect(store.getSnapshot().items[0]!.voices.map((voice) => [voice.id, voice.name])).toEqual([
      [first!.id, 'Frau Becker'],
      ['voice-added-1', 'Herr Aydin'],
    ]);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(20);
    expect(createJob).toHaveBeenCalledWith(
      expect.objectContaining({ speakerNames: { [first!.id]: 'Frau Becker', 'voice-added-1': 'Herr Aydin' } }),
      expect.anything(),
    );
  });

  it('sends no names when no voice has one', async () => {
    const { api, store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    const createJob = vi.spyOn(api, 'createJob');
    store.addFiles([file('a.mp3')]);
    await vi.advanceTimersByTimeAsync(60);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(20);
    expect(createJob.mock.calls[0]?.[0]).not.toHaveProperty('speakerNames');
  });

  // Oracle: the agreed plan (9.12.2026) — a voice's colour is a key of the DS SPEAKER_COLORS, given
  // by blocks.ts' order when none is picked, sent with the job per voice id, kept by a voice found again.
  it('gives each voice a colour by the order and sends every colour with the job', async () => {
    const { api, store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    const createJob = vi.spyOn(api, 'createJob');
    store.addFiles([file('a.mp3')]);
    await vi.advanceTimersByTimeAsync(60);
    const item = store.getSnapshot().items[0]!;
    expect(item.voices.map((voice) => voice.color)).toEqual(['category-6', 'category-2']);
    const [first, second] = item.voices;
    store.setVoices(item.id, [{ ...first!, color: 'brand' }, second!]);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(20);
    expect(createJob).toHaveBeenCalledWith(
      expect.objectContaining({ speakerColors: { [first!.id]: 'brand', [second!.id]: 'category-2' } }),
      expect.anything(),
    );
  });

  it('keeps the colour of a voice the new analysis finds again, and takes no unknown colour from the server', async () => {
    const { api, store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    store.addFiles([file('a.mp3')]);
    await vi.advanceTimersByTimeAsync(60);
    const item = store.getSnapshot().items[0]!;
    const [first] = item.voices;
    store.setVoices(item.id, [{ ...first!, color: 'category-1' }]);
    vi.spyOn(api, 'analyzeSpeakers').mockResolvedValueOnce([
      { id: 'new-voice', name: '', samples: [], color: 'category-10' as never },
      { id: first!.id, name: '', samples: [] },
    ]);
    store.reanalyze(item.id);
    await vi.advanceTimersByTimeAsync(10);
    expect(store.getSnapshot().items[0]!.voices.map((voice) => [voice.id, voice.color])).toEqual([
      ['new-voice', 'category-6'],
      [first!.id, 'category-1'],
    ]);
  });

  // ORACLE: the developer's choice (10.12.2026): the voices give way only when a run found new ones.
  it('keeps the voices found before when a new run fails, and sends none of their names with the job then', async () => {
    const { api, store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    const createJob = vi.spyOn(api, 'createJob');
    store.addFiles([file('a.mp3')]);
    await vi.advanceTimersByTimeAsync(60);
    const item = store.getSnapshot().items[0]!;
    store.nameVoices(item.id, { [item.voices[0]!.id]: 'Frau Becker' });
    const run = store.getSnapshot().items[0]!.analysisRun;
    vi.spyOn(api, 'analyzeSpeakers').mockRejectedValueOnce(new Error('down'));
    store.reanalyze(item.id);
    await vi.advanceTimersByTimeAsync(10);
    const after = store.getSnapshot().items[0]!;
    expect(after.analysis).toBe('failed');
    expect(after.voices.map((voice) => voice.name)).toEqual(['Frau Becker', '']);
    // No new run found voices: the dialog's form is not started anew.
    expect(after.analysisRun).toBe(run);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(20);
    expect(createJob.mock.calls[0]![0]).not.toHaveProperty('speakerNames');
  });

  it('counts each run that found voices, so the dialog starts anew also when they are the same', async () => {
    const { store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    store.addFiles([file('a.mp3')]);
    expect(store.getSnapshot().items[0]!.analysisRun).toBe(0);
    await vi.advanceTimersByTimeAsync(60);
    expect(store.getSnapshot().items[0]!.analysisRun).toBe(1);
    store.reanalyze(store.getSnapshot().items[0]!.id);
    await vi.advanceTimersByTimeAsync(60);
    expect(store.getSnapshot().items[0]!.analysisRun).toBe(2);
  });

  it('lets a file go while it is analysed, without an error', async () => {
    const { store } = queue({ analyzeSpeakers: true, fake: { analysisMs: 50 } });
    store.addFiles([file('a.mp3')]);
    const id = store.getSnapshot().items[0]!.id;
    await store.remove(id);
    await vi.advanceTimersByTimeAsync(80);
    expect(store.getSnapshot().items).toEqual([]);
  });
});

// ORACLE: the order the user drags the ready files to, written out; a file with a job is not moved.
describe('TranscriptionQueue: arranging ready files', () => {
  const placed = (store: TranscriptionQueue) => store.getSnapshot().items.map((item) => `${item.groupId}:${item.name}`);

  it('moves a ready file to another transcript and puts the files of a transcript in the dragged order', () => {
    const { store } = queue();
    store.addFiles([file('a.mp3', 1000, 1), file('b.mp3', 1000, 2), file('c.mp3', 1000, 3)]);
    const first = store.getSnapshot().groups[0]!.id;
    const second = store.addGroup();
    const [a, b, c] = store.getSnapshot().items.map((item) => item.id);
    store.arrangeReady({ [first]: [c!, a!], [second]: [b!] });
    expect(placed(store)).toEqual([`${first}:c.mp3`, `${first}:a.mp3`, `${second}:b.mp3`]);
  });

  it('keeps a file that has a job where it is, ahead of the ready ones, and a file the order leaves out last', async () => {
    const { store } = queue({ maxActiveJobs: 1 });
    store.addFiles([file('a.mp3', 1000, 1)]);
    const group = store.getSnapshot().groups[0]!.id;
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(50);
    store.addFiles([file('b.mp3', 1000, 2), file('c.mp3', 1000, 3)]);
    const [, b, c] = store.getSnapshot().items.map((item) => item.id);
    store.arrangeReady({ [group]: [c!] });
    // `a` has a job and stays first; `c` is named; `b` is left out and follows.
    expect(placed(store)).toEqual([`${group}:a.mp3`, `${group}:c.mp3`, `${group}:b.mp3`]);
    expect(store.getSnapshot().items.map((item) => item.id)).toContain(b);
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
    store.start(nameByPlace);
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
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(30);
    expect(await store.removeGroup(second)).toBe(true);
    expect(store.getSnapshot().groups).toHaveLength(1);
    expect(store.getSnapshot().items.map((item) => item.name)).toEqual(['a.mp3']);
    expect(deleteJob).toHaveBeenCalledTimes(1);
  });

  it('keeps a transcript when one of its files cannot be deleted', async () => {
    const { store, api } = queue();
    store.addFiles([file('a.mp3')]);
    store.start(nameByPlace);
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
    store.start(nameByPlace);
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
    store.start(nameByPlace);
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
    store.start(nameByPlace);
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

describe('TranscriptionQueue: the transcripts\' names', () => {
  // ORACLE: the contract (docs/api-contracts/transcription.md): each file is sent with its transcript's name, the
  // one the queue shows („Transkript 2"), and a transcript keeps it once started, as the server does.
  it('names each transcript at the start, sends the name with every file, and keeps it after one before it goes', async () => {
    const { store, api } = queue();
    const createJob = vi.spyOn(api, 'createJob');
    store.addFiles([file('a.mp3')]);
    const second = store.addGroup();
    store.addFiles([file('b.mp3'), file('c.mp3')], second);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(0);
    expect(createJob.mock.calls.map(([input]) => [input.filename, input.groupName, input.groupOrder])).toEqual([
      ['a.mp3', 'Transkript 1', 0],
      ['b.mp3', 'Transkript 2', 0],
      ['c.mp3', 'Transkript 2', 1],
    ]);
    await store.removeGroup(store.getSnapshot().groups[0]!.id);
    expect(store.getSnapshot().groups.map((group) => group.name)).toEqual(['Transkript 2']);
  });

  it('takes a restored transcript\'s name from the server, and leaves a new one unnamed until it starts', async () => {
    const restored: Job = {
      id: 'j1', groupId: 'g-9', groupName: 'Transkript 4', groupOrder: 0, filename: 'alt.mp3', size: 5000,
      mimeType: 'audio/mpeg', duration: null, status: 'transcribing', progress: { percent: 50 }, error: null,
      createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
    };
    const { store } = queue({ fake: { jobs: [restored] } });
    await store.restore();
    store.addGroup();
    expect(store.getSnapshot().groups.map((group) => group.name)).toEqual(['Transkript 4', null]);
  });
});

describe('TranscriptionQueue: settings and disposal', () => {
  it('sends the settings chosen before the start with the job', async () => {
    const { store, api } = queue();
    const createJob = vi.spyOn(api, 'createJob');
    store.setSettings({ language: 'de', speakerCount: 'multi', llmCorrection: false });
    store.addFiles([file('a.mp3', 1234, 1, 'audio/mpeg')]);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(0);
    expect(createJob).toHaveBeenCalledWith(
      {
        groupId: store.getSnapshot().groups[0]!.id,
        groupName: 'Transkript 1',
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
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(0);
    expect(createJob).toHaveBeenCalledWith(expect.objectContaining({ llmCorrection: true }), expect.any(AbortSignal));
  });

  it('stops asking the server once disposed', async () => {
    const { store, api } = queue();
    const fetchJob = vi.spyOn(api, 'fetchJob');
    store.addFiles([file('a.mp3')]);
    store.start(nameByPlace);
    await vi.advanceTimersByTimeAsync(100);
    store.dispose();
    fetchJob.mockClear();
    await vi.advanceTimersByTimeAsync(2000);
    expect(fetchJob).not.toHaveBeenCalled();
  });
});
