import { useEffect, useState } from 'react';
import { errorInfo } from '../../utils/userErrors';
import type { Job, JobResult, TranscriptionApi } from './types';

/** What the audio of a result is doing: the text is shown without waiting for it. */
export type AudioState = { status: 'loading' } | { status: 'ready'; blob: Blob } | { status: 'failed' };

export type ResultState =
  | { status: 'loading' }
  /** The job is not completed (still running, failed or cancelled): there is no result to show. */
  | { status: 'notReady'; job: Job }
  /** Gone, expired or not the user's. */
  | { status: 'notFound' }
  | { status: 'error' }
  | { status: 'ready'; job: Job; result: JobResult; audio: AudioState };

type Loaded = { key: string; value: Exclude<ResultState, { status: 'loading' }> };

/**
 * One completed job's result and its audio. The job answers first, so the text shows at once; the
 * audio follows, and one that cannot be loaded leaves the text (and says so). `attempt` loads it
 * again, e.g. after an error.
 */
export function useTranscriptionResult(api: TranscriptionApi, jobId: string, attempt = 0): ResultState {
  const key = `${jobId}:${attempt}`;
  const [loaded, setLoaded] = useState<Loaded | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const publish = (value: Loaded['value']): void => {
      if (!controller.signal.aborted) setLoaded({ key, value });
    };
    api
      .fetchJob(jobId, controller.signal)
      .then((job) => {
        if (job.status !== 'completed' || !job.result) {
          publish({ status: 'notReady', job });
          return;
        }
        const result = job.result;
        publish({ status: 'ready', job, result, audio: { status: 'loading' } });
        api
          .fetchAudio(jobId, controller.signal)
          .then((blob) => publish({ status: 'ready', job, result, audio: { status: 'ready', blob } }))
          .catch(() => publish({ status: 'ready', job, result, audio: { status: 'failed' } }));
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        publish(errorInfo(err).status === 404 ? { status: 'notFound' } : { status: 'error' });
      });
    return () => controller.abort();
  }, [api, jobId, key]);

  // What was loaded for another job (or attempt) is not this one's.
  return loaded?.key === key ? loaded.value : { status: 'loading' };
}
