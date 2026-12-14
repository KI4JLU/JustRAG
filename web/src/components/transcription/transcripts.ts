import type { Job, JobResult, Segment, Transcript, TranscriptFile } from './types';

/*
 * A transcript is the files of a group (ki-chat's „Transcript 1“): what the server joins, and what
 * the sidebar lists. The fake server joins with `joinTranscript`, as the contract asks the real one
 * to (docs/api-contracts/transcription.md).
 */

/** The group a job belongs to; a job without one is a transcript of its own. */
export function transcriptIdOf(job: Pick<Job, 'id' | 'groupId'>): string {
  return job.groupId ?? job.id;
}

/** A file's name without its extension. */
function baseName(filename: string): string {
  return filename.replace(/\.[^./\\]+$/, '') || filename;
}

/** The jobs of a group in their order in it. */
function ordered(jobs: readonly Job[]): Job[] {
  return [...jobs].sort((a, b) => (a.groupOrder ?? 0) - (b.groupOrder ?? 0) || a.createdAt.localeCompare(b.createdAt));
}

/**
 * The transcript of a group's jobs, each with its own result: the segments in the files' order, every
 * file's times shifted by the lengths of the files before it (a file's own `duration`, else where its
 * last segment ends), ids counted on. Speakers stay as named, so a name in two files is one speaker;
 * a speaker's colour is the first file's that picked one. `completed` once every job is, `failed`
 * when one failed. Its name is the group's, else the only file's name.
 */
export function joinTranscript(id: string, jobs: readonly Job[], resultOf: (job: Job) => JobResult | null): Transcript {
  const files = ordered(jobs);
  const status: Transcript['status'] = files.some((job) => job.status === 'failed' || job.status === 'cancelled')
    ? 'failed'
    : files.length > 0 && files.every((job) => job.status === 'completed')
      ? 'completed'
      : 'processing';
  const parts: TranscriptFile[] = [];
  const segments: Segment[] = [];
  const speakerColors: Record<string, string> = {};
  let language: string | null = null;
  let start = 0;
  for (const job of files) {
    const result = status === 'completed' ? resultOf(job) : null;
    const own = result?.segments ?? [];
    const duration = job.duration ?? own[own.length - 1]?.end ?? 0;
    parts.push({ jobId: job.id, filename: job.filename, size: job.size, duration, start });
    for (const segment of own) {
      segments.push({ ...segment, id: segments.length, start: segment.start + start, end: segment.end + start });
    }
    for (const [speaker, color] of Object.entries(result?.speakerColors ?? {})) {
      if (!(speaker in speakerColors)) speakerColors[speaker] = color;
    }
    language ??= result?.language ?? null;
    start += duration;
  }
  const times = files.map((job) => job.updatedAt).sort();
  return {
    id,
    name: files[0]?.groupName ?? (files.length === 1 ? baseName(files[0]!.filename) : id),
    status,
    files: parts,
    result:
      status === 'completed'
        ? { segments, language, ...(Object.keys(speakerColors).length > 0 ? { speakerColors } : {}) }
        : null,
    createdAt: files.map((job) => job.createdAt).sort()[0] ?? '',
    updatedAt: times[times.length - 1] ?? '',
  };
}

/** A finished transcript as the sidebar lists it. */
export interface TranscriptEntry {
  id: string;
  name: string;
  /** When its last file finished. */
  updatedAt: string;
  /** Pinned in the sidebar's „Verlauf". */
  pinned: boolean;
  /** Finished and not opened yet, or marked unread. */
  unread: boolean;
}

/**
 * The finished transcripts among the user's jobs, newest first: a group shows once all its files are
 * completed, under its name.
 */
export function finishedTranscripts(jobs: readonly Job[]): TranscriptEntry[] {
  const groups = new Map<string, Job[]>();
  for (const job of jobs) {
    if (job.status === 'cancelled') continue;
    const id = transcriptIdOf(job);
    groups.set(id, [...(groups.get(id) ?? []), job]);
  }
  const entries: TranscriptEntry[] = [];
  for (const [id, members] of groups) {
    if (!members.every((job) => job.status === 'completed')) continue;
    const joined = joinTranscript(id, members, () => null);
    entries.push({
      id,
      name: joined.name,
      updatedAt: joined.updatedAt,
      pinned: members.some((job) => job.pinned === true),
      unread: members.some((job) => job.unread === true),
    });
  }
  return entries.sort((a, b) => new Date(b.updatedAt).getTime() - new Date(a.updatedAt).getTime());
}
