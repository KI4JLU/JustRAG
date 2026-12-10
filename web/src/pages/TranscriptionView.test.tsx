import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TranscriptionView } from './TranscriptionView';
import { resetTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { createFakeApi, type FakeApiOptions } from '../components/transcription/fakeApi';
import { translations } from '../i18n/translations';

vi.mock('../api', () => ({ API_BASE_URL: '' }));
// The shell is the subject of its own tests; here the page is.
vi.mock('../components/shell/AppChrome', () => ({
  AppChrome: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
const themeMock = { t: (k: string): string => k, language: 'en' as const };
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toastMock = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
vi.mock('../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const onOpenTranscriptionResult = vi.fn();
vi.mock('../contexts/AppNavContext', () => ({ useAppNav: () => ({ onOpenTranscriptionResult }) }));
const showConfirm = vi.fn(async () => true);
vi.mock('../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm }) }));

/*
 * The transcription page's upload queue. ORACLE: the draft contract (Atlas#266) and the Campus
 * requirements T-03 to T-11: files are checked after the choice and refused ones are named, the
 * queue starts the ready files, each row shows its phase and a bar while it is on its way. Texts are
 * the translation keys (the theme is stubbed); sizes and counts are written out below.
 */

const MB = 1024 * 1024;

function audio(name: string, size = 2 * MB, lastModified = 1): File {
  const file = new File([new Uint8Array(1)], name, { type: 'audio/mpeg', lastModified });
  Object.defineProperty(file, 'size', { value: size });
  return file;
}

function renderView(options: FakeApiOptions = {}) {
  const api = createFakeApi({ stepMs: 10, answersPerStage: 2, ...options });
  const view = render(<TranscriptionView api={api} />);
  const input = () => view.container.querySelector('input[type="file"]') as HTMLInputElement;
  return { ...view, api, input };
}

const user = () => userEvent.setup({ advanceTimers: vi.advanceTimersByTime });

const identity = (key: string): string => key;
/** The German texts of the real translations, for the few tests that read a counted sentence. */
const german = (key: string): string => (translations as Record<string, { de: string }>)[key]?.de ?? key;

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.clearAllMocks();
  resetTranscriptionConfig();
  themeMock.t = identity;
  // A row plays its file: jsdom has no media stack, no canvas and no object URLs.
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined);
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => {});
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
  URL.createObjectURL = vi.fn(() => 'blob:row');
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('TranscriptionView: availability', () => {
  it('says so when transcription is switched off', async () => {
    renderView({ enabled: false });
    expect(await screen.findByText('transcriptionDisabled')).toBeInTheDocument();
    expect(screen.queryByText('transcriptionDropTitle')).toBeNull();
  });

  it('says so when the config cannot be read', async () => {
    const api = createFakeApi();
    api.fetchConfig = vi.fn().mockRejectedValue(new Error('down'));
    render(<TranscriptionView api={api} />);
    expect(await screen.findByText('transcriptionUnavailable')).toBeInTheDocument();
  });

  it('names the size limit from the config in the drop area', async () => {
    renderView({ limits: { maxFileBytes: 25 * MB } });
    // The stub's text is the key: the limit goes through `{size}`, so the key stays whole.
    expect(await screen.findByText('transcriptionDropHint')).toBeInTheDocument();
  });
});

describe('TranscriptionView: the queue', () => {
  it('shows a chosen file ready, with its size, and nothing else yet', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('Interview.mp3', 2 * MB));
    expect(await screen.findByText('Interview.mp3')).toBeInTheDocument();
    expect(screen.getByText('transcriptionPhaseReady')).toBeInTheDocument();
    expect(screen.getByText('2.0 MB')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionStart' })).toBeEnabled();
  });

  it('names the files it refuses, and takes the others', async () => {
    const { input } = renderView({ limits: { maxFileBytes: 5 * MB } });
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), [
      audio('a.mp3'),
      new File(['x'], 'notes.txt', { type: 'text/plain' }),
      audio('big.wav', 6 * MB),
    ]);
    // Two refused: the stub shows the keys, so the alert is its title and two list entries.
    expect(await screen.findByText('transcriptionRefusedTitle')).toBeInTheDocument();
    expect(screen.getByText('transcriptionRefusedUnsupported')).toBeInTheDocument();
    expect(screen.getByText('transcriptionRefusedTooLarge')).toBeInTheDocument();
    expect(screen.getAllByRole('listitem').filter((el) => el.textContent?.includes('a.mp3'))).toHaveLength(1);

    await user().click(screen.getByRole('button', { name: 'transcriptionRefusedDismiss' }));
    expect(screen.queryByText('transcriptionRefusedTitle')).toBeNull();
  });

  it('runs a file from the start to done, with a bar on the way', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('Interview.mp3'));
    await user().click(await screen.findByRole('button', { name: 'transcriptionStart' }));

    // On its way: a bar named after the file, and the start has nothing left to do.
    expect(await screen.findByRole('progressbar', { name: 'transcriptionProgressNamed' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionStart' })).toBeDisabled();

    // Upload 80 ms, then one answer every 3 s: two while queued, four while transcribing (25 % each).
    await act(() => vi.advanceTimersByTimeAsync(30_000));
    expect(screen.getByText('transcriptionPhaseCompleted')).toBeInTheDocument();
    expect(screen.queryByRole('progressbar')).toBeNull();
  });

  it('says why the start is off once every file is started, and names a file chosen twice', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('Interview.mp3'));
    // A ready file: the start is on and nothing needs explaining.
    expect(await screen.findByRole('button', { name: 'transcriptionStart' })).toBeEnabled();
    expect(screen.queryByText('transcriptionNothingToStart')).toBeNull();

    await user().click(screen.getByRole('button', { name: 'transcriptionStart' }));
    await act(() => vi.advanceTimersByTimeAsync(30_000));
    expect(screen.getByText('transcriptionPhaseCompleted')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionStart' })).toBeDisabled();
    expect(screen.getByText('transcriptionNothingToStart')).toBeInTheDocument();

    // The same file again adds no row, and the alert says so instead of nothing happening.
    await user().upload(input(), audio('Interview.mp3'));
    expect(await screen.findByText('transcriptionRefusedDuplicate')).toBeInTheDocument();
    expect(screen.getAllByText('Interview.mp3')).toHaveLength(1);
  });

  it('shows why a file failed and offers to try it again', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('zu-gross.mp3'));
    await user().click(await screen.findByRole('button', { name: 'transcriptionStart' }));
    await act(() => vi.advanceTimersByTimeAsync(2000));
    expect(screen.getByText('transcriptionPhaseFailed')).toBeInTheDocument();
    // 413 `file_too_large` without a limit: the error mapper's key for it.
    expect(screen.getByText('errorFileTooLarge')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionRetryNamed' })).toBeInTheDocument();
  });

  it('offers the AI optimisation on, sends the choice with the job, and shows it off when the server has none', async () => {
    const { input, api } = renderView();
    const createJob = vi.spyOn(api, 'createJob');
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('a.mp3'));
    const option = await screen.findByRole('checkbox', { name: 'transcriptionOptimizeSpeakers' });
    expect(option).toBeChecked();
    await user().click(option);
    expect(option).not.toBeChecked();
    await user().click(screen.getByRole('button', { name: 'transcriptionStart' }));
    await waitFor(() => expect(createJob).toHaveBeenCalledWith(expect.objectContaining({ llmCorrection: false }), expect.anything()));
  });

  it('disables the AI optimisation when the server does not offer it', async () => {
    const { input } = renderView({ llmCorrection: false });
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('a.mp3'));
    const option = await screen.findByRole('checkbox', { name: 'transcriptionOptimizeSpeakers' });
    expect(option).toBeDisabled();
    expect(option).not.toBeChecked();
  });

  it('counts the files and their size in the list header', async () => {
    themeMock.t = german;
    const { input } = renderView();
    await screen.findByText('Audiodateien hierher ziehen oder auswählen');
    await user().upload(input(), [audio('a.mp3', 2 * MB), audio('b.mp3', 3 * MB, 2)]);
    // ORACLE: two files, 2 MB and 3 MB, the sum written out.
    expect(await screen.findByText('Dateiliste (2)')).toBeInTheDocument();
    expect(screen.getByText('Dateigröße: 5.0 MB gesamt')).toBeInTheDocument();
  });

  it('lets a file be listened to before it is started, and shows its length', async () => {
    const { input, container } = renderView();
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('a.mp3', 2 * MB));
    expect(await screen.findByRole('slider', { name: 'transcriptionPlayerSeek' })).toBeInTheDocument();
    expect(screen.getByText('2.0 MB')).toBeInTheDocument();

    // The browser reads the recording's length: 507 seconds are 08:27.
    const media = container.querySelector('audio')!;
    Object.defineProperty(media, 'duration', { value: 507, configurable: true });
    fireEvent.loadedMetadata(media);
    expect(await screen.findByText('2.0 MB · 08:27')).toBeInTheDocument();
  });

  it('has no player for a job restored from the server: its bytes are not here', async () => {
    renderView({
      jobs: [
        {
          id: 'j1', filename: 'alt.mp3', size: 3 * MB, mimeType: 'audio/mpeg', duration: 94,
          status: 'completed', progress: { percent: 100 }, error: null,
          createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
        },
      ],
    });
    expect(await screen.findByText('alt.mp3')).toBeInTheDocument();
    expect(screen.queryByRole('slider')).toBeNull();
  });

  it('takes files dropped anywhere on the page, but once when the drop area took them', async () => {
    renderView();
    await screen.findByText('transcriptionDropTitle');
    const dropped = (name: string) => ({
      dataTransfer: { files: [audio(name)], types: ['Files'] },
    });
    // Beside the drop area: the page takes the file.
    fireEvent.drop(document.body, dropped('a.mp3'));
    expect(await screen.findByText('a.mp3')).toBeInTheDocument();
    // On the drop area: it takes the file and the page leaves it alone (no "already in the list").
    fireEvent.drop(screen.getByText('transcriptionDropTitle'), dropped('b.mp3'));
    expect(await screen.findByText('b.mp3')).toBeInTheDocument();
    expect(screen.queryByText('transcriptionRefusedTitle')).toBeNull();
    expect(screen.getAllByText('b.mp3')).toHaveLength(1);
  });

  describe('transcripts', () => {
    const groupOf = (name: string) => within(screen.getByRole('region', { name }));

    it('starts with one transcript, adds more, and says an empty one is empty', async () => {
      themeMock.t = german;
      const { input } = renderView();
      await screen.findByText('Audiodateien hierher ziehen oder auswählen');
      await user().upload(input(), audio('a.mp3'));
      expect(await screen.findByRole('region', { name: 'Transkript 1' })).toBeInTheDocument();
      expect(groupOf('Transkript 1').getByText('a.mp3')).toBeInTheDocument();

      await user().click(screen.getByRole('button', { name: 'Weiteres Transkript hinzufügen' }));
      expect(screen.getByRole('region', { name: 'Transkript 2' })).toBeInTheDocument();
      expect(groupOf('Transkript 2').getByText(/Noch keine Dateien/)).toBeInTheDocument();
    });

    it('adds files to the transcript whose plus is pressed, and the drop area to the last one', async () => {
      themeMock.t = german;
      const { input } = renderView();
      await screen.findByText('Audiodateien hierher ziehen oder auswählen');
      await user().upload(input(), audio('a.mp3'));
      await user().click(await screen.findByRole('button', { name: 'Weiteres Transkript hinzufügen' }));

      // The plus of the first transcript opens the chooser for it.
      await user().click(screen.getByRole('button', { name: 'Dateien zu Transkript 1 hinzufügen' }));
      await user().upload(input(), audio('b.mp3', 1000, 2));
      expect(groupOf('Transkript 1').getByText('b.mp3')).toBeInTheDocument();
      expect(groupOf('Transkript 2').queryByText('b.mp3')).toBeNull();

      // Without a plus the last transcript takes them.
      await user().upload(input(), audio('c.mp3', 1000, 3));
      expect(groupOf('Transkript 2').getByText('c.mp3')).toBeInTheDocument();
    });

    it('deletes an empty transcript at once, and numbers the others anew', async () => {
      themeMock.t = german;
      const { input } = renderView();
      await screen.findByText('Audiodateien hierher ziehen oder auswählen');
      await user().upload(input(), audio('a.mp3'));
      await user().click(await screen.findByRole('button', { name: 'Weiteres Transkript hinzufügen' }));
      await user().click(screen.getByRole('button', { name: 'Weiteres Transkript hinzufügen' }));
      await user().click(screen.getByRole('button', { name: 'Dateien zu Transkript 3 hinzufügen' }));
      await user().upload(input(), audio('z.mp3', 1000, 9));

      await user().click(screen.getByRole('button', { name: 'Transkript 2 löschen' }));
      expect(showConfirm).not.toHaveBeenCalled();
      expect(screen.queryByRole('region', { name: 'Transkript 3' })).toBeNull();
      // What was the third is the second now, with its file.
      expect(groupOf('Transkript 2').getByText('z.mp3')).toBeInTheDocument();
    });

    it('asks before it deletes a transcript with a job on the server, and deletes it there', async () => {
      themeMock.t = german;
      const { input, api } = renderView();
      const deleteJob = vi.spyOn(api, 'deleteJob');
      await screen.findByText('Audiodateien hierher ziehen oder auswählen');
      await user().upload(input(), audio('a.mp3'));
      await user().click(await screen.findByRole('button', { name: 'Transkription starten' }));
      await act(() => vi.advanceTimersByTimeAsync(50));

      showConfirm.mockResolvedValueOnce(false);
      await user().click(screen.getByRole('button', { name: 'Transkript 1 löschen' }));
      expect(deleteJob).not.toHaveBeenCalled();
      expect(screen.getByText('a.mp3')).toBeInTheDocument();

      await user().click(screen.getByRole('button', { name: 'Transkript 1 löschen' }));
      await waitFor(() => expect(deleteJob).toHaveBeenCalledWith('fake-job-1'));
      await waitFor(() => expect(screen.queryByText('a.mp3')).toBeNull());
      expect(showConfirm).toHaveBeenLastCalledWith(
        '„Transkript 1“ und alle seine Dateien werden gelöscht, auch auf dem Server.',
        'Transkript löschen',
        { tone: 'destructive', confirmLabel: 'Löschen' },
      );
    });
  });

  it('opens the result of a completed file, by its job', async () => {
    renderView({
      jobs: [
        {
          id: 'j1', filename: 'alt.mp3', size: 3 * MB, mimeType: 'audio/mpeg', duration: 94,
          status: 'completed', progress: { percent: 100 }, error: null,
          createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
        },
        {
          id: 'j2', filename: 'laeuft.mp3', size: 3 * MB, mimeType: 'audio/mpeg', duration: null,
          status: 'transcribing', progress: { percent: 10 }, error: null,
          createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
        },
      ],
    });
    await user().click(await screen.findByRole('button', { name: 'transcriptionOpenResultNamed' }));
    expect(onOpenTranscriptionResult).toHaveBeenCalledWith('j1');
    // Only the finished file has a result to open.
    expect(screen.getAllByRole('button', { name: 'transcriptionOpenResultNamed' })).toHaveLength(1);
  });

  it('removes a file that has no job without asking', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('a.mp3'));
    await user().click(await screen.findByRole('button', { name: 'transcriptionRemoveNamed' }));
    await waitFor(() => expect(screen.queryByText('a.mp3')).toBeNull());
    expect(showConfirm).not.toHaveBeenCalled();
  });

  it('asks before it deletes a file that has a job on the server', async () => {
    const { input, api } = renderView();
    const deleteJob = vi.spyOn(api, 'deleteJob');
    await screen.findByText('transcriptionDropTitle');
    await user().upload(input(), audio('a.mp3'));
    await user().click(await screen.findByRole('button', { name: 'transcriptionStart' }));
    await act(() => vi.advanceTimersByTimeAsync(50));

    showConfirm.mockResolvedValueOnce(false);
    await user().click(screen.getByRole('button', { name: 'transcriptionRemoveNamed' }));
    expect(deleteJob).not.toHaveBeenCalled();
    expect(screen.getByText('a.mp3')).toBeInTheDocument();

    await user().click(screen.getByRole('button', { name: 'transcriptionRemoveNamed' }));
    await waitFor(() => expect(deleteJob).toHaveBeenCalledWith('fake-job-1'));
    await waitFor(() => expect(screen.queryByText('a.mp3')).toBeNull());
    expect(showConfirm).toHaveBeenLastCalledWith(
      'transcriptionDeleteConfirm',
      'transcriptionDeleteTitle',
      { tone: 'destructive', confirmLabel: 'transcriptionDelete' },
    );
  });

  it('shows the jobs the server still has for the user, as rows without bytes', async () => {
    renderView({
      jobs: [
        {
          id: 'j1', filename: 'alt.mp3', size: 3 * MB, mimeType: 'audio/mpeg', duration: null,
          status: 'completed', progress: { percent: 100 }, error: null,
          createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
        },
      ],
    });
    expect(await screen.findByText('alt.mp3')).toBeInTheDocument();
    expect(screen.getByText('transcriptionPhaseCompleted')).toBeInTheDocument();
    // No bytes in this browser: nothing to try again, only to remove.
    expect(screen.queryByRole('button', { name: 'transcriptionRetryNamed' })).toBeNull();
  });
});
