import { describe, expect, it } from 'vitest';
import { joinTranscript, transcriptIdOf } from './transcripts';
import type { Job, JobResult } from './types';

/*
 * ORACLE: ki-chat's joined transcript (TranscriptUI.js, the merge after a group's files are done, read
 * 10.12.2026) and the developer's screenshots of „Transcript 1": the files' segments in their order, each
 * file's times shifted by the lengths of the files before it, one title for all; a speaker of the same name
 * in two files is one speaker. The numbers below are written out by hand.
 */

const job = (id: string, order: number, patch: Partial<Job> = {}): Job => ({
  id,
  groupId: 'g1',
  groupName: 'Transkript 1',
  groupOrder: order,
  filename: `${id}.mp3`,
  size: 1000,
  mimeType: 'audio/mpeg',
  duration: 30,
  status: 'completed',
  progress: null,
  error: null,
  createdAt: '2026-12-10T10:00:00Z',
  updatedAt: '2026-12-10T10:00:00Z',
  expiresAt: null,
  ...patch,
});

const results: Record<string, JobResult> = {
  a: {
    language: 'en',
    segments: [
      { id: 0, start: 0, end: 10, text: 'One.', speaker: 'Stimme 1' },
      { id: 1, start: 10, end: 28, text: 'Two.', speaker: 'Stimme 2' },
    ],
    speakerColors: { 'Stimme 1': 'category-6' },
  },
  b: {
    language: 'en',
    segments: [{ id: 0, start: 2, end: 12, text: 'Three.', speaker: 'Stimme 1' }],
    speakerColors: { 'Stimme 1': 'category-1', 'Stimme 3': 'brand' },
  },
};

describe('joinTranscript', () => {
  it('puts the files after each other in their order, the later times shifted by the lengths before them', () => {
    // Given out of order: the group's order counts.
    const transcript = joinTranscript('g1', [job('b', 1), job('a', 0)], (one) => results[one.id] ?? null);
    expect(transcript.name).toBe('Transkript 1');
    expect(transcript.status).toBe('completed');
    expect(transcript.files.map((file) => [file.jobId, file.start, file.duration])).toEqual([
      ['a', 0, 30],
      ['b', 30, 30],
    ]);
    // b's segment at 2–12 s comes after a's 30 s: 32–42 s; ids counted on.
    expect(transcript.result?.segments.map((segment) => [segment.id, segment.start, segment.end, segment.speaker])).toEqual([
      [0, 0, 10, 'Stimme 1'],
      [1, 10, 28, 'Stimme 2'],
      [2, 32, 42, 'Stimme 1'],
    ]);
  });

  it('keeps one colour per speaker, the first file\'s, and takes a later file\'s for a speaker new there', () => {
    const transcript = joinTranscript('g1', [job('a', 0), job('b', 1)], (one) => results[one.id] ?? null);
    expect(transcript.result?.speakerColors).toEqual({ 'Stimme 1': 'category-6', 'Stimme 3': 'brand' });
  });

  it('measures a file without a length by where its last segment ends', () => {
    const transcript = joinTranscript('g1', [job('a', 0, { duration: null }), job('b', 1)], (one) => results[one.id] ?? null);
    expect(transcript.files[1]!.start).toBe(28);
  });

  it('has no result while a file is not finished, and fails when one failed', () => {
    const running = joinTranscript('g1', [job('a', 0), job('b', 1, { status: 'transcribing' })], (one) => results[one.id] ?? null);
    expect(running.status).toBe('processing');
    expect(running.result).toBeNull();
    const failed = joinTranscript('g1', [job('a', 0), job('b', 1, { status: 'failed' })], (one) => results[one.id] ?? null);
    expect(failed.status).toBe('failed');
  });

  it('names a file without a group by its name without the extension, and keys it by its own id', () => {
    const single = job('solo', 0, { groupId: null, groupName: null, filename: 'Interview.final.m4a' });
    expect(transcriptIdOf(single)).toBe('solo');
    expect(joinTranscript('solo', [single], () => null).name).toBe('Interview.final');
  });
});
