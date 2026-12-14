import axios from 'axios';
import { API_BASE_URL } from '../../api';
import {
  DEFAULT_MAX_FILE_BYTES,
  type Job,
  type JobCreate,
  type JobCreated,
  type Summary,
  type Template,
  type TemplateInput,
  type Transcript,
  type TranscriptionApi,
  type TranscriptionConfig,
  type TranscriptPatch,
} from './types';

/*
 * The transcription's routes (draft contract, Atlas#266). The browser's session goes with every
 * call the way the other views' do; the upload is one `PUT` of the whole file with `Content-Length`
 * as announced.
 */

const BASE = `${API_BASE_URL}/api/transcription`;

async function fetchConfig(signal?: AbortSignal): Promise<TranscriptionConfig> {
  const res = await axios.get<Partial<TranscriptionConfig> & { enabled: boolean }>(`${BASE}/config`, { signal });
  const limits = res.data.limits;
  return {
    enabled: res.data.enabled === true,
    // Offered unless the server says otherwise.
    llmCorrection: res.data.llmCorrection ?? true,
    // The contract has no speaker analysis yet: off unless the server offers it.
    speakerAnalysis: res.data.speakerAnalysis ?? false,
    // A server that leaves a limit out falls back on the contract's numbers.
    limits: {
      maxFileBytes: limits?.maxFileBytes ?? DEFAULT_MAX_FILE_BYTES,
      maxActiveJobs: limits?.maxActiveJobs ?? 3,
      maxDurationSeconds: limits?.maxDurationSeconds ?? null,
    },
  };
}

async function listJobs(signal?: AbortSignal): Promise<Job[]> {
  const res = await axios.get<{ jobs?: Job[] }>(`${BASE}/jobs`, { signal });
  return res.data.jobs ?? [];
}

async function createJob(input: JobCreate, signal?: AbortSignal): Promise<JobCreated> {
  const res = await axios.post<JobCreated>(`${BASE}/jobs`, input, { signal });
  return res.data;
}

async function uploadFile(
  target: { url: string; method: 'PUT'; headers: Record<string, string> },
  file: File,
  onProgress: (fraction: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  await axios.request({
    url: target.url,
    method: target.method,
    headers: { ...target.headers, 'Content-Type': file.type || 'application/octet-stream' },
    data: file,
    signal,
    // Without a limit the default would cut a big file off.
    maxBodyLength: Infinity,
    maxContentLength: Infinity,
    onUploadProgress: (event) => {
      if (event.total) onProgress(event.loaded / event.total);
    },
  });
}

async function fetchJob(id: string, signal?: AbortSignal): Promise<Job> {
  const res = await axios.get<Job>(`${BASE}/jobs/${encodeURIComponent(id)}`, { signal });
  return res.data;
}

async function fetchTranscript(id: string, signal?: AbortSignal): Promise<Transcript> {
  const res = await axios.get<Transcript>(`${BASE}/transcripts/${encodeURIComponent(id)}`, { signal });
  return res.data;
}

async function deleteTranscript(id: string): Promise<void> {
  await axios.delete(`${BASE}/transcripts/${encodeURIComponent(id)}`);
}

async function updateTranscript(id: string, patch: TranscriptPatch): Promise<void> {
  await axios.patch(`${BASE}/transcripts/${encodeURIComponent(id)}`, patch);
}

async function fetchAudio(id: string, signal?: AbortSignal): Promise<Blob> {
  // Through axios, so the session's header goes with it: an `<audio src>` would send none.
  const res = await axios.get<Blob>(`${BASE}/jobs/${encodeURIComponent(id)}/audio/file`, {
    responseType: 'blob',
    signal,
  });
  return res.data;
}

async function listTemplates(signal?: AbortSignal): Promise<Template[]> {
  const res = await axios.get<{ templates?: Template[] }>(`${BASE}/templates`, { signal });
  return res.data.templates ?? [];
}

async function deleteTemplate(id: string): Promise<void> {
  await axios.delete(`${BASE}/templates/${encodeURIComponent(id)}`);
}

async function createTemplate(input: TemplateInput, signal?: AbortSignal): Promise<Template> {
  const res = await axios.post<{ template: Template }>(`${BASE}/templates`, input, { signal });
  return res.data.template;
}

async function updateTemplate(id: string, input: TemplateInput, signal?: AbortSignal): Promise<Template> {
  const res = await axios.put<{ template: Template }>(`${BASE}/templates/${encodeURIComponent(id)}`, input, { signal });
  return res.data.template;
}

async function createSummary(transcriptId: string, templateId: string, signal?: AbortSignal): Promise<Summary> {
  // A model writes it from the whole transcript: this takes a while, and the answer is the finished summary.
  const res = await axios.post<{ summary: Summary }>(
    `${BASE}/transcripts/${encodeURIComponent(transcriptId)}/summary`,
    { templateId },
    { signal },
  );
  return res.data.summary;
}

async function deleteJob(id: string): Promise<void> {
  await axios.delete(`${BASE}/jobs/${encodeURIComponent(id)}`);
}

export const transcriptionApi: TranscriptionApi = {
  fetchConfig,
  listJobs,
  createJob,
  uploadFile,
  fetchJob,
  fetchTranscript,
  deleteTranscript,
  updateTranscript,
  fetchAudio,
  listTemplates,
  deleteTemplate,
  createTemplate,
  updateTemplate,
  createSummary,
  deleteJob,
};
