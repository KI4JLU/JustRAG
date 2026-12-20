import { describe, expect, it } from 'vitest';
import { createFakeApi } from './fakeApi';
import { FAKE_RESULT } from './fakeResult';
import { DEFAULT_SETTINGS, type Job } from './types';

/*
 * ORACLE: the draft contract (docs/api-contracts/transcription.md, item 10) — the colours sent with
 * a job per voice id come back on the result per speaker, as the segments' `speaker` carries the
 * voices; the in-memory server gives the n-th voice's colour to the n-th named speaker to appear.
 */
async function completed(speakerColors?: Record<string, 'brand' | 'category-1'>): Promise<Job> {
  const api = createFakeApi({ stepMs: 0, answersPerStage: 1 });
  const { job, upload } = await api.createJob({
    filename: 'a.mp3',
    size: 1,
    mimeType: 'audio/mpeg',
    groupId: 'g',
    groupName: 'Transkript 1',
    groupOrder: 0,
    ...DEFAULT_SETTINGS,
    ...(speakerColors ? { speakerColors } : {}),
  });
  await api.uploadFile(upload, new File(['x'], 'a.mp3'), () => {});
  let current = job;
  for (let answer = 0; answer < 10 && current.status !== 'completed'; answer += 1) current = await api.fetchJob(job.id);
  // The answer that completes the job is a list's; the job's own next answer carries the result.
  return current.status === 'completed' ? api.fetchJob(job.id) : current;
}

describe('fake transcription server', () => {
  it('carries the voices’ colours over to the speakers of the result', async () => {
    const job = await completed({ 'voice-1-1': 'brand', 'voice-1-2': 'category-1' });
    expect(job.status).toBe('completed');
    expect(job.result?.speakerColors).toEqual({ 'Frau Becker': 'brand', 'Herr Aydin': 'category-1' });
  });

  it('answers the plain result when the job came without colours', async () => {
    const job = await completed();
    expect(job.result).toEqual(FAKE_RESULT);
  });
});
