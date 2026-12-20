import { useEffect, useState } from 'react';
import { errorInfo } from '../../utils/userErrors';
import type { JobResult, Transcript, TranscriptionApi } from './types';

/**
 * What the audio of a transcript is doing: the text is shown without waiting for it. Ready once every
 * file's audio is here (one blob per file, in the files' order).
 */
export type AudioState = { status: 'loading' } | { status: 'ready'; blobs: Blob[] } | { status: 'failed' };

export type ResultState =
  | { status: 'loading' }
  /** Not every file is completed (still running, or one failed): there is no joined result to show. */
  | { status: 'notReady'; transcript: Transcript }
  /** Gone, expired or not the user's. */
  | { status: 'notFound' }
  | { status: 'error' }
  | { status: 'ready'; transcript: Transcript; result: JobResult; audio: AudioState };

type Loaded = { key: string; value: Exclude<ResultState, { status: 'loading' }> };

/**
 * One finished transcript (all files of a group) and its audio. The transcript answers first, so the
 * text shows at once; each file's audio follows, and audio that cannot be loaded leaves the text (and
 * says so). `attempt` loads it again, e.g. after an error.
 */
export function useTranscriptionResult(api: TranscriptionApi, transcriptId: string, attempt = 0): ResultState {
  const key = `${transcriptId}:${attempt}`;
  const [loaded, setLoaded] = useState<Loaded | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const publish = (value: Loaded['value']): void => {
      if (!controller.signal.aborted) setLoaded({ key, value });
    };
    api
      .fetchTranscript(transcriptId, controller.signal)
      .then((transcript) => {
        if (transcript.status !== 'completed' || !transcript.result) {
          publish({ status: 'notReady', transcript });
          return;
        }
        const result = transcript.result;
        publish({ status: 'ready', transcript, result, audio: { status: 'loading' } });
        Promise.all(transcript.files.map((file) => api.fetchAudio(file.jobId, controller.signal)))
          .then((blobs) => publish({ status: 'ready', transcript, result, audio: { status: 'ready', blobs } }))
          .catch(() => publish({ status: 'ready', transcript, result, audio: { status: 'failed' } }));
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        publish(errorInfo(err).status === 404 ? { status: 'notFound' } : { status: 'error' });
      });
    return () => controller.abort();
  }, [api, transcriptId, key]);

  // What was loaded for another transcript (or attempt) is not this one's.
  return loaded?.key === key ? loaded.value : { status: 'loading' };
}
