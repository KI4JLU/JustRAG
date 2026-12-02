import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TranscriptionResultView } from './TranscriptionResultView';
import { resetTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { createFakeApi, type FakeApiOptions } from '../components/transcription/fakeApi';
import type { Job, TranscriptionApi } from '../components/transcription/types';

vi.mock('../api', () => ({ API_BASE_URL: '' }));
// The shell is the subject of its own tests; here the page is.
vi.mock('../components/shell/AppChrome', () => ({
  AppChrome: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
const themeMock = { t: (k: string) => k, language: 'en' as const };
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toastMock = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
vi.mock('../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const showConfirm = vi.fn(async () => true);
vi.mock('../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm }) }));
const onViewTranscription = vi.fn();
vi.mock('../contexts/AppNavContext', () => ({ useAppNav: () => ({ onViewTranscription }) }));
vi.mock('../hooks/useReducedMotion', () => ({ useReducedMotion: () => false }));
const copyToClipboard = vi.fn<(text: string) => Promise<boolean>>(async () => true);
vi.mock('../utils/clipboard', () => ({ copyToClipboard: (text: string) => copyToClipboard(text) }));

/*
 * One completed transcription. ORACLE: the draft contract (Atlas#266) and the Campus requirements
 * T-24 and T-25: the text is shown as speaker blocks (consecutive segments of a speaker; speech
 * without a voice after a pause of more than 3 seconds is a speaker of its own), the block the
 * player is in is marked, a block plays from its start and can be copied. The blocks below are those
 * of the fake server's result, written out by hand from `fakeResult.ts`.
 */

const COMPLETED: Job = {
  id: 'job-1',
  filename: 'Sitzung.mp3',
  size: 3 * 1024 * 1024,
  mimeType: 'audio/mpeg',
  duration: 94,
  status: 'completed',
  progress: { percent: 100 },
  error: null,
  createdAt: '2026-12-01T10:00:00Z',
  updatedAt: '2026-12-01T10:05:00Z',
  expiresAt: null,
};

const play = vi.fn(async () => {});
const pause = vi.fn();

beforeEach(() => {
  vi.clearAllMocks();
  resetTranscriptionConfig();
  // jsdom has no media stack and no canvas: the player's controls are what is under test.
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockImplementation(play);
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(pause);
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => {});
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
  URL.createObjectURL = vi.fn(() => 'blob:story');
  URL.revokeObjectURL = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
});

function renderResult(options: FakeApiOptions = {}, jobId = 'job-1', apiOverride?: Partial<TranscriptionApi>) {
  const api = { ...createFakeApi({ jobs: [COMPLETED], ...options }), ...apiOverride };
  const view = render(<TranscriptionResultView jobId={jobId} api={api} />);
  return { ...view, api };
}

const blocks = () => within(screen.getByRole('list', { name: 'transcriptionTranscriptLabel' })).getAllByRole('listitem');

describe('TranscriptionResultView', () => {
  it('shows the text as speaker blocks, in the order of speaking', async () => {
    renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    // Frau Becker, Herr Aydin, Frau Becker, a stretch without a voice, Herr Aydin, Frau Becker.
    expect(blocks()).toHaveLength(6);
    expect(within(blocks()[0]!).getByText('Frau Becker')).toBeInTheDocument();
    expect(within(blocks()[0]!).getByText(/^Guten Morgen und herzlich willkommen/)).toBeInTheDocument();
    // Two segments of one speaker are one block, joined.
    expect(within(blocks()[0]!).getByText(/willkommen zur heutigen Sitzung\. Wir haben drei Punkte/)).toBeInTheDocument();
    expect(within(blocks()[1]!).getByText('Herr Aydin')).toBeInTheDocument();
    // Without a voice: the localised "Unbekannt n" (the stub shows the key).
    expect(within(blocks()[3]!).getByText('transcriptionUnknownSpeaker')).toBeInTheDocument();
    expect(within(blocks()[3]!).getByText('[00:00:48]')).toBeInTheDocument();
  });

  it('heads the result with the file name and the language of the recording', async () => {
    renderResult();
    expect(await screen.findByRole('heading', { level: 2, name: 'Sitzung.mp3' })).toBeInTheDocument();
    // The fake server's result says German.
    expect(screen.getByText('DE')).toBeInTheDocument();
  });

  it('saves the text as a file, a paragraph per block', async () => {
    const written: Blob[] = [];
    URL.createObjectURL = vi.fn((blob: Blob | MediaSource) => {
      written.push(blob as Blob);
      return 'blob:text';
    });
    const names: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download);
    });
    renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionSaveText' }));

    expect(names).toEqual(['Sitzung.txt']);
    const text = await new Promise<string>((resolve) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result));
      reader.readAsText(written[written.length - 1]!);
    });
    // ORACLE: the blocks of the fake server's result, written out by hand.
    const paragraphs = text.trimEnd().split('\n\n');
    expect(paragraphs).toHaveLength(6);
    expect(paragraphs[0]).toBe(
      '[00:00:00] Frau Becker: Guten Morgen und herzlich willkommen zur heutigen Sitzung. Wir haben drei Punkte auf der Tagesordnung.',
    );
    expect(paragraphs[3]).toBe(
      '[00:00:48] transcriptionUnknownSpeaker: Eine Frage zur Auswertung der Freitexte. Werden die auch ausgewertet?',
    );
  });

  it('names the player after the file and goes back to the queue', async () => {
    renderResult();
    expect(await screen.findByRole('slider', { name: 'transcriptionPlayerSeek' })).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionResultBack' }));
    expect(onViewTranscription).toHaveBeenCalledTimes(1);
  });

  it('marks the block the player is in', async () => {
    const { container } = renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await waitFor(() => expect(container.querySelector('audio')).not.toBeNull());
    const audio = container.querySelector('audio')!;
    audio.currentTime = 20;
    fireEvent.timeUpdate(audio);
    // 20 s is in Herr Aydin's first block (15 to 36).
    expect(blocks()[1]).toHaveAttribute('aria-current', 'true');
    expect(blocks()[0]).not.toHaveAttribute('aria-current');
    audio.currentTime = 40;
    fireEvent.timeUpdate(audio);
    expect(blocks()[2]).toHaveAttribute('aria-current', 'true');
    expect(blocks()[1]).not.toHaveAttribute('aria-current');
  });

  it('plays from a block and offers to pause the block that plays', async () => {
    const { container } = renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await waitFor(() => expect(container.querySelector('audio')).not.toBeNull());
    const audio = container.querySelector('audio')!;
    // The play button of the second block.
    await userEvent.click(within(blocks()[1]!).getByRole('button', { name: 'transcriptionPlayBlock' }));
    expect(play).toHaveBeenCalledTimes(1);

    // The audio starts: the block it is in shows pause.
    audio.currentTime = 20;
    fireEvent.timeUpdate(audio);
    fireEvent.play(audio);
    await userEvent.click(within(blocks()[1]!).getByRole('button', { name: 'transcriptionPauseBlock' }));
    expect(pause).toHaveBeenCalled();
  });

  it('copies a block with its speaker and says so', async () => {
    renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await userEvent.click(within(blocks()[1]!).getByRole('button', { name: 'transcriptionCopyBlock' }));
    expect(copyToClipboard).toHaveBeenCalledWith(
      'Herr Aydin: Danke. Ich würde gern mit dem Bericht zur Evaluation beginnen. Die Rücklaufquote lag bei 62 Prozent, das ist mehr als im letzten Semester.',
    );
    await waitFor(() => expect(toastMock.success).toHaveBeenCalledWith('transcriptionCopied'));
  });

  it('says so when copying is not possible', async () => {
    copyToClipboard.mockResolvedValueOnce(false);
    renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await userEvent.click(within(blocks()[0]!).getByRole('button', { name: 'transcriptionCopyBlock' }));
    await waitFor(() => expect(toastMock.error).toHaveBeenCalledWith('transcriptionCopyFailed'));
  });

  it('shows the text without the audio when it cannot be loaded, and says so', async () => {
    renderResult({}, 'job-1', { fetchAudio: vi.fn().mockRejectedValue(new Error('down')) });
    expect(await screen.findByText('transcriptionAudioFailed')).toBeInTheDocument();
    expect(blocks()).toHaveLength(6);
    // Nothing to play: the block's buttons are off.
    expect(within(blocks()[0]!).getByRole('button', { name: 'transcriptionPlayBlock' })).toBeDisabled();
  });

  it('says when the transcription is not finished, and when it is gone', async () => {
    const running: Job = { ...COMPLETED, id: 'job-2', status: 'transcribing', progress: { percent: 30 } };
    const { unmount } = renderResult({ jobs: [running] }, 'job-2');
    expect(await screen.findByText('transcriptionResultNotReady')).toBeInTheDocument();
    unmount();

    resetTranscriptionConfig();
    renderResult({}, 'unknown-job');
    expect(await screen.findByText('transcriptionResultNotFound')).toBeInTheDocument();
  });

  it('offers to load again after an error', async () => {
    const real = createFakeApi({ jobs: [COMPLETED] });
    const failure = Object.assign(new Error('500'), { isAxiosError: true, response: { status: 500, data: {} } });
    // The first answer fails, the next ones are the server's.
    const fetchJob = vi.fn(real.fetchJob).mockRejectedValueOnce(failure);
    renderResult({}, 'job-1', { fetchJob });
    expect(await screen.findByText('transcriptionResultFailed')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionResultReload' }));
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    expect(fetchJob).toHaveBeenCalledTimes(2);
  });

  it('says so when transcription is switched off', async () => {
    renderResult({ enabled: false });
    expect(await screen.findByText('transcriptionDisabled')).toBeInTheDocument();
  });
});

describe('TranscriptionResultView: the Export tab', () => {
  const readBlob = (blob: Blob): Promise<string> =>
    new Promise((resolve) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result));
      reader.readAsText(blob);
    });

  /** Collects what is downloaded: the file's name, its type and its text. */
  function captureDownloads() {
    const blobs: Blob[] = [];
    const names: string[] = [];
    URL.createObjectURL = vi.fn((blob: Blob | MediaSource) => {
      blobs.push(blob as Blob);
      return 'blob:export';
    });
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download);
    });
    return { blobs, names };
  }

  async function openExport() {
    const view = renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTabExport' }));
    return view;
  }

  it('switches to the export and back, and the preview keeps its audio', async () => {
    const { container } = await openExport();
    const audio = container.querySelector('audio');
    expect(audio).not.toBeNull();
    // The preview is out of sight (and out of the tree of roles), the export is shown.
    expect(screen.queryByRole('list', { name: 'transcriptionTranscriptLabel' })).toBeNull();
    expect(screen.getByRole('button', { name: 'transcriptionExportDownload' })).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTabPreview' }));
    expect(screen.getByRole('list', { name: 'transcriptionTranscriptLabel' })).toBeInTheDocument();
    // The same audio element: playing was not cut off.
    expect(container.querySelector('audio')).toBe(audio);
  });

  /** Opens the format menu of the download button and picks a format. */
  async function pickFormat(label: string) {
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportChooseFormat' }));
    await userEvent.click(await screen.findByRole('menuitemradio', { name: label }));
  }

  /** Chooses a document in the list of the tab (the summary starts it). */
  const choose = (name: RegExp) => userEvent.click(screen.getByRole('button', { name }));

  it('starts with the full text as Word, the preview being the record it is made from', async () => {
    const downloads = captureDownloads();
    await openExport();
    await choose(/transcriptionExportFull/);
    const preview = screen.getByLabelText('transcriptionExportPreview');
    // A line with the time and the speaker, the text under it.
    expect(preview.textContent).toMatch(/^\[00:00:00\] Frau Becker:\nGuten Morgen und herzlich willkommen/);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.docx']));
    expect(downloads.blobs.at(-1)?.type).toBe('application/vnd.openxmlformats-officedocument.wordprocessingml.document');
  });

  it('saves the full text as PDF, Markdown or plain text, as chosen on the button', async () => {
    const downloads = captureDownloads();
    await openExport();
    await choose(/transcriptionExportFull/);

    await pickFormat('PDF');
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.pdf']));
    expect(downloads.blobs.at(-1)?.type).toBe('application/pdf');

    await pickFormat('Markdown');
    const preview = screen.getByLabelText('transcriptionExportPreview');
    expect(preview.textContent).toMatch(/^# Sitzung\n\n\*\*Frau Becker\*\* \[00:00:00\]\n\nGuten Morgen/);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.pdf', 'Sitzung.md']));

    await pickFormat('TXT');
    expect(preview.textContent).toMatch(/^\[00:00:00\] Frau Becker: Guten Morgen/);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.pdf', 'Sitzung.md', 'Sitzung.txt']));
    expect(await readBlob(downloads.blobs.at(-1)!)).toBe(preview.textContent);
  });

  it('makes subtitles in SRT from the segments, and in WebVTT when chosen', async () => {
    const downloads = captureDownloads();
    await openExport();
    await userEvent.click(screen.getByRole('button', { name: /transcriptionExportSubtitles/ }));
    const preview = screen.getByLabelText('transcriptionExportPreview');
    // ORACLE: the first segment of the fake server's result, 0 to 7.5 s.
    expect(preview.textContent).toMatch(
      /^1\n00:00:00,000 --> 00:00:07,500\nFrau Becker: Guten Morgen und herzlich willkommen zur heutigen Sitzung\.\n\n2\n00:00:07,500 --> 00:00:15,000/,
    );
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.srt']));
    expect(downloads.blobs.at(-1)?.type).toBe('application/x-subrip;charset=utf-8');

    await pickFormat('WebVTT');
    expect(preview.textContent).toMatch(/^WEBVTT\n\n00:00:00\.000 --> 00:00:07\.500/);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.srt', 'Sitzung.vtt']));
  });

  it('offers the raw data as JSON only, with the file, its language and the segments', async () => {
    const downloads = captureDownloads();
    await openExport();
    await userEvent.click(screen.getByRole('button', { name: /transcriptionExportRaw/ }));
    // One format: nothing to choose.
    expect(screen.queryByRole('button', { name: 'transcriptionExportChooseFormat' })).toBeNull();
    const data = JSON.parse(screen.getByLabelText('transcriptionExportPreview').textContent ?? '') as {
      filename: string;
      language: string;
      duration: number;
      segments: unknown[];
    };
    expect(data).toMatchObject({ filename: 'Sitzung.mp3', language: 'de', duration: 94 });
    expect(data.segments).toHaveLength(10);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.json']));
  });

  it('copies what the preview shows and says so', async () => {
    await openExport();
    await choose(/transcriptionExportFull/);
    const text = screen.getByLabelText('transcriptionExportPreview').textContent;
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportCopy' }));
    expect(copyToClipboard).toHaveBeenCalledWith(text);
    await waitFor(() => expect(toastMock.success).toHaveBeenCalledWith('transcriptionCopied'));
  });
});

/** Collects what is downloaded: the file's name and its blob. */
function captureSummaryDownloads() {
  const blobs: Blob[] = [];
  const names: string[] = [];
  URL.createObjectURL = vi.fn((blob: Blob | MediaSource) => {
    blobs.push(blob as Blob);
    return 'blob:summary';
  });
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    names.push(this.download);
  });
  return { blobs, names };
}

/** jsdom's own `localStorage` is not there under this runner: an in-memory one. */
class MemoryStorage implements Storage {
  private data = new Map<string, string>();
  get length() {
    return this.data.size;
  }
  clear() {
    this.data.clear();
  }
  getItem(key: string) {
    return this.data.get(key) ?? null;
  }
  key(index: number) {
    return Array.from(this.data.keys())[index] ?? null;
  }
  removeItem(key: string) {
    this.data.delete(key);
  }
  setItem(key: string, value: string) {
    this.data.set(key, value);
  }
}

describe('TranscriptionResultView: the summary', () => {
  async function openSummary(options: FakeApiOptions = {}) {
    // A summary takes a moment on the fake server; here a few milliseconds.
    const view = renderResult({ summaryMs: 5, ...options });
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTabExport' }));
    return view;
  }

  const create = () => userEvent.click(screen.getByRole('button', { name: 'transcriptionSummaryCreate' }));

  beforeEach(() => {
    vi.stubGlobal('localStorage', new MemoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('starts the tab: the standard template, nothing written yet, and nothing to download', async () => {
    await openSummary();
    expect(await screen.findByText('Standard-Protokoll')).toBeInTheDocument();
    expect(screen.getByText('transcriptionSummaryEmptyTitle')).toBeInTheDocument();
    expect(screen.getByText('transcriptionSummaryNotCreated')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionExportDownload' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'transcriptionExportCopy' })).toBeDisabled();
    // The summary is the chosen document.
    expect(screen.getByRole('button', { name: /transcriptionExportSummary/ })).toHaveAttribute('aria-pressed', 'true');
  });

  it('shows the sections a template will write, and remembers the choice', async () => {
    await openSummary();
    await userEvent.click(await screen.findByRole('button', { name: /Standard-Protokoll/ }));
    await userEvent.click(await screen.findByRole('button', { name: /Mein Interview-Format/ }));

    // ORACLE: the headings of the template's sections (components/transcription/fakeTemplates.ts).
    expect(await screen.findByText('Wichtigste Entscheidungen')).toBeInTheDocument();
    expect(screen.getByText('Offene Aufgaben')).toBeInTheDocument();
    expect(screen.getByText('transcriptionSummaryWillContain')).toBeInTheDocument();
    expect(window.localStorage.getItem('transcriptionTemplate')).toBe('mein-interview-format');
  });

  it('writes the summary, shows it formatted, and then offers to download and copy it', async () => {
    const downloads = captureSummaryDownloads();
    await openSummary();
    await create();
    // The Markdown of the fake summary: a bold word becomes a <strong>.
    expect(await screen.findByText('Evaluation', { selector: 'strong' })).toBeInTheDocument();
    expect(screen.queryByText('transcriptionSummaryNotCreated')).toBeNull();
    expect(screen.getByRole('button', { name: 'transcriptionSummaryRecreate' })).toBeEnabled();

    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.docx']));
    expect(downloads.blobs.at(-1)?.type).toBe('application/vnd.openxmlformats-officedocument.wordprocessingml.document');

    // The copy is the text it reads as: without the Markdown signs.
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportCopy' }));
    expect(copyToClipboard).toHaveBeenCalledTimes(1);
    const copied = String(copyToClipboard.mock.calls[0]?.[0]);
    expect(copied).toContain('Es ging um die Evaluation, die Freitexte und das Budget.');
    expect(copied).not.toContain('**');
  });

  it('keeps the summary when the tab changes', async () => {
    await openSummary();
    await create();
    await screen.findByText('Evaluation', { selector: 'strong' });
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTabPreview' }));
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTabExport' }));
    expect(screen.getByText('Evaluation', { selector: 'strong' })).toBeInTheDocument();
  });

  it('says so when the summary cannot be written, and offers to try again', async () => {
    await openSummary({ failingTemplateId: 'legacy' });
    await create();
    expect(await screen.findByText('transcriptionSummaryFailed')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionSummaryCreate' })).toBeEnabled();
  });

  it('deletes a template of the user’s own after a question, and offers none for a built-in one', async () => {
    await openSummary();
    await userEvent.click(await screen.findByRole('button', { name: /Standard-Protokoll/ }));
    await screen.findByRole('button', { name: /Vorlesung kurz/ });
    // Only the user's own template has a trash.
    expect(screen.getAllByRole('button', { name: 'transcriptionTemplateDelete' })).toHaveLength(1);

    showConfirm.mockResolvedValueOnce(false);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateDelete' }));
    expect(screen.getByRole('button', { name: /Vorlesung kurz/ })).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateDelete' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: /Vorlesung kurz/ })).toBeNull());
    expect(showConfirm).toHaveBeenLastCalledWith('transcriptionTemplateDeleteConfirm', 'transcriptionTemplateDeleteTitle', {
      tone: 'destructive',
      confirmLabel: 'transcriptionDelete',
    });
  });
});

// The player is the design system's; these only keep the calls honest.
describe('TranscriptionResultView and the audio', () => {
  it('asks for the audio of the job that is shown', async () => {
    const fetchAudio = vi.fn(async () => new Blob(['x'], { type: 'audio/wav' }));
    renderResult({}, 'job-1', { fetchAudio });
    await act(async () => {
      await Promise.resolve();
    });
    await waitFor(() => expect(fetchAudio).toHaveBeenCalledWith('job-1', expect.anything()));
  });
});
