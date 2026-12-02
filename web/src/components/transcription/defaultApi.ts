import { transcriptionApi } from './api';
import { createFakeApi } from './fakeApi';
import type { TranscriptionApi } from './types';

/**
 * What the view talks to: the server's routes. `VITE_TRANSCRIPTION_FAKE=1` (a dev server only)
 * swaps in the in-memory server, to work on the view while the routes are not built (Atlas#266).
 * The test is on a build-time constant, so a production build leaves the fake out.
 */
export const defaultTranscriptionApi: TranscriptionApi =
  import.meta.env.VITE_TRANSCRIPTION_FAKE === '1' ? createFakeApi() : transcriptionApi;
