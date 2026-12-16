import { describe, it, expect, vi, afterEach, beforeAll, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { ChromeSheetContext } from '../components/shell/chromeSheetContext';
import { TranslatorView } from './TranslatorView';
import { resetTranslatorConfig } from '../components/translator/translatorConfig';
import { SESSION_KEY, TYPING_PAUSE_MS, type TranslatorApi } from '../components/translator/translatorStore';
import type { RephraseRequest, TranslateRequest } from '../components/translator/types';

vi.mock('axios');
vi.mock('../api', () => ({ API_BASE_URL: '' }));
vi.mock('../hooks/useReducedMotion', () => ({ useReducedMotion: () => false, getMotionProps: () => ({}) }));
// The shell is the subject of its own tests; here the page is.
vi.mock('../components/shell/AppChrome', () => ({
  AppChrome: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
const themeMock = { t: (k: string) => k, language: 'en' as const };
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const authMock = { token: 'tok', user: { id: 'user-1', username: 'grace', role: 'user' } };
vi.mock('../contexts/AuthContext', () => ({ useAuth: () => authMock }));
const toastMock = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
vi.mock('../contexts/ToastContext', () => ({ useToast: () => toastMock }));
vi.mock('../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm: vi.fn() }) }));

/*
 * The translator page. ORACLE: docs/api-contracts/translator.md — the page shows while
 * `config.enabled` and says so when it is off; a text travels as its sentences, each with the
 * whitespace that follows it, and the answer has one string per sentence; the limits come from
 * `config.limits`. The request bodies are written out by hand.
 */
const CONFIG = {
  enabled: true,
  defaultTargetLanguage: 'de',
  languages: [
    { code: 'de', name: 'German' },
    { code: 'en-gb', name: 'English (UK)' },
  ],
  glossaryLanguages: ['de', 'en'],
  model: 'm',
  modelSource: 'fastTier',
  limits: {
    textMax: 50000,
    segmentsMax: 5000,
    detectSampleMax: 500,
    suggestTextMax: 2000,
    glossariesPerRequestMax: 20,
    glossaryImportMaxBytes: 5242880,
  },
};

class MemoryStorage implements Storage {
  private data = new Map<string, string>();
  get length() {
    return this.data.size;
  }
  clear() {
    this.data.clear();
  }
  getItem(k: string) {
    return this.data.get(k) ?? null;
  }
  key(i: number) {
    return Array.from(this.data.keys())[i] ?? null;
  }
  removeItem(k: string) {
    this.data.delete(k);
  }
  setItem(k: string, v: string) {
    this.data.set(k, v);
  }
}

function answer(config: Record<string, unknown> | Error, glossaries: unknown[] = []) {
  vi.mocked(axios.get).mockImplementation(async (url: string) => {
    if (url.endsWith('/api/translator/config')) {
      if (config instanceof Error) throw config;
      return { data: config };
    }
    if (url.endsWith('/api/glossaries')) return { data: { glossaries, languages: ['de', 'en'] } };
    return { data: {} };
  });
}

function makeApi() {
  const api: TranslatorApi = {
    translate: vi.fn(async (request: TranslateRequest) => ({
      text: request.text.map((sentence) => `EN:${sentence.trim()} `),
      detectedSource: 'de' as const,
    })),
    rephrase: vi.fn(async (request: RephraseRequest) => ({
      text: request.text.map((s) => s.toUpperCase()),
      detectedLanguage: 'de' as const,
    })),
    detect: vi.fn(async () => 'de' as const),
    suggest: vi.fn(async () => []),
  };
  return api;
}

beforeAll(() => {
  // jsdom does no layout; the markdown field (ProseMirror) measures the selection.
  const emptyRects = () => Object.assign([], { item: () => null }) as unknown as DOMRectList;
  Range.prototype.getClientRects = emptyRects;
  Range.prototype.getBoundingClientRect = () => new DOMRect();
  (Text.prototype as unknown as { getClientRects: () => DOMRectList }).getClientRects = emptyRects;
  document.elementFromPoint = () => null;
});

beforeEach(() => {
  vi.mocked(axios.get).mockReset();
  resetTranslatorConfig();
  Object.defineProperty(window, 'sessionStorage', { value: new MemoryStorage(), configurable: true, writable: true });
  // Live editing and formatting start on; most tests are about the plain, manual flow.
  window.sessionStorage.setItem(SESSION_KEY, JSON.stringify({ version: 2, userId: 'user-1', live: false, formatted: false }));
  Element.prototype.scrollIntoView = vi.fn();
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
});

/** How long a wait may take on a busy machine, and a test that clicks through several views. */
const SLOW = 10_000;
const TEST_TIMEOUT = 25_000;

describe('TranslatorView', () => {
  it('says so when the extension is off, and shows no text board', async () => {
    answer({ ...CONFIG, enabled: false });
    render(<TranslatorView api={makeApi()} />);
    expect(await screen.findByText('translatorDisabled')).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  it('says so when the config cannot be read (a role without the permission)', async () => {
    answer(new Error('403'));
    render(<TranslatorView api={makeApi()} />);
    expect(await screen.findByText('translatorUnavailable')).toBeInTheDocument();
  });

  it('offers both modes by their names and starts in translating, into the language opposite the UI', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    const mode = await screen.findByRole('group', { name: 'translatorMode' });
    expect(mode).toHaveTextContent('translatorModeTranslate');
    expect(mode).toHaveTextContent('translatorModeRephrase');
    expect(screen.getByRole('button', { name: 'translatorModeTranslate' })).toHaveAttribute('aria-pressed', 'true');
    // Nothing starred and an English UI: the preferred target is German.
    expect(await screen.findByRole('button', { name: /translatorTarget: translatorLang_de/ })).toBeInTheDocument();
  });

  it('stars a preferred target in the target menu, without choosing the row, and unstars it again', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    await userEvent.click(await screen.findByRole('button', { name: /translatorTarget: translatorLang_de/ }));
    const menu = (await screen.findAllByRole('menuitemradio'))[0]!.closest('[role="menu"]') as HTMLElement;
    // The default is marked as preferred; another language offers its star.
    expect(within(menu).getByRole('button', { name: 'translatorStarredDefaultTarget: translatorLang_de' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    await userEvent.click(within(menu).getByRole('button', { name: 'translatorStarTarget: translatorLang_fr' }));
    // The menu stays open; the starred language is now the target and the preferred one.
    expect(within(menu).getByRole('menuitemradio', { name: /translatorLang_fr/ })).toHaveAttribute('aria-checked', 'true');
    const star = within(menu).getByRole('button', { name: 'translatorUnstarTarget: translatorLang_fr' });
    expect(star).toHaveAttribute('aria-pressed', 'true');
    // Starring it again goes back to the default.
    await userEvent.click(star);
    expect(within(menu).getByRole('menuitemradio', { name: /translatorLang_de/ })).toHaveAttribute('aria-checked', 'true');
  });

  it('turns an English text into the preferred German, a German one into English', async () => {
    answer(CONFIG);
    const api = makeApi();
    vi.mocked(api.detect).mockResolvedValue('en-gb');
    render(<TranslatorView api={api} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Good morning, see you soon.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    await waitFor(() => expect(api.translate).toHaveBeenCalledTimes(1));
    // Plain English stays "Automatisch"; the target is German all the same, never English.
    expect(vi.mocked(api.translate).mock.calls[0][0]).toMatchObject({ source: null, target: 'de' });
  });

  it('translates a text sentence by sentence and shows the answer', async () => {
    answer(CONFIG);
    const api = makeApi();
    render(<TranslatorView api={api} />);
    const source = await screen.findByLabelText('translatorText');
    await userEvent.type(source, 'Guten Morgen. Bis bald.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));

    await waitFor(() => expect(api.translate).toHaveBeenCalledTimes(1));
    const request = vi.mocked(api.translate).mock.calls[0][0];
    expect(request.text).toEqual(['Guten Morgen. ', 'Bis bald.']);
    // The text is detected as German, the preferred target (an English UI) is German too: source
    // and target never match, so the target is British English.
    expect(request.source).toBe('de');
    expect(request.target).toBe('en-gb');
    expect(request.glossaryIds).toEqual([]);
    await waitFor(() =>
      expect(screen.getByRole('textbox', { name: 'translatorResult' })).toHaveTextContent(
        'EN:Guten Morgen. EN:Bis bald.',
      ),
    );
    // Nothing changed since: the button is off until the text or a setting does.
    expect(screen.getByRole('button', { name: 'translatorTranslate' })).toBeDisabled();
  });

  it('opens the sentence menu from the keyboard, on the sentence the caret is in', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Guten Morgen. Bis bald.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    const board = await screen.findByRole('textbox', { name: 'translatorResult' });
    await waitFor(() => expect(board).toHaveTextContent('EN:Guten Morgen. EN:Bis bald.'));
    expect(board).toHaveAttribute('aria-keyshortcuts', 'Alt+Enter Shift+F10');
    expect(board).toHaveAccessibleDescription('translatorSentenceMenuHint');

    // The caret is in the second sentence.
    const second = board.querySelectorAll('.sentence-item')[1] as HTMLElement;
    const walker = document.createTreeWalker(second, NodeFilter.SHOW_TEXT);
    let text = walker.nextNode() as Text;
    while ((text.textContent?.length ?? 0) < 4) text = walker.nextNode() as Text;
    board.focus();
    window.getSelection()?.setBaseAndExtent(text, 3, text, 3);
    fireEvent.keyDown(board, { key: 'Enter', altKey: true });

    const toolbar = await screen.findByRole('toolbar', { name: 'translatorSentenceMenu' });
    // Focus went into it, so the arrow keys work at once.
    await waitFor(() => expect(toolbar.contains(document.activeElement)).toBe(true));
    // On the first action that can be used: nothing was changed yet, so not the undo.
    const rephrase = within(toolbar).getByRole('button', { name: 'translatorSentenceRephrase' });
    expect(rephrase).toHaveFocus();
    await userEvent.keyboard('{ArrowRight}');
    expect(toolbar.contains(document.activeElement)).toBe(true);
    expect(rephrase).not.toHaveFocus();
    await userEvent.keyboard('{ArrowLeft}');
    expect(rephrase).toHaveFocus();

    // Escape closes it and gives the focus back to the board.
    await userEvent.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('toolbar')).toBeNull());
    expect(board).toHaveFocus();
  });

  it('does not open the sentence menu from the keyboard without a caret in the result', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Guten Morgen.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    const board = await screen.findByRole('textbox', { name: 'translatorResult' });
    await waitFor(() => expect(board).toHaveTextContent('EN:Guten Morgen.'));
    window.getSelection()?.removeAllRanges();
    fireEvent.keyDown(board, { key: 'F10', shiftKey: true });
    expect(screen.queryByRole('toolbar')).toBeNull();
  });

  it('leaves the result board alone while it is typed in, and lays it out again once typing pauses', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Guten Morgen. Bis bald.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    const board = await screen.findByRole('textbox', { name: 'translatorResult' });
    await waitFor(() => expect(board).toHaveTextContent('EN:Guten Morgen. EN:Bis bald.'));

    // jsdom has no `innerText`: the board's text stands in for it.
    Object.defineProperty(board, 'innerText', { get: () => board.textContent ?? '', configurable: true });
    const sentence = board.querySelector('.sentence-item');
    expect(sentence).not.toBeNull();
    board.append(document.createTextNode('Neu.'));
    fireEvent.input(board);

    // Under the fingers: the same elements, not a board built anew with every keystroke.
    expect(board.querySelector('.sentence-item')).toBe(sentence);
    expect(board.textContent).toContain('Neu.');
    expect(board.querySelectorAll('.sentence-item')).toHaveLength(2);
    await waitFor(() => expect(board.querySelector('.sentence-item')).not.toBe(sentence), {
      timeout: TYPING_PAUSE_MS + 2000,
    });
    // The new words are a sentence of their own now.
    expect(board.querySelectorAll('.sentence-item')).toHaveLength(3);
    expect(board.textContent).toContain('Neu.');
  });

  it('keeps the text in the tab’s session', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Hallo');
    const stored = JSON.parse(window.sessionStorage.getItem(SESSION_KEY) ?? '{}');
    expect(stored.translate.source).toBe('Hallo');
  });

  it('stores the session with its user, and takes it back for that user', async () => {
    answer(CONFIG);
    const first = render(<TranslatorView api={makeApi()} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Hallo');
    expect(JSON.parse(window.sessionStorage.getItem(SESSION_KEY) ?? '{}').userId).toBe('user-1');
    first.unmount();

    render(<TranslatorView api={makeApi()} />);
    expect(await screen.findByLabelText('translatorText')).toHaveValue('Hallo');
  });

  it('shows nobody the text of another user left in the tab, and deletes it', async () => {
    answer(CONFIG);
    window.sessionStorage.setItem(
      SESSION_KEY,
      JSON.stringify({ version: 2, userId: 'someone-else', live: false, formatted: false, mode: 'translate', translate: { source: 'Vertraulich' } }),
    );
    render(<TranslatorView api={makeApi()} />);
    // The defaults (formatted field), empty.
    expect(await screen.findByRole('textbox', { name: 'translatorText' })).toHaveTextContent(/^$/);
    expect(window.sessionStorage.getItem(SESSION_KEY)).toBeNull();
    expect(screen.queryByText('Vertraulich')).toBeNull();
  });

  it('does not write the session back when an answer arrives after sign-out and the page is gone', async () => {
    answer(CONFIG);
    let release!: () => void;
    const api = makeApi();
    vi.mocked(api.translate).mockImplementation(
      (request: TranslateRequest) =>
        new Promise((resolve) => {
          release = () => resolve({ text: request.text.map((sentence) => `EN:${sentence}`), detectedSource: 'de' });
        }),
    );
    const view = render(<TranslatorView api={api} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Hallo Welt.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    await waitFor(() => expect(api.translate).toHaveBeenCalledTimes(1));

    // Signing out clears the tab's session, and the signed-in tree goes away with the request still open.
    window.sessionStorage.removeItem(SESSION_KEY);
    view.unmount();
    release();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(window.sessionStorage.getItem(SESSION_KEY)).toBeNull();
  });

  it('turns the swap button off while a translation is on its way', async () => {
    answer(CONFIG);
    let release!: () => void;
    const api = makeApi();
    vi.mocked(api.translate).mockImplementation(
      (request: TranslateRequest) =>
        new Promise((resolve) => {
          release = () => resolve({ text: request.text.map((sentence) => `EN:${sentence}`), detectedSource: 'de' });
        }),
    );
    render(<TranslatorView api={api} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Hallo Welt.');
    expect(screen.getByRole('button', { name: 'translatorSwap' })).toBeEnabled();
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    await waitFor(() => expect(api.translate).toHaveBeenCalledTimes(1));
    expect(screen.getByRole('button', { name: 'translatorSwap' })).toBeDisabled();
    release();
    await waitFor(() => expect(screen.getByRole('button', { name: 'translatorSwap' })).toBeEnabled());
  });

  it('shows a failed glossary list with a retry, and the dialog opens its buttons once it worked', async () => {
    let failing = true;
    vi.mocked(axios.get).mockImplementation(async (url: string) => {
      if (url.endsWith('/api/translator/config')) return { data: CONFIG };
      if (url.endsWith('/api/glossaries')) {
        if (failing) throw new Error('503');
        return { data: { glossaries: [], languages: ['de', 'en'] } };
      }
      return { data: {} };
    });
    render(<TranslatorView api={makeApi()} />);
    await userEvent.click(await screen.findByRole('button', { name: /translatorGlossariesTitle/ }, { timeout: SLOW }));
    expect(await screen.findByText('translatorGlossariesLoadFailed', undefined, { timeout: SLOW })).toBeInTheDocument();
    expect(screen.queryByRole('status')).toBeNull();

    failing = false;
    await userEvent.click(screen.getByRole('button', { name: 'translatorGlossariesRetry' }));
    await waitFor(() => expect(screen.queryByText('translatorGlossariesLoadFailed')).toBeNull(), { timeout: SLOW });
  }, TEST_TIMEOUT);

  it('switches to rewriting, which has its own text and sends a rephrase request', async () => {
    answer(CONFIG);
    const api = makeApi();
    render(<TranslatorView api={api} />);
    await userEvent.click(await screen.findByRole('button', { name: 'translatorModeRephrase' }));
    const source = await screen.findByLabelText('translatorRephraseText');
    await userEvent.type(source, 'Das ist gut.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorRephrase' }));
    await waitFor(() => expect(api.rephrase).toHaveBeenCalledTimes(1));
    expect(vi.mocked(api.rephrase).mock.calls[0][0]).toMatchObject({ text: ['Das ist gut.'], style: null, tone: null });
  });

  it('starts with live editing and formatting on', async () => {
    window.sessionStorage.removeItem(SESSION_KEY);
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    expect(await screen.findByRole('switch', { name: 'translatorLive' })).toBeChecked();
    expect(screen.getByRole('switch', { name: 'translatorFormatted' })).toBeChecked();
    expect(await screen.findByRole('textbox', { name: 'translatorText' })).not.toBeInstanceOf(HTMLTextAreaElement);
  }, TEST_TIMEOUT);

  it('keeps an empty result read-only while formatting is on', async () => {
    window.sessionStorage.setItem(SESSION_KEY, JSON.stringify({ version: 2, userId: 'user-1', live: false, formatted: true }));
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    expect(await screen.findByRole('region', { name: 'translatorResult' })).toBeInTheDocument();
    // The editable board stays behind it, out of sight, and is not the surface.
    expect(screen.getByRole('textbox', { name: 'translatorResult', hidden: true })).toHaveClass('hidden');
  }, TEST_TIMEOUT);

  it('offers formatting under the editing tools and shows the result as formatted markdown', async () => {
    answer(CONFIG);
    const api = makeApi();
    vi.mocked(api.translate).mockImplementation(async () => ({
      text: ['## Title\n\nSome **bold** text.'],
      detectedSource: 'de' as const,
    }));
    render(<TranslatorView api={api} />);
    const formatting = await screen.findByRole('switch', { name: 'translatorFormatted' });
    expect(formatting).not.toBeChecked();
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Hallo.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    const board = await screen.findByRole('textbox', { name: 'translatorResult' });
    await waitFor(() => expect(board).toHaveTextContent('## Title'));
    expect(screen.queryByRole('region', { name: 'translatorResult' })).toBeNull();

    await userEvent.click(formatting);
    const formatted = await screen.findByRole('region', { name: 'translatorResult' });
    expect(within(formatted).getByRole('heading', { level: 2, name: 'Title' })).toBeInTheDocument();
    expect(within(formatted).getByText('bold').tagName).toBe('STRONG');
    // The editable board stays mounted behind it, out of sight.
    expect(board).toHaveClass('hidden');

    await userEvent.click(formatting);
    expect(screen.queryByRole('region', { name: 'translatorResult' })).toBeNull();
    expect(board).not.toHaveClass('hidden');
    expect(board).toHaveTextContent('## Title');
  }, TEST_TIMEOUT);

  it('shows pasted HTML rendered with formatting on and raw with it off; sends, edits and copies the code', async () => {
    window.sessionStorage.setItem(SESSION_KEY, JSON.stringify({ version: 2, userId: 'user-1', live: false, formatted: true }));
    answer(CONFIG);
    const api = makeApi();
    vi.mocked(api.translate).mockImplementation(async (request: TranslateRequest) => ({
      text: request.text.map((block) => block.replace('Was ist ein IAM-System?', 'What is an IAM system?')),
      detectedSource: 'de' as const,
    }));
    render(<TranslatorView api={api} />);
    const html = '<h2>Identity and Access Management</h2>\n<div class="accordion-body"><strong>Was ist ein IAM-System?</strong></div>\n';
    const field = await screen.findByRole('textbox', { name: 'translatorText' });
    fireEvent.paste(field, { clipboardData: { getData: (type: string) => (type === 'text/plain' ? html : '') } });
    // Rendered, never parsed as markdown: a heading and bold text, the format named.
    const source = await screen.findByRole('region', { name: 'translatorText' });
    expect(within(source).getByRole('heading', { level: 2, name: 'Identity and Access Management' })).toBeInTheDocument();
    expect(within(source).getByText('Was ist ein IAM-System?').closest('strong')).not.toBeNull();
    expect(screen.getByText('HTML')).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    await waitFor(() => expect(api.translate).toHaveBeenCalledTimes(1), { timeout: SLOW });
    expect(vi.mocked(api.translate).mock.calls[0][0].text.join('')).toBe(html.trim());
    // The prompt is told it is HTML.
    expect(vi.mocked(api.translate).mock.calls[0][0].format).toBe('html');
    // The result rendered as well.
    const result = await screen.findByRole('region', { name: 'translatorResult' });
    const strong = (_: string, element: Element | null) => element?.tagName === 'STRONG' && element.textContent === 'What is an IAM system?';
    await waitFor(() => expect(within(result).getByText(strong)).toBeInTheDocument());
    // A word of the rendered result opens the sentence menu, word suggestions included.
    await userEvent.click(within(result).getByText('system'));
    expect(await screen.findByRole('button', { name: 'translatorSentenceReplaceWord' })).toBeEnabled();
    await userEvent.click(screen.getByRole('button', { name: 'translatorSentenceClose' }));

    // The clipboard gets the translated code, markup untouched.
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    const copies = screen.getAllByRole('button', { name: 'translatorCopy' });
    await userEvent.click(copies[copies.length - 1]);
    await waitFor(() => expect(writeText).toHaveBeenCalledTimes(1));
    expect(writeText).toHaveBeenCalledWith(
      '<h2>Identity and Access Management</h2>\n<div class="accordion-body"><strong>What is an IAM system?</strong></div>',
    );

    // An edit in the rendered source changes only that text in the code.
    const heading = within(source).getByText('Identity and Access Management');
    heading.textContent = 'Identitäts- & Zugriffsverwaltung';
    fireEvent.input(heading);
    // Raw: the code as it is, with the edit.
    await userEvent.click(screen.getByRole('switch', { name: 'translatorFormatted' }));
    const plain = await screen.findByRole('textbox', { name: 'translatorText' });
    expect(plain.tagName).toBe('TEXTAREA');
    expect(plain).toHaveValue(html.replace('Identity and Access Management', 'Identitäts- &amp; Zugriffsverwaltung'));
  }, TEST_TIMEOUT);

  it('writes the source formatted while formatting is on, and sends it as markdown', async () => {
    answer(CONFIG);
    const api = makeApi();
    render(<TranslatorView api={api} />);
    await userEvent.click(await screen.findByRole('switch', { name: 'translatorFormatted' }));
    const source = await screen.findByRole('textbox', { name: 'translatorText' });
    // A field of formatted text, not the plain one.
    expect(source.tagName).not.toBe('TEXTAREA');
    await userEvent.click(source);
    await userEvent.keyboard('## Hallo');
    expect(source.querySelector('h2')).toHaveTextContent('Hallo');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    await waitFor(() => expect(api.translate).toHaveBeenCalledTimes(1), { timeout: SLOW });
    expect(vi.mocked(api.translate).mock.calls[0][0].text.join('')).toMatch(/^## Hallo\s*$/);
  }, TEST_TIMEOUT);

  it('shows an existing source formatted when formatting goes on, and plain again when it goes off', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    const plain = await screen.findByLabelText('translatorText');
    expect(plain.tagName).toBe('TEXTAREA');
    await userEvent.type(plain, 'Hallo **Welt**');
    const formatting = screen.getByRole('switch', { name: 'translatorFormatted' });
    await userEvent.click(formatting);
    const formatted = await screen.findByRole('textbox', { name: 'translatorText' });
    expect(formatted.querySelector('strong')).toHaveTextContent('Welt');
    await userEvent.click(formatting);
    expect(await screen.findByLabelText('translatorText')).toHaveValue('Hallo **Welt**');
  }, TEST_TIMEOUT);

  it('shows the result formatted as well, beside the formatted source', async () => {
    answer(CONFIG);
    const api = makeApi();
    vi.mocked(api.translate).mockImplementation(async () => ({ text: ['- eins\n- zwei'], detectedSource: 'de' as const }));
    render(<TranslatorView api={api} />);
    await userEvent.click(await screen.findByRole('switch', { name: 'translatorFormatted' }));
    await userEvent.click(await screen.findByRole('textbox', { name: 'translatorText' }));
    await userEvent.keyboard('Hallo');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    const result = await screen.findByRole('region', { name: 'translatorResult' }, { timeout: SLOW });
    expect(within(result).getAllByRole('listitem')).toHaveLength(2);
  }, TEST_TIMEOUT);

  it('keeps “show changes” available with formatting on: the formatted result shows the changes, and plainly when they are off', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    await userEvent.click(await screen.findByRole('button', { name: 'translatorModeRephrase' }));
    const changes = await screen.findByRole('switch', { name: 'translatorShowChanges' });
    await userEvent.click(screen.getByRole('switch', { name: 'translatorFormatted' }));
    expect(changes).toBeEnabled();
    await userEvent.click(changes);
    expect(changes).toBeChecked();

    await userEvent.click(await screen.findByRole('textbox', { name: 'translatorRephraseText' }));
    await userEvent.keyboard('Das ist gut.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorRephrase' }));
    // Still the formatted result, with the changes (old → new) marked in it.
    const result = await screen.findByRole('region', { name: 'translatorRephrased' }, { timeout: SLOW });
    await waitFor(() => expect(result.querySelector('ins, del')).not.toBeNull());

    await userEvent.click(changes);
    await waitFor(() => expect(result.querySelector('ins, del')).toBeNull());
    expect(result).toHaveTextContent('DAS IST GUT.');
  }, TEST_TIMEOUT);

  it('follows the mode in its heading and subtitle', async () => {
    answer(CONFIG);
    render(<TranslatorView api={makeApi()} />);
    await screen.findByRole('textbox', { name: 'translatorText' });
    expect(screen.getByRole('heading', { name: 'translatorTitle' })).toBeInTheDocument();
    expect(screen.getByText('translatorDescription')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'translatorModeRephrase' }));
    expect(await screen.findByRole('heading', { name: 'translatorTitleRephrase' })).toBeInTheDocument();
    expect(screen.getByText('translatorDescriptionRephrase')).toBeInTheDocument();
    expect(screen.queryByText('translatorDescription')).toBeNull();
  }, TEST_TIMEOUT);

  describe('with the frame, from the tablet up', () => {
    const original = window.matchMedia;
    const slot = document.createElement('div');
    const frame = { register: vi.fn(), slot, close: vi.fn() };
    /** `wide`: the window is wide enough for the column beside the board. */
    const screenOf = (wide: boolean) => {
      window.matchMedia = ((query: string) => ({
        matches: query.includes('min-width: 1280px') ? wide : false,
        media: query,
        onchange: null,
        addListener: () => {},
        removeListener: () => {},
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      })) as unknown as typeof window.matchMedia;
    };
    const renderFramed = () =>
      render(
        <ChromeSheetContext.Provider value={frame}>
          <TranslatorView api={makeApi()} />
        </ChromeSheetContext.Provider>,
      );
    afterEach(() => {
      window.matchMedia = original;
    });

    it('shows the settings as a column beside the board on a wide screen, and the button in the row of the modes hides it', async () => {
      screenOf(true);
      answer(CONFIG);
      renderFramed();
      const column = await screen.findByRole('complementary', { name: 'translatorSettings' });
      expect(within(column).getByRole('switch', { name: 'translatorLive' })).toBeInTheDocument();
      const button = screen.getByRole('button', { name: 'translatorSettingsOpen' });
      expect(button).toHaveAttribute('aria-pressed', 'true');
      await userEvent.click(button);
      expect(screen.queryByRole('complementary', { name: 'translatorSettings' })).toBeNull();
      expect(button).toHaveAttribute('aria-pressed', 'false');
      await userEvent.click(button);
      expect(await screen.findByRole('complementary', { name: 'translatorSettings' })).toBeInTheDocument();
    }, TEST_TIMEOUT);

    it('opens the settings as a card from the button on a medium screen, with the board at its full width', async () => {
      screenOf(false);
      answer(CONFIG);
      renderFramed();
      await screen.findByRole('textbox', { name: 'translatorText' });
      expect(screen.queryByRole('complementary', { name: 'translatorSettings' })).toBeNull();
      expect(screen.queryByRole('switch', { name: 'translatorLive' })).toBeNull();
      await userEvent.click(screen.getByRole('button', { name: 'translatorSettingsOpen' }));
      const card = await screen.findByRole('dialog', { name: 'translatorSettings' });
      expect(within(card).getByRole('switch', { name: 'translatorLive' })).toBeInTheDocument();
    }, TEST_TIMEOUT);
  });

  it('hands the settings to the frame’s sheet on a phone instead of laying them out beside the board', async () => {
    const original = window.matchMedia;
    window.matchMedia = ((query: string) => ({
      matches: query.includes('max-width'),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })) as unknown as typeof window.matchMedia;
    const slot = document.createElement('div');
    document.body.append(slot);
    const frame = { register: vi.fn(), slot, close: vi.fn() };
    try {
      answer(CONFIG);
      render(
        <ChromeSheetContext.Provider value={frame}>
          <TranslatorView api={makeApi()} />
        </ChromeSheetContext.Provider>,
      );
      await screen.findByRole('textbox', { name: 'translatorText' });
      // No settings column beside the board: they are in the frame's sheet.
      expect(screen.queryByRole('complementary', { name: 'translatorSettings' })).toBeNull();
      const toggle = await within(slot).findByRole('switch', { name: 'translatorFormatted' });
      await userEvent.click(toggle);
      expect(toggle).toBeChecked();
      expect(frame.register).toHaveBeenCalledWith(expect.objectContaining({ title: 'translatorSettingsOpen', label: 'translatorSettings' }));
    } finally {
      window.matchMedia = original;
      slot.remove();
    }
  }, TEST_TIMEOUT);

  it('shows a refused request’s message, not the server’s text', async () => {
    answer(CONFIG);
    const api = makeApi();
    vi.mocked(api.translate).mockRejectedValue(
      Object.assign(new Error('x'), {
        isAxiosError: true,
        response: { status: 502, data: { error: 'upstream blew up', code: 'translator_model_failed' } },
      }),
    );
    vi.mocked(axios.isAxiosError).mockImplementation((e: unknown) => !!(e as { isAxiosError?: boolean })?.isAxiosError);
    render(<TranslatorView api={api} />);
    await userEvent.type(await screen.findByLabelText('translatorText'), 'Hallo Welt.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('errorTranslatorModelFailed');
    expect(screen.queryByText('upstream blew up')).toBeNull();
  });

  it('lists the user’s glossaries in the settings and sends the chosen ones', async () => {
    answer(CONFIG, [
      {
        id: 'g1',
        name: 'Hochschule',
        description: '',
        category: 'general',
        visibility: 'private',
        entryCount: 4,
        creatorName: 'Ada',
        role: 'viewer',
        isMember: false,
        canEdit: false,
        canManage: false,
        canDelete: false,
        createdAt: '',
        updatedAt: '',
      },
    ]);
    const api = makeApi();
    render(<TranslatorView api={api} />);
    // The page and the list load one after the other, and this test clicks through four views:
    // on a busy machine (the whole suite in parallel, a compile beside it) that outlasts the
    // default 5 s of a test, so the waits and the test itself get room.
    await userEvent.click(await screen.findByRole('button', { name: /translatorGlossariesTitle/ }, { timeout: SLOW }));
    await userEvent.click(await screen.findByRole('checkbox', { name: /Hochschule/ }, { timeout: SLOW }));
    await userEvent.click(screen.getByRole('button', { name: /translatorBack/ }));
    // Back hands the focus to the button that opened the view, one frame later; typing before that
    // would lose its focus half-way through the word.
    await waitFor(() => expect(screen.getByRole('button', { name: /translatorGlossariesTitle/ })).toHaveFocus(), { timeout: SLOW });
    await userEvent.type(screen.getByLabelText('translatorText'), 'Hallo.');
    await userEvent.click(screen.getByRole('button', { name: 'translatorTranslate' }));
    await waitFor(() => expect(api.translate).toHaveBeenCalled(), { timeout: SLOW });
    expect(vi.mocked(api.translate).mock.calls[0][0].glossaryIds).toEqual(['g1']);
  }, TEST_TIMEOUT);
});
