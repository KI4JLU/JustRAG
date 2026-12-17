/*
 * The transcription's contract with the server, as far as the upload queue reads it. The routes are
 * not built yet (Atlas#266); this is the draft the web builds against, taken from the JLU Campus
 * contract. A change on the server's side only touches this file and `api.ts`.
 */

import type { SpeakerColor } from '@ki4jlu/design-system';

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
  /**
   * The colours picked for the speakers (a segment's `speaker` → a key of the DS `SPEAKER_COLORS`,
   * such as `"category-3"`). A speaker it leaves out, or a key the palette does not know, has its
   * default colour.
   */
  speakerColors?: Record<string, string>;
}

export interface Job {
  id: string;
  /** The group (one transcript) this file belongs to; `null` when the server has none. */
  groupId?: string | null;
  /** The transcript's name the file was started under („Transkript 1“); `null` when the server has none. */
  groupName?: string | null;
  /** The file's place in its transcript, from 0. */
  groupOrder?: number;
  /** The transcript is pinned in the sidebar's „Verlauf" (the same on every file of it). */
  pinned?: boolean;
  /** The transcript finished and was not opened yet, or the user marked it unread (as `pinned`). */
  unread?: boolean;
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
  /**
   * Whether the server analyses the speakers of a file before it is transcribed, so the user can
   * name them („Sprecher anpassen“). Off unless the server says so: the contract has no such step yet.
   */
  speakerAnalysis: boolean;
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

/** A layout of the full transcript the user saved under a name (ki-chat's own „Formatierungen“). */
export interface SavedFormat {
  id: string;
  name: string;
  speakers: boolean;
  timestamps: boolean;
  avatars: boolean;
  bubbles: boolean;
  anonymize: boolean;
  order: 'chronological' | 'speaker';
}

/** What the model wrote for a transcript by a template. */
export interface Summary {
  /** The finished summary as Markdown. */
  markdown: string;
  templateId: string;
  generatedAt: string;
}

/** One voice the analysis found in a file, with stretches of it to listen to. */
export interface SpeakerVoice {
  id: string;
  /** The name the user gave it; empty while it has none. */
  name: string;
  /** Stretches of the audio where the voice is clear, in seconds. */
  samples: readonly { start: number; end: number }[];
  /** The colour picked for it, a key of the DS `SPEAKER_COLORS`; the queue gives each voice one. */
  color?: SpeakerColor;
}

export interface JobCreate extends JobSettings {
  /** The names the user gave the voices of the analysis (voice id → name); only the named ones. */
  speakerNames?: Record<string, string>;
  /** The colours of the voices of the analysis (voice id → a key of the DS `SPEAKER_COLORS`). */
  speakerColors?: Record<string, SpeakerColor>;
  /** The group (one transcript) the file belongs to, its name as the queue shows it, and its place in it, from 0. */
  groupId: string;
  groupName: string;
  groupOrder: number;
  filename: string;
  /** Bytes the browser will upload; the server accepts exactly these. */
  size: number;
  mimeType: string;
}

/** One file of a transcript: its job, and where its audio starts on the transcript's time line. */
export interface TranscriptFile {
  jobId: string;
  filename: string;
  size: number;
  /** Seconds. */
  duration: number;
  /** Seconds from the start of the transcript: the lengths of the files before it. */
  start: number;
}

/**
 * One transcript: the files of a group (ki-chat's „Transcript 1“), their texts joined in their order
 * with the later timestamps shifted by the lengths of the files before, and the speakers of the same
 * name one speaker. `GET /transcripts/{groupId}`.
 */
export interface Transcript {
  /** The group's id. */
  id: string;
  name: string;
  /** `completed` once every file is; `failed` when one failed; else `processing`. */
  status: 'processing' | 'completed' | 'failed';
  files: TranscriptFile[];
  /** The joined result; only once `completed`. */
  result: JobResult | null;
  createdAt: string;
  updatedAt: string;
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

/** `PATCH /transcripts/{id}`: what the sidebar's menu changes of a transcript. */
export interface TranscriptPatch {
  name?: string;
  pinned?: boolean;
  unread?: boolean;
}

/** The routes the queue uses. The default talks to the server; stories and tests hand in a fake. */
export interface TranscriptionApi {
  fetchConfig(signal?: AbortSignal): Promise<TranscriptionConfig>;
  /** The user's jobs that are not saved, deleted or expired. */
  listJobs(signal?: AbortSignal): Promise<Job[]>;
  createJob(input: JobCreate, signal?: AbortSignal): Promise<JobCreated>;
  /**
   * The voices in a file the user has chosen, before it is started (only when the config offers
   * `speakerAnalysis`). Left out by a server without the step.
   */
  analyzeSpeakers?(file: File, speakerCount: SpeakerCount, signal?: AbortSignal): Promise<SpeakerVoice[]>;
  /** `onProgress` gets the share of the bytes sent so far, 0 to 1. */
  uploadFile(
    target: UploadTarget,
    file: File,
    onProgress: (fraction: number) => void,
    signal?: AbortSignal,
  ): Promise<void>;
  fetchJob(id: string, signal?: AbortSignal): Promise<Job>;
  /** One transcript: its files and, once all are completed, their joined result (`404` when gone). */
  fetchTranscript(id: string, signal?: AbortSignal): Promise<Transcript>;
  /** Deletes a transcript with all its files; also answers when it is gone already. */
  deleteTranscript(id: string): Promise<void>;
  /** Renames, pins or marks a transcript (read or unread); only the fields given change. */
  updateTranscript(id: string, patch: TranscriptPatch): Promise<void>;
  /** The summary templates: the built-in ones, then the user's own. */
  listTemplates(signal?: AbortSignal): Promise<Template[]>;
  /** One of the user's own; a built-in cannot be deleted. */
  deleteTemplate(id: string): Promise<void>;
  /** Makes a template of the user's own; answers with it, id included. */
  createTemplate(input: TemplateInput, signal?: AbortSignal): Promise<Template>;
  /** Changes one of the user's own templates (`403` for a built-in one, `404` when gone). */
  updateTemplate(id: string, input: TemplateInput, signal?: AbortSignal): Promise<Template>;
  /** Writes a summary of a completed transcript (all its files) by a template; takes a while. */
  createSummary(transcriptId: string, templateId: string, signal?: AbortSignal): Promise<Summary>;
  /**
   * Writes a summary of the Export tab's example (`sampleTranscript.ts`, which the server holds as well)
   * by a template; nothing is stored. Absent while the server has no route for it: the example's
   * summary is then offered but off.
   */
  createSampleSummary?(templateId: string, signal?: AbortSignal): Promise<Summary>;
  /**
   * „Vorschau testen" in the template editor: what the model writes for each AI section of a template
   * not yet saved, in order, from an excerpt of the transcript (of the Export tab's example when
   * `null`); nothing is stored. Absent while the server has no route for it: the button is then off.
   */
  previewTemplate?(structure: TemplateBlock[], transcriptId: string | null, signal?: AbortSignal): Promise<string[]>;
  /**
   * The user's own layouts of the full transcript (ki-chat: `/req/transcription/formats`). All three
   * are absent while the server has no route for them: the presets work, saving one's own is off.
   */
  listFormats?(signal?: AbortSignal): Promise<SavedFormat[]>;
  /** Saves a layout under a name — a new one, or (with `id`) a change of one; answers with it. */
  saveFormat?(format: Omit<SavedFormat, 'id'> & { id?: string }): Promise<SavedFormat>;
  deleteFormat?(id: string): Promise<void>;
  /** The job's audio, for the player; the session's header goes with the request. */
  fetchAudio(id: string, signal?: AbortSignal): Promise<Blob>;
  /** Also answers when the job is gone already. */
  deleteJob(id: string): Promise<void>;
}
