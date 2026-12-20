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
