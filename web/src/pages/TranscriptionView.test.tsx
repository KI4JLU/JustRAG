import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TranscriptionView } from './TranscriptionView';
import { resetTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { createFakeApi, type FakeApiOptions } from '../components/transcription/fakeApi';
import { translations } from '../i18n/translations';
import { ChromeSheetContext } from '../components/shell/chromeSheetContext';
import { refreshTranscriptionHistory } from '../components/transcription/transcriptionHistory';

/** A file's name in the list: the player shows it with its size, `name · 2.0 MB`. */
const named = (name: string): RegExp => new RegExp(`^${name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}( · .*)?$`);

vi.mock('../api', () => ({ API_BASE_URL: '' }));
// The sidebar's list of finished transcriptions is read again when a job finishes or goes: the page says so.
// The view tabs open the newest transcript of „Verlauf": a test sets what the list holds.
const history: { transcripts: { id: string; name: string; updatedAt: string; pinned: boolean; unread: boolean }[] } = { transcripts: [] };
const markTranscriptRead = vi.fn();
vi.mock('../components/transcription/transcriptionHistory', () => ({
  refreshTranscriptionHistory: vi.fn(async () => {}),
  useTranscriptionHistorySource: vi.fn(),
  useTranscriptionHistory: () => ({ state: { status: 'ready', transcripts: history.transcripts }, retry: () => {} }),
  markTranscriptRead: (id: string) => markTranscriptRead(id),
}));
// The shell is the subject of its own tests; here the page is.
vi.mock('../components/shell/AppChrome', () => ({
  AppChrome: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
const themeMock = { t: (k: string): string => k, language: 'en' as const };
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toastMock = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
vi.mock('../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const onOpenTranscriptionResult = vi.fn();
const onViewTranscriptionExport = vi.fn();
vi.mock('../contexts/AppNavContext', () => ({ useAppNav: () => ({ onOpenTranscriptionResult, onViewTranscriptionExport }) }));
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
  // The speaker analysis is off unless a test asks for it: it changes what a ready row says.
  const api = createFakeApi({ stepMs: 10, answersPerStage: 2, speakerAnalysis: false, ...options });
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
  vi.unstubAllGlobals();
  // A test that gave the browser a microphone takes it away again.
  Reflect.deleteProperty(navigator, 'mediaDevices');
});

describe('TranscriptionView: availability', () => {
  it('says so when transcription is switched off', async () => {
    renderView({ enabled: false });
    expect(await screen.findByText('transcriptionDisabled')).toBeInTheDocument();
    expect(screen.queryByText('transcriptionFilesEmpty')).toBeNull();
  });

  it('says so when the config cannot be read', async () => {
    const api = createFakeApi();
    api.fetchConfig = vi.fn().mockRejectedValue(new Error('down'));
    render(<TranscriptionView api={api} />);
    expect(await screen.findByText('transcriptionUnavailable')).toBeInTheDocument();
  });

  // ORACLE: the text asked for (ki-chat's): the types on one line, the limit on the next, 25 MB from the config.
  // ORACLE: the Atlas proposal's empty drop area — title, what else to do, the files, then the button.
  it('reads title, description and the accepted types with the configured limit, the button last, on the empty page', async () => {
    themeMock.t = german;
    renderView({ limits: { maxFileBytes: 25 * MB } });
    const title = await screen.findByText('Audiodatei hierher ziehen');
    const description = screen.getByText('oder klicke, um eine Datei auszuwählen. Du kannst auch oben direkt aufnehmen.');
    const formats = screen.getByText('MP3, WAV, M4A, MP4, OGG und WEBM, maximal 25 MB pro Datei');
    const button = screen.getByRole('button', { name: 'Vom Computer auswählen' });
    const follows = (a: Element, b: Element) => Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    expect(follows(title, description)).toBe(true);
    expect(follows(description, formats)).toBe(true);
    expect(follows(formats, button)).toBe(true);
  });

  it('says under the empty drop area that files uploaded elsewhere show up here too', async () => {
    themeMock.t = german;
    renderView();
    const hint = await screen.findByText(
      'Audiodateien, die du als Chat-Anhang, als Quelle in einem Thema oder in der Dateibibliothek hochlädst, erscheinen hier ebenfalls automatisch.',
    );
    const button = screen.getByRole('button', { name: 'Vom Computer auswählen' });
    expect(Boolean(button.compareDocumentPosition(hint) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
  });
});

describe('TranscriptionView: the views', () => {
  afterEach(() => {
    history.transcripts = [];
  });

  // ORACLE: the Atlas proposal's four views; without any transcript „Bearbeiten" and „Vorschau" are off,
  // and „Export" shows the export on an example (the proposal's „Beispielinhalt").
  it('shows the four views as tabs, „Aufnahme" chosen, „Export" on the example while „Verlauf" is empty', async () => {
    renderView();
    const list = await screen.findByRole('tablist', { name: 'transcriptionViews' });
    const tabs = within(list).getAllByRole('tab');
    expect(tabs.map((tab) => tab.textContent)).toEqual([
      'transcriptionViewRecord',
      'transcriptionViewEdit',
      'transcriptionViewPreview',
      'transcriptionViewExport',
    ]);
    expect(tabs[0]).toHaveAttribute('aria-selected', 'true');
    expect(tabs[1]).toBeDisabled();
    expect(tabs[2]).toBeDisabled();
    expect(tabs[3]).toBeEnabled();
    // The recording and the files are the chosen tab's panel.
    expect(screen.getByRole('tabpanel', { name: 'transcriptionViewRecord' })).toHaveTextContent('transcriptionFilesTitle');
    // Manual activation: the focus moves with the arrows, Enter opens the view.
    tabs[0]!.focus();
    await user().keyboard('{End}{Enter}');
    expect(onViewTranscriptionExport).toHaveBeenCalledTimes(1);
    expect(onOpenTranscriptionResult).not.toHaveBeenCalled();
  });

  // ORACLE: the Atlas proposal: „Vorschau" without an open file opens the newest transcript of „Verlauf"
  // and marks it read; the decision (14.12.) keeps „Bearbeiten" off until the editor exists.
  it('opens the newest transcript of „Verlauf" from „Vorschau" and „Export", and marks it read', async () => {
    history.transcripts = [
      { id: 'newest', name: 'Neu', updatedAt: '2026-12-14T10:00:00Z', pinned: false, unread: true },
      { id: 'older', name: 'Alt', updatedAt: '2026-12-01T10:00:00Z', pinned: false, unread: false },
    ];
    renderView();
    const preview = await screen.findByRole('tab', { name: 'transcriptionViewPreview' });
    expect(preview).toBeEnabled();
    expect(screen.getByRole('tab', { name: 'transcriptionViewEdit' })).toBeDisabled();
    await user().click(preview);
    expect(onOpenTranscriptionResult).toHaveBeenLastCalledWith('newest', 'preview');
    expect(markTranscriptRead).toHaveBeenCalledWith('newest');
    await user().click(screen.getByRole('tab', { name: 'transcriptionViewExport' }));
    expect(onOpenTranscriptionResult).toHaveBeenLastCalledWith('newest', 'export');
  });
});

describe('TranscriptionView: the microphone menu', () => {
  // ORACLE: the Atlas proposal's picker: the input level, the microphones as a choice, a line,
  // „Diktat-Einstellungen" and „Sprache des Transkripts" with its value, switched in place.
  it('shows the level, the microphones and the language, and sets the language for the next files', async () => {
    // A browser that can record; the permission prompt stays open (the promise never settles).
    vi.stubGlobal('MediaRecorder', { isTypeSupported: () => true });
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: { getUserMedia: () => new Promise(() => undefined), enumerateDevices: async () => [] },
    });
    renderView();
    const clicks = user();
    await clicks.click(await screen.findByRole('button', { name: /transcriptionRecordChooseMic/ }));
    const menu = await screen.findByRole('menu', { name: /transcriptionRecordChooseMic/ });
    expect(within(menu).getByRole('meter', { name: 'transcriptionRecordLevel' })).toBeInTheDocument();
    expect(within(menu).getByRole('menuitemradio', { name: 'transcriptionRecordDefaultMic' })).toHaveAttribute('aria-checked', 'true');
    expect(within(menu).getByText('transcriptionRecordSettings')).toBeInTheDocument();
    const language = within(menu).getByRole('menuitem', { name: /transcriptionRecordLanguage/ });
    expect(language).toHaveTextContent('transcriptionLanguageAuto');
    // No second menu: each press switches to the next language, and the menu stays open.
    expect(language).not.toHaveAttribute('aria-haspopup');
    await clicks.click(language);
    expect(within(menu).getByRole('menuitem', { name: /transcriptionRecordLanguage/ })).toHaveTextContent('transcriptionLanguageDe');
    expect(screen.queryAllByRole('menu')).toHaveLength(1);
    // By keyboard as well: Enter on the row, and after the last language the first again.
    within(menu).getByRole('menuitem', { name: /transcriptionRecordLanguage/ }).focus();
    await clicks.keyboard('{Enter}');
    expect(within(menu).getByRole('menuitem', { name: /transcriptionRecordLanguage/ })).toHaveTextContent('transcriptionLanguageEn');
    await clicks.keyboard('{Enter}');
    expect(within(menu).getByRole('menuitem', { name: /transcriptionRecordLanguage/ })).toHaveTextContent('transcriptionLanguageAuto');
    await clicks.keyboard('{Enter}');
    // Closed and opened again, the choice is kept for the next files.
    await clicks.keyboard('{Escape}');
    await clicks.click(await screen.findByRole('button', { name: /transcriptionRecordChooseMic/ }));
    expect(await screen.findByRole('menuitem', { name: /transcriptionRecordLanguage/ })).toHaveTextContent('transcriptionLanguageDe');
  });
  it('says in the menu why there is no level when the browser cannot record', async () => {
    // jsdom has no MediaRecorder and no getUserMedia: the recorder is unsupported.
    renderView();
    await user().click(await screen.findByRole('button', { name: /transcriptionRecordChooseMic/ }));
    const menu = await screen.findByRole('menu', { name: /transcriptionRecordChooseMic/ });
    expect(within(menu).queryByRole('meter')).toBeNull();
    expect(within(menu).getByText('transcriptionRecordUnsupported')).toBeInTheDocument();
  });
});

describe('TranscriptionView: the queue', () => {
  // ORACLE: the Atlas proposal's „Aufnahme" view keeps its recording card above the files in every state.
  it('keeps the recording card above the list once files are chosen', async () => {
    const { input } = renderView();
    expect(await screen.findByRole('button', { name: 'transcriptionRecordStart' })).toBeInTheDocument();
    await user().upload(input(), audio('Interview.mp3'));
    await screen.findByText(named('Interview.mp3'));
    const record = screen.getByRole('button', { name: 'transcriptionRecordStart' });
    const list = screen.getByRole('heading', { name: /transcriptionQueueTitle/ });
    // Before the list in the document, so above it on the page.
    expect(record.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('shows a chosen file ready, with its size, and nothing else yet', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('Interview.mp3', 2 * MB));
    expect(await screen.findByText(named('Interview.mp3'))).toBeInTheDocument();
    expect(screen.getByText('transcriptionPhaseReady')).toBeInTheDocument();
    // The list row's player (dense): the name bold, its size a small note apart from it.
    expect(screen.getByText('2.0 MB')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionStart' })).toBeEnabled();
  });

  it('names the files it refuses, and takes the others', async () => {
    const { input } = renderView({ limits: { maxFileBytes: 5 * MB } });
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), [
      audio('a.mp3'),
      new File(['x'], 'notes.txt', { type: 'text/plain' }),
      audio('big.wav', 6 * MB),
    ]);
    // Two refused, one toast as an upload to „Mein Wissen“: the first file's reason, then how many more
    // (the stub shows the keys).
    expect(await screen.findByText(named('a.mp3'))).toBeInTheDocument();
    expect(toastMock.error).toHaveBeenCalledTimes(1);
    expect(toastMock.error).toHaveBeenCalledWith('errorUnsupportedType uploadFailedMore');
  });

  it('runs a file from the start to done, with a bar on the way', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('Interview.mp3'));
    await user().click(await screen.findByRole('button', { name: 'transcriptionStart' }));

    // On its way: a bar named after the file, and the start has nothing left to do. As ki-chat, a ring turns on
    // the start button where its play icon was, while the file is worked on.
    expect(await screen.findByRole('progressbar', { name: 'transcriptionProgressNamed' })).toBeInTheDocument();
    // ki-chat's words meanwhile: „Transkription läuft …“.
    const start = screen.getByRole('button', { name: 'transcriptionRunning' });
    expect(start).toBeDisabled();
    expect(start.querySelector('[data-variant="circle"]')).not.toBeNull();

    // Upload 80 ms, then one answer every 3 s: two while queued, four while transcribing (25 % each).
    await act(() => vi.advanceTimersByTimeAsync(30_000));
    expect(screen.getByText('transcriptionPhaseCompleted')).toBeInTheDocument();
    expect(screen.queryByRole('progressbar')).toBeNull();
    // Done: the ring is gone, the play icon is back.
    expect(screen.getByRole('button', { name: 'transcriptionStart' }).querySelector('[data-variant="circle"]')).toBeNull();
  });

  it('says why the start is off once every file is started, and names a file chosen twice', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('Interview.mp3'));
    // A ready file: the start is on and nothing needs explaining.
    expect(await screen.findByRole('button', { name: 'transcriptionStart' })).toBeEnabled();
    expect(screen.queryByText('transcriptionNothingToStart')).toBeNull();

    await user().click(screen.getByRole('button', { name: 'transcriptionStart' }));
    await act(() => vi.advanceTimersByTimeAsync(30_000));
    expect(screen.getByText('transcriptionPhaseCompleted')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'transcriptionStart' })).toBeDisabled();
    expect(screen.getByText('transcriptionNothingToStart')).toBeInTheDocument();

    // The same file again adds no row, and a toast says so instead of nothing happening.
    await user().upload(input(), audio('Interview.mp3'));
    await waitFor(() => expect(toastMock.error).toHaveBeenCalledWith('transcriptionRefusedDuplicate'));
    expect(screen.getAllByText(named('Interview.mp3'))).toHaveLength(1);
  });

  it('shows why a file failed and offers to try it again', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionFilesEmpty');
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
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('a.mp3'));
    const option = await screen.findByRole('switch', { name: 'transcriptionOptimizeSpeakers' });
    expect(option).toBeChecked();
    await user().click(option);
    expect(option).not.toBeChecked();
    await user().click(screen.getByRole('button', { name: 'transcriptionStart' }));
    await waitFor(() => expect(createJob).toHaveBeenCalledWith(expect.objectContaining({ llmCorrection: false }), expect.anything()));
  });

  it('disables the AI optimisation when the server does not offer it', async () => {
    const { input } = renderView({ llmCorrection: false });
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('a.mp3'));
    const option = await screen.findByRole('switch', { name: 'transcriptionOptimizeSpeakers' });
    expect(option).toBeDisabled();
    expect(option).not.toBeChecked();
  });

  it('counts the files and their size in the list header', async () => {
    themeMock.t = german;
    const { input } = renderView();
    await screen.findByText('Audiodatei hierher ziehen');
    await user().upload(input(), [audio('a.mp3', 2 * MB), audio('b.mp3', 3 * MB, 2)]);
    // ORACLE: two files, 2 MB and 3 MB, the sum written out.
    expect(await screen.findByText('Dateiliste (2)')).toBeInTheDocument();
    expect(screen.getByText('Dateigröße: 5.0 MB gesamt')).toBeInTheDocument();
  });

  it('lets a file be listened to before it is started, and shows its length', async () => {
    const { input, container } = renderView();
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('a.mp3', 2 * MB));
    expect(await screen.findByRole('slider', { name: 'transcriptionPlayerSeek' })).toBeInTheDocument();
    expect(screen.getByText('2.0 MB')).toBeInTheDocument();

    // The browser reads the recording's length: 507 seconds are 08:27.
    const media = container.querySelector('audio')!;
    Object.defineProperty(media, 'duration', { value: 507, configurable: true });
    fireEvent.loadedMetadata(media);
    // The player's line shows the length beside the position.
    expect(await screen.findByText('00:00 / 08:27')).toBeInTheDocument();
  });

  it('puts a grip on a file that is not started, named after the file, and none on a started one', async () => {
    const { input } = renderView();
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('a.mp3'));
    expect(await screen.findByRole('button', { name: 'transcriptionMoveNamed' })).toBeInTheDocument();
    await user().click(screen.getByRole('button', { name: 'transcriptionStart' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'transcriptionMoveNamed' })).toBeNull());
  });

  // ORACLE: ki-chat's row — a people button over a blue number beside the remove button; the number is how
  // many voices have no name; the dialog is „Sprecher anpassen“. The fake server finds two voices.
  describe('speaker adjustment', () => {
    it('analyses a chosen file, then offers the button with the number of voices without a name', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      await screen.findByText('Audiodatei hierher ziehen');
      await user().upload(input(), audio('a.mp3'));
      expect(await screen.findByText('Analysiere Sprecher …')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /Sprecher anpassen/ })).toBeNull();

      await act(() => vi.advanceTimersByTimeAsync(100));
      expect(await screen.findByRole('button', { name: 'Sprecher anpassen: a.mp3, 2 ohne Namen' })).toBeInTheDocument();
      expect(screen.getByText('Bereit für Transkription')).toBeInTheDocument();
    });

    // ORACLE: ki-chat's dialog (the developer's screenshot, 3.12.2026): a card per voice with its name (the default
    // „Stimme n“ to start with), a button to take it out, „Beispiel 1“ … and a plus; „Stimme hinzufügen“ below.
    const openDialog = async (input: () => HTMLInputElement) => {
      await screen.findByText('Audiodatei hierher ziehen');
      await user().upload(input(), audio('a.mp3'));
      await act(() => vi.advanceTimersByTimeAsync(100));
      // A sortable row swallows a click in the first 300 ms of the clock (the DS starts its „last drop“ at 0).
      await act(() => vi.advanceTimersByTimeAsync(400));
      await user().click(await screen.findByRole('button', { name: 'Sprecher anpassen: a.mp3, 2 ohne Namen' }));
      return screen.findByRole('dialog', { name: 'Sprecher anpassen' });
    };

    it('shows each voice with its default name, five samples and a plus', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      expect(within(dialog).getByText('a.mp3')).toBeInTheDocument();
      expect(within(dialog).getByRole('textbox', { name: 'Name von Stimme 1' })).toHaveValue('Stimme 1');
      expect(within(dialog).getByRole('textbox', { name: 'Name von Stimme 2' })).toHaveValue('Stimme 2');
      expect(within(dialog).getAllByRole('button', { name: /Beispiel \d von Stimme 1 anhören/ })).toHaveLength(5);
      expect(within(dialog).getAllByRole('button', { name: 'Weiteres Beispiel hinzufügen' })).toHaveLength(2);
      expect(within(dialog).getByRole('button', { name: 'Stimme hinzufügen' })).toBeInTheDocument();
      expect(within(dialog).getByRole('button', { name: 'Analyse wiederholen' })).toBeInTheDocument();
    });

    // ORACLE: the developer's choices (10.12.2026): while the analysis runs again nothing closes and nothing moves —
    // every element of the form (dot, name, trash, chips, plus, an open editor, „Stimme hinzufügen“) is a skeleton in
    // its own place and measures, the button says „Analysiere Sprecher …“; the form, and an open editor, give way
    // only once the new voices come: one change, when the data changed.
    it('turns every element into a skeleton in its place while the analysis runs again, then puts the new voices in', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      const name = within(dialog).getByRole('textbox', { name: 'Name von Stimme 1' });
      await user().clear(name);
      await user().type(name, 'Frau Becker');
      await user().click(within(dialog).getByRole('button', { name: 'Beispiel 1 von Stimme 1 bearbeiten' }));
      expect(within(dialog).getByRole('textbox', { name: 'Anfang' })).toBeInTheDocument();

      await user().click(within(dialog).getByRole('button', { name: 'Analyse wiederholen' }));
      // The button says what runs and cannot be pressed again; a screen reader hears it.
      expect(within(dialog).getByRole('button', { name: 'Analysiere Sprecher …' })).toBeDisabled();
      expect(within(dialog).getByRole('status')).toHaveTextContent('Die Sprecher werden analysiert …');
      // The elements stay where they are (the typed name, the open editor), each covered by its own skeleton and out
      // of reach: none is found by its role.
      const covered = (element: Element) => element.closest('[data-slot="skeleton-cover"]');
      const typed = within(dialog).getByDisplayValue('Frau Becker');
      expect(covered(typed)).toHaveAttribute('data-active');
      expect(covered(typed)!.querySelector('[data-slot="skeleton"]')).not.toBeNull();
      expect(covered(within(dialog).getByLabelText(/^Anfang/))).toHaveAttribute('data-active');
      expect(within(dialog).getAllByText('Beispiel 1').every((chip) => covered(chip)?.hasAttribute('data-active'))).toBe(true);
      expect(covered(within(dialog).getByText('Stimme hinzufügen'))).toHaveAttribute('data-active');
      expect(within(dialog).queryByRole('textbox', { name: 'Name von Stimme 1' })).toBeNull();
      expect(within(dialog).queryByRole('button', { name: /^Beispiel 1 von Stimme 1/ })).toBeNull();
      // Two voices: per voice a dot, a name, a trash, five chips and the plus; the editor's player and trash; the add slot.
      expect(dialog.querySelectorAll('[data-slot="skeleton-cover"][data-active]')).toHaveLength(2 * 9 + 2 + 1);
      expect(within(dialog).getByRole('button', { name: 'Speichern' })).toBeDisabled();
      const form = typed.closest('fieldset')!;
      expect(form).toHaveAttribute('aria-busy', 'true');
      expect(form).toHaveAttribute('inert');

      await act(() => vi.advanceTimersByTimeAsync(100));
      // The new voices: the names start again, the editor is closed, no skeleton left.
      expect(await within(dialog).findByRole('textbox', { name: 'Name von Stimme 1' })).toHaveValue('Stimme 1');
      expect(within(dialog).queryByRole('textbox', { name: 'Anfang' })).toBeNull();
      expect(dialog.querySelector('[data-slot="skeleton-cover"][data-active]')).toBeNull();
      expect(within(dialog).getByRole('button', { name: 'Analyse wiederholen' })).toBeEnabled();
      expect(within(dialog).getByRole('status')).toHaveTextContent('');
    });

    it('names a voice, counts the rest as without a name, and sends the names with the job', async () => {
      themeMock.t = german;
      const { input, api } = renderView({ speakerAnalysis: true });
      const createJob = vi.spyOn(api, 'createJob');
      const dialog = await openDialog(input);
      const field = within(dialog).getByRole('textbox', { name: 'Name von Stimme 1' });
      await user().clear(field);
      await user().type(field, 'Frau Becker');
      await user().click(within(dialog).getByRole('button', { name: 'Speichern' }));

      // One voice is named now; the other still has its default name, which says nothing. Saved, the button
      // turns green as ki-chat's (`is-saved`), and its name says so.
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      const saved = screen.getByRole('button', { name: 'Sprecher anpassen: a.mp3, gespeichert, 1 ohne Namen' });
      expect(saved).toHaveClass('bg-success-container', 'text-on-success-container');

      await user().click(screen.getByRole('button', { name: 'Transkription starten' }));
      await waitFor(() =>
        expect(createJob).toHaveBeenCalledWith(
          expect.objectContaining({ speakerNames: { 'voice-1-1': 'Frau Becker' } }),
          expect.anything(),
        ),
      );
    });

    // ORACLE: ki-chat's avatar picker (screenshots 9.12.2026) — the voice's dot opens its colours; the agreed
    // plan: the colour is kept with „Speichern“ as the name, and goes with the job per voice id as a palette key.
    it('picks the colour of a voice on its dot, gives an added voice a free one, and sends the colours with the job', async () => {
      themeMock.t = german;
      const { input, api } = renderView({ speakerAnalysis: true });
      const createJob = vi.spyOn(api, 'createJob');
      const dialog = await openDialog(input);

      await user().click(within(dialog).getByRole('button', { name: 'Farbe von Stimme 1: Blau' }));
      await user().click(await screen.findByRole('button', { name: 'Dunkelblau' }));
      expect(within(dialog).getByRole('button', { name: 'Farbe von Stimme 1: Dunkelblau' })).toBeInTheDocument();

      // Stimme 2 (Grün) out, a new one in: it takes the first colour no other voice has.
      await user().click(within(dialog).getByRole('button', { name: 'Stimme 2 entfernen' }));
      await user().click(within(dialog).getByRole('button', { name: 'Stimme hinzufügen' }));
      expect(within(dialog).getByRole('button', { name: 'Farbe von Stimme 2: Blau' })).toBeInTheDocument();

      await user().click(within(dialog).getByRole('button', { name: 'Speichern' }));
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      await user().click(screen.getByRole('button', { name: 'Transkription starten' }));
      await waitFor(() =>
        expect(createJob).toHaveBeenCalledWith(
          expect.objectContaining({ speakerColors: { 'voice-1-1': 'brand', 'voice-added-1': 'category-6' } }),
          expect.anything(),
        ),
      );
    });

    it('takes a voice out, puts one in, adds a sample, and keeps all that on save', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);

      await user().click(within(dialog).getByRole('button', { name: 'Stimme 2 entfernen' }));
      expect(within(dialog).queryByRole('textbox', { name: 'Name von Stimme 2' })).toBeNull();

      await user().click(within(dialog).getByRole('button', { name: 'Stimme hinzufügen' }));
      const added = within(dialog).getByRole('textbox', { name: 'Name von Stimme 2' });
      expect(added).toHaveValue('Stimme 2');
      await user().clear(added);
      await user().type(added, 'Herr Aydin');
      // The new voice has no stretch yet: its plus makes the first one.
      expect(within(dialog).queryByRole('button', { name: /Beispiel 1 von Stimme 2 anhören/ })).toBeNull();
      await user().click(within(dialog).getAllByRole('button', { name: 'Weiteres Beispiel hinzufügen' })[1]!);
      expect(within(dialog).getByRole('button', { name: /Beispiel 1 von Stimme 2 anhören/ })).toBeInTheDocument();

      await user().click(within(dialog).getByRole('button', { name: 'Speichern' }));
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      // „Herr Aydin“ is named, the first voice still has its default name.
      expect(screen.getByRole('button', { name: 'Sprecher anpassen: a.mp3, gespeichert, 1 ohne Namen' })).toBeInTheDocument();
    });

    // ORACLE: the developer's sketch (10.12.2026): the samples in a grid of equal columns (five where there is
    // room), row under row, and the plus a column of its own after the grid, not one of its cells.
    it('lays the samples out in a grid of equal columns, the plus in a column of its own beside it', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      const add = within(dialog).getAllByRole('button', { name: 'Weiteres Beispiel hinzufügen' })[0]!;
      await user().click(add);
      await user().click(add);
      // The fake's five samples and two more: seven chips, all in one grid.
      const chips = within(dialog).getAllByRole('button', { name: /^Beispiel \d von Stimme 1 anhören$/ });
      expect(chips).toHaveLength(7);
      // The DS ChipGrid lays them out (its own tests hold the columns): one grid, every chip in it.
      const grid = chips[0]!.closest('[data-slot="chip-grid-cells"]')!;
      expect(grid).not.toBeNull();
      expect(chips.every((chip) => chip.closest('[data-slot="chip-grid-cells"]') === grid)).toBe(true);
      // A chip's cell does not grow into the rest of its row.
      expect(chips[6]!.parentElement).not.toHaveClass('flex-1');
      // The plus is not a cell of the grid but the grid's action, a column of its own.
      expect(grid).not.toContainElement(add);
      expect(add.closest('[data-slot="chip-grid-action"]')).not.toBeNull();
    });

    // ORACLE: ki-chat's chip (read 3.12.2026): the pencil shows on the chip and opens the editor of that stretch
    // under the chips — where it starts and ends as mm:ss, and a way to take it out; the plus opens a new one.
    it('edits where a sample starts and ends, in mm:ss, and takes a sample out', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      const pencil = within(dialog).getByRole('button', { name: 'Beispiel 1 von Stimme 1 bearbeiten' });
      // ORACLE: the developer's screenshot (9.12.2026) — a rule parts the pencil from the label, as a split
      // button's chevron; it is only a line, hidden from assistive technology.
      const rule = pencil.parentElement!.querySelector('[data-orientation="vertical"]');
      expect(rule).not.toBeNull();
      expect(rule).not.toHaveAttribute('role', 'separator');
      await user().click(pencil);

      // The fake's first stretch of the first voice is 0 s to 4 s.
      const start = within(dialog).getByRole('textbox', { name: 'Anfang' });
      const end = within(dialog).getByRole('textbox', { name: 'Ende' });
      // ORACLE: ki-chat's editor („Start:“, „End:“, read 9.12.2026) — the colon on the label, in German here;
      // the fields' names stay without it.
      expect(within(dialog).getByText('Anfang').closest('label')).toHaveTextContent(/^Anfang:$/);
      expect(within(dialog).getByText('Ende').closest('label')).toHaveTextContent(/^Ende:$/);
      expect(start).toHaveValue('00:00');
      expect(end).toHaveValue('00:04');

      await user().clear(end);
      await user().type(end, '01:05');
      await user().tab();
      expect(end).toHaveValue('01:05');
      // A text that is no time is put back.
      await user().clear(start);
      await user().type(start, 'abc');
      await user().tab();
      expect(start).toHaveValue('00:00');

      // The trash asks in its place, as ki-chat: ✕ keeps the sample, ✓ takes it out.
      await user().click(within(dialog).getByRole('button', { name: 'Beispiel löschen' }));
      await user().click(within(dialog).getByRole('button', { name: 'Abbrechen' }));
      expect(within(dialog).getByRole('textbox', { name: 'Anfang' })).toBeInTheDocument();
      await user().click(within(dialog).getByRole('button', { name: 'Beispiel löschen' }));
      await user().click(within(dialog).getByRole('button', { name: 'Bestätigen' }));
      expect(within(dialog).queryByRole('textbox', { name: 'Anfang' })).toBeNull();
      expect(within(dialog).getAllByRole('button', { name: /Beispiel \d von Stimme 1 anhören/ })).toHaveLength(4);
    });

    // ORACLE: ki-chat's sample editor (the developer's screenshots, 8.12.2026): the file's waveform with the
    // stretch's two handles over the start and end fields; a handle moved moves the time in its field.
    it('moves the start of a sample with the handle on the waveform, and the field follows', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      await user().click(within(dialog).getByRole('button', { name: 'Beispiel 1 von Stimme 1 bearbeiten' }));
      // The browser reports the file's length once its metadata is in.
      const audio = dialog.querySelector('audio')!;
      Object.defineProperty(audio, 'duration', { value: 120, configurable: true });
      act(() => { audio.dispatchEvent(new Event('loadedmetadata')); });

      const handle = await within(dialog).findByRole('slider', { name: 'Anfang des Ausschnitts' });
      act(() => handle.focus());
      await user().keyboard('{ArrowRight}');
      // The fake's first stretch is 0 s to 4 s: the start is a second later now.
      expect(within(dialog).getByRole('textbox', { name: 'Anfang' })).toHaveValue('00:01');
      expect(within(dialog).getByRole('slider', { name: 'Anfang des Ausschnitts' })).toHaveAttribute('aria-valuenow', '1');
    });

    // ORACLE: ki-chat's css/transcript.css (read 8.12.2026): the sample that plays is tinted and shows a speaker
    // whose arcs come in turn (`.snippet-chip.is-playing .playing-animation`).
    it('marks the sample that plays with the sounding speaker, and only that one', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      const first = within(dialog).getByRole('button', { name: 'Beispiel 1 von Stimme 1 anhören' });
      expect(first.querySelector('[data-slot=playing-indicator]')).toBeNull();
      await user().click(first);
      expect(first).toHaveAttribute('aria-pressed', 'true');
      expect(first.querySelector('[data-slot=playing-indicator]')).not.toBeNull();
      expect(dialog.querySelectorAll('[data-slot=playing-indicator]')).toHaveLength(1);
      // While it plays the chip has no pencil (the whole label shows); the other chips keep theirs.
      expect(within(dialog).queryByRole('button', { name: 'Beispiel 1 von Stimme 1 bearbeiten' })).toBeNull();
      expect(within(dialog).getByRole('button', { name: 'Beispiel 2 von Stimme 1 bearbeiten' })).toBeInTheDocument();
      await user().click(first);
      expect(first.querySelector('[data-slot=playing-indicator]')).toBeNull();
      expect(within(dialog).getByRole('button', { name: 'Beispiel 1 von Stimme 1 bearbeiten' })).toBeInTheDocument();
    });

    it('opens the editor of a new sample at once, a stretch after the last one', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      await user().click(within(dialog).getAllByRole('button', { name: 'Weiteres Beispiel hinzufügen' })[0]!);
      // The fake's last stretch is 48 s to 52 s; the new one starts 8 s after it.
      expect(within(dialog).getByRole('textbox', { name: 'Anfang' })).toHaveValue('01:00');
      expect(within(dialog).getByRole('textbox', { name: 'Ende' })).toHaveValue('01:04');
      expect(within(dialog).getAllByRole('button', { name: /Beispiel \d von Stimme 1 anhören/ })).toHaveLength(6);
      // No „Fertig“, as ki-chat: the chip's pencil closes the editor again.
      expect(within(dialog).queryByRole('button', { name: 'Fertig' })).toBeNull();
      await user().click(within(dialog).getByRole('button', { name: 'Beispiel 6 von Stimme 1 bearbeiten' }));
      expect(within(dialog).queryByRole('textbox', { name: 'Anfang' })).toBeNull();
    });

    it('leaves the voices as they were when the dialog is closed', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: true });
      const dialog = await openDialog(input);
      await user().click(within(dialog).getByRole('button', { name: 'Stimme 1 entfernen' }));
      // The footer's „Schließen“ has the word on it; the dialog's cross in the corner has only the name.
      const close = within(dialog).getAllByRole('button', { name: 'Schließen' }).find((button) => button.textContent === 'Schließen');
      await user().click(close!);
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      // Closed without saving: nothing changed, the button stays grey.
      const button = screen.getByRole('button', { name: 'Sprecher anpassen: a.mp3, 2 ohne Namen' });
      expect(button).not.toHaveClass('bg-success-container');
    });

    it('has no button where the server offers no analysis, and none on a started file', async () => {
      themeMock.t = german;
      const { input } = renderView({ speakerAnalysis: false });
      await screen.findByText('Audiodatei hierher ziehen');
      await user().upload(input(), audio('a.mp3'));
      expect(await screen.findByText('Bereit für Transkription')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /Sprecher anpassen/ })).toBeNull();
    });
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
    expect(await screen.findByText(named('alt.mp3'))).toBeInTheDocument();
    expect(screen.queryByRole('slider')).toBeNull();
  });

  it('takes files dropped anywhere on the page, but once when the drop area took them', async () => {
    renderView();
    await screen.findByText('transcriptionFilesEmpty');
    const dropped = (name: string) => ({
      dataTransfer: { files: [audio(name)], types: ['Files'] },
    });
    // Beside the drop area: the page takes the file.
    fireEvent.drop(document.body, dropped('a.mp3'));
    expect(await screen.findByText(named('a.mp3'))).toBeInTheDocument();
    // On the drop area: it takes the file and the page leaves it alone (no "already in the list").
    fireEvent.drop(screen.getByText('transcriptionDropTitle'), dropped('b.mp3'));
    expect(await screen.findByText(named('b.mp3'))).toBeInTheDocument();
    expect(toastMock.error).not.toHaveBeenCalled();
    expect(screen.getAllByText(named('b.mp3'))).toHaveLength(1);
  });

  describe('transcripts', () => {
    const groupOf = (name: string) => within(screen.getByRole('region', { name }));

    /** Two transcripts from the server, each with one file that stopped (so its transcript can still take files). */
    const twoStopped = {
      jobs: ['j1', 'j2'].map((id, index) => ({
        id, filename: `alt${index + 1}.mp3`, size: 3 * MB, mimeType: 'audio/mpeg', duration: 94,
        status: 'failed' as const, progress: null, error: { code: 'transcription_failed', message: 'x' },
        createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
      })),
    };

    it('starts with one transcript, and keeps it, saying it is empty, when its last file is removed', async () => {
      themeMock.t = german;
      const { input } = renderView();
      await screen.findByText('Audiodatei hierher ziehen');
      await user().upload(input(), audio('a.mp3'));
      expect(await screen.findByRole('region', { name: 'Transkript 1' })).toBeInTheDocument();
      expect(groupOf('Transkript 1').getByText(named('a.mp3'))).toBeInTheDocument();

      await act(() => vi.advanceTimersByTimeAsync(400));
      await user().click(screen.getByRole('button', { name: 'Datei a.mp3 entfernen' }));
      expect(screen.getByRole('region', { name: 'Transkript 1' })).toBeInTheDocument();
      expect(groupOf('Transkript 1').getByText(/Noch keine Dateien/)).toBeInTheDocument();
    });

    // ORACLE: ki-chat's page (read 3.12.2026) — the plus of a transcript makes a new, empty one at the end.
    it('makes a new empty transcript with the plus, and the next files go to the last one', async () => {
      themeMock.t = german;
      const { input } = renderView();
      await screen.findByText('Audiodatei hierher ziehen');
      await user().upload(input(), audio('a.mp3'));
      await user().click(await screen.findByRole('button', { name: 'Neues Transkript hinzufügen' }));
      expect(screen.getByRole('region', { name: 'Transkript 2' })).toBeInTheDocument();
      expect(groupOf('Transkript 2').getByText(/Noch keine Dateien/)).toBeInTheDocument();

      await user().upload(input(), audio('b.mp3', 1000, 2));
      expect(groupOf('Transkript 2').getByText(named('b.mp3'))).toBeInTheDocument();
      expect(groupOf('Transkript 1').queryByText(named('b.mp3'))).toBeNull();
    });

    it('has no plus on a finished transcript, which opens from its row instead', async () => {
      themeMock.t = german;
      renderView({
        jobs: [
          {
            id: 'j1', filename: 'alt.mp3', size: 3 * MB, mimeType: 'audio/mpeg', duration: 94,
            status: 'completed', progress: { percent: 100 }, error: null,
            createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
          },
        ],
      });
      expect(await screen.findByRole('button', { name: 'Transkript 1 öffnen' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Neues Transkript hinzufügen' })).toBeNull();
    });

    // ORACLE: COMPONENT_GUIDELINES „Tooltip“ — an icon-only button says what it does in a DS tooltip on
    // hover and focus; its name (aria-label) stays.
    it('names the transcript trash in a tooltip', async () => {
      themeMock.t = german;
      renderView(twoStopped);
      const trash = await screen.findByRole('button', { name: 'Transkript 1 löschen' });
      await user().hover(trash);
      expect(await screen.findByRole('tooltip', { name: 'Transkript 1 löschen' })).toBeInTheDocument();
    });

    it('names the remove of a file in a tooltip', async () => {
      themeMock.t = german;
      renderView(twoStopped);
      const remove = await screen.findByRole('button', { name: 'Datei alt1.mp3 entfernen' });
      await user().hover(remove);
      expect(await screen.findByRole('tooltip', { name: 'Datei alt1.mp3 entfernen' })).toBeInTheDocument();
    });

    it('deletes an empty transcript at once, and numbers the others anew', async () => {
      themeMock.t = german;
      renderView(twoStopped);
      expect(await screen.findByRole('region', { name: 'Transkript 2' })).toBeInTheDocument();
      // The first transcript's only file has a job: removing it asks first, and leaves the transcript empty.
      await user().click(screen.getByRole('button', { name: 'Datei alt1.mp3 entfernen' }));
      expect(showConfirm).toHaveBeenCalledTimes(1);
      await waitFor(() => expect(groupOf('Transkript 1').getByText(/Noch keine Dateien/)).toBeInTheDocument());

      await user().click(screen.getByRole('button', { name: 'Transkript 1 löschen' }));
      // An empty transcript goes without a question; what was the second is the first now, with its file.
      expect(showConfirm).toHaveBeenCalledTimes(1);
      expect(screen.queryByRole('region', { name: 'Transkript 2' })).toBeNull();
      expect(groupOf('Transkript 1').getByText(named('alt2.mp3'))).toBeInTheDocument();
    });

    it('asks before it deletes a transcript of files not yet started too, and names every file', async () => {
      themeMock.t = german;
      const { input } = renderView();
      await screen.findByText('Audiodatei hierher ziehen');
      await user().upload(input(), [audio('huckfinn_01.mp3'), audio('huckfinn_02.mp3')]);
      showConfirm.mockResolvedValueOnce(false);
      await user().click(await screen.findByRole('button', { name: 'Transkript 1 löschen' }));
      expect(showConfirm).toHaveBeenLastCalledWith(
        'Transkript mit „huckfinn_01.mp3“, „huckfinn_02.mp3“ wirklich löschen? Laufende Transkriptionsaufträge werden abgebrochen und die hochgeladenen Dateien entfernt.',
        'Transkript löschen',
        { tone: 'destructive', confirmLabel: 'Löschen' },
      );
      // Refused: the files stay.
      expect(screen.getByText(named('huckfinn_01.mp3'))).toBeInTheDocument();
    });

    it('asks before it deletes a transcript with files, naming them, and deletes its jobs on the server', async () => {
      themeMock.t = german;
      const { input, api } = renderView();
      const deleteJob = vi.spyOn(api, 'deleteJob');
      await screen.findByText('Audiodatei hierher ziehen');
      await user().upload(input(), audio('a.mp3'));
      await user().click(await screen.findByRole('button', { name: 'Transkription starten' }));
      await act(() => vi.advanceTimersByTimeAsync(50));

      showConfirm.mockResolvedValueOnce(false);
      await user().click(screen.getByRole('button', { name: 'Transkript 1 löschen' }));
      expect(deleteJob).not.toHaveBeenCalled();
      expect(screen.getByText(named('a.mp3'))).toBeInTheDocument();

      await user().click(screen.getByRole('button', { name: 'Transkript 1 löschen' }));
      await waitFor(() => expect(deleteJob).toHaveBeenCalledWith('fake-job-1'));
      await waitFor(() => expect(screen.queryByText(named('a.mp3'))).toBeNull());
      expect(showConfirm).toHaveBeenLastCalledWith(
        'Transkript mit „a.mp3“ wirklich löschen? Laufende Transkriptionsaufträge werden abgebrochen und die hochgeladenen Dateien entfernt.',
        'Transkript löschen',
        { tone: 'destructive', confirmLabel: 'Löschen' },
      );
    });
  });

  // ORACLE: ki-chat's file list (the developer's screenshot, 10.12.2026): a transcript of several files has one
  // button, „Transcript 1 öffnen", for the text of all of them, and it shows once every file is done.
  it('opens a transcript of several files with one button, once all its files are finished', async () => {
    themeMock.t = german;
    const part = (id: string, filename: string, order: number, status: 'completed' | 'transcribing') => ({
      id, filename, size: 3 * MB, mimeType: 'audio/mpeg', duration: status === 'completed' ? 94 : null,
      groupId: 'g1', groupName: 'Transkript 1', groupOrder: order,
      status, progress: { percent: status === 'completed' ? 100 : 10 }, error: null,
      createdAt: '2026-12-01T10:00:00Z', updatedAt: '2026-12-01T10:00:00Z', expiresAt: null,
    });
    const view = renderView({ jobs: [part('j1', 'teil1.mp3', 0, 'completed'), part('j2', 'teil2.mp3', 1, 'transcribing')] });
    await screen.findByText(named('teil2.mp3'));
    // The second file still runs: nothing to open yet, not even the first file's text.
    expect(screen.queryByRole('button', { name: /öffnen$/ })).toBeNull();
    view.unmount();

    renderView({ jobs: [part('j1', 'teil1.mp3', 0, 'completed'), part('j2', 'teil2.mp3', 1, 'completed')] });
    await user().click(await screen.findByRole('button', { name: 'Transkript 1 öffnen' }));
    expect(onOpenTranscriptionResult).toHaveBeenCalledWith('g1');
    expect(screen.getAllByRole('button', { name: /öffnen$/ })).toHaveLength(1);
  });

  it('opens a single finished file without a group as a transcript of its own', async () => {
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
    await user().click(await screen.findByRole('button', { name: 'transcriptionOpenGroup' }));
    expect(onOpenTranscriptionResult).toHaveBeenCalledWith('j1');
    // A job without a group is a transcript of its own (its id is the job's): only the finished one opens.
    expect(screen.getAllByRole('button', { name: 'transcriptionOpenGroup' })).toHaveLength(1);
  });

  it('asks before it removes a file that is not started yet too, in the words of ki-chat', async () => {
    themeMock.t = german;
    const { input } = renderView();
    await screen.findByText('Audiodatei hierher ziehen');
    await user().upload(input(), audio('a.mp3'));
    showConfirm.mockResolvedValueOnce(false);
    await user().click(await screen.findByRole('button', { name: 'Datei a.mp3 entfernen' }));
    expect(showConfirm).toHaveBeenLastCalledWith(
      '„a.mp3“ wirklich löschen? Der Transkriptionsauftrag wird abgebrochen und die hochgeladene Datei entfernt.',
      'Auftrag löschen',
      { tone: 'destructive', confirmLabel: 'Löschen' },
    );
    expect(screen.getByText(named('a.mp3'))).toBeInTheDocument();
    await user().click(screen.getByRole('button', { name: 'Datei a.mp3 entfernen' }));
    await waitFor(() => expect(screen.queryByText(named('a.mp3'))).toBeNull());
  });

  it('asks before it deletes a file that has a job on the server', async () => {
    const { input, api } = renderView();
    const deleteJob = vi.spyOn(api, 'deleteJob');
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('a.mp3'));
    await user().click(await screen.findByRole('button', { name: 'transcriptionStart' }));
    await act(() => vi.advanceTimersByTimeAsync(50));

    showConfirm.mockResolvedValueOnce(false);
    await user().click(screen.getByRole('button', { name: 'transcriptionRemoveNamed' }));
    expect(deleteJob).not.toHaveBeenCalled();
    expect(screen.getByText(named('a.mp3'))).toBeInTheDocument();

    await user().click(screen.getByRole('button', { name: 'transcriptionRemoveNamed' }));
    await waitFor(() => expect(deleteJob).toHaveBeenCalledWith('fake-job-1'));
    await waitFor(() => expect(screen.queryByText(named('a.mp3'))).toBeNull());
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
    expect(await screen.findByText(named('alt.mp3'))).toBeInTheDocument();
    expect(screen.getByText('transcriptionPhaseCompleted')).toBeInTheDocument();
    // No bytes in this browser: nothing to try again, only to remove.
    expect(screen.queryByRole('button', { name: 'transcriptionRetryNamed' })).toBeNull();
  });
});

describe('TranscriptionView: the settings in the frame', () => {
  const original = window.matchMedia;
  /** `phone`: below `md`; `wide`: from 1280px, room for the column beside the list. */
  const screenOf = ({ phone = false, wide = false }: { phone?: boolean; wide?: boolean }) => {
    window.matchMedia = ((query: string) => ({
      matches: query.includes('max-width') ? phone : query.includes('min-width: 1280px') ? wide : false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })) as unknown as typeof window.matchMedia;
  };
  const frame = { register: vi.fn(), slot: null as HTMLElement | null, close: vi.fn() };
  const renderFramed = async () => {
    const api = createFakeApi({ stepMs: 10, answersPerStage: 2, speakerAnalysis: false });
    const view = render(
      <ChromeSheetContext.Provider value={frame}>
        <TranscriptionView api={api} />
      </ChromeSheetContext.Provider>,
    );
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(view.container.querySelector('input[type="file"]') as HTMLInputElement, audio('Interview.mp3'));
    await screen.findByText(named('Interview.mp3'));
    return view;
  };
  afterEach(() => {
    window.matchMedia = original;
    frame.slot = null;
  });

  it('shows a column beside the list on a wide screen, and the button in the toolbar hides it', async () => {
    screenOf({ wide: true });
    await renderFramed();
    const column = await screen.findByRole('complementary', { name: 'transcriptionSettingsLabel' });
    expect(within(column).getByText('transcriptionLanguage')).toBeInTheDocument();
    const button = screen.getByRole('button', { name: 'transcriptionSettingsTitle' });
    expect(button).toHaveAttribute('aria-pressed', 'true');
    await user().click(button);
    expect(screen.queryByRole('complementary', { name: 'transcriptionSettingsLabel' })).toBeNull();
    expect(button).toHaveAttribute('aria-pressed', 'false');
    await user().click(button);
    expect(await screen.findByRole('complementary', { name: 'transcriptionSettingsLabel' })).toBeInTheDocument();
  });

  it('opens a card from the button on a medium screen, with the list at its full width', async () => {
    screenOf({});
    await renderFramed();
    expect(screen.queryByRole('complementary', { name: 'transcriptionSettingsLabel' })).toBeNull();
    expect(screen.queryByText('transcriptionLanguage')).toBeNull();
    await user().click(screen.getByRole('button', { name: 'transcriptionSettingsTitle' }));
    const card = await screen.findByRole('dialog', { name: 'transcriptionSettingsLabel' });
    expect(within(card).getByText('transcriptionLanguage')).toBeInTheDocument();
  });

  it('hands the settings to the frame’s sheet on a phone, with no column and no button in the page', async () => {
    screenOf({ phone: true });
    const slot = document.createElement('div');
    document.body.append(slot);
    frame.slot = slot;
    try {
      await renderFramed();
      expect(screen.queryByRole('complementary', { name: 'transcriptionSettingsLabel' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'transcriptionSettingsTitle' })).toBeNull();
      expect(await within(slot).findByText('transcriptionLanguage')).toBeInTheDocument();
      expect(frame.register).toHaveBeenCalledWith(
        expect.objectContaining({ title: 'transcriptionSettingsTitle', label: 'transcriptionSettingsLabel' }),
      );
    } finally {
      slot.remove();
    }
  });
});

describe('TranscriptionView: the sidebar list of finished transcriptions', () => {
  it('tells the list to read again when a file finishes', async () => {
    const { input, api } = renderView();
    await screen.findByText('transcriptionFilesEmpty');
    await user().upload(input(), audio('Interview.mp3'));
    await screen.findByText(named('Interview.mp3'));
    // A file that is only chosen is no finished transcription: nothing to tell yet.
    expect(refreshTranscriptionHistory).not.toHaveBeenCalled();
    await user().click(screen.getByRole('button', { name: 'transcriptionStart' }));
    await act(() => vi.advanceTimersByTimeAsync(30_000));
    expect(screen.getByText('transcriptionPhaseCompleted')).toBeInTheDocument();
    expect(refreshTranscriptionHistory).toHaveBeenCalledTimes(1);
    expect(refreshTranscriptionHistory).toHaveBeenCalledWith(api);
  });
});
