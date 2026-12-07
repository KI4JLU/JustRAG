import { describe, it, expect, beforeEach, afterEach, vi, type Mock } from 'vitest';
import { stubViewport } from '../test/viewport';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { Button } from '@ki4jlu/design-system';
import App from './App';
import { getKbPreview, setKbPreview } from '../preview/kbPreview';
import { HISTORY_FILTERS_KEY } from '../hooks/useHistoryFilters';
import { translations } from '../i18n/translations';

/* ---------------------------------------------------------------------------
 * The topic header's scoped search, on the real route.
 *
 * The route into the topic view is the header search itself (a chat hit,
 * KI-837), so every test starts inside topic kb-1 with chat-7 on screen. From
 * there it exercises what only the topic view does:
 *  - the request carries `kb_id=kb-1` and the field NAMES the topic;
 *  - a hit in the SAME topic swaps the chat or opens the preview WITHOUT
 *    reopening the topic (reopening runs `handleNewChat`, which would replace
 *    the chat on screen with an empty one);
 *  - „search all topics" repeats the SAME text without `kb_id`, keeps the
 *    caret, and a hit in ANOTHER topic then navigates there;
 *  - widening lasts one query: reopening the list searches scoped again;
 *  - a 404 on the scoped request is an inline state, not an error toast.
 *
 * ONLY the network is stubbed (axios and `fetch`), plus what jsdom cannot do:
 * pointer capture and `scrollIntoView`. No provider, context or app hook is
 * mocked.
 *
 * ORACLES, independent of the code under test:
 *  - the recorded request URLs — with or without `kb_id`, and how often
 *    `GET /api/kb/kb-1` (the topic open) was requested;
 *  - fixture text that reaches the DOM through exactly one response each
 *    (message bodies, the preview file's body);
 *  - translations.ts for every accessible name, WAI-ARIA's combobox roles,
 *    and `document.activeElement`.
 * ------------------------------------------------------------------------- */

vi.mock('axios', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    delete: vi.fn(),
    isAxiosError: (e: unknown) => !!e && typeof e === 'object' && 'isAxiosError' in e,
    defaults: { headers: { common: {} as Record<string, string> } },
    interceptors: { request: { use: vi.fn(() => 2), eject: vi.fn() }, response: { use: vi.fn(() => 1), eject: vi.fn() } },
  },
}));

// Update the authenticated shell's parent independently of route and chat data.
const panelRenders = vi.hoisted(() => vi.fn());
vi.mock('../hooks/useFoldedSections', async importOriginal => {
  const actual = await importOriginal<typeof import('../hooks/useFoldedSections')>();
  return { useFoldedSections: () => { panelRenders(); return actual.useFoldedSections(); } };
});
vi.mock('./AuthenticatedApp', async importOriginal => {
  const { default: AuthenticatedApp } = await importOriginal<typeof import('./AuthenticatedApp')>();
  const { useReducer } = await import('react');
  function Parent() {
    const [, update] = useReducer(n => n + 1, 0);
    return <><Button onClick={update}>Update parent</Button><AuthenticatedApp /></>;
  }
  return { default: Parent };
});

const mockedGet = axios.get as unknown as Mock;

function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() { return data.size; },
    clear: () => data.clear(),
    getItem: (k: string) => data.get(k) ?? null,
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    removeItem: (k: string) => { data.delete(k); },
    setItem: (k: string, v: string) => { data.set(k, v); },
  } as Storage;
}

/* -- Fixtures ------------------------------------------------------------- */

const kb = (id: string, name: string) => ({
  id, name, description: null, userId: 'user-1',
  createdAt: '2026-01-01T00:00:00Z', isPro: false, isGlobal: false, myRole: 'owner',
  aiConfigId: null, chatModel: null, embeddingModel: null, rerankModel: null, ttsModel: null,
});
const KB1 = kb('11111111-1111-4111-8111-111111111111', 'Prüfungsordnungen');
const KB2 = kb('22222222-2222-4222-8222-222222222222', 'Statistik');

const chatEntry = (id: string, kbId: string, title: string) => ({
  id, kbId, userId: 'user-1', title, type: 'chat',
  createdAt: '2026-09-20T09:00:00Z', updatedAt: '2026-09-20T10:00:00Z',
});
const chatHit = (id: string, kbId: string, kbName: string, title: string) => ({
  id, title, type: 'chat', kbId, kbName, updatedAt: '2026-09-20T10:00:00Z', match: 'prefix',
});

/** chat id → [user turn, AI turn]; each body appears in exactly one response. */
const MESSAGES: Record<string, [string, string]> = {
  '77777777-7777-4777-8777-777777777777': ['Wie lange dauert die mündliche Prüfung?', 'Die mündliche Prüfung dauert 30 Minuten.'],
  '88888888-8888-4888-8888-888888888888': ['Welche Module sind Pflicht?', 'Pflicht sind die Module A und B.'],
  '99999999-9999-4999-8999-999999999999': ['Was ist ein Median?', 'Der Median ist der mittlere Wert.'],
};
const PREVIEW_BODY = 'Paragraph 12 regelt die Wiederholung von Prüfungen.';

const empty = { topics: [], sources: [], chats: [], messages: [] };
/** Header search (no kb_id), used to enter the topic view. */
const ENTRY_SEARCH = { query: 'Prüf', kbId: null, ...empty, chats: [chatHit('77777777-7777-4777-8777-777777777777', '11111111-1111-4111-8111-111111111111', 'Prüfungsordnungen', 'Prüfungsfragen')] };
/** Scoped to kb-1: a second chat and a markdown source of the same topic. */
const SCOPED_SEARCH = {
  query: 'x', kbId: '11111111-1111-4111-8111-111111111111', ...empty,
  // A topic hit for kb-1 too: scoped mode must not render it.
  topics: [{ id: '11111111-1111-4111-8111-111111111111', name: 'Prüfungsordnungen', description: null, visibility: 'private', role: 'owner', match: 'prefix' }],
  sources: [{ id: 'f-1', name: 'Wiederholung.md', type: 'md', kbId: '11111111-1111-4111-8111-111111111111', kbName: 'Prüfungsordnungen', match: 'prefix' }],
  chats: [chatHit('88888888-8888-4888-8888-888888888888', '11111111-1111-4111-8111-111111111111', 'Prüfungsordnungen', 'Modulwahl')],
};
/** Widened (no kb_id, q=Stat): a topic and a chat in ANOTHER topic. */
const WIDE_SEARCH = {
  query: 'Stat', kbId: null, ...empty,
  topics: [{ id: '22222222-2222-4222-8222-222222222222', name: 'Statistik', description: null, visibility: 'private', role: 'owner', match: 'prefix' }],
  chats: [chatHit('99999999-9999-4999-8999-999999999999', '22222222-2222-4222-8222-222222222222', 'Statistik', 'Statistik-Grundlagen')],
};

let scopedSearch: () => Promise<unknown> = () => Promise.resolve({ data: SCOPED_SEARCH });

function routeGets() {
  mockedGet.mockImplementation((url: string) => {
    const u = String(url);
    if (u.includes('/api/search?')) {
      const params = new URLSearchParams(u.slice(u.indexOf('?') + 1));
      if (params.get('kb_id') === '11111111-1111-4111-8111-111111111111') return scopedSearch();
      return Promise.resolve({ data: params.get('q') === 'Stat' ? WIDE_SEARCH : ENTRY_SEARCH });
    }
    if (/\/api\/kb\/11111111-1111-4111-8111-111111111111$/.test(u)) return Promise.resolve({ data: KB1 });
    if (/\/api\/kb\/22222222-2222-4222-8222-222222222222$/.test(u)) return Promise.resolve({ data: KB2 });
    if (u.endsWith('/api/kb/11111111-1111-4111-8111-111111111111/chats')) {
      return Promise.resolve({ data: [chatEntry('77777777-7777-4777-8777-777777777777', '11111111-1111-4111-8111-111111111111', 'Prüfungsfragen'), chatEntry('88888888-8888-4888-8888-888888888888', '11111111-1111-4111-8111-111111111111', 'Modulwahl')] });
    }
    if (u.endsWith('/api/kb/22222222-2222-4222-8222-222222222222/chats')) return Promise.resolve({ data: [chatEntry('99999999-9999-4999-8999-999999999999', '22222222-2222-4222-8222-222222222222', 'Statistik-Grundlagen')] });
    // The sidebar history: the caller's chats across topics.
    if (u.endsWith('/api/chats')) {
      return Promise.resolve({ data: { chats: [
        { ...chatEntry('77777777-7777-4777-8777-777777777777', '11111111-1111-4111-8111-111111111111', 'Prüfungsfragen'), kbName: 'Prüfungsordnungen', kbVisibility: 'private', kbRole: 'owner' },
        { ...chatEntry('99999999-9999-4999-8999-999999999999', '22222222-2222-4222-8222-222222222222', 'Statistik-Grundlagen'), kbName: 'Statistik', kbVisibility: 'private', kbRole: 'view' },
      ], kept: [], nextCursor: null } });
    }
    // A chat hit is re-read through GET /api/chats/{id}.
    const one = u.match(/\/api\/chats\/([0-9a-f-]{36})$/);
    if (one) {
      const rows = [
        chatEntry('77777777-7777-4777-8777-777777777777', '11111111-1111-4111-8111-111111111111', 'Prüfungsfragen'),
        chatEntry('88888888-8888-4888-8888-888888888888', '11111111-1111-4111-8111-111111111111', 'Modulwahl'),
        chatEntry('99999999-9999-4999-8999-999999999999', '22222222-2222-4222-8222-222222222222', 'Statistik-Grundlagen'),
      ];
      const row = rows.find((c) => c.id === one[1]);
      if (row) return Promise.resolve({ data: row });
    }
    const msg = u.match(/\/api\/chats\/([0-9a-f-]{36})\/messages$/);
    if (msg && MESSAGES[msg[1]]) {
      const [user, ai] = MESSAGES[msg[1]];
      return Promise.resolve({
        data: [
          { id: `${msg[1]}-u`, parentMessageId: null, role: 'user', content: user },
          { id: `${msg[1]}-a`, parentMessageId: `${msg[1]}-u`, role: 'ai', content: ai },
        ],
      });
    }
    if (u.endsWith('/api/files/f-1/preview')) return Promise.resolve({ data: PREVIEW_BODY });
    return Promise.resolve({ data: [] });
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  scopedSearch = () => Promise.resolve({ data: SCOPED_SEARCH });
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
  stubViewport();
  vi.stubGlobal('localStorage', memoryStorage());
  vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new Error('offline'))));
  window.history.replaceState(null, '', '/');
  localStorage.setItem('token', 'test-token');
  localStorage.setItem('user', JSON.stringify({ id: 'user-1', username: 'grace', role: 'user' }));
  localStorage.setItem('language', 'de');
  routeGets();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

/* -- Helpers -------------------------------------------------------------- */

const urls = () => mockedGet.mock.calls.map(([u]) => String(u));
const count = (re: RegExp) => urls().filter((u) => re.test(u)).length;
const searchUrls = () => urls().filter((u) => u.includes('/api/search?'));
const sidebarNav = () => screen.getByRole('navigation', { name: translations.mainNavigation.de });
const scopedName = translations.topicSearchPlaceholder.de.replace('{topic}', 'Prüfungsordnungen');

/** The search is a palette: „Suchen" in the sidebar opens it. */
async function openPalette() {
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull());
  await userEvent.click(await screen.findByRole('button', { name: translations.searchOpen.de }));
}

/** Boots the app and enters topic kb-1 with chat-7 on screen, via the header search. */
async function enterTopic() {
  render(<App />);
  await screen.findByRole('heading', { level: 1, name: translations.myTopics.de }, { timeout: 15000 });
  await openPalette();
  await userEvent.type(await screen.findByRole('combobox', { name: translations.globalSearchPlaceholder.de }), 'Prüf');
  await userEvent.click(await screen.findByRole('option', { name: /Prüfungsfragen/ }, { timeout: 2000 }));
  await screen.findByText(MESSAGES['77777777-7777-4777-8777-777777777777'][1], {}, { timeout: 5000 });
  // Opening the hit closed the palette; the topic view's own „Suchen" opens it scoped.
  await openPalette();
  return screen.findByRole('combobox', { name: scopedName });
}

const activeOption = (field: HTMLElement) => document.getElementById(field.getAttribute('aria-activedescendant') ?? '');

describe('App — the topic header search, scoped to the open topic', () => {
  it('names the topic, sends kb_id, and omits the Topics group', async () => {
    const field = await enterTopic();
    // ORACLE: translations.ts with the fixture's topic name — the scope is in
    // the accessible name, i.e. audible, and in the placeholder.
    expect(field).toHaveAttribute('placeholder', scopedName);

    await userEvent.type(field, 'Modul');
    const listbox = await screen.findByRole('listbox', { name: translations.globalSearchResults.de });
    await within(listbox).findByRole('option', { name: /Modulwahl/ });

    // ORACLE: the recorded URL. One scoped request, for the final text.
    expect(searchUrls().filter((u) => u.includes('kb_id='))).toEqual([
      expect.stringMatching(/\/api\/search\?q=Modul&kb_id=11111111-1111-4111-8111-111111111111$/),
    ]);
    // The fixture carries a topic hit; scoped mode shows no Topics group.
    expect(within(listbox).queryByRole('group', { name: translations.globalSearchGroupTopics.de })).toBeNull();
    expect(within(listbox).getByRole('option', { name: translations.topicSearchAllTopics.de })).toBeInTheDocument();
  }, 30000);

  it('checks access before swapping to a chat of the same topic', async () => {
    const field = await enterTopic();
    const topicOpens = count(/\/api\/kb\/11111111-1111-4111-8111-111111111111$/);
    expect(topicOpens).toBe(1);

    await userEvent.type(field, 'Modul');
    await screen.findByRole('option', { name: /Modulwahl/ });
    await waitFor(() => expect(activeOption(field)).toHaveTextContent('Wiederholung.md'));
    await userEvent.keyboard('{ArrowDown}');
    expect(activeOption(field)).toHaveTextContent('Modulwahl');
    await userEvent.keyboard('{Enter}');

    // The second topic read validates access. The messages belong to the hit.
    expect(await screen.findByText(MESSAGES['88888888-8888-4888-8888-888888888888'][1], {}, { timeout: 5000 })).toBeInTheDocument();
    expect(screen.queryByText(MESSAGES['77777777-7777-4777-8777-777777777777'][1])).toBeNull();
    expect(count(/\/api\/kb\/11111111-1111-4111-8111-111111111111$/)).toBe(topicOpens + 1);
  }, 30000);

  it.each([403, 404])('rechecks denied history after a scoped hit receives %s', async (status) => {
    const field = await enterTopic();
    await userEvent.type(field, 'Modul');
    const hit = await screen.findByRole('option', { name: /Modulwahl/ });
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string) => url.endsWith(`/api/kb/${KB1.id}`)
      ? Promise.reject({ isAxiosError: true, response: { status } }) : url.endsWith('/api/kb') ? Promise.resolve({ data: [KB1] }) : gets(url));
    await userEvent.click(hit);
    expect(mockedGet).not.toHaveBeenCalledWith(expect.stringContaining(`/chats/${SCOPED_SEARCH.chats[0].id}/messages`));
    expect(await screen.findByRole('heading', { name: translations.myTopics.de })).toBeVisible();
    mockedGet.mockClear();
    await userEvent.click(await within(sidebarNav()).findByText('Prüfungsfragen'));
    await waitFor(() => expect(urls().some(url => url.endsWith(`/api/kb/${KB1.id}`))).toBe(true));
    expect(await screen.findByRole('heading', { name: translations.myTopics.de })).toBeVisible();
    expect(urls().some(url => url.endsWith('/messages'))).toBe(false);
    const toast = screen.getByRole('region', { name: `${translations.toastRegionLabel.de} alt+T` });
    for (const close of await within(toast).findAllByRole('button', { name: translations.close.de })) fireEvent.click(close);
    await waitFor(() => expect(toast).toBeEmptyDOMElement());
  });

  it('requires a fresh topic check after a cancelled navigation records a denial', async () => {
    const field = await enterTopic();
    await userEvent.type(field, 'Modul');
    const gets = mockedGet.getMockImplementation()!;
    let deny!: () => void;
    const check = vi.fn(() => new Promise((_resolve, reject) => {
      deny = () => reject({ isAxiosError: true, response: { status: 403 } });
    }));
    mockedGet.mockImplementation(url => url.endsWith(`/api/kb/${KB1.id}`) ? check() : gets(url));
    await userEvent.click(await screen.findByRole('option', { name: /Modulwahl/ }));
    await waitFor(() => expect(check).toHaveBeenCalledOnce());
    await userEvent.click(within(sidebarNav()).getByRole('button', { name: translations.myTopics.de }));
    await screen.findByRole('heading', { name: translations.myTopics.de });
    await act(async () => deny());
    await userEvent.click(within(sidebarNav()).getByText('Prüfungsfragen'));
    expect(screen.queryByText(MESSAGES[ENTRY_SEARCH.chats[0].id][1])).toBeNull();
    await waitFor(() => expect(check).toHaveBeenCalledTimes(2));
    await act(async () => deny());
    expect(await screen.findByRole('heading', { name: translations.myTopics.de })).toBeVisible();
    const toast = screen.getByRole('region', { name: `${translations.toastRegionLabel.de} alt+T` });
    for (const close of await within(toast).findAllByRole('button', { name: translations.close.de })) fireEvent.click(close);
    await waitFor(() => expect(toast).toBeEmptyDOMElement());
  });

  it('keeps the active composer and its attachment during a same-chat access check', async () => {
    await enterTopic();
    await userEvent.keyboard('{Escape}');
    const form = document.getElementById('chat-composer')!;
    fireEvent.change(screen.getByLabelText('Upload files'), {
      target: { files: [new File(['draft'], 'draft.pdf', { type: 'application/pdf' })] },
    });
    fireEvent.click(await screen.findByRole('button', { name: translations.uploadStorageNoticeAccept.de }));
    const chip = document.getElementById('chat-composer-attachments')!;
    expect(chip).toHaveTextContent('draft.pdf');
    scopedSearch = () => Promise.resolve({ data: { ...SCOPED_SEARCH, chats: ENTRY_SEARCH.chats } });
    await openPalette();
    await userEvent.type(await screen.findByRole('combobox', { name: scopedName }), 'Prüf');
    const gets = mockedGet.getMockImplementation()!;
    let allow!: () => void;
    mockedGet.mockImplementation((url: string) => url.endsWith(`/api/kb/${KB1.id}`)
      ? new Promise(resolve => { allow = () => resolve({ data: KB1 }); }) : gets(url));
    await userEvent.click(await screen.findByRole('option', { name: /Prüfungsfragen/ }));
    await screen.findByTestId('chat-transcript-loading');
    expect(chip).toBeInTheDocument();
    expect(form.closest('[inert]')).not.toBeNull();
    expect(screen.queryByText(MESSAGES[ENTRY_SEARCH.chats[0].id][1])).toBeNull();
    await act(async () => allow());
    await screen.findByText(MESSAGES[ENTRY_SEARCH.chats[0].id][1]);
    expect(form.closest('[inert]')).toBeNull();
    expect(chip).toBeInTheDocument();
  });

  it('resolves an unlisted search hit in its stored preview role', async () => {
    const gets = mockedGet.getMockImplementation()!;
    const target = SCOPED_SEARCH.chats[0];
    mockedGet.mockImplementation((url: string) => {
      if (url.endsWith(`/kb/${KB1.id}/chats`)) return Promise.resolve({ data: [] });
      if (url.endsWith(`/api/chats/${target.id}`)) {
        return Promise.resolve({ data: { ...chatEntry(target.id, KB1.id, target.title), previewRole: 'view' } });
      }
      return gets(url);
    });
    const field = await enterTopic();
    try {
      await act(async () => setKbPreview({ kbId: KB1.id, ownRole: 'owner', role: 'view' }, { keepChat: true }));
      await userEvent.type(field, 'Modul');
      await userEvent.click(await screen.findByRole('option', { name: /Modulwahl/ }));
      await screen.findByText(MESSAGES[target.id][1]);
      expect(getKbPreview()?.role).toBe('view');
      expect(mockedGet).toHaveBeenCalledWith(expect.stringContaining(`/api/chats/${target.id}`));
    } finally {
      await act(async () => setKbPreview(null, { keepChat: true }));
    }
  });

  it('opens a source of the SAME topic in the preview and keeps the chat on screen', async () => {
    const field = await enterTopic();
    const topicOpens = count(/\/api\/kb\/11111111-1111-4111-8111-111111111111$/);

    await userEvent.type(field, 'Wied');
    await userEvent.click(await screen.findByRole('option', { name: /Wiederholung\.md/ }));

    // ORACLE: the file body, which only `GET /api/files/f-1/preview` carries…
    expect(await screen.findByText(PREVIEW_BODY, {}, { timeout: 5000 })).toBeInTheDocument();
    // …while chat-7 is still the chat (a reopen would have emptied it)…
    expect(screen.getByText(MESSAGES['77777777-7777-4777-8777-777777777777'][1])).toBeInTheDocument();
    // …and the topic was not requested again.
    expect(count(/\/api\/kb\/11111111-1111-4111-8111-111111111111$/)).toBe(topicOpens);
  }, 30000);

  it('widens the same text to all topics with the caret kept, and a hit elsewhere navigates there', async () => {
    const field = await enterTopic();
    await userEvent.type(field, 'Stat');
    await screen.findByRole('option', { name: translations.topicSearchAllTopics.de });

    // The widen row is the LAST option; the list loops, so ↑ from the first
    // lands on it. Keyboard-reachable, and announced as the active option.
    await waitFor(() => expect(activeOption(field)).not.toBeNull());
    await userEvent.keyboard('{ArrowUp}');
    expect(activeOption(field)).toHaveAccessibleName(translations.topicSearchAllTopics.de);
    await userEvent.keyboard('{Enter}');

    // ORACLE: the recorded URL — the same q, now WITHOUT kb_id.
    await waitFor(() => expect(searchUrls()).toContainEqual(expect.stringMatching(/\/api\/search\?q=Stat$/)));
    const widened = await screen.findByRole('option', { name: /Statistik-Grundlagen/ });
    // Text and caret intact; the field's name says it is no longer scoped.
    expect(document.activeElement).toBe(field);
    expect(field).toHaveValue('Stat');
    expect(field).toHaveAccessibleName(translations.globalSearchPlaceholder.de);
    // Widened results have a Topics group, and no second widen row.
    expect(screen.getByRole('group', { name: translations.globalSearchGroupTopics.de })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: translations.topicSearchAllTopics.de })).toBeNull();

    // A hit in ANOTHER topic navigates like the header: topic, then chat.
    await userEvent.click(widened);
    expect(await screen.findByText(MESSAGES['99999999-9999-4999-8999-999999999999'][1], {}, { timeout: 5000 })).toBeInTheDocument();
    expect(count(/\/api\/kb\/22222222-2222-4222-8222-222222222222$/)).toBe(1);
    // …and the palette, opened again, now names the new topic.
    await openPalette();
    expect(await screen.findByRole('combobox', {
      name: translations.topicSearchPlaceholder.de.replace('{topic}', 'Statistik'),
    })).toBeInTheDocument();
  }, 30000);

  it('closes the palette on Escape and starts scoped again when it is opened after widening', async () => {
    const field = await enterTopic();
    await userEvent.type(field, 'Stat');
    await userEvent.click(await screen.findByRole('option', { name: translations.topicSearchAllTopics.de }));
    await screen.findByRole('option', { name: /Statistik-Grundlagen/ });

    // One Escape closes the list and the palette with it.
    await userEvent.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull());
    const before = searchUrls().length;

    await openPalette();
    const reopened = await screen.findByRole('combobox', { name: scopedName });
    await userEvent.type(reopened, 'Stat');

    // ORACLE: the next request is scoped again, for the same text.
    await waitFor(() => expect(searchUrls().length).toBeGreaterThan(before));
    expect(searchUrls().at(-1)).toMatch(/\/api\/search\?q=Stat&kb_id=11111111-1111-4111-8111-111111111111$/);
    expect(document.activeElement).toBe(reopened);
  }, 30000);

  it('says the topic is unavailable on a 404, offers all topics, and raises no toast', async () => {
    scopedSearch = () => Promise.reject({ response: { status: 404 } });
    const field = await enterTopic();
    await userEvent.type(field, 'Modul');

    const line = await screen.findByText(translations.topicSearchTopicUnavailable.de, {}, { timeout: 2000 });
    expect(line).toHaveAttribute('role', 'status');
    expect(screen.queryByText(translations.globalSearchError.de)).toBeNull();
    // The combobox registers its items after mount; on a slow runner the
    // option can land a tick after the status line.
    expect(await screen.findByRole('option', { name: translations.topicSearchAllTopics.de }, { timeout: 2000 })).toBeInTheDocument();
    // `hidden`: the open search popup hides the rest of the page from assistive tech.
    const toasts = screen.getByRole('region', { name: `${translations.toastRegionLabel.de} alt+T`, hidden: true });
    expect(toasts).not.toBeNull();
    expect(toasts!.textContent).toBe('');
    expect(document.activeElement).toBe(field);
  }, 30000);
});

/* The overview pages and a topic share one shell: opening a topic and leaving
 * it again changes the main area, not the sidebar.
 *
 * ORACLE: DOM node identity. React keeps a DOM node exactly as long as the
 * component instance that rendered it; a shell that was unmounted and mounted
 * again renders a NEW `<nav>` element, however alike the two look. */
describe('App — one shell for the overview and a topic', () => {

  it('keeps the sidebar mounted from the overview into a topic and back', async () => {
    render(<App />);
    await screen.findByRole('heading', { level: 1, name: translations.myTopics.de }, { timeout: 15000 });
    const before = sidebarNav();

    await openPalette();
    await userEvent.type(await screen.findByRole('combobox', { name: translations.globalSearchPlaceholder.de }), 'Prüf');
    await userEvent.click(await screen.findByRole('option', { name: /Prüfungsfragen/ }, { timeout: 2000 }));
    await screen.findByText(MESSAGES['77777777-7777-4777-8777-777777777777'][1], {}, { timeout: 5000 });

    // In the topic: the same column, now with the primary navigation above the topic's chats.
    expect(sidebarNav()).toBe(before);
    const inTopic = within(sidebarNav());
    expect(inTopic.getByRole('button', { name: translations.sharedTopics.de })).toBeInTheDocument();
    expect(inTopic.getByRole('button', { name: translations.newChat.de })).toBeInTheDocument();

    await userEvent.click(inTopic.getByRole('button', { name: translations.sharedTopics.de }));
    await screen.findByRole('heading', { level: 1, name: translations.sharedTopics.de });
    expect(sidebarNav()).toBe(before);
    // „Neuer Chat" belongs to a topic: „Neues Thema" takes its place. The history stays.
    expect(within(sidebarNav()).queryByRole('button', { name: translations.newChat.de })).toBeNull();
    expect(within(sidebarNav()).getByRole('button', { name: translations.newTopic.de })).toBeInTheDocument();
    expect(within(sidebarNav()).getByText('Statistik-Grundlagen')).toBeInTheDocument();
  });

  it('retains the remote rename from a topic GET after opening another topic', async () => {
    const id = '77777777-7777-4777-8777-777777777777';
    const renamed = chatEntry(id, KB1.id, 'Prüfungsfragen im Wintersemester');
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url, config) => url.endsWith(`/api/kb/${KB1.id}/chats`)
      ? Promise.resolve({ data: [renamed] }) : gets(url, config));
    render(<App />);
    await screen.findByRole('heading', { level: 1, name: translations.myTopics.de }, { timeout: 15000 });
    const history = within(sidebarNav());
    await userEvent.click(await history.findByText('Prüfungsfragen'));
    await history.findByText(renamed.title);
    await userEvent.click(history.getByText('Statistik-Grundlagen'));
    await screen.findByText(MESSAGES['99999999-9999-4999-8999-999999999999'][1]);
    expect(history.getByText(renamed.title)).toBeInTheDocument();
    expect(count(/\/api\/chats$/)).toBe(1);
  });

  it('keeps 60 rows when a page-three chat opens from the new-chat route', async () => {
    const target = '77777777-7777-4777-8777-777777777777';
    const rows = Array.from({ length: 60 }, (_, i) => ({
      ...chatEntry(i === 59 ? target : i === 58 ? '88888888-8888-4888-8888-888888888888' : String(i), KB1.id, `Paged chat ${i + 1}`),
      updatedAt: new Date(Date.UTC(2026, 9, 1, 0, 0, 60 - i)).toISOString(),
      kbName: KB1.name, kbVisibility: 'private', kbRole: 'owner',
    }));
    const otherGets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url, config) => {
      if (!url.endsWith('/api/chats')) return otherGets(url, config);
      const offset = Number(config.params.cursor ?? 0);
      return Promise.resolve({ data: { chats: rows.slice(offset, offset + 20), ...(offset === 0 ? { kept: [] } : {}), nextCursor: offset < 40 ? String(offset + 20) : null } });
    });
    window.history.replaceState(null, '', `/kb/${KB1.id}`);
    render(<App />);
    const history = within(await screen.findByRole('navigation', { name: translations.mainNavigation.de }));
    for (const n of [20, 40]) {
      await history.findByText(`Paged chat ${n}`);
      fireEvent.click(history.getByRole('button', { name: translations.historyLoadMore.de }));
    }
    await userEvent.click(await history.findByText('Paged chat 60'));
    await screen.findByText(MESSAGES[target][1]);
    expect(window.location.pathname).toMatch(/^\/c\//);
    expect(history.getAllByTestId('history-item-title')).toHaveLength(60);
    expect(history.getByText('Paged chat 60')).toHaveAttribute('aria-current', 'true');
    expect(count(/\/api\/chats$/)).toBe(3);
  });

  it('shows a newly joined Discover topic in the Shared topics history filter', async () => {
    localStorage.setItem(HISTORY_FILTERS_KEY, JSON.stringify({ section: 'shared-topics' }));
    window.history.replaceState(null, '', '/discover');
    const topic = { ...KB2, visibility: 'public', isGlobal: true, myRole: 'view', roleOrigin: 'member' };
    const chat = { ...chatEntry('public-chat', topic.id, 'Public topic chat'), kbName: topic.name, kbVisibility: 'public', kbRole: 'view' };
    let joined = false;
    const otherGets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url, config) => {
      if (url.includes('/api/kb/catalog?')) return Promise.resolve({ data: [{ ...topic, joined, myRole: joined ? 'view' : null, categoryIds: [], isFavorite: false }] });
      if (url.endsWith('/api/kb/global')) return Promise.resolve({ data: joined ? [topic] : [] });
      if (url.endsWith('/api/chats')) return Promise.resolve({ data: { chats: joined ? [chat] : [], kept: [], nextCursor: null } });
      return otherGets(url, config);
    });
    vi.mocked(axios.post).mockImplementationOnce(async () => { joined = true; return { data: { kbId: topic.id, kbName: topic.name, role: 'view' } }; });
    render(<App />);
    const history = within(await screen.findByRole('navigation', { name: translations.mainNavigation.de }));
    await history.findByText(translations.historyFilterEmpty.de);
    // The card opens the info dialog; joining there opens the topic.
    await userEvent.click(await screen.findByRole('button', { name: `${translations.openKb.de}: ${topic.name}` }));
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: translations.joinTopic.de }));
    await history.findByText(chat.title);
    expect(axios.post).toHaveBeenCalledWith(expect.stringContaining(`/api/kb/${topic.id}/join`));
    expect(mockedGet.mock.calls.filter(([url]) => url.endsWith('/api/chats')).map(([, config]) => config.params))
      .toEqual(Array(2).fill({ limit: 20, sort: 'activity', section: 'shared-topics' }));
  });

  it('keeps the mounted history panel out of an unrelated parent update', async () => {
    render(<App />);
    await screen.findByRole('heading', { level: 1, name: translations.myTopics.de });
    await within(sidebarNav()).findByText('Statistik-Grundlagen');
    expect(panelRenders).toHaveBeenCalled();
    panelRenders.mockClear();
    fireEvent.click(screen.getByText('Update parent'));
    expect(panelRenders).not.toHaveBeenCalled();
  });

  // ORACLE: the request fixtures — GET /api/chats lists chats of two topics,
  // and each chat's messages appear in exactly one response.
  it('lists every topic\'s chats on the overview and opens one in its topic', async () => {
    render(<App />);
    await screen.findByRole('heading', { level: 1, name: translations.myTopics.de }, { timeout: 15000 });
    const history = within(sidebarNav());
    expect(await history.findByText('Prüfungsfragen')).toBeInTheDocument();
    expect(history.getByText('Statistik-Grundlagen')).toBeInTheDocument();

    await userEvent.click(history.getByText('Statistik-Grundlagen'));

    expect(await screen.findByText(MESSAGES['99999999-9999-4999-8999-999999999999'][1], {}, { timeout: 5000 })).toBeInTheDocument();
    expect(window.location.pathname).toMatch(/^\/c\//);
  });
});
