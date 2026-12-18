import { useEffect, useMemo, useRef, useSyncExternalStore } from 'react';
import { TranscriptionQueue, type QueueState } from './queueStore';
import { refreshTranscriptionHistory } from './transcriptionHistory';
import type { TranscriptionApi, TranscriptionConfig } from './types';

/**
 * The upload queue for one view: made once per API and limits, working while the view is mounted
 * and showing the jobs the server still has for the user when it opens (after a reload).
 */
export function useTranscriptionQueue(
  api: TranscriptionApi,
  limits: TranscriptionConfig['limits'],
  analyzeSpeakers = false,
): { queue: TranscriptionQueue; state: QueueState } {
  const { maxFileBytes, maxActiveJobs } = limits;
  const queue = useMemo(
    () => new TranscriptionQueue({ api, maxFileBytes, maxActiveJobs, analyzeSpeakers }),
    [api, maxFileBytes, maxActiveJobs, analyzeSpeakers],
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

  // The sidebar's „Verlauf" lists the finished transcriptions: a file that finishes, or a finished
  // one that is deleted, changes it. The first count is the page's own start and says nothing.
  const finished = state.items.filter((item) => item.jobId !== null && item.phase === 'completed').length;
  const counted = useRef<number | null>(null);
  useEffect(() => {
    const before = counted.current;
    counted.current = finished;
    if (before !== null && before !== finished) void refreshTranscriptionHistory(api);
  }, [finished, api]);

  return { queue, state };
}
