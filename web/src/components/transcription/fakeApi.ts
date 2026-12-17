import { fakeAudio } from './fakeAudio';
import { FAKE_TEMPLATES } from './fakeTemplates';
import { FAKE_DURATION_SECONDS, FAKE_RESULT } from './fakeResult';
import { TEMPLATE_BLOCKS_MAX, TEMPLATE_NAME_MAX } from './templateDraft';
import { SAMPLE_DURATION, SAMPLE_NAME, SAMPLE_SEGMENTS } from './sampleTranscript';
import { blockMarkdown, type PlaceholderValues } from './templateStructure';
import { joinTranscript, transcriptIdOf } from './transcripts';
import {
  DEFAULT_MAX_FILE_BYTES,
  type Job,
  type JobCreate,
  type JobResult,
  type SavedFormat,
  type SpeakerCount,
  type Summary,
  type Template,
  type TemplateInput,
  type TranscriptionApi,
  type TranscriptionConfig,
} from './types';

/*
 * A transcription server in memory, for stories, tests and for working on the view before the
 * routes exist (`VITE_TRANSCRIPTION_FAKE=1`). A file whose name contains "kaputt" fails while it is
 * transcribed; one containing "zu-gross" is refused by the server's size check on upload.
 */

/** The speakers of a transcript, each once, in the order they first speak. */
function speakersOf(segments: readonly { speaker?: string | null }[]): string {
  return [...new Set(segments.flatMap((segment) => (segment.speaker ? [segment.speaker] : [])))].join(', ');
}

/** What the model would write by a template: each instruction taken up, so a story shows each section. */
function instructionTakenUp(instruction: string): string {
  return `- ${instruction.replace(/\.$/, '')}: hier steht, was das Modell dazu im Gespräch gefunden hat.\n- Es ging um die **Evaluation**, die Freitexte und das Budget.`;
}

/** The example meeting told in a few sentences. */
const SAMPLE_TOLD =
  'Die Sitzung hat drei Punkte auf der Tagesordnung. Herr Aydin stellt die Evaluation des Wintersemesters vor: Die Rücklaufquote liegt bei 62 % und damit über dem letzten Semester. Auf Nachfrage von Dr. Weber wird erklärt, dass auch die Freitexte ausgewertet werden. Anschließend leitet Frau Becker zum Budget für das nächste Jahr über.';

/**
 * What the model would write of the example (`sampleTranscript.ts`), as the Atlas proposal shows it: the
 * meeting told in a few sentences, its decisions and its tasks — by what an instruction asks for.
 */
function sampleWritten(instruction: string): string {
  // „Fasse … zusammen", the standard protocol: the meeting told.
  if (/zusammen|protokoll/i.test(instruction)) return SAMPLE_TOLD;
  if (/entscheid|beschl/i.test(instruction)) {
    return '- Die Freitexte der Evaluation werden codiert und ausgewertet.\n- 10.000 Euro des Budgets für Tutorien gehen an die Schreibberatung.';
  }
  if (/aufgabe|to-do|offene/i.test(instruction)) {
    return '- Freitexte bis Ende des Monats auswerten (Herr Aydin)\n- Evaluationsbericht bis zur nächsten Sitzung verschicken (Herr Aydin)';
  }
  return SAMPLE_TOLD;
}

function summaryOf(template: Template, values: PlaceholderValues, written: (instruction: string) => string = instructionTakenUp): Summary {
  const markdown = template.structure.map((block) => blockMarkdown(block, values, written)).join('\n\n');
  return { markdown, templateId: template.id, generatedAt: new Date().toISOString() };
}

export interface FakeApiOptions {
  /** The switch the config reports. */
  enabled?: boolean;
  /** Whether the AI optimisation is offered. */
  llmCorrection?: boolean;
  /** Whether the speaker analysis is offered (on in the fake: it is what the page is worked on with). */
  speakerAnalysis?: boolean;
  /** Milliseconds the speaker analysis of a file takes. */
  analysisMs?: number;
  limits?: Partial<TranscriptionConfig['limits']>;
  /** Milliseconds one step of the upload takes. */
  stepMs?: number;
  /** Jobs the user already has on the server. */
  jobs?: Job[];
  /** Asked for a job: how many answers a stage lasts before the job moves on. */
  answersPerStage?: number;
  /** Milliseconds a summary takes to write. */
  summaryMs?: number;
  /** A summary of this template fails (to show the error). */
  failingTemplateId?: string;
  /** Saving a template is refused (to show the error). */
  failingTemplateSave?: boolean;
}

const UPLOAD_STEPS = 8;

class FakeHttpError extends Error {
  readonly isAxiosError = true;
  readonly response: { status: number; data: unknown };
  constructor(status: number, code: string) {
    super(`HTTP ${status} (${code})`);
    this.response = { status, data: { code } };
  }
}

function wait(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new DOMException('Aborted', 'AbortError'));
      return;
    }
    const timer = setTimeout(resolve, ms);
    signal?.addEventListener(
      'abort',
      () => {
        clearTimeout(timer);
        reject(new DOMException('Aborted', 'AbortError'));
      },
      { once: true },
    );
  });
}

/** What the server's check says of a template to be saved (`400` as the contract's). */
function checkTemplateInput(input: TemplateInput): void {
  if (input.name.trim() === '' || input.name.length > TEMPLATE_NAME_MAX) throw new FakeHttpError(400, 'invalid_template');
  if (input.structure.length === 0 || input.structure.length > TEMPLATE_BLOCKS_MAX) throw new FakeHttpError(400, 'invalid_template');
}

export function createFakeApi(options: FakeApiOptions = {}): TranscriptionApi {
  const stepMs = options.stepMs ?? 120;
  const answersPerStage = options.answersPerStage ?? 2;
  const summaryMs = options.summaryMs ?? 900;
  const templates = new Map(FAKE_TEMPLATES.map((template) => [template.id, template]));
  // The user's own layouts of the full transcript, in memory.
  const formats = new Map<string, SavedFormat>();
  const jobs = new Map<string, Job>((options.jobs ?? []).map((job) => [job.id, job]));
  const answers = new Map<string, number>();
  /** The voices' colours each job was created with (voice id → key), in the order of the voices. */
  const voiceColors = new Map<string, Record<string, string>>();
  /**
   * The canned result of a job. As the server would, it carries the voices' colours over to the
   * speakers of the segments: the n-th voice's colour goes to the n-th named speaker to appear.
   */
  const resultFor = (id: string): JobResult => {
    const colors = Object.values(voiceColors.get(id) ?? {});
    if (colors.length === 0) return FAKE_RESULT;
    const speakers = [...new Set(FAKE_RESULT.segments.flatMap((segment) => (segment.speaker ? [segment.speaker] : [])))];
    const speakerColors = Object.fromEntries(
      speakers.flatMap((speaker, index) => (colors[index] ? [[speaker, colors[index]] as const] : [])),
    );
    return { ...FAKE_RESULT, speakerColors };
  };
  let counter = 0;
  let analyses = 0;
  let templateCounter = 0;

  /** A group's jobs; `404` when it has none. */
  const groupJobs = (id: string): Job[] => {
    const members = [...jobs.values()].filter((job) => transcriptIdOf(job) === id);
    if (members.length === 0) throw new FakeHttpError(404, 'not_found');
    return members;
  };
  /** A group joined as the server would: the files' results after each other, times shifted. */
  const transcriptOf = (id: string) =>
    joinTranscript(id, groupJobs(id), (job) => (job.status === 'completed' ? (job.result ?? resultFor(job.id)) : null));

  const touch = (job: Job, patch: Partial<Job>): Job => {
    const next = { ...job, ...patch, updatedAt: new Date().toISOString() };
    jobs.set(job.id, next);
    return next;
  };

  return {
    async fetchConfig() {
      return {
        enabled: options.enabled ?? true,
        llmCorrection: options.llmCorrection ?? true,
        speakerAnalysis: options.speakerAnalysis ?? true,
        limits: {
          maxFileBytes: DEFAULT_MAX_FILE_BYTES,
          maxActiveJobs: 3,
          maxDurationSeconds: null,
          ...options.limits,
        },
      };
    },

    async listJobs() {
      return [...jobs.values()];
    },

    async analyzeSpeakers(_file: File, speakerCount: SpeakerCount, signal?: AbortSignal) {
      await new Promise<void>((resolve, reject) => {
        const timer = setTimeout(resolve, options.analysisMs ?? stepMs * 4);
        signal?.addEventListener('abort', () => {
          clearTimeout(timer);
          reject(new DOMException('aborted', 'AbortError'));
        });
      });
      analyses += 1;
      // One voice when the user said there is one, else two, each with five stretches to listen to.
      const voices = speakerCount === 'single' ? 1 : 2;
      return Array.from({ length: voices }, (_unused, index) => ({
        id: `voice-${analyses}-${index + 1}`,
        name: '',
        samples: Array.from({ length: 5 }, (_stretch, at) => ({ start: at * 12 + index * 6, end: at * 12 + index * 6 + 4 })),
      }));
    },

    async createJob(input: JobCreate) {
      counter += 1;
      const now = new Date().toISOString();
      const job: Job = {
        id: `fake-job-${counter}`,
        groupId: input.groupId,
        groupName: input.groupName,
        groupOrder: input.groupOrder,
        filename: input.filename,
        size: input.size,
        mimeType: input.mimeType,
        duration: null,
        status: 'uploading',
        progress: null,
        error: null,
        createdAt: now,
        updatedAt: now,
        expiresAt: null,
      };
      jobs.set(job.id, job);
      if (input.speakerColors) voiceColors.set(job.id, input.speakerColors);
      return { job, upload: { url: `/fake/${job.id}/upload`, method: 'PUT' as const, headers: {} } };
    },

    async uploadFile(target, file, onProgress, signal) {
      const id = target.url.split('/')[2] ?? '';
      if (file.name.includes('zu-gross')) {
        await wait(stepMs, signal);
        throw new FakeHttpError(413, 'file_too_large');
      }
      for (let step = 1; step <= UPLOAD_STEPS; step += 1) {
        await wait(stepMs, signal);
        onProgress(step / UPLOAD_STEPS);
      }
      const job = jobs.get(id);
      if (job) touch(job, { status: 'queued' });
    },

    async fetchJob(id) {
      const job = jobs.get(id);
      if (!job) throw new FakeHttpError(404, 'not_found');
      // A job's own answer carries its result once it is completed; the list leaves it out.
      if (job.status === 'completed') return { ...job, result: job.result ?? resultFor(id) };
      if (job.status !== 'queued' && job.status !== 'transcribing') return job;
      const seen = (answers.get(id) ?? 0) + 1;
      answers.set(id, seen);
      if (job.status === 'queued') {
        return seen >= answersPerStage ? touch(job, { status: 'transcribing', progress: { percent: 0 } }) : job;
      }
      const percent = Math.min(100, (job.progress?.percent ?? 0) + 100 / answersPerStage / 2);
      if (percent < 100) return touch(job, { progress: { percent } });
      if (job.filename.includes('kaputt')) {
        return touch(job, { status: 'failed', error: { code: 'transcription_failed', message: 'engine error' } });
      }
      // A finished file is new to the user until its transcript is opened (the sidebar's dot).
      return touch(job, { status: 'completed', progress: { percent: 100 }, duration: FAKE_DURATION_SECONDS, unread: true });
    },

    async fetchTranscript(id) {
      return transcriptOf(id);
    },

    async deleteTranscript(id) {
      for (const job of [...jobs.values()]) {
        if (transcriptIdOf(job) !== id) continue;
        jobs.delete(job.id);
        voiceColors.delete(job.id);
        answers.delete(job.id);
      }
    },

    async updateTranscript(id, patch) {
      const members = [...jobs.values()].filter((job) => transcriptIdOf(job) === id);
      if (members.length === 0) throw new FakeHttpError(404, 'not_found');
      for (const job of members) {
        // Not `touch`: a name, a pin or the read state does not make the transcript newer.
        jobs.set(job.id, {
          ...job,
          ...(patch.name !== undefined ? { groupName: patch.name } : {}),
          ...(patch.pinned !== undefined ? { pinned: patch.pinned } : {}),
          ...(patch.unread !== undefined ? { unread: patch.unread } : {}),
        });
      }
    },

    async fetchAudio(id) {
      const job = jobs.get(id);
      if (!job) throw new FakeHttpError(404, 'not_found');
      return fakeAudio(job.duration ?? FAKE_DURATION_SECONDS);
    },

    async listTemplates() {
      return [...templates.values()];
    },

    async deleteTemplate(id) {
      const template = templates.get(id);
      if (!template) throw new FakeHttpError(404, 'not_found');
      if (template.builtIn) throw new FakeHttpError(403, 'forbidden');
      templates.delete(id);
    },

    async createTemplate(input) {
      if (options.failingTemplateSave) throw new FakeHttpError(503, 'module_unavailable');
      checkTemplateInput(input);
      templateCounter += 1;
      const template: Template = { id: `own-${templateCounter}`, builtIn: false, ...input };
      templates.set(template.id, template);
      return template;
    },

    async updateTemplate(id, input) {
      if (options.failingTemplateSave) throw new FakeHttpError(503, 'module_unavailable');
      const current = templates.get(id);
      if (!current) throw new FakeHttpError(404, 'not_found');
      if (current.builtIn) throw new FakeHttpError(403, 'forbidden');
      checkTemplateInput(input);
      const template: Template = { ...current, ...input };
      templates.set(id, template);
      return template;
    },

    async createSummary(transcriptId, templateId, signal) {
      const template = templates.get(templateId);
      if (!template) throw new FakeHttpError(404, 'not_found');
      const transcript = transcriptOf(transcriptId);
      if (transcript.status !== 'completed' || !transcript.result) throw new FakeHttpError(409, 'not_completed');
      await wait(summaryMs, signal);
      if (templateId === options.failingTemplateId) throw new FakeHttpError(502, 'module_unavailable');
      const length = transcript.files.reduce((sum, file) => sum + file.duration, 0);
      return summaryOf(template, {
        title: transcript.name,
        date: new Date(transcript.createdAt).toLocaleDateString('de-DE'),
        participants: speakersOf(transcript.result.segments),
        duration: `${Math.floor(length / 60)} Min.`,
      });
    },

    async listFormats() {
      return [...formats.values()];
    },

    async saveFormat(input) {
      const id = input.id ?? `format-${formats.size + 1}`;
      const saved = { ...input, id };
      formats.set(id, saved);
      return saved;
    },

    async deleteFormat(id) {
      formats.delete(id);
    },

    async previewTemplate(structure, transcriptId, signal) {
      await wait(summaryMs, signal);
      const written = transcriptId === null ? sampleWritten : instructionTakenUp;
      return structure.flatMap((block) => (block.type === 'section' ? [written(block.instruction)] : []));
    },

    async createSampleSummary(templateId, signal) {
      const template = templates.get(templateId);
      if (!template) throw new FakeHttpError(404, 'not_found');
      await wait(summaryMs, signal);
      if (templateId === options.failingTemplateId) throw new FakeHttpError(502, 'module_unavailable');
      const values = {
        title: SAMPLE_NAME,
        date: new Date().toLocaleDateString('de-DE'),
        participants: speakersOf(SAMPLE_SEGMENTS),
        duration: `${Math.floor(SAMPLE_DURATION / 60)} Min.`,
      };
      return summaryOf(template, values, sampleWritten);
    },

    async deleteJob(id) {
      jobs.delete(id);
      voiceColors.delete(id);
      answers.delete(id);
    },
  };
}
