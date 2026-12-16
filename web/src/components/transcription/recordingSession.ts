import { useSyncExternalStore } from 'react';

/**
 * Whether the recording card is recording right now, for the frame: while it records, the frame bar
 * shows „Transkription / Neue Aufnahme" (as a transcript's page shows its name there). The card and
 * the frame are not in the same part of the tree, so the card registers here how to stop it; the
 * breadcrumb's „Transkription" stops (and keeps) the recording before it leaves.
 */
let stopper: (() => void) | null = null;
const listeners = new Set<() => void>();

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const isRecording = (): boolean => stopper !== null;

/** The card: `stop` while it records, `null` once it stopped (or unmounted). */
export function setRecordingSession(stop: (() => void) | null): void {
  if (stop === stopper) return;
  stopper = stop;
  listeners.forEach((listener) => listener());
}

/** Stops the running recording, if there is one; the card keeps it as a file in the queue. */
export function stopRunningRecording(): void {
  stopper?.();
}

/** True while the recording card records. */
export function useRecordingSession(): boolean {
  return useSyncExternalStore(subscribe, isRecording, isRecording);
}
