import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TranscriptionResultView } from './TranscriptionResultView';
import { resetTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { createFakeApi, type FakeApiOptions } from '../components/transcription/fakeApi';
import { FAKE_RESULT } from '../components/transcription/fakeResult';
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
// A view tab navigates (its URL); here the page is drawn again with that view, as the router would.
let showTab: (tab: 'preview' | 'edit' | 'export') => void = () => undefined;
const onOpenTranscriptionResult = vi.fn((_id: string, tab: 'preview' | 'edit' | 'export' = 'preview') => showTab(tab));
vi.mock('../contexts/AppNavContext', () => ({ useAppNav: () => ({ onViewTranscription, onOpenTranscriptionResult }) }));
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

function renderResult(
  options: FakeApiOptions = {},
  transcriptId = 'job-1',
  apiOverride?: Partial<TranscriptionApi>,
  tab: 'preview' | 'export' = 'preview',
) {
  const api = { ...createFakeApi({ jobs: [COMPLETED], ...options }), ...apiOverride };
  const view = render(<TranscriptionResultView transcriptId={transcriptId} api={api} tab={tab} />);
  showTab = (next) => view.rerender(<TranscriptionResultView transcriptId={transcriptId} api={api} tab={next === 'export' ? 'export' : 'preview'} />);
  return { ...view, api };
}

const blocks = () => within(screen.getByRole('list', { name: 'transcriptionTranscriptLabel' })).getAllByRole('listitem');

describe('TranscriptionResultView: the views', () => {
  // ORACLE: the Atlas proposal's four views on a transcript's page; „Bearbeiten" stays off until the editor exists.
  it('shows the open view chosen, leads „Aufnahme" back to the recording page and keeps „Bearbeiten" off', async () => {
    renderResult({}, 'job-1', undefined, 'export');
    const list = await screen.findByRole('tablist', { name: 'transcriptionViews' });
    expect(within(list).getByRole('tab', { name: 'transcriptionViewExport' })).toHaveAttribute('aria-selected', 'true');
    expect(within(list).getByRole('tab', { name: 'transcriptionViewEdit' })).toBeDisabled();
    await userEvent.click(within(list).getByRole('tab', { name: 'transcriptionViewRecord' }));
    expect(onViewTranscription).toHaveBeenCalled();
  });
});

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

  // ORACLE: the agreed plan (9.12.2026) — the server keeps the colours picked for the speakers as palette keys
  // (`result.speakerColors`); a speaker without one, or with a key the palette does not know, has its default.
  it('paints each speaker in the colour picked for it, the others in their default', async () => {
    const colored: Job = {
      ...COMPLETED,
      result: { ...FAKE_RESULT, speakerColors: { 'Frau Becker': 'brand', 'Herr Aydin': 'category-10' } },
    };
    renderResult({ jobs: [colored] });
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    const dot = (index: number) => within(blocks()[index]!).getAllByRole('button')[0]!;
    expect(dot(0).style.backgroundColor).toBe('var(--color-speaker-brand)');
    expect(dot(2).style.backgroundColor).toBe('var(--color-speaker-brand)');
    // Herr Aydin is the second speaker: his default; the stretch without a voice, the third.
    expect(dot(1).style.backgroundColor).toBe('var(--color-category-2)');
    expect(dot(3).style.backgroundColor).toBe('var(--color-category-8)');
  });

  it('heads the result with the transcript\'s name (a file without a group: its name), and no badge of the language', async () => {
    renderResult();
    expect(await screen.findByRole('heading', { level: 2, name: 'Sitzung' })).toBeInTheDocument();
    // The fake server's result says German; the page does not show it (the developer's wish, 8.12.2026).
    expect(screen.queryByText('DE')).toBeNull();
  });

  // ORACLE: ki-chat's „Transcript 1" of two recordings (the developer's screenshots, 10.12.2026): one title, the
  // text of both after each other, the second file's times from the start of the first (26:42 + …), one player
  // over both, and a speaker of the same name in both one speaker in one colour.
  it('shows a group of files as one transcript: one title, both texts, the later times shifted, one player', async () => {
    const group = { groupId: 'g1', groupName: 'Transkript 1' };
    const fetchAudio = vi.fn(async () => new Blob(['x'], { type: 'audio/wav' }));
    renderResult(
      { jobs: [{ ...COMPLETED, ...group, groupOrder: 0 }, { ...COMPLETED, ...group, id: 'job-2', filename: 'Teil_2.mp3', groupOrder: 1 }] },
      'g1',
      { fetchAudio },
    );
    expect(await screen.findByRole('heading', { level: 2, name: 'Transkript 1' })).toBeInTheDocument();
    // Six blocks per file; Frau Becker ends the first and starts the second, so they join into one: 11.
    expect(blocks()).toHaveLength(11);
    // The second file's first words join Frau Becker's last block of the first; Herr Aydin starts 15 s into the
    // second file, which starts after the first file's 94 s: 109 s.
    expect(within(blocks()[5]!).getByText(/Guten Morgen/)).toBeInTheDocument();
    expect(within(blocks()[6]!).getByText('[00:01:49]')).toBeInTheDocument();
    // One player over both files: 2 × 94 s.
    const slider = screen.getByRole('slider', { name: 'transcriptionPlayerSeek' });
    await waitFor(() => expect(slider).toHaveAttribute('aria-valuemax', '188'));
    expect(fetchAudio).toHaveBeenCalledTimes(2);
    expect(fetchAudio).toHaveBeenCalledWith('job-1', expect.anything());
    expect(fetchAudio).toHaveBeenCalledWith('job-2', expect.anything());
  });

  it('shows no joined text while a file of the group is not finished', async () => {
    const group = { groupId: 'g1', groupName: 'Transkript 1' };
    renderResult(
      { jobs: [{ ...COMPLETED, ...group }, { ...COMPLETED, ...group, id: 'job-2', status: 'transcribing', groupOrder: 1 }] },
      'g1',
    );
    expect(await screen.findByText('transcriptionResultNotReady')).toBeInTheDocument();
  });

  it('names the player after the file, and leaves the way back to the bar', async () => {
    renderResult();
    expect(await screen.findByRole('slider', { name: 'transcriptionPlayerSeek' })).toBeInTheDocument();
    // The way back is the frame bar's breadcrumb („Transkription / <file>"), not a link on the page.
    expect(screen.queryByRole('button', { name: /backTo/ })).toBeNull();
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
    // The recording reports its length, as a browser does: DS 0.123.0 plays a block only once it has.
    Object.defineProperty(audio, 'duration', { configurable: true, value: COMPLETED.duration });
    fireEvent.loadedMetadata(audio);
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
    // The DS copy button writes to the clipboard itself and confirms in its tooltip and a live region.
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, 'writeText');
    renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await user.click(within(blocks()[1]!).getByRole('button', { name: 'transcriptionCopyBlock' }));
    expect(writeText).toHaveBeenCalledWith(
      'Herr Aydin: Danke. Ich würde gern mit dem Bericht zur Evaluation beginnen. Die Rücklaufquote lag bei 62 Prozent, das ist mehr als im letzten Semester.',
    );
    await waitFor(() =>
      expect(Array.from(document.querySelectorAll('[aria-live="polite"]')).some((node) => node.textContent === 'transcriptionCopied')).toBe(true),
    );
  });

  it('says so when copying is not possible', async () => {
    const user = userEvent.setup();
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValueOnce(new Error('denied'));
    renderResult();
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    await user.click(within(blocks()[0]!).getByRole('button', { name: 'transcriptionCopyBlock' }));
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
    const fetchTranscript = vi.fn(real.fetchTranscript).mockRejectedValueOnce(failure);
    renderResult({}, 'job-1', { fetchTranscript });
    expect(await screen.findByText('transcriptionResultFailed')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionResultReload' }));
    await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
    expect(fetchTranscript).toHaveBeenCalledTimes(2);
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
    await userEvent.click(screen.getByRole('tab', { name: 'transcriptionViewExport' }));
    return view;
  }

  it('switches to the export and back, and the preview keeps its audio', async () => {
    const { container } = await openExport();
    const audio = container.querySelector('audio');
    expect(audio).not.toBeNull();
    // The preview is out of sight (and out of the tree of roles), the export is shown.
    expect(screen.queryByRole('list', { name: 'transcriptionTranscriptLabel' })).toBeNull();
    expect(screen.getByRole('button', { name: 'transcriptionExportDownload' })).toBeInTheDocument();

    await userEvent.click(screen.getByRole('tab', { name: 'transcriptionViewPreview' }));
    expect(screen.getByRole('list', { name: 'transcriptionTranscriptLabel' })).toBeInTheDocument();
    // The same audio element: playing was not cut off.
    expect(container.querySelector('audio')).toBe(audio);
  });

  /** Opens the row of formats above the download button (its chevron) and picks one. */
  async function pickFormat(label: string) {
    const chevron = screen.getByRole('button', { name: 'transcriptionExportChooseFormat' });
    if (chevron.getAttribute('aria-expanded') !== 'true') await userEvent.click(chevron);
    const formats = screen.getByRole('group', { name: 'transcriptionExportChooseFormat' });
    await userEvent.click(within(formats).getByRole('button', { name: label }));
    expect(within(formats).getByRole('button', { name: label })).toHaveAttribute('aria-pressed', 'true');
  }

  /** Chooses a document in the list of the tab (the summary starts it). */
  const choose = (name: RegExp) => userEvent.click(screen.getByRole('button', { name }));

  /** The full text's statements in the preview, as cards (the Atlas proposal). */
  const statements = () => within(screen.getByRole('list', { name: 'transcriptionExportFull' })).getAllByRole('listitem');

  // ORACLE: the Atlas proposal and ki-chat's „Dialog (Standard)“ — a card per statement with the speaker's
  // name and its time over the text; the formatting named on its strip.
  it('starts with the full text as Word, in the default formatting: a card per statement, named and timed', async () => {
    const downloads = captureDownloads();
    await openExport();
    await choose(/transcriptionExportFull/);
    expect(screen.getByRole('button', { name: /transcriptionFormatPreset_dialog/ })).toBeInTheDocument();
    const first = statements()[0]!;
    expect(first).toHaveTextContent('Frau Becker');
    expect(first).toHaveTextContent('[00:00:00]');
    expect(first).toHaveTextContent(/Guten Morgen und herzlich willkommen/);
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
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.pdf', 'Sitzung.md']));
    expect(await readBlob(downloads.blobs.at(-1)!)).toMatch(/^# Sitzung\n\n\*\*Frau Becker\*\* \[00:00:00\]\n\nGuten Morgen/);

    // ki-chat's record: the time and the speaker as a head line, the text under it.
    await pickFormat('TXT');
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.pdf', 'Sitzung.md', 'Sitzung.txt']));
    expect(await readBlob(downloads.blobs.at(-1)!)).toMatch(/^\[00:00:00\] Frau Becker:\nGuten Morgen/);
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

  // ORACLE: the Atlas proposal — „Sprechernamen“ in a strip under the subtitles' preview title, on at first.
  it('writes the subtitles with or without the speakers, as „Sprechernamen“ says', async () => {
    await openExport();
    await userEvent.click(screen.getByRole('button', { name: /transcriptionExportSubtitles/ }));
    const names = screen.getByRole('checkbox', { name: 'transcriptionFormatSpeakers' });
    expect(names).toBeChecked();
    const preview = screen.getByLabelText('transcriptionExportPreview');
    expect(preview.textContent).toContain('Frau Becker: Guten Morgen');
    await userEvent.click(names);
    expect(preview.textContent).not.toContain('Frau Becker:');
    expect(preview.textContent).toMatch(/^1\n00:00:00,000 --> 00:00:07,500\nGuten Morgen/);
  });

  it('offers the raw data as JSON only, with the file, its language and the segments', async () => {
    const downloads = captureDownloads();
    await openExport();
    await userEvent.click(screen.getByRole('button', { name: /transcriptionExportRaw/ }));
    // One format, still shown in the row the chevron opens (the Atlas proposal), chosen.
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportChooseFormat' }));
    const formats = screen.getByRole('group', { name: 'transcriptionExportChooseFormat' });
    expect(within(formats).getAllByRole('button').map((b) => b.textContent)).toEqual(['JSON']);
    expect(within(formats).getByRole('button', { name: 'JSON' })).toHaveAttribute('aria-pressed', 'true');
    const data = JSON.parse(screen.getByLabelText('transcriptionExportPreview').textContent ?? '') as {
      filename: string;
      language: string;
      duration: number;
      segments: unknown[];
    };
    expect(data).toMatchObject({ filename: 'Sitzung', language: 'de', duration: 94 });
    expect(data.segments).toHaveLength(10);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportDownload' }));
    await waitFor(() => expect(downloads.names).toEqual(['Sitzung.json']));
  });

  it('copies the full text as its formatting lays it out, and says so', async () => {
    await openExport();
    await choose(/transcriptionExportFull/);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportCopy' }));
    expect(String(copyToClipboard.mock.calls.at(-1)?.[0])).toMatch(/^\[00:00:00\] Frau Becker:\nGuten Morgen/);
    await waitFor(() => expect(toastMock.success).toHaveBeenCalledWith('transcriptionCopied'));
  });

  describe('the formatting', () => {
    async function adjust(apiOverride?: Partial<TranscriptionApi>) {
      renderResult({}, 'job-1', apiOverride);
      await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
      await userEvent.click(screen.getByRole('tab', { name: 'transcriptionViewExport' }));
      await choose(/transcriptionExportFull/);
      await userEvent.click(screen.getByRole('button', { name: /transcriptionFormatPreset_dialog/ }));
      expect(screen.getByRole('heading', { name: 'transcriptionFormatEditorTitle' })).toBeInTheDocument();
    }
    const back = () => userEvent.click(screen.getByRole('button', { name: 'transcriptionFormatBack' }));
    const copied = async () => {
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionExportCopy' }));
      return String(copyToClipboard.mock.calls.at(-1)?.[0]);
    };

    // ORACLE: ki-chat's presets (ExportManager.js): „Lesefassung“ names without times, „Mit Zeitcodes“ times
    // without names, „Nur Fließtext“ neither; the one in use is marked.
    it('lays the text out by a preset, on screen and in the copy', async () => {
      await adjust();
      expect(screen.getByRole('button', { name: /transcriptionFormatPreset_dialog/, pressed: true })).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: /transcriptionFormatPreset_reading/ }));
      await back();
      expect(screen.getByRole('button', { name: /transcriptionFormatPreset_reading/ })).toBeInTheDocument();
      expect(await copied()).toMatch(/^Frau Becker:\nGuten Morgen/);

      await userEvent.click(screen.getByRole('button', { name: /transcriptionFormatPreset_reading/ }));
      await userEvent.click(screen.getByRole('button', { name: /transcriptionFormatPreset_timecodes/ }));
      await back();
      expect(await copied()).toMatch(/^\[00:00:00\]:\nGuten Morgen/);

      await userEvent.click(screen.getByRole('button', { name: /transcriptionFormatPreset_timecodes/ }));
      await userEvent.click(screen.getByRole('button', { name: /transcriptionFormatPreset_plain/ }));
      await back();
      expect(await copied()).toMatch(/^Guten Morgen/);
    });

    it('anonymises the speakers, groups them, and leaves one out — a custom formatting', async () => {
      await adjust();
      await userEvent.click(screen.getByRole('switch', { name: 'transcriptionFormatAnonymize' }));
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionFormatOrderSpeaker' }));
      await userEvent.click(screen.getByRole('button', { name: 'Herr Aydin', pressed: true }));
      expect(screen.getByRole('button', { name: 'Herr Aydin', pressed: false })).toBeInTheDocument();
      await back();
      expect(screen.getByRole('button', { name: /transcriptionFormatCustom/ })).toBeInTheDocument();
      const text = await copied();
      // Grouped (ki-chat): the speaker over all their statements, each with its own time.
      expect(text).toMatch(/^transcriptionFormatAnonymous:\n\[00:00:00\] Guten Morgen/);
      expect(text).not.toContain('Herr Aydin');
      expect(text).not.toContain('Frau Becker');
    });

    it('saves the formatting as one\u2019s own where the server keeps it, and offers it off elsewhere', async () => {
      await adjust();
      await userEvent.type(screen.getByRole('textbox', { name: 'transcriptionFormatName' }), 'Mein Protokoll');
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionFormatSave' }));
      expect(await screen.findByRole('button', { name: 'Mein Protokoll' })).toBeInTheDocument();
      expect(toastMock.success).toHaveBeenCalledWith('transcriptionFormatSaved');
    });

    it('offers saving one\u2019s own off, and says why, while the server cannot keep it', async () => {
      await adjust({ listFormats: undefined, saveFormat: undefined, deleteFormat: undefined });
      const save = screen.getByRole('button', { name: 'transcriptionFormatSave' });
      expect(save).toBeDisabled();
      expect(save).toHaveAccessibleDescription('transcriptionFormatSaveSoon');
    });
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
    await userEvent.click(screen.getByRole('tab', { name: 'transcriptionViewExport' }));
    return view;
  }

  const create = () => userEvent.click(screen.getByRole('button', { name: 'transcriptionSummaryCreate' }));

  /** The card of a template in the picker: the DS item that holds its name. */
  const templateCard = (name: string): HTMLElement => {
    const card = screen.getByText(name, { selector: 'span' }).closest('[data-slot="item"]');
    if (!(card instanceof HTMLElement)) throw new Error(`no card for ${name}`);
    return card;
  };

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
    await userEvent.click(within(templateCard('Meeting-Protokoll')).getByRole('button', { name: 'transcriptionTemplateUseNamed' }));

    // ORACLE: the headings of the template's sections (components/transcription/fakeTemplates.ts).
    expect(await screen.findByText('Beschlüsse')).toBeInTheDocument();
    expect(screen.getByText('To-dos')).toBeInTheDocument();
    expect(screen.getByText('transcriptionSummaryWillContain')).toBeInTheDocument();
    expect(window.localStorage.getItem('transcriptionTemplate')).toBe('meeting-protocol');
  });

  it('writes the summary, shows it formatted, and then offers to download and copy it', async () => {
    const downloads = captureSummaryDownloads();
    await openSummary();
    await create();
    // The Markdown of the fake summary: a bold word becomes a <strong>.
    // One bold word per section of the standard template (two sections).
    expect(await screen.findAllByText('Evaluation', { selector: 'strong' })).toHaveLength(2);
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

  // ORACLE: the Atlas proposal's ↻ at the end of the preview's title — off until there is a summary,
  // then „Zusammenfassung neu generieren" after a question naming its template; „Abbrechen" keeps it.
  it('writes a finished summary again from the preview title, after a question', async () => {
    // Long enough to see the button off while the summary is written again.
    await openSummary({ summaryMs: 150 });
    const refresh = await screen.findByRole('button', { name: 'transcriptionPreviewRefresh' });
    expect(refresh).toBeDisabled();
    await create();
    await screen.findAllByText('Evaluation', { selector: 'strong' });
    const regenerate = screen.getByRole('button', { name: 'transcriptionSummaryRegenerate' });
    expect(regenerate).toBeEnabled();

    showConfirm.mockResolvedValueOnce(false);
    await userEvent.click(regenerate);
    expect(showConfirm).toHaveBeenLastCalledWith(
      'transcriptionSummaryRegenerateConfirm',
      'transcriptionSummaryRegenerateTitle',
      { tone: 'destructive', confirmLabel: 'transcriptionSummaryRegenerateAction' },
    );
    expect(screen.getAllByText('Evaluation', { selector: 'strong' })).toHaveLength(2);
    expect(screen.queryByText('transcriptionSummaryWorking')).toBeNull();

    showConfirm.mockResolvedValueOnce(true);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionSummaryRegenerate' }));
    // While it is written again the button is off, then the new summary stands there.
    await waitFor(() => expect(screen.getByRole('button', { name: 'transcriptionPreviewRefresh' })).toBeDisabled());
    expect(await screen.findByRole('button', { name: 'transcriptionSummaryRegenerate' })).toBeEnabled();
  });

  it('keeps the summary when the tab changes', async () => {
    await openSummary();
    await create();
    await screen.findAllByText('Evaluation', { selector: 'strong' });
    await userEvent.click(screen.getByRole('tab', { name: 'transcriptionViewPreview' }));
    await userEvent.click(screen.getByRole('tab', { name: 'transcriptionViewExport' }));
    expect(screen.getAllByText('Evaluation', { selector: 'strong' })).toHaveLength(2);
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
    await screen.findByText('Mein Sitzungsprotokoll');
    // Only the user's own template has a trash.
    expect(screen.getAllByRole('button', { name: 'transcriptionTemplateDelete' })).toHaveLength(1);

    showConfirm.mockResolvedValueOnce(false);
    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateDelete' }));
    expect(screen.getByText('Mein Sitzungsprotokoll')).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateDelete' }));
    await waitFor(() => expect(screen.queryByText('Mein Sitzungsprotokoll')).toBeNull());
    expect(showConfirm).toHaveBeenLastCalledWith('transcriptionTemplateDeleteConfirm', 'transcriptionTemplateDeleteTitle', {
      tone: 'destructive',
      confirmLabel: 'transcriptionDelete',
    });
  });

  describe('the template picker (Ändern)', () => {
    const change = async () => userEvent.click(await screen.findByRole('button', { name: /Standard-Protokoll/ }));

    it('takes the place of the preview: the arrow back, the title, the own templates and the library', async () => {
      await openSummary();
      await change();
      expect(screen.getByRole('heading', { name: 'transcriptionTemplateDialogTitle' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'transcriptionTemplateBack' })).toBeInTheDocument();
      expect(screen.getByText('transcriptionTemplateOwn')).toBeInTheDocument();
      expect(screen.getByText('transcriptionTemplateLibrary')).toBeInTheDocument();
      // The download bar belongs to the preview: not while a template is chosen.
      expect(screen.queryByText('transcriptionExportDownloadAs')).toBeNull();
      // The list of what to export stays.
      expect(screen.getByRole('button', { name: /transcriptionExportFull/ })).toBeInTheDocument();
    });

    it('describes a template by the sections it writes, and marks the one in use', async () => {
      await openSummary();
      await change();
      // ORACLE: components/transcription/fakeTemplates.ts
      expect(within(templateCard('Fokusgruppe')).getByText('Diskussion · Moderation · Kernthemen')).toBeInTheDocument();
      expect(within(templateCard('Standard-Protokoll')).getByText('Zusammenfassung · To-dos')).toBeInTheDocument();
      // The standard template is the one in use (and only that card says so).
      expect(within(templateCard('Standard-Protokoll')).getByText('transcriptionTemplateActive')).toBeInTheDocument();
      expect(screen.getAllByText('transcriptionTemplateActive')).toHaveLength(1);
    });

    it('goes back without a change by the arrow, and by choosing another document', async () => {
      await openSummary();
      await change();
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateBack' }));
      expect(screen.getByText('transcriptionSummaryEmptyTitle')).toBeInTheDocument();
      expect(window.localStorage.getItem('transcriptionTemplate')).toBeNull();

      await change();
      await userEvent.click(screen.getByRole('button', { name: /transcriptionExportFull/ }));
      await userEvent.click(screen.getByRole('button', { name: /transcriptionExportSummary/ }));
      expect(screen.getByText('transcriptionSummaryEmptyTitle')).toBeInTheDocument();
      expect(screen.queryByRole('heading', { name: 'transcriptionTemplateDialogTitle' })).toBeNull();
    });

    it('searches the names, descriptions and sections, and says when nothing matches', async () => {
      await openSummary();
      await change();
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateSearch' }));
      const field = screen.getByRole('searchbox', { name: 'transcriptionTemplateSearch' });
      expect(field).toHaveFocus();
      // A section heading finds the template that has it.
      await userEvent.type(field, 'zitate');
      expect(screen.getByText('Interview')).toBeInTheDocument();
      expect(screen.queryByText('Fokusgruppe')).toBeNull();
      await userEvent.clear(field);
      await userEvent.type(field, 'gibt-es-nicht');
      expect(screen.getByText('transcriptionTemplateNoMatch')).toBeInTheDocument();
      // Escape closes the search and shows the whole list again.
      await userEvent.keyboard('{Escape}');
      expect(screen.queryByRole('searchbox')).toBeNull();
      expect(screen.getByText('Fokusgruppe')).toBeInTheDocument();
    });

    it('offers the tile for a new template and „Anpassen“ on every card', async () => {
      await openSummary();
      await change();
      expect(screen.getByText('transcriptionTemplateNew').closest('button')).toBeEnabled();
      expect(within(templateCard('Interview')).getByRole('button', { name: 'transcriptionTemplateAdaptNamed' })).toBeEnabled();
    });
  });

  describe('the template editor', () => {
    const change = () => userEvent.click(screen.getByText('transcriptionTemplateChange'));
    const save = () => userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateSave' }));
    const nameField = () => screen.getByRole('textbox', { name: 'transcriptionTemplateNameLabel' });
    /** The editor's blocks, in order. */
    const blockItems = () => within(screen.getByRole('list', { name: 'transcriptionTemplateBlocks' })).getAllByRole('listitem');

    async function openNew(options: FakeApiOptions = {}) {
      await openSummary(options);
      await change();
      await userEvent.click(screen.getByText('transcriptionTemplateNew').closest('button')!);
    }

    it('starts a new template with the title, a line of facts and one section, and the preview fills the facts in', async () => {
      await openNew();
      expect(screen.getByRole('heading', { name: 'transcriptionTemplateEditorTitle' })).toBeInTheDocument();
      expect(nameField()).toHaveValue('transcriptionTemplateNewName');
      expect(blockItems()).toHaveLength(3);
      // The preview: the transcript's own title in the heading, and the section not written yet (ki-chat).
      expect(screen.getByRole('heading', { name: 'Sitzung', level: 1 })).toBeInTheDocument();
      expect(screen.getByText('transcriptionTemplateNotGenerated')).toBeInTheDocument();
      // The picker is gone while editing.
      expect(screen.queryByRole('heading', { name: 'transcriptionTemplateDialogTitle' })).toBeNull();
    });

    // ORACLE: ki-chat's template editor — „Vorschau testen" fills each AI section of the preview with what the
    // model writes from an excerpt (here the fake server's text), under the notice that it is a test.
    it('tests the preview: each AI section filled in, after a wait', async () => {
      await openNew();
      expect(screen.getByText('transcriptionTemplatePreviewNotice')).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplatePreviewTest' }));
      expect(await screen.findByText(/hier steht, was das Modell dazu im Gespräch gefunden hat/)).toBeInTheDocument();
      expect(screen.queryByText('transcriptionTemplateNotGenerated')).toBeNull();
      // Writing one section again is not there yet: its ↻ is off.
      expect(screen.getByRole('button', { name: 'transcriptionTemplateRegenerateSection' })).toBeDisabled();
    });

    it('offers the test preview off, and says why, while the server cannot write it', async () => {
      renderResult({ summaryMs: 5 }, 'job-1', { previewTemplate: undefined });
      await screen.findByRole('list', { name: 'transcriptionTranscriptLabel' });
      await userEvent.click(screen.getByRole('tab', { name: 'transcriptionViewExport' }));
      await change();
      await userEvent.click(screen.getByText('transcriptionTemplateNew').closest('button')!);
      const test = screen.getByRole('button', { name: 'transcriptionTemplatePreviewTest' });
      expect(test).toBeDisabled();
      expect(test).toHaveAccessibleDescription('transcriptionTemplatePreviewSoon');
      // Instead of a note to click it, each section says what it is told to write.
      expect(screen.getByText('transcriptionTemplateModelWrites')).toBeInTheDocument();
      expect(screen.queryByText('transcriptionTemplateNotGenerated')).toBeNull();
    });

    it('drops a tested section once its instruction changes: it no longer says what the draft writes', async () => {
      await openNew();
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplatePreviewTest' }));
      await screen.findByText(/hier steht, was das Modell dazu im Gespräch gefunden hat/);
      await userEvent.type(screen.getByRole('textbox', { name: 'transcriptionTemplateInstruction' }), ' Kurz.');
      expect(screen.queryByText(/hier steht, was das Modell dazu im Gespräch gefunden hat/)).toBeNull();
      expect(screen.getByText('transcriptionTemplateNotGenerated')).toBeInTheDocument();
    });

    it('saves it as the template in use, and the tab shows the summary of it', async () => {
      await openNew();
      await userEvent.clear(nameField());
      await userEvent.type(nameField(), 'Mein Format');
      await save();
      // Back on the summary, with the new template named and remembered.
      expect(await screen.findByText('Mein Format')).toBeInTheDocument();
      expect(screen.getByText('transcriptionSummaryEmptyTitle')).toBeInTheDocument();
      expect(window.localStorage.getItem('transcriptionTemplate')).toBe('own-1');
      // And it is in the picker as one of the user's own (with its trash).
      await change();
      expect(screen.getAllByRole('button', { name: 'transcriptionTemplateDelete' })).toHaveLength(2);
    });

    it('does not save without a name, and says so', async () => {
      await openNew();
      await userEvent.clear(nameField());
      await save();
      expect(screen.getByText('transcriptionTemplateProblemName')).toBeInTheDocument();
      expect(nameField()).toHaveFocus();
      expect(nameField()).toHaveAttribute('aria-invalid', 'true');
      expect(window.localStorage.getItem('transcriptionTemplate')).toBeNull();
    });

    it('does not save an AI section without an instruction', async () => {
      await openNew();
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateShortcut_free' }));
      await save();
      expect(screen.getByText('transcriptionTemplateProblemInstruction')).toBeInTheDocument();
      expect(blockItems()).toHaveLength(4);
    });

    it('adds blocks from the palette, moves them with the arrows and removes them', async () => {
      await openNew();
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateInsertDivider' }));
      expect(blockItems()).toHaveLength(4);
      // The last block moves up above the section; the first has no arrow up.
      await userEvent.click(within(blockItems()[3]!).getByRole('button', { name: /transcriptionTemplateMoveUp/ }));
      expect(within(blockItems()[2]!).getByText('transcriptionTemplateTypeDivider')).toBeInTheDocument();
      expect(within(blockItems()[0]!).getByRole('button', { name: /transcriptionTemplateMoveUp/ })).toBeDisabled();
      await userEvent.click(within(blockItems()[2]!).getByRole('button', { name: /transcriptionTemplateRemoveBlock/ }));
      expect(blockItems()).toHaveLength(3);
    });

    // ORACLE: the Atlas proposal — each block card has a grip (⠿) to drag it, beside its arrows.
    it('gives every block a grip to drag it by, named after the block', async () => {
      await openNew();
      for (const item of blockItems()) {
        expect(within(item).getByRole('button', { name: /^transcriptionTemplateDrag: / })).toBeInTheDocument();
      }
    });

    it('puts a fact at the cursor of the field last used', async () => {
      await openNew();
      const heading = within(blockItems()[0]!).getByRole('textbox', { name: 'transcriptionTemplateTypeHeading' });
      await userEvent.click(heading);
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateInsert_date' }));
      expect(heading).toHaveValue('{{title}}{{date}}');
      expect(blockItems()).toHaveLength(3);
    });

    it('adapts a built-in template as a copy of its own: the built-in one stays', async () => {
      await openSummary();
      await change();
      await userEvent.click(within(templateCard('Interview')).getByRole('button', { name: 'transcriptionTemplateAdaptNamed' }));
      // The blocks of the built-in template are there (ORACLE: components/transcription/fakeTemplates.ts).
      expect(blockItems()).toHaveLength(5);
      await userEvent.clear(nameField());
      await userEvent.type(nameField(), 'Interview kurz');
      await save();
      expect(await screen.findByText('Interview kurz')).toBeInTheDocument();
      await change();
      // Both stand in the list: the built-in one unchanged, the copy among the user's own.
      expect(templateCard('Interview')).toBeInTheDocument();
      expect(templateCard('Interview kurz')).toBeInTheDocument();
    });

    it('changes a template of the user’s own in place, and does not touch the other templates', async () => {
      await openSummary();
      await change();
      await userEvent.click(within(templateCard('Mein Sitzungsprotokoll')).getByRole('button', { name: 'transcriptionTemplateAdaptNamed' }));
      await userEvent.clear(nameField());
      await userEvent.type(nameField(), 'Vorlesung v2');
      await save();
      expect(await screen.findByText('Vorlesung v2')).toBeInTheDocument();
      // The same template (its id), not a copy.
      expect(window.localStorage.getItem('transcriptionTemplate')).toBe('eigene-vorlage');
      await change();
      expect(screen.queryByText('Mein Sitzungsprotokoll')).toBeNull();
      expect(templateCard('Interview')).toBeInTheDocument();
      expect(screen.getAllByRole('button', { name: 'transcriptionTemplateDelete' })).toHaveLength(1);
    });

    it('keeps the work and says so when the server refuses it', async () => {
      await openNew({ failingTemplateSave: true });
      await userEvent.clear(nameField());
      await userEvent.type(nameField(), 'Bleibt');
      await save();
      expect(await screen.findByText('transcriptionTemplateSaveFailed')).toBeInTheDocument();
      expect(nameField()).toHaveValue('Bleibt');
      expect(blockItems()).toHaveLength(3);
      expect(window.localStorage.getItem('transcriptionTemplate')).toBeNull();
    });

    it('goes back to the picker by the arrow, without saving', async () => {
      await openNew();
      await userEvent.click(screen.getByRole('button', { name: 'transcriptionTemplateBack' }));
      expect(screen.getByRole('heading', { name: 'transcriptionTemplateDialogTitle' })).toBeInTheDocument();
      expect(screen.getAllByRole('button', { name: 'transcriptionTemplateDelete' })).toHaveLength(1);
    });
  });
});
