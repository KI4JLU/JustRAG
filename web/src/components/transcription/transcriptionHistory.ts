import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { defaultTranscriptionApi } from './defaultApi';
import { finishedTranscripts, type TranscriptEntry } from './transcripts';
import type { TranscriptionApi } from './types';

/**
 * The finished transcripts (a group, once all its files are done), for the sidebar's „Verlauf" while the transcription pages are open
 * (the way ki-chat lists them beside its transcript page). One list for the whole app: the sidebar
 * and the queue page are not in the same part of the tree, so the page tells this module when its
 * jobs changed (`refreshTranscriptionHistory`) and the sidebar re-reads.
 */
export interface TranscriptionHistoryState {
  status: 'idle' | 'loading' | 'ready' | 'error';
  /** Finished transcripts (every file of the group completed), the most recently finished first. */
  transcripts: TranscriptEntry[];
}

const IDLE: TranscriptionHistoryState = { status: 'idle', transcripts: [] };

let state = IDLE;
let source: TranscriptionApi = defaultTranscriptionApi;
let controller: AbortController | null = null;
const listeners = new Set<() => void>();

function publish(next: TranscriptionHistoryState): void {
  state = next;
  listeners.forEach((listener) => listener());
}

/** The age ranges of the list, newest first (ki-chat's „Heute", „Letzte 7 Tage", …). */
export const AGE_RANGES = ['today', 'week', 'month', 'older'] as const;
export type AgeRange = (typeof AGE_RANGES)[number];

export interface TranscriptAgeGroup {
  range: AgeRange;
  transcripts: TranscriptEntry[];
}

/** Whole calendar days (local time) between a date and `now`; DST does not shift a day. */
function daysAgo(date: Date, now: Date): number {
  const day = (value: Date) => Date.UTC(value.getFullYear(), value.getMonth(), value.getDate());
  return Math.round((day(now) - day(date)) / 86_400_000);
}

/**
 * Splits a list that is already sorted newest first into ranges: today, the 7 days before it, the
 * 23 days before those (to 30 days back) and everything older. An empty range is left out.
 * `now` is a parameter so a test has its own clock.
 */
export function groupByAge(transcripts: readonly TranscriptEntry[], now: Date = new Date()): TranscriptAgeGroup[] {
  const groups: TranscriptAgeGroup[] = [];
  for (const transcript of transcripts) {
    const age = daysAgo(new Date(transcript.updatedAt), now);
    const range: AgeRange = age <= 0 ? 'today' : age <= 7 ? 'week' : age <= 30 ? 'month' : 'older';
    const last = groups[groups.length - 1];
    if (last && last.range === range) last.transcripts.push(transcript);
    else groups.push({ range, transcripts: [transcript] });
  }
  return groups;
}

/**
 * Reads the jobs again. The list in view stays while it loads, so a row does not blink when a
 * transcription finishes; a failed read keeps it and says so.
 */
export function refreshTranscriptionHistory(api: TranscriptionApi = source): Promise<void> {
  source = api;
  controller?.abort();
  const own = new AbortController();
  controller = own;
  publish({ status: state.status === 'ready' ? 'ready' : 'loading', transcripts: state.transcripts });
  return api.listJobs(own.signal).then(
    (jobs) => {
      if (own.signal.aborted) return;
      publish({ status: 'ready', transcripts: finishedTranscripts(jobs) });
    },
    () => {
      if (own.signal.aborted) return;
      publish({ status: 'error', transcripts: state.transcripts });
    },
  );
}

/** Forgets the list: another user signed in, or the extension was switched off. */
export function resetTranscriptionHistory(): void {
  controller?.abort();
  controller = null;
  source = defaultTranscriptionApi;
  publish(IDLE);
}

/**
 * Marks a transcript read (opened from somewhere else than its row, e.g. the view tabs), then reads the
 * list again. Quiet on failure: the dot just stays.
 */
export function markTranscriptRead(id: string): void {
  void source.updateTranscript(id, { unread: false }).then(
    () => refreshTranscriptionHistory(),
    () => undefined,
  );
}

/** What the sidebar's list talks to: the api of the last page that refreshed it. */
export function transcriptionHistoryApi(): TranscriptionApi {
  return source;
}

const subscribe = (listener: () => void): (() => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};
const getSnapshot = (): TranscriptionHistoryState => state;

/**
 * A page that talks to its own api (a story's or a test's fake server) points the sidebar's list at it,
 * so the list shows that server's jobs and not the default routes'. With the default api nothing is read
 * again: the list's own first read already uses it.
 */
export function useTranscriptionHistorySource(api: TranscriptionApi): void {
  useEffect(() => {
    if (api !== source) void refreshTranscriptionHistory(api);
  }, [api]);
}

/** The list; the first one to use it reads it. */
export function useTranscriptionHistory(): { state: TranscriptionHistoryState; retry: () => void } {
  const current = useSyncExternalStore(subscribe, getSnapshot);
  const idle = current.status === 'idle';
  useEffect(() => {
    if (idle) void refreshTranscriptionHistory();
  }, [idle]);
  const retry = useCallback(() => void refreshTranscriptionHistory(), []);
  return { state: current, retry };
}
