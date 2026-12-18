import { fakeAudio } from './fakeAudio';
import { FAKE_TEMPLATES } from './fakeTemplates';
import { FAKE_DURATION_SECONDS, FAKE_RESULT } from './fakeResult';
import { TEMPLATE_BLOCKS_MAX, TEMPLATE_NAME_MAX } from './templateDraft';
import { blockMarkdown } from './templateStructure';
import {
  DEFAULT_MAX_FILE_BYTES,
  type Job,
  type JobCreate,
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

export interface FakeApiOptions {
  /** The switch the config reports. */
  enabled?: boolean;
  /** Whether the AI optimisation is offered. */
  llmCorrection?: boolean;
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
  const jobs = new Map<string, Job>((options.jobs ?? []).map((job) => [job.id, job]));
  const answers = new Map<string, number>();
  let counter = 0;
  let templateCounter = 0;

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

    async createJob(input: JobCreate) {
      counter += 1;
      const now = new Date().toISOString();
      const job: Job = {
        id: `fake-job-${counter}`,
        groupId: input.groupId,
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
      if (job.status === 'completed') return { ...job, result: job.result ?? FAKE_RESULT };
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
      return touch(job, { status: 'completed', progress: { percent: 100 }, duration: FAKE_DURATION_SECONDS });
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

    async createSummary(jobId, templateId, signal) {
      const job = jobs.get(jobId);
      const template = templates.get(templateId);
      if (!job || !template) throw new FakeHttpError(404, 'not_found');
      await wait(summaryMs, signal);
      if (templateId === options.failingTemplateId) throw new FakeHttpError(502, 'module_unavailable');
      const title = job.filename.replace(/\.[^.]+$/, '');
      const values = {
        title,
        date: new Date(job.createdAt).toLocaleDateString('de-DE'),
        participants: [...new Set(FAKE_RESULT.segments.flatMap((segment) => (segment.speaker ? [segment.speaker] : [])))].join(', '),
        duration: `${Math.floor((job.duration ?? FAKE_DURATION_SECONDS) / 60)} Min.`,
      };
      // What the model would write: the instruction taken up, so a story shows each section.
      const written = (instruction: string): string => `- ${instruction.replace(/\.$/, '')}: hier steht, was das Modell dazu im Gespräch gefunden hat.\n- Es ging um die **Evaluation**, die Freitexte und das Budget.`;
      const markdown = template.structure.map((block) => blockMarkdown(block, values, written)).join('\n\n');
      return { markdown, templateId, generatedAt: new Date().toISOString() };
    },

    async deleteJob(id) {
      jobs.delete(id);
      answers.delete(id);
    },
  };
}
