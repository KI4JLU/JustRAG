import { useEffect, useMemo, useSyncExternalStore } from 'react';
import { TranscriptionQueue, type QueueState } from './queueStore';
import type { TranscriptionApi, TranscriptionConfig } from './types';

/**
 * The upload queue for one view: made once per API and limits, working while the view is mounted
 * and showing the jobs the server still has for the user when it opens (after a reload).
 */
export function useTranscriptionQueue(
  api: TranscriptionApi,
  limits: TranscriptionConfig['limits'],
): { queue: TranscriptionQueue; state: QueueState } {
  const { maxFileBytes, maxActiveJobs } = limits;
  const queue = useMemo(
    () => new TranscriptionQueue({ api, maxFileBytes, maxActiveJobs }),
    [api, maxFileBytes, maxActiveJobs],
  );

  useEffect(() => {
    queue.attach();
    const controller = new AbortController();
    // Not being able to list the jobs only means the queue starts empty.
    queue.restore(controller.signal).catch(() => {});
    return () => {
      controller.abort();
      queue.dispose();
    };
  }, [queue]);

  const state = useSyncExternalStore(queue.subscribe, queue.getSnapshot);
  return { queue, state };
}
