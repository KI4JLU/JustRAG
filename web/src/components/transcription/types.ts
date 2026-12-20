/*
 * The transcription's contract with the server, as far as the upload queue reads it. The routes are
 * not built yet (Atlas#266); this is the draft the web builds against, taken from the JLU Campus
 * contract. A change on the server's side only touches this file and `api.ts`.
 */

/** Audio the queue takes: by MIME type, or by the file name's extension. */
export const TRANSCRIPTION_EXTENSIONS = ['mp3', 'wav', 'm4a', 'mp4', 'ogg', 'webm'] as const;

export const TRANSCRIPTION_MIME_TYPES = [
  'audio/mpeg',
  'audio/mp3',
  'audio/wav',
  'audio/m4a',
  'audio/ogg',
  'audio/webm',
  'video/mp4',
] as const;

/** What the server falls back on before (or without) a config answer. */
export const DEFAULT_MAX_FILE_BYTES = 500 * 1024 * 1024;

export const JOB_STATUSES = ['uploading', 'queued', 'transcribing', 'completed', 'failed', 'cancelled'] as const;
export type JobStatus = (typeof JOB_STATUSES)[number];

export const LANGUAGES = ['auto', 'de', 'en'] as const;
export type TranscriptionLanguage = (typeof LANGUAGES)[number];

export const SPEAKER_COUNTS = ['auto', 'single', 'multi'] as const;
export type SpeakerCount = (typeof SPEAKER_COUNTS)[number];

/** What a file is transcribed with; chosen before the queue starts. */
export interface JobSettings {
  language: TranscriptionLanguage;
  speakerCount: SpeakerCount;
  /** „Sprecher per KI optimieren": a chat model corrects the text and the speaker assignment. */
  llmCorrection: boolean;
}

export const DEFAULT_SETTINGS: JobSettings = { language: 'auto', speakerCount: 'auto', llmCorrection: true };

export interface JobError {
  code: string;
  message: string;
}

/** One stretch of speech: seconds from the start of the audio, the text, and who says it. */
export interface Segment {
  id: number;
  start: number;
  end: number;
  text: string;
  /** The speaker's name; `null` when no voice could be assigned. */
  speaker: string | null;
}

/** What a completed job came to; only in the answer of `GET /jobs/{id}`, lists leave it out. */
export interface JobResult {
  segments: Segment[];
  /** The language the recording was found to be in, if the server says. */
  language: string | null;
}

export interface Job {
  id: string;
  /** The group (one transcript) this file belongs to; `null` when the server has none. */
  groupId?: string | null;
  filename: string;
  size: number;
  mimeType: string;
  /** Seconds; measured by the server, so `null` until then. */
  duration: number | null;
  status: JobStatus;
  /** What the server reports of a running job; `percent` is `null` when it cannot say. */
  progress: { percent: number | null } | null;
  error: JobError | null;
  /** Set once `completed`, and only in the answer of `GET /jobs/{id}`. */
  result?: JobResult | null;
  createdAt: string;
  updatedAt: string;
  /** When the server deletes the job and its audio unless it is saved first. */
  expiresAt: string | null;
}

/** `GET /api/transcription/config`: the switch and the limits. */
export interface TranscriptionConfig {
  enabled: boolean;
  /** Whether the AI optimisation is offered; the option is off and disabled when it is not. */
  llmCorrection: boolean;
  limits: {
    maxFileBytes: number;
    /** Jobs a user may have on their way at once. */
    maxActiveJobs: number;
    maxDurationSeconds: number | null;
  };
}

/** A block of a summary template, in order: what stands in the summary, or what the model writes. */
export type TemplateBlock =
  | { type: 'heading'; level: 1 | 2 | 3; text: string }
  | { type: 'text'; text: string }
  | { type: 'divider' }
  | { type: 'section'; id?: string; heading: string; instruction: string };

/** A summary template: built in (read only) or one of the user's own. */
export interface Template {
  id: string;
  name: string;
  description: string;
  builtIn: boolean;
  structure: TemplateBlock[];
}

/** What the user sends to make or change a template of their own. */
export interface TemplateInput {
  name: string;
  description: string;
  structure: TemplateBlock[];
}

/** What the model wrote for a transcript by a template. */
export interface Summary {
  /** The finished summary as Markdown. */
  markdown: string;
  templateId: string;
  generatedAt: string;
}

export interface JobCreate extends JobSettings {
  /** The group (one transcript) the file belongs to, and its place in it, from 0. */
  groupId: string;
  groupOrder: number;
  filename: string;
  /** Bytes the browser will upload; the server accepts exactly these. */
  size: number;
  mimeType: string;
}

/** Where and how the browser uploads the bytes: one `PUT` of the whole file. */
export interface UploadTarget {
  url: string;
  method: 'PUT';
  headers: Record<string, string>;
}

export interface JobCreated {
  job: Job;
  upload: UploadTarget;
}

/** The routes the queue uses. The default talks to the server; stories and tests hand in a fake. */
export interface TranscriptionApi {
  fetchConfig(signal?: AbortSignal): Promise<TranscriptionConfig>;
  /** The user's jobs that are not saved, deleted or expired. */
  listJobs(signal?: AbortSignal): Promise<Job[]>;
  createJob(input: JobCreate, signal?: AbortSignal): Promise<JobCreated>;
  /** `onProgress` gets the share of the bytes sent so far, 0 to 1. */
  uploadFile(
    target: UploadTarget,
    file: File,
    onProgress: (fraction: number) => void,
    signal?: AbortSignal,
  ): Promise<void>;
  fetchJob(id: string, signal?: AbortSignal): Promise<Job>;
  /** The summary templates: the built-in ones, then the user's own. */
  listTemplates(signal?: AbortSignal): Promise<Template[]>;
  /** One of the user's own; a built-in cannot be deleted. */
  deleteTemplate(id: string): Promise<void>;
  /** Makes a template of the user's own; answers with it, id included. */
  createTemplate(input: TemplateInput, signal?: AbortSignal): Promise<Template>;
  /** Changes one of the user's own templates (`403` for a built-in one, `404` when gone). */
  updateTemplate(id: string, input: TemplateInput, signal?: AbortSignal): Promise<Template>;
  /** Writes a summary of a completed job's transcript by a template; takes a while. */
  createSummary(jobId: string, templateId: string, signal?: AbortSignal): Promise<Summary>;
  /** The job's audio, for the player; the session's header goes with the request. */
  fetchAudio(id: string, signal?: AbortSignal): Promise<Blob>;
  /** Also answers when the job is gone already. */
  deleteJob(id: string): Promise<void>;
}
