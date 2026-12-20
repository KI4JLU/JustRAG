import { useEffect, useSyncExternalStore } from 'react';
import { defaultTranscriptionApi } from './defaultApi';
import type { TranscriptionApi, TranscriptionConfig } from './types';

/*
 * GET /api/transcription/config, read once per session and shared by everything that needs it: the
 * navigation (the entry shows only while `enabled`) and the page. The answer is kept outside React
 * so the shell and the page do not each ask. `unavailable` is any failure, including a 403 for a
 * user without the permission: the entry stays hidden. Same shape as the translator's config.
 */

export type TranscriptionConfigState =
  | { status: 'idle' | 'loading' | 'unavailable'; config: null }
  | { status: 'ready'; config: TranscriptionConfig };

let state: TranscriptionConfigState = { status: 'idle', config: null };
let inflight: Promise<void> | null = null;
/** Counts resets: a read that began before one (another user's) must not publish its answer. */
let generation = 0;
const listeners = new Set<() => void>();

function publish(next: TranscriptionConfigState): void {
  state = next;
  for (const listener of listeners) listener();
}

/**
 * Reads the config unless it is read or being read; `force` reads it again. `api` is the server's
 * routes; stories and tests hand in another.
 */
export function loadTranscriptionConfig(force = false, api: TranscriptionApi = defaultTranscriptionApi): Promise<void> {
  if (inflight) return force ? inflight.then(() => loadTranscriptionConfig(true, api)) : inflight;
  if (!force && (state.status === 'ready' || state.status === 'unavailable')) return Promise.resolve();
  if (state.status !== 'ready') publish({ status: 'loading', config: null });
  const mine = generation;
  inflight = api
    .fetchConfig()
    .then((config) => {
      if (mine === generation) publish({ status: 'ready', config });
    })
    .catch(() => {
      if (mine === generation) publish({ status: 'unavailable', config: null });
    })
    .finally(() => {
      if (mine === generation) inflight = null;
    });
  return inflight;
}

/** Forgets the answer: another user signs in, or a test starts. */
export function resetTranscriptionConfig(): void {
  generation += 1;
  inflight = null;
  publish({ status: 'idle', config: null });
}

const subscribe = (listener: () => void): (() => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};

/** The transcription's config; starts reading it on first use. */
export function useTranscriptionConfig(api: TranscriptionApi = defaultTranscriptionApi): TranscriptionConfigState {
  const current = useSyncExternalStore(subscribe, () => state);
  useEffect(() => {
    if (current.status === 'idle') void loadTranscriptionConfig(false, api);
  }, [current.status, api]);
  return current;
}

/** Whether transcription is switched on for this user: the navigation entry follows it. */
export function useTranscriptionEnabled(): boolean {
  const { config } = useTranscriptionConfig();
  return config?.enabled === true;
}
