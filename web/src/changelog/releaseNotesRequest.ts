import { useSyncExternalStore } from 'react';

/*
 * The release whose notes are shown in a dialog over the app (the release
 * notification's action; ReleaseNotesHost shows it). The full list stays on
 * the public /changelog page.
 */

let current: string | null = null;
const listeners = new Set<() => void>();

function emit() {
  for (const l of listeners) l();
}

/** Opens the release notes dialog for `version` (vYY.M.N). */
export function showReleaseNotes(version: string) {
  current = version;
  emit();
}

export function clearReleaseNotes() {
  current = null;
  emit();
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => { listeners.delete(l); };
}

export function useReleaseNotesRequest(): string | null {
  return useSyncExternalStore(subscribe, () => current, () => null);
}
