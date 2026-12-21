import { describe, it, expect, beforeEach, afterEach, vi, type Mock } from 'vitest';
import { stashLiveDrafts, takeStashedDrafts } from '../utils/composerDraftStash';
import * as chatAttachments from '../utils/chatAttachments';
import { uploadStorageNoticeKey } from '../hooks/useUploadStorageNotice';
import { Profiler, memo, type ComponentProps } from 'react';
import { stubViewport } from '../test/viewport';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import App from './App';
import { ChatTurnStore } from '../chatTurns/store';
import { translations } from '../i18n/translations';
import { POST_LOGIN_PATH_KEY } from '../routing/postLoginPath';
import { toShortId } from '../routing/shortId';

const KB_ID = 'd0ddefd4-6ccd-49a5-a7f0-2f1eba3c8141';
const KB_GONE = '0f0f0f0f-0000-4000-8000-000000000001';
const C7 = 'bfe5f9d2-dba3-4d0f-af2d-f55fde1f33a8';
const C8 = '6f9619ff-8b86-4011-b42d-00c04fc964ff';
const C9 = 'aaaaaaaa-0000-4000-8000-000000000009';
const C404 = '0f0f0f0f-0000-4000-8000-000000000404';
/** The URLs, written as the app writes them (short ids). */
const KB_URL = `/kb/${toShortId(KB_ID)}`;
const chatUrl = (id: string) => `/c/${toShortId(id)}`;

/* ---------------------------------------------------------------------------
 * Every view has a URL, and the browser's history moves between them.
 *
 * Rendered through the real <App />, so the router, the route tree and the
 * authenticated app's view switch are all the production ones; only the
 * network is stubbed.
 *
 * ORACLES: `window.location` for "the URL names the view" (the browser's own
 * state, which the router writes through `history`), translations.ts plus
 * WAI-ARIA's h1 mapping for "this view is on screen", and the recorded GET
 * URLs for "the topic was loaded by id".
 * ------------------------------------------------------------------------- */

vi.mock('axios', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    delete: vi.fn(),
    isAxiosError: (e: unknown) => !!(e && typeof e === 'object' && 'isAxiosError' in e),
    defaults: { headers: { common: {} as Record<string, string> } },
    interceptors: { request: { use: vi.fn(() => 2), eject: vi.fn() }, response: { use: vi.fn(() => 1), eject: vi.fn() } },
  },
}));

const rowCommits = vi.fn();
const sidebarCommits = vi.fn();
vi.mock(import('../components/chat/MessageBubble'), async importOriginal => {
  const { default: Bubble } = await importOriginal();
  return { default: memo((props: ComponentProps<typeof Bubble>) =>
    <Profiler id="message" onRender={rowCommits}><Bubble {...props} /></Profiler>) };
});
vi.mock(import('../components/history/HistoryPanel'), async importOriginal => {
  const history = await importOriginal();
  return { ...history, HistoryPanel: memo((props: ComponentProps<typeof history.HistoryPanel>) =>
    <Profiler id="history" onRender={sidebarCommits}><history.HistoryPanel {...props} /></Profiler>) };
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

const KB1 = {
  id: KB_ID, name: 'Prüfungsordnungen', description: null, userId: 'user-1',
  createdAt: '2026-01-01T00:00:00Z', isPro: false, isGlobal: false, myRole: 'owner',
  
};

const CHAT = (id: string, title: string) => ({
  id, kbId: KB_ID, userId: 'user-1', title, type: 'chat',
  createdAt: '2026-09-20T09:00:00Z', updatedAt: '2026-09-20T10:00:00Z', teamId: null, agentId: null,
});
const CHATS = [CHAT(C7, 'Prüfungsdauer'), CHAT(C8, 'Pflichtmodule')];
/** chat id → the AI answer; each appears in exactly one response. */
const ANSWERS: Record<string, string> = {
  [C7]: 'Die mündliche Prüfung dauert 30 Minuten.',
  [C8]: 'Pflicht sind die Module A und B.',
  [C9]: 'Der Median liegt bei sieben.',
};

const notFound = () => Promise.reject(Object.assign(new Error('not found'), {
  isAxiosError: true, response: { status: 404, data: { error: 'not found' } },
}));

function routeGets() {
  mockedGet.mockImplementation((url: string) => {
    const u = String(url);
    if (u.endsWith('/api/chats')) return Promise.resolve({ data: { chats: [], kept: [], nextCursor: null } });
    if (u.endsWith('/api/site-config')) return Promise.resolve({ data: {} });
    if (u.endsWith('/api/auth/providers')) {
      return Promise.resolve({ data: { providers: [{ id: 'p1', type: 'oidc', name: 'Uni-SSO' }], localAuthEnabled: true } });
    }
    if (u.endsWith(`/api/kb/${KB_ID}`)) return Promise.resolve({ data: KB1 });
    if (u.endsWith(`/api/kb/${KB_ID}/chats`)) return Promise.resolve({ data: CHATS });
    const one = u.match(/\/api\/chats\/([0-9a-f-]{36})$/);
    if (one) {
      const row = CHATS.find((c) => c.id === one[1]);
      return row ? Promise.resolve({ data: row }) : notFound();
    }
    const msg = u.match(/\/api\/chats\/([0-9a-f-]{36})\/messages$/);
    if (msg && ANSWERS[msg[1]]) {
      return Promise.resolve({ data: [
        { id: `${msg[1]}-u`, parentMessageId: null, role: 'user', content: `Frage ${msg[1]}` },
        { id: `${msg[1]}-a`, parentMessageId: `${msg[1]}-u`, role: 'ai', content: ANSWERS[msg[1]] },
      ] });
    }
    if (u.endsWith(`/api/kb/${KB_GONE}`)) return notFound();
    return Promise.resolve({ data: [] });
  });
}

function signIn(role = 'user', id = 'user-1') {
  localStorage.setItem('token', 'test-token');
  localStorage.setItem('user', JSON.stringify({ id, username: 'grace', role }));
}

beforeEach(() => {
  vi.clearAllMocks();
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
  stubViewport();
  vi.stubGlobal('localStorage', memoryStorage());
  vi.stubGlobal('sessionStorage', memoryStorage());
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ text: () => Promise.resolve('<p>Document body</p>') })));
  window.history.replaceState(null, '', '/');
  localStorage.setItem('language', 'de');
  routeGets();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

/** The lazy AuthenticatedApp chunk is a real module load; see the sibling suites. */
const SLOW = { timeout: 15000 };

// „Thema anhängen" sits in the composer's + menu.
async function openTopicPicker() {
  await userEvent.click(await screen.findByRole('button', { name: translations.attachFiles.de }, SLOW));
  await userEvent.click(await screen.findByRole('menuitem', { name: translations.agentTopic.de }));
}

const heading = (key: keyof typeof translations) =>
  screen.findByRole('heading', { level: 1, name: translations[key].de }, SLOW);

/** The topic view is on screen: its bar names the topic as the current page. */
const topicOpen = () => screen.findByText(KB1.name, { selector: '[aria-current="page"]' }, SLOW);

const path = () => window.location.pathname;

/** jsdom's history traversal is asynchronous (it fires popstate later). */
async function goBack() {
  await act(async () => { window.history.back(); });
}
async function goForward() {
  await act(async () => { window.history.forward(); });
}

describe('App routing — signed in', () => {
  beforeEach(() => signIn());

  it.each([
    ['/', 'myTopics'],
    ['/shared', 'sharedTopics'],
    ['/discover', 'discoverTopics'],
  ] as const)('opens %s directly on its view', async (url, key) => {
    window.history.replaceState(null, '', url);
    render(<App />);
    expect(await heading(key)).toBeInTheDocument();
    expect(path()).toBe(url);
  });

  /* Oracle: API.md § leaving and GET /api/chats — keeping chats goes through
   * POST /leave and only where the impact reports canKeepChats (a published
   * public topic); deleting them or the topic goes through DELETE. Leaving a
   * private topic deletes the chats. The history drops deleted chats and
   * keeps those of a public topic the caller can reopen. */
  it.each([
    { isPublic: true, deleteChats: false, deleteTopic: false, gone: false },
    { isPublic: true, deleteChats: true, deleteTopic: false, gone: true },
    { isPublic: false, deleteChats: true, deleteTopic: false, gone: true },
    { isPublic: false, deleteChats: false, deleteTopic: true, gone: true },
  ])('updates history when removing a topic (%j)', async ({ isPublic, deleteChats, deleteTopic, gone }) => {
    const kb = { ...KB1, myRole: deleteTopic ? 'owner' : 'view', isGlobal: isPublic, visibility: isPublic ? 'public' : 'private' };
    const row = { ...CHATS[0], kbName: kb.name, kbRole: kb.myRole, kbVisibility: kb.visibility };
    const gets = mockedGet.getMockImplementation()!;
    const remove = vi.mocked(axios.delete).mockResolvedValue({ data: { deletedChats: deleteChats ? 1 : 0 } });
    const leave = vi.mocked(axios.post).mockResolvedValue({ data: { deletedChats: 0 } });
    const written = () => remove.mock.calls.length + leave.mock.calls.length;
    mockedGet.mockImplementation((url, config) => {
      if (url.endsWith(isPublic ? '/api/kb/global' : '/api/kb')) return Promise.resolve({ data: written() ? [] : [kb] });
      if (url.endsWith('/membership/impact')) return Promise.resolve({ data: { chatCount: 2, canKeepChats: isPublic } });
      if (url.endsWith('/api/chats')) return Promise.resolve({ data: { chats: [row], kept: [], nextCursor: null } });
      return gets(url, config);
    });
    window.history.replaceState(null, '', deleteTopic ? '/' : '/shared');
    render(<App />);
    const label = deleteTopic ? translations.delete.de : translations.leaveTopic.de;
    await screen.findByText(row.title, {}, SLOW);
    await userEvent.click(await screen.findByRole('button', { name: `${translations.kbActions.de}: ${kb.name}` }));
    await userEvent.click(await screen.findByRole('menuitem', { name: `${label}…` }));
    if (!deleteTopic) {
      const dialog = within(await screen.findByRole('alertdialog', { name: translations.leaveTopicTitle.de.replace('{name}', kb.name) }));
      expect(dialog.getByText(translations[isPublic ? 'leaveTopicPublic' : 'leaveTopicPrivate'].de)).toBeVisible();
      if (isPublic) {
        const checkbox = dialog.getByRole('checkbox', { name: translations.leaveTopicDeleteChats.de.replace('{n}', '2') });
        expect(checkbox).not.toBeChecked();
        if (deleteChats) await userEvent.click(checkbox);
      } else {
        expect(dialog.queryByRole('checkbox')).toBeNull();
        expect(dialog.getByText(translations.leaveTopicDeletesChats.de.replace('{n}', '2'))).toBeVisible();
      }
    }
    await userEvent.click(await screen.findByRole('button', { name: label }));
    await waitFor(() => expect(written()).toBe(1));
    if (deleteTopic || deleteChats) {
      expect(remove).toHaveBeenCalledWith(expect.stringMatching(deleteTopic ? /\/api\/kb\/[^/]+$/ : /\/membership$/));
    } else {
      expect(leave).toHaveBeenCalledWith(expect.stringMatching(/\/leave$/), { deleteChats: false });
    }
    await heading('myTopics');
    if (gone) await waitFor(() => expect(screen.queryByText(row.title)).toBeNull());
    else expect(screen.getByText(row.title)).toBeVisible();
  });

  it('opens the public start page and enables chat after joining', async () => {
    const unjoined = { ...KB1, isGlobal: true, isPublished: true, visibility: 'public', myRole: null, roleOrigin: 'public' };
    const member = { ...unjoined, myRole: 'view', roleOrigin: 'member' };
    const gets = mockedGet.getMockImplementation()!;
    const join = vi.mocked(axios.post).mockResolvedValue({ data: { kbId: KB_ID, kbName: KB1.name, role: 'view' } });
    vi.mocked(axios.put).mockResolvedValue({ status: 204 });
    mockedGet.mockImplementation((url, config) => {
      if (url.endsWith(`/api/kb/${KB_ID}`)) return Promise.resolve({ data: unjoined });
      if (url.endsWith('/api/kb/global')) return Promise.resolve({ data: join.mock.calls.length ? [member] : [] });
      return gets(url, config);
    });

    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    await topicOpen();
    expect(await screen.findByTestId('chat-start-page')).toBeVisible();
    expect(document.getElementById('chat-composer')).toBeNull();
    // Opened by its address, the topic shows the join card first, as „Entdecken" does.
    const card = await screen.findByRole('dialog');
    expect(within(card).getByText(translations.joinInviteRoleViewTitle.de)).toBeVisible();
    expect(within(card).getByText(translations.topicJoinDialogTitle.de)).toBeVisible();

    // Before joining there is nothing to keep at hand: no favorite star.
    expect(screen.queryByRole('button', { name: translations.addFavorite.de })).toBeNull();
    await userEvent.click(within(card).getByRole('button', { name: translations.joinTopic.de }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());

    await waitFor(() => expect(document.getElementById('chat-composer')).toBeVisible());
    expect(path()).toBe(KB_URL);
    expect(join).toHaveBeenCalledWith(expect.stringContaining(`/api/kb/${KB_ID}/join`));
    await userEvent.click(screen.getByRole('button', { name: translations.sharedTopics.de }));
    expect(await screen.findByRole('button', { name: `${translations.openKb.de}: ${KB1.name}` })).toBeVisible();
  });

  it('leaves for „Entdecken" when the join card of a linked topic is closed', async () => {
    const unjoined = { ...KB1, isGlobal: true, isPublished: true, visibility: 'public', myRole: null, roleOrigin: 'public' };
    const gets = mockedGet.getMockImplementation()!;
    const join = vi.mocked(axios.post);
    mockedGet.mockImplementation((url, config) => url.endsWith(`/api/kb/${KB_ID}`)
      ? Promise.resolve({ data: unjoined })
      : gets(url, config));

    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    await topicOpen();
    const card = await screen.findByRole('dialog');
    await userEvent.click(within(card).getByRole('button', { name: translations.cancel.de }));

    await waitFor(() => expect(path()).toBe('/discover'));
    expect(join).not.toHaveBeenCalled();
  });

  it('keeps a chat of a left public topic readable, with joining in place of the composer', async () => {
    const left = { ...KB1, isGlobal: true, isPublished: true, visibility: 'public', myRole: null, roleOrigin: 'public' };
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url, config) => url.endsWith(`/api/kb/${KB_ID}`)
      ? Promise.resolve({ data: left })
      : gets(url, config));

    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    expect(await screen.findByText(ANSWERS[C7], {}, SLOW)).toBeVisible();
    expect(await screen.findByRole('button', { name: translations.joinTopic.de })).toBeVisible();
    expect(screen.getByText(translations.topicRejoinPrompt.de)).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.getElementById('chat-composer')).toBeNull();
  });

  // Oracle: kbaccess.RequiresJoin — a published public topic takes a
  // membership from system admins and superadmins too; once joined (a view
  // row) their rung still resolves them to admin / owner.
  it.each([
    ['user', 'member', 'view', 'view'],
    ['admin', 'systemAdmin', 'view', 'admin'],
    ['superadmin', 'superadmin', 'view', 'owner'],
  ])('shows the public composer for a joined %s with origin %s', async (role, roleOrigin, myRole, effectiveRole) => {
    signIn(role);
    const gets = mockedGet.getMockImplementation()!;
    const kb = { ...KB1, isGlobal: true, isPublished: true, visibility: 'public', myRole, roleOrigin, effectiveRole };
    mockedGet.mockImplementation((url, config) => url.endsWith(`/api/kb/${KB_ID}`)
      ? Promise.resolve({ data: kb })
      : gets(url, config));
    window.history.replaceState(null, '', KB_URL);
    render(<App />);

    await topicOpen();
    await waitFor(() => expect(document.getElementById('chat-composer')).toBeVisible());
    expect(screen.queryByRole('button', { name: translations.joinTopic.de })).toBeNull();
  });

  it.each([
    ['admin', 'systemAdmin', 'admin'],
    ['superadmin', 'superadmin', 'owner'],
  ])('offers joining to a %s who has not joined the public topic', async (role, roleOrigin, effectiveRole) => {
    signIn(role);
    const gets = mockedGet.getMockImplementation()!;
    const kb = { ...KB1, isGlobal: true, isPublished: true, visibility: 'public', myRole: null, roleOrigin, effectiveRole };
    mockedGet.mockImplementation((url, config) => url.endsWith(`/api/kb/${KB_ID}`)
      ? Promise.resolve({ data: kb })
      : gets(url, config));
    window.history.replaceState(null, '', KB_URL);
    render(<App />);

    await topicOpen();
    // The join card comes first for them too.
    const card = await screen.findByRole('dialog');
    expect(within(card).getByRole('button', { name: translations.joinTopic.de })).toBeVisible();
    expect(screen.getByText(translations.topicJoinPrompt.de)).toBeInTheDocument();
    expect(document.getElementById('chat-composer')).toBeNull();
  });

  // The second row: a system admin opened a staged topic (no join needed) and
  // it was published meanwhile; the refusal switches them to the join bar too.
  it.each([
    ['membership has ended', 'user', { isPublished: true, myRole: 'view', roleOrigin: 'member' }],
    ['a staged topic was published meanwhile', 'admin', { isPublished: false, myRole: null, roleOrigin: 'systemAdmin', effectiveRole: 'admin' }],
  ])('offers joining when a send reports that %s', async (_name, role, extra) => {
    signIn(role);
    const member = { ...KB1, isGlobal: true, visibility: 'public', ...extra };
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url, config) => {
      if (url.endsWith(`/api/kb/${KB_ID}`)) return Promise.resolve({ data: member });
      if (url.includes(`/api/kb/${KB_ID}/files`)) {
        return Promise.resolve({ data: [{ id: 'f1', name: 'po.pdf', status: 'completed', kbId: KB_ID }] });
      }
      return gets(url, config);
    });
    const send = vi.fn(async () => new Response(JSON.stringify({ code: 'kb_join_required' }), { status: 403 }));
    const fallback = window.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => String(url).includes('/chat?stream=true')
      ? send() : fallback(url, init));

    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    await topicOpen();
    const input = document.getElementById('chat-message-input')!;
    await waitFor(() => expect(input.closest('[inert]')).toBeNull());
    await userEvent.type(input, 'Was gilt für die Prüfung?{Enter}');

    expect(await screen.findByText(translations.errorKbJoinRequired.de)).toBeVisible();
    expect(screen.getByRole('button', { name: translations.joinTopic.de })).toBeVisible();
    expect(document.getElementById('chat-composer')).toBeNull();
    expect(send).toHaveBeenCalledOnce();
  });

  // Oracle: API.md § Chat — a self-joined reader of a topic staged since it
  // was loaded gets kb_not_published_readonly; the chat turns read-only (the
  // notice replaces the composer, no join offer) and says why.
  it('shows the chat read-only when a send reports the topic is not published', async () => {
    const reader = { ...KB1, isGlobal: true, isPublished: true, visibility: 'public', myRole: 'view', roleOrigin: 'member' };
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url, config) => {
      if (url.endsWith(`/api/kb/${KB_ID}`)) return Promise.resolve({ data: reader });
      if (url.includes(`/api/kb/${KB_ID}/files`)) {
        return Promise.resolve({ data: [{ id: 'f1', name: 'po.pdf', status: 'completed', kbId: KB_ID }] });
      }
      return gets(url, config);
    });
    const send = vi.fn(async () => new Response(JSON.stringify({ code: 'kb_not_published_readonly' }), { status: 403 }));
    const fallback = window.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => String(url).includes('/chat?stream=true')
      ? send() : fallback(url, init));

    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    await topicOpen();
    const input = document.getElementById('chat-message-input')!;
    await waitFor(() => expect(input.closest('[inert]')).toBeNull());
    await userEvent.type(input, 'Was gilt für die Prüfung?{Enter}');

    expect(await screen.findByText(translations.errorKbNotPublishedReadOnly.de)).toBeVisible();
    expect(screen.getByText(translations.topicReadOnlyTitle.de)).toBeVisible();
    expect(screen.queryByRole('button', { name: translations.joinTopic.de })).toBeNull();
    expect(document.getElementById('chat-composer')).toBeNull();
    expect(send).toHaveBeenCalledOnce();
  });

  it('writes the view into the URL and walks back and forward through it', async () => {
    render(<App />);
    await heading('myTopics');

    await userEvent.click(screen.getByRole('button', { name: translations.sharedTopics.de }));
    await heading('sharedTopics');
    expect(path()).toBe('/shared');

    await userEvent.click(screen.getByRole('button', { name: translations.discoverTopics.de }));
    await heading('discoverTopics');
    expect(path()).toBe('/discover');

    await goBack();
    await heading('sharedTopics');
    expect(path()).toBe('/shared');

    await goBack();
    await heading('myTopics');
    expect(path()).toBe('/');

    await goForward();
    await heading('sharedTopics');
    expect(path()).toBe('/shared');
  });

  it('opens a topic from its URL by loading it by id', async () => {
    window.history.replaceState(null, '', KB_URL);
    render(<App />);

    expect(await topicOpen()).toBeInTheDocument();
    expect(screen.getByTestId('chat-start-page')).toBeInTheDocument();
    expect(screen.queryByTestId('chat-transcript-loading')).toBeNull();
    const paths = mockedGet.mock.calls.map(([url]) => new URL(url, window.location.origin).pathname);
    expect(paths).toContain(`/api/kb/${KB_ID}`);
    expect(paths).toContain(`/api/kb/${KB_ID}/chats`);
    expect(paths).not.toContain(`/api/kb/${KB_ID}/generated-content`);
    expect(path()).toBe(KB_URL);
  });

  it('returns from a topic to the overview with the back button', async () => {
    render(<App />);
    await heading('myTopics');
    await act(async () => { window.history.pushState(null, '', KB_URL); window.dispatchEvent(new PopStateEvent('popstate')); });
    await topicOpen();

    await goBack();
    expect(await heading('myTopics')).toBeInTheDocument();
    expect(path()).toBe('/');
  });

  it('replaces the URL of a topic that cannot be opened with the overview', async () => {
    window.history.replaceState(null, '', `/kb/${toShortId(KB_GONE)}`);
    render(<App />);

    expect(await heading('myTopics')).toBeInTheDocument();
    await waitFor(() => expect(path()).toBe('/'));
  });

  it('replaces an unknown path with the overview', async () => {
    window.history.replaceState(null, '', '/no/such/page');
    render(<App />);

    expect(await heading('myTopics')).toBeInTheDocument();
    await waitFor(() => expect(path()).toBe('/'));
  });

  it.each(['/terms', '/privacy', '/accessibility', '/changelog'] as const)(
    'opens %s from its URL, even before the AI-use notice is accepted', async (url) => {
    // ORACLE: routing/legal.ts — the legal pages and the changelog are public: rendered before
    // the signed-in app, so neither its redirects nor the notice reach them.
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((u, config) => String(u).endsWith('/api/user/policy-acceptance')
      ? Promise.resolve({ data: { version: 'v1', required: true } })
      : gets(u, config));
    window.history.replaceState(null, '', url);
    render(<App />);
    const key = ({ '/terms': 'termsOfUseTitle', '/privacy': 'privacyPolicyTitle', '/accessibility': 'accessibilityTitle', '/changelog': 'changelogTitle' } as const)[url];
    expect(await heading(key)).toBeInTheDocument();
    expect(path()).toBe(url);
    // The notice is a NoticeDialog (role alertdialog); its lookup never ran.
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(mockedGet.mock.calls.some(([u]) => String(u).endsWith('/api/user/policy-acceptance'))).toBe(false);

    // Home from there is the signed-in app, and the notice it still owes.
    await userEvent.click(screen.getByRole('link', { name: translations.goToApp.de.replace('{name}', 'JLU RAG') }));
    expect(await screen.findByRole('alertdialog', {}, SLOW)).toBeInTheDocument();
    expect(path()).toBe('/');
  });

  it('opens a legal page under any spelling the router matches (/Privacy)', async () => {
    window.history.replaceState(null, '', '/Privacy');
    render(<App />);
    expect(await heading('privacyPolicyTitle')).toBeInTheDocument();
  });
});

describe('App routing — chats', () => {
  beforeEach(() => signIn());

  const answer = (id: string) => screen.findByText(ANSWERS[id], {}, SLOW);

  function withSendableSource() {
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string) => String(url).includes(`/api/kb/${KB_ID}/files`)
      ? Promise.resolve({ data: [{ id: '0f0f0f0f-0000-4000-8000-0000000f11e5', name: 'po.pdf', status: 'completed', kbId: KB_ID }] })
      : gets(url));
  }

  it.each([
    { nextDraft: 'Next question', switchChat: false },
    { nextDraft: 'Original question', switchChat: false },
    { nextDraft: 'Next chat draft', switchChat: true },
    { nextDraft: 'Fresh first question', switchChat: false, newChat: true },
  ])('scopes an attachment submission during blob conversion ($nextDraft)', async ({ nextDraft, switchChat, newChat }) => {
    withSendableSource();
    signIn('user', 'attachment-user');
    localStorage.setItem(uploadStorageNoticeKey('attachment-user', 'chat'), '1');
    const upload = vi.spyOn(chatAttachments, 'uploadChatAttachment').mockResolvedValueOnce({
      id: 'attachment-1', name: 'notes.txt', mime: 'text/plain', size: 1, tokens: 1,
    }).mockResolvedValueOnce({
      id: 'attachment-2', name: 'later.txt', mime: 'text/plain', size: 1, tokens: 1,
    });
    const file = new File(['x'], 'notes.txt', { type: 'text/plain' });
    let finishConversion!: (blob: Blob) => void;
    const readBlob = vi.fn(() => new Promise<Blob>(resolve => { finishConversion = resolve; }));
    const streamRequest = vi.fn();
    const fallback = fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (String(url).startsWith('blob:')) return Promise.resolve({ blob: readBlob });
      if (String(url).endsWith('/chat?stream=true')) {
        streamRequest(JSON.parse(String(init?.body)));
        return Promise.resolve(new Response('data: [DONE]\n\n'));
      }
      return fallback(url, init);
    });

    window.history.replaceState(null, '', newChat ? KB_URL : chatUrl(C7));
    render(<App />);
    if (newChat) await topicOpen();
    else await answer(C7);
    fireEvent.change(screen.getByLabelText('Upload files'), { target: { files: [file] } });
    await waitFor(() => expect(upload).toHaveBeenCalled());
    const input = document.getElementById('chat-message-input')!;
    fireEvent.change(input, { target: { value: 'Original question' } });
    fireEvent.click(document.getElementById('chat-composer-submit')!);
    await waitFor(() => expect(readBlob).toHaveBeenCalledOnce());
    if (newChat) {
      await userEvent.click(screen.getByRole('button', { name: translations.newChat.de }));
      expect(path()).toBe(KB_URL);
    } else if (switchChat) {
      await userEvent.click(screen.getByText('Pflichtmodule'));
      await answer(C8);
    }
    const currentInput = document.getElementById('chat-message-input')!;
    fireEvent.change(currentInput, { target: { value: 'Still editing' } });
    fireEvent.change(currentInput, { target: { value: nextDraft } });
    fireEvent.change(screen.getByLabelText('Upload files'), {
      target: { files: [new File(['y'], 'later.txt', { type: 'text/plain' })] },
    });
    await waitFor(() => expect(upload).toHaveBeenCalledTimes(2));
    // Wait for the real blob conversion to finish before checking for a send.
    const converted = new Promise<void>(resolve => {
      vi.stubGlobal('FileReader', class extends FileReader {
        override readAsDataURL(blob: Blob) {
          this.addEventListener('loadend', () => resolve(), { once: true });
          super.readAsDataURL(blob);
        }
      });
    });
    await act(async () => { finishConversion(file); await converted; });
    expect(document.getElementById('chat-composer-attachments')).toHaveTextContent('later.txt');
    if (switchChat || newChat) {
      expect(streamRequest).not.toHaveBeenCalled();
      expect(currentInput).toHaveValue(nextDraft);
      return;
    }

    await waitFor(() => expect(streamRequest).toHaveBeenCalledWith(expect.objectContaining({
      message: 'Original question', attachmentIds: ['attachment-1'],
    })));
    expect(input).toHaveValue(nextDraft);
  });

  it.each(['edited draft', 'edit undone', 'different chat', 'unchanged draft'])('applies a late rewrite only to its original draft and chat (%s)', async scenario => {
    let finishRewrite!: (response: Response) => void;
    const rewrite = vi.fn(() => new Promise<Response>(resolve => { finishRewrite = resolve; }));
    const fallback = fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) =>
      String(url).endsWith('/api/enhance') ? rewrite() : fallback(url, init));
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await answer(C7);
    const input = document.getElementById('chat-message-input')!;
    fireEvent.change(input, { target: { value: 'Question' } });
    await userEvent.click(screen.getByRole('button', { name: translations.enhanceTooltip.de }));
    await userEvent.click(await screen.findByRole('menuitem', { name: translations.rewrite.de }));
    expect(rewrite).toHaveBeenCalledOnce();
    if (scenario === 'edited draft' || scenario === 'edit undone') {
      fireEvent.change(input, { target: { value: 'Edited question' } });
      if (scenario === 'edit undone') fireEvent.change(input, { target: { value: 'Question' } });
    } else if (scenario === 'different chat') {
      await userEvent.click(await screen.findByText('Pflichtmodule'));
      await answer(C8);
    }
    const currentInput = document.getElementById('chat-message-input') as HTMLTextAreaElement;
    const before = currentInput.value;
    const otherControl = document.getElementById('chat-composer-attach-trigger')!;
    otherControl.focus();
    await act(async () => { finishRewrite(Response.json({ enhanced: 'Rewritten question' })); });
    expect(currentInput).toHaveValue(scenario === 'unchanged draft' ? 'Rewritten question' : before);
    expect(scenario === 'unchanged draft' ? currentInput : otherControl).toHaveFocus();
  });

  it('keeps draft keystrokes out of the transcript rows and sidebar', async () => {
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await answer(C7);
    await screen.findByText('Pflichtmodule');
    const input = document.getElementById('chat-message-input')!;
    expect(rowCommits).toHaveBeenCalled();
    expect(sidebarCommits).toHaveBeenCalled();
    rowCommits.mockClear();
    sidebarCommits.mockClear();

    for (const text of ['F', 'Fr', 'Fra', 'Frag', 'Frage']) {
      fireEvent.change(input, { target: { value: text } });
    }
    expect(input).toHaveValue('Frage');
    expect(document.getElementById('chat-composer-enhance-trigger')).toBeEnabled();
    expect(rowCommits).not.toHaveBeenCalled();
    expect(sidebarCommits).not.toHaveBeenCalled();
  });

  it.each(['history', 'deep link'] as const)('opens a saved chat from %s without mounting the topic start page', async (from) => {
    const otherTopic = { ...KB1, id: 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee', name: 'Statistik' };
    const row = { ...CHAT(C9, 'Statistikfragen'), kbId: otherTopic.id, kbName: otherTopic.name, kbVisibility: 'private', kbRole: 'owner' };
    const detailUrl = `/api/chats/${C9}`;
    const messagesUrl = `${detailUrl}/messages`;
    const gets = mockedGet.getMockImplementation()!;
    let releaseTopic!: () => void;
    let releaseMessages!: () => void;
    const topicReady = new Promise<void>(resolve => { releaseTopic = resolve; });
    const messagesReady = new Promise<void>(resolve => { releaseMessages = resolve; });
    mockedGet.mockImplementation((url: string) => {
      if (url.endsWith('/api/chats')) return Promise.resolve({ data: { chats: [row], kept: [], nextCursor: null } });
      if (url.endsWith(detailUrl)) return Promise.resolve({ data: row });
      if (url.endsWith(`/api/kb/${otherTopic.id}`)) {
        return topicReady.then(() => ({ data: otherTopic }));
      }
      // The target topic's list cannot supply the row. Its file list and start
      // configuration do load, so a stray start page could generate questions.
      if (url.endsWith(`/api/kb/${otherTopic.id}/chats`)) return new Promise(() => {});
      if (url.includes(`/api/kb/${otherTopic.id}/files`)) return Promise.resolve({ data: [{ id: 'f1', name: 'skript.pdf', status: 'completed' }] });
      if (url.endsWith('/start-page')) return Promise.resolve({ data: { configured: false, startPage: { roleEntries: [], roleStarts: {} } } });
      if (url.endsWith('/behavior')) return Promise.resolve({ data: { behavior: { activeRoleId: 'chat' } } });
      if (url.endsWith(messagesUrl)) return messagesReady.then(() => gets(url));
      return gets(url);
    });

    window.history.replaceState(null, '', chatUrl(from === 'history' ? C8 : C9));
    // Sample the real DOM at every React commit, including commits between awaits.
    const startPageMounted = vi.fn();
    render(<Profiler id="route" onRender={() => {
      if (screen.queryByTestId('chat-start-page')) startPageMounted();
    }}><App /></Profiler>);
    if (from === 'history') {
      await answer(C8);
      await userEvent.click(await screen.findByText(row.title));
    }
    await waitFor(() => expect(mockedGet).toHaveBeenCalledWith(expect.stringContaining(`/api/kb/${otherTopic.id}`)), SLOW);
    expect(screen.getByTestId('chat-transcript-loading')).toBeInTheDocument();

    const status = screen.getByText(translations.chatLoadingMessages.de).closest('[role="status"]');
    expect(status).toBeInTheDocument();
    expect(status?.closest('[aria-busy="true"]')).toBeNull();

    await act(async () => releaseTopic());
    await waitFor(() => expect(mockedGet).toHaveBeenCalledWith(expect.stringContaining(messagesUrl)));
    expect(screen.getByTestId('chat-transcript-loading')).toBeInTheDocument();
    const stage = screen.getByTestId('chat-transcript-loading').closest('[aria-busy="true"]');
    expect(stage).not.toBeNull();
    expect(status).toHaveTextContent(translations.chatLoadingMessages.de);
    await act(async () => releaseMessages());

    expect(await answer(C9)).toBeInTheDocument();
    expect(path()).toBe(chatUrl(C9));
    expect(stage).toHaveAttribute('aria-busy', 'false');
    expect(status).toBeInTheDocument();
    expect(status).toBeEmptyDOMElement();
    expect(screen.queryByTestId('chat-transcript-loading')).toBeNull();
    expect(startPageMounted).not.toHaveBeenCalled();
    const urls = mockedGet.mock.calls.map(([url]) => String(url));
    expect(urls.filter(url => url.endsWith(detailUrl))).toHaveLength(from === 'history' ? 0 : 1);
    expect(urls.filter(url => url.endsWith(messagesUrl))).toHaveLength(1);
    expect(urls.some(url => url.endsWith('/starter-questions'))).toBe(false);

    if (from === 'history') {
      await goBack();
      expect(await answer(C8)).toBeInTheDocument();
      await goForward();
      expect(await answer(C9)).toBeInTheDocument();
      expect(startPageMounted).not.toHaveBeenCalled();
      expect(mockedGet).not.toHaveBeenCalledWith(expect.stringMatching(new RegExp(`${detailUrl}$`)));
    }
  });

  it('retries a failed transcript from the saved chat', async () => {
    const gets = mockedGet.getMockImplementation()!;
    let unavailable = true;
    mockedGet.mockImplementation((url: string) => {
      if (unavailable && url.endsWith(`/api/chats/${C7}/messages`)) {
        return Promise.reject({ isAxiosError: true, response: { status: 503 } });
      }
      return gets(url);
    });
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await topicOpen();
    const retry = await screen.findByRole('button', { name: translations.chatReloadMessages.de });
    expect(screen.getByText(translations.chatMessagesUnavailable.de)).toBeVisible();
    expect(screen.queryByTestId('chat-start-page')).toBeNull();
    expect(path()).toBe(chatUrl(C7));
    unavailable = false;
    await userEvent.click(retry);
    expect(await answer(C7)).toBeVisible();
  });

  it('shows an empty transcript for an empty saved branch', async () => {
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string) => url.endsWith(`/api/chats/${C7}/messages`)
      ? Promise.resolve({ data: [] }) : gets(url));
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await waitFor(() => expect(mockedGet).toHaveBeenCalledWith(expect.stringContaining(`/api/chats/${C7}/messages`)), SLOW);
    await waitFor(() => expect(screen.queryByTestId('chat-transcript-loading')).toBeNull());
    expect(screen.queryByTestId('chat-start-page')).toBeNull();
    expect(screen.getByRole('textbox')).toBeInTheDocument();
    expect(path()).toBe(chatUrl(C7));
  });

  it('remembers a same-topic history row for Back when the topic list lacks it', async () => {
    const gets = mockedGet.getMockImplementation()!;
    const history = CHATS.map(c => ({ ...c, kbName: KB1.name, kbVisibility: 'private', kbRole: 'owner' }));
    mockedGet.mockImplementation((url: string) => {
      if (url.endsWith('/api/chats')) return Promise.resolve({ data: { chats: history, kept: [], nextCursor: null } });
      if (url.endsWith(`/api/kb/${KB_ID}/chats`)) return Promise.resolve({ data: [] });
      return gets(url);
    });
    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    await topicOpen();
    await userEvent.click(await screen.findByText('Pflichtmodule'));
    await answer(C8);
    await userEvent.click(await screen.findByText('Prüfungsdauer'));
    await answer(C7);
    await goBack();
    expect(await answer(C8)).toBeVisible();
    expect(mockedGet).not.toHaveBeenCalledWith(expect.stringMatching(new RegExp(`/chats/${C8}$`)));
  });

  it('walks back and forward between chats and the new chat', async () => {
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await answer(C7);

    await act(async () => { window.history.pushState(null, '', chatUrl(C8)); window.dispatchEvent(new PopStateEvent('popstate')); });
    expect(await answer(C8)).toBeInTheDocument();
    expect(screen.queryByText(ANSWERS[C7])).not.toBeInTheDocument();

    await goBack();
    expect(await answer(C7)).toBeInTheDocument();
    expect(path()).toBe(chatUrl(C7));

    await act(async () => { window.history.pushState(null, '', KB_URL); window.dispatchEvent(new PopStateEvent('popstate')); });
    await waitFor(() => expect(screen.queryByText(ANSWERS[C7])).not.toBeInTheDocument());
  });

  it('writes a chat picked in the history into the URL, as a step back can undo', async () => {
    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    await topicOpen();

    await userEvent.click(await screen.findByText('Pflichtmodule', {}, SLOW));
    expect(await answer(C8)).toBeInTheDocument();
    await waitFor(() => expect(path()).toBe(chatUrl(C8)));

    await goBack();
    await waitFor(() => expect(path()).toBe(KB_URL));
    await waitFor(() => expect(screen.queryByText(ANSWERS[C8])).not.toBeInTheDocument());
  });

  it('acknowledges a retained chat explicitly reopened from history on the topics overview', async () => {
    const row = { ...CHATS[0], kbName: KB1.name, kbVisibility: 'private', kbRole: 'owner',
      turn: null, unread: false, manualUnread: false, seq: 0 };
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string, config: unknown) => {
      if (url.endsWith('/api/chats')) return Promise.resolve({ data: { chats: [row], kept: [], nextCursor: null } });
      return gets(url, config);
    });
    const fetch = vi.mocked(globalThis.fetch);
    fetch.mockImplementation(async url => {
      if (String(url).endsWith('/unread')) {
        return new Response(null, { status: 204, headers: { 'X-Chat-Manual-Unread-Revision': '1' } });
      }
      if (String(url).endsWith('/read')) {
        return new Response(null, { status: 204, headers: { 'X-Chat-Manual-Unread-Revision': '2' } });
      }
      return new Response(null, { status: 503 });
    });
    const acks = () => fetch.mock.calls.filter(([url]) => String(url).endsWith(`/chats/${C7}/read`));
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await answer(C7);
    const title = await screen.findByText(row.title, { selector: '[data-testid="history-item-title"] > span' });
    const item = title.closest('li')!;
    await userEvent.click(within(item).getByRole('button', { name: `${translations.chatActions.de} ${row.title}` }));
    await userEvent.click(await screen.findByRole('menuitem', { name: translations.markChatUnread.de }));
    expect(item.querySelector('[data-slot=sidebar-card-icon]')).toHaveAttribute('data-status', 'unread');
    expect(within(item).getByTestId('history-item-title')).toHaveAccessibleDescription(translations.chatMarkedUnread.de);

    await userEvent.click(screen.getByRole('button', { name: translations.myTopics.de }));
    await heading('myTopics');
    expect(acks()).toHaveLength(0);
    await userEvent.click(await screen.findByText(row.title, { selector: '[data-testid="history-item-title"] > span' }));
    await answer(C7);
    await waitFor(() => expect(acks()).toHaveLength(1));
    expect(acks()[0][1]?.body).toBe('{"revision":0,"manual_unread_revision":1}');
    expect(mockedGet.mock.calls.filter(([url]) => String(url).endsWith(`/chats/${C7}/messages`))).toHaveLength(1);
  });

  // Oracle: DOM node identity. A remount anywhere above the question replays
  // its entrance animation (the slide-in seen when the server confirmed it).
  // Control acceptance independently of the first id, saved answer and EOF.
  function deferredTurn() {
    let accept!: () => void;
    let frames!: ReadableStreamDefaultController<Uint8Array>;
    const response = new Promise<Response>(resolve => {
      const body = new ReadableStream<Uint8Array>({ start(controller) { frames = controller; } });
      accept = () => resolve(new Response(body));
    });
    const post = vi.fn<(init?: RequestInit) => Promise<Response>>().mockReturnValue(response);
    const fallback = window.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => String(url).includes('/chat?stream=true')
      ? post(init) : fallback(url, init));

    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string) => String(url).includes(`/api/kb/${KB_ID}/files`)
      ? Promise.resolve({ data: [{ id: 'f1', name: 'po.pdf', status: 'completed', kbId: KB_ID }] })
      : gets(url));
    return {
      post, accept,
      push: (frame: object) => frames.enqueue(new TextEncoder().encode(`data: ${JSON.stringify(frame)}\n\n`)),
      end: () => frames.close(),
    };
  }

  it.each(['same', 'other'])('lists a late first chat id after switching to a chat in the %s topic', async topic => {
    const turn = deferredTurn();
    if (topic === 'other') {
      const other = { ...KB1, id: 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee', name: 'Statistik' };
      const row = { ...CHATS[0], kbId: other.id, kbName: other.name, kbVisibility: 'private', kbRole: 'owner' };
      const gets = mockedGet.getMockImplementation()!;
      mockedGet.mockImplementation((url, config) => {
        if (url.endsWith('/api/chats')) return Promise.resolve({ data: { chats: [row], kept: [], nextCursor: null } });
        if (url.endsWith(`/api/kb/${KB_ID}/chats`)) return Promise.resolve({ data: [CHATS[1]] });
        if (url.endsWith(`/api/kb/${other.id}`)) return Promise.resolve({ data: other });
        if (url.endsWith(`/api/kb/${other.id}/chats`)) return Promise.resolve({ data: [row] });
        return gets(url, config);
      });
    }
    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    const input = await screen.findByRole('textbox', { name: /./ }, SLOW);
    await waitFor(() => expect(input.closest('[inert]')).toBeNull());
    await userEvent.type(input, 'Late chat title{Enter}');
    await waitFor(() => expect(turn.post).toHaveBeenCalledOnce());
    await userEvent.click(await screen.findByText('Prüfungsdauer'));
    await answer(C7);
    await act(async () => {
      turn.accept();
      turn.push({ chatId: C9, userMessageId: 'question' });
      turn.end();
    });
    const history = within(screen.getByRole('navigation', { name: translations.mainNavigation.de }));
    expect(await history.findByText('Late chat title')).toBeVisible();
    expect(path()).toBe(chatUrl(C7));
  });

  it.each([
    { questionPresent: true, newerTurn: false },
    { questionPresent: false, newerTurn: false },
    { questionPresent: false, newerTurn: true },
  ])('reconciles the saved turn after reopening (question present: $questionPresent, newer turn: $newerTurn)', async ({ questionPresent, newerTurn }) => {
    const turn = deferredTurn();
    const question = { id: 'question', parentMessageId: `${C8}-a`, role: 'user', content: 'Pending question' };
    let saved = false;
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation(async (url: string) => {
      const res = await gets(url);
      if (!url.endsWith(`/chats/${C8}/messages`)) return res;
      const rows = [...res.data];
      if (saved || (questionPresent && turn.post.mock.calls.length)) rows.push(question);
      if (saved) rows.push({ id: 'answer', parentMessageId: question.id, role: 'ai', content: 'Persisted answer' });
      return { data: rows };
    });
    window.history.replaceState(null, '', chatUrl(C8));
    render(<App />);
    await answer(C8);
    const input = document.getElementById('chat-message-input')!;
    await userEvent.type(input, `${question.content}{Enter}`);
    await waitFor(() => expect(turn.post).toHaveBeenCalledOnce());
    await userEvent.click(screen.getByText('Prüfungsdauer'));
    await answer(C7);
    await userEvent.click(screen.getByText('Pflichtmodule'));
    await answer(C8);
    if (newerTurn) {
      turn.post.mockResolvedValueOnce(new Response('data: {"userMessageId":"new-question","content":"Newer answer","aiMessageId":"new-answer"}\n\n'));
      await userEvent.type(input, 'Newer question{Enter}');
      await screen.findByText('Newer answer');
    }
    saved = true;
    await act(async () => {
      turn.accept();
      turn.push({ aiMessageId: 'answer' });
      turn.end();
    });
    expect(await screen.findByText(newerTurn ? 'Newer answer' : 'Persisted answer')).toBeVisible();
    expect(screen.getByText(newerTurn ? 'Newer question' : question.content)).toBeVisible();
    turn.post.mockResolvedValueOnce(new Response('data: [DONE]\n\n'));
    await userEvent.type(input, 'Next question{Enter}');
    await waitFor(() => expect(turn.post).toHaveBeenCalledTimes(newerTurn ? 3 : 2));
    expect(JSON.parse(String(turn.post.mock.lastCall?.[0]?.body))).toMatchObject({
      chatId: C8, parentMessageId: newerTurn ? 'new-answer' : 'answer',
    });
  });

  it('removes only the accepted attachments after switching to another chat', async () => {
    const turn = deferredTurn();
    signIn('user', 'late-acceptance-user');
    localStorage.setItem(uploadStorageNoticeKey('late-acceptance-user', 'chat'), '1');
    const upload = vi.spyOn(chatAttachments, 'uploadChatAttachment').mockImplementation(async (_kb, file) => ({
      id: file.filename!, name: file.filename!, mime: 'text/plain', size: 1, tokens: 1,
    }));
    const pick = (name: string) => fireEvent.change(screen.getByLabelText('Upload files'), {
      target: { files: [new File(['x'], name, { type: 'text/plain' })] },
    });
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await answer(C7);
    pick('sent.txt');
    await waitFor(() => expect(upload).toHaveBeenCalledOnce());
    await userEvent.type(document.getElementById('chat-message-input')!, 'Pending send{Enter}');
    await waitFor(() => expect(turn.post).toHaveBeenCalledOnce());
    await userEvent.click(screen.getByText('Pflichtmodule'));
    await answer(C8);
    pick('next.txt');
    await waitFor(() => expect(upload).toHaveBeenCalledTimes(2));
    await act(async () => turn.accept());
    const chips = document.getElementById('chat-composer-attachments')!;
    try {
      await waitFor(() => expect(chips).not.toHaveTextContent('sent.txt'));
      expect(chips).toHaveTextContent('next.txt');
      turn.post.mockResolvedValueOnce(new Response('data: [DONE]\n\n'));
      await userEvent.type(document.getElementById('chat-message-input')!, 'Second send{Enter}');
      await waitFor(() => expect(turn.post).toHaveBeenCalledTimes(2));
      expect(JSON.parse(String(turn.post.mock.calls[1][0]?.body))).toMatchObject({ chatId: C8, attachmentIds: ['next.txt'] });
    } finally {
      await act(async () => turn.end());
    }
  });

  it('focuses the desktop composer after a slow transcript unlocks it', async () => {
    const media = window.matchMedia;
    vi.stubGlobal('matchMedia', (q: string) => ({ ...media(q), matches: q === '(pointer: fine)' || media(q).matches }));
    const turn = deferredTurn(); // supplies a sendable source for the real composer
    const gets = mockedGet.getMockImplementation()!;
    let release!: () => void;
    mockedGet.mockImplementation((url: string) => url.endsWith(`/chats/${C8}/messages`)
      ? new Promise(resolve => { release = () => resolve(gets(url)); }) : gets(url));
    window.history.replaceState(null, '', chatUrl(C7));
    render(<App />);
    await answer(C7);
    await userEvent.click(screen.getByText('Pflichtmodule'));
    await screen.findByTestId('chat-transcript-loading');
    const input = document.getElementById('chat-message-input')!;
    expect(input.closest('[inert]')).not.toBeNull();
    // Give the premature focus callback its frame. jsdom does not enforce inert.
    await act(async () => { await new Promise(requestAnimationFrame); });
    input.blur();
    await act(async () => release());
    await answer(C8);
    await waitFor(() => expect(input).toHaveFocus());
    expect(input.closest('[inert]')).toBeNull();
    expect(turn.post).not.toHaveBeenCalled();
  });

  it('keeps three history pages and the mounted question when the stream creates a chat', async () => {
    const turn = deferredTurn();
    turn.accept();
    // Three history pages already loaded when the first server frame creates
    // a distinct chat. Its optimistic title also appears in the sidebar.
    const newChatId = '0f0f0f0f-0000-4000-8000-000000000cab';
    const rows = Array.from({ length: 60 }, (_, i) => ({
      ...CHAT(String(i), `Existing chat ${i + 1}`), kbName: KB1.name, kbRole: 'owner', kbVisibility: 'private',
      updatedAt: new Date(Date.UTC(2026, 8, 1, 0, 0, 60 - i)).toISOString(),
    }));
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string, config) => {
      if (url.endsWith('/api/chats')) {
        const offset = Number(config.params.cursor ?? 0);
        return Promise.resolve({ data: { chats: rows.slice(offset, offset + 20), ...(offset === 0 ? { kept: [] } : {}), nextCursor: offset < 40 ? String(offset + 20) : null } });
      }
      if (url.endsWith(`/api/kb/${KB_ID}/chats`)) return Promise.resolve({ data: [] });
      return gets(url, config);
    });

    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    const input = await screen.findByRole('textbox', { name: /./ }, SLOW);
    await waitFor(() => expect(input).toBeEnabled());
    const history = within(screen.getByRole('navigation', { name: translations.mainNavigation.de }));
    for (const n of [20, 40]) {
      await history.findByText(`Existing chat ${n}`);
      fireEvent.click(history.getByRole('button', { name: translations.historyLoadMore.de }));
    }
    await history.findByText('Existing chat 60');
    await userEvent.type(input, 'Wie lange dauert es?{Enter}');
    const question = await screen.findByText('Wie lange dauert es?');

    await act(async () => {
      turn.push({ chatId: newChatId, userMessageId: '0f0f0f0f-0000-4000-8000-00000000aaaa' });
    });
    await waitFor(() => expect(path()).toBe(chatUrl(newChatId)));
    // The same DOM node: nothing above it remounted, so nothing replays its entrance.
    expect(question.isConnected).toBe(true);
    expect(question).toHaveTextContent('Wie lange dauert es?');
    expect(history.getByText('Wie lange dauert es?').closest('[data-testid="history-item-title"]')).toHaveAttribute('aria-current', 'true');
    expect(history.getAllByTestId('history-item-title')).toHaveLength(60);
    expect(history.getByText('Existing chat 59')).toBeInTheDocument();
    expect(mockedGet.mock.calls.filter(([url]) => url.endsWith('/api/chats'))).toHaveLength(3);

    await act(async () => turn.end());
  });

  it('keeps the confirmed question mounted and ignores its late stream frames after switching chats', async () => {
    const turn = deferredTurn();
    turn.accept();
    window.history.replaceState(null, '', KB_URL);
    render(<App />);
    const input = await screen.findByRole('textbox', { name: /./ }, SLOW);
    await waitFor(() => expect(input).toBeEnabled());
    await userEvent.type(input, 'Wie lange dauert es?{Enter}');
    const question = await screen.findByText('Wie lange dauert es?');

    await act(async () => {
      turn.push({ chatId: C8, userMessageId: '0f0f0f0f-0000-4000-8000-00000000aaaa' });
      await new Promise((r) => setTimeout(r, 50));
    });
    await waitFor(() => expect(path()).toBe(chatUrl(C8)));
    // The same DOM node: nothing above it remounted, so nothing replays its entrance.
    expect(question.isConnected).toBe(true);
    expect(screen.getByText('Wie lange dauert es?')).toBe(question);

    await userEvent.click(await screen.findByText('Pflichtmodule'));
    expect(screen.getByText('Wie lange dauert es?')).toBe(question);
    expect(mockedGet).not.toHaveBeenCalledWith(expect.stringContaining(`/api/chats/${C8}/messages`));

    await userEvent.click(await screen.findByText('Prüfungsdauer'));
    await answer(C7);
    await act(async () => {
      turn.push({ aiMessageId: '0f0f0f0f-0000-4000-8000-00000000bbbb' });
      turn.end();
    });
    expect(path()).toBe(chatUrl(C7));
    expect(screen.getByText(ANSWERS[C7])).toBeInTheDocument();
  });

  // Oracle: back leaves a chat link whose lookup failed (5xx) instead of
  // returning to it — returning would fail and redirect again, a back trap.
  it('replaces a chat link whose lookup only failed (5xx), so back does not trap the user on it', async () => {
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string) => (String(url).endsWith(`/api/chats/${C7}`)
      ? Promise.reject(Object.assign(new Error('unavailable'), { isAxiosError: true, response: { status: 503 } }))
      : gets(url)));
    window.history.replaceState(null, '', '/shared');
    window.history.pushState(null, '', chatUrl(C7));
    render(<App />);

    expect(await heading('myTopics')).toBeInTheDocument();
    await waitFor(() => expect(path()).toBe('/'));
    await goBack();
    await waitFor(() => expect(path()).toBe('/shared'));
  });

  it('toasts and returns to the overview when a chat in history has since been deleted', async () => {
    const row = { ...CHATS[0], kbName: KB1.name, kbVisibility: 'private', kbRole: 'owner' };
    const gets = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation((url: string) => {
      if (url.endsWith('/api/chats')) return Promise.resolve({ data: { chats: [row], kept: [], nextCursor: null } });
      if (url.endsWith(`/api/chats/${C7}/messages`)) return notFound();
      return gets(url);
    });

    render(<App />);
    await heading('myTopics');
    await userEvent.click(await screen.findByText(row.title));
    expect(await screen.findByText(translations.chatLoadError.de)).toBeInTheDocument();
    expect(await heading('myTopics')).toBeInTheDocument();
    expect(path()).toBe('/');
  });

  it('sends a chat that is not the caller\'s (or gone) to the overview', async () => {
    window.history.replaceState(null, '', chatUrl(C404));
    render(<App />);
    expect(await heading('myTopics')).toBeInTheDocument();
    await waitFor(() => expect(path()).toBe('/'));
  });
});

describe('App routing — settings dialogs', () => {
  it('opens the user settings on the tab ?settings= names', async () => {
    signIn();
    window.history.replaceState(null, '', '/shared?settings=chat');
    render(<App />);
    const dialog = await screen.findByRole('dialog', { name: translations.settings.de }, SLOW);
    expect(within(dialog).getByRole('heading', { level: 2, name: translations.settingsChat.de })).toBeInTheDocument();
    // The page underneath stays the one the path names.
    expect(path()).toBe('/shared');
  });

  it('opens the admin console on the section ?admin= names, for an admin', async () => {
    signIn('admin');
    window.history.replaceState(null, '', '/?admin=users');
    render(<App />);
    const dialog = await screen.findByRole('dialog', { name: translations.adminDashboard.de }, SLOW);
    expect(within(dialog).getByRole('heading', { level: 2, name: translations.adminTabUsers.de })).toBeInTheDocument();
  });

  it.each(['users', 'agents'])('ignores and strips ?admin=%s for a user without a system admin role', async section => {
    signIn();
    window.history.replaceState(null, '', `/?admin=${section}`);
    render(<App />);
    await heading('myTopics');
    await waitFor(() => expect(window.location.search).toBe(''));
    expect(screen.queryByRole('dialog', { name: translations.adminDashboard.de })).not.toBeInTheDocument();
  });

  it('opens a topic\'s settings on the section ?topic= names', async () => {
    signIn();
    window.history.replaceState(null, '', `${KB_URL}?topic=roles`);
    render(<App />);
    const dialog = await screen.findByRole('dialog', { name: translations.kbSettingsTitle.de }, SLOW);
    expect(within(dialog).getByRole('heading', { level: 2, name: translations.kbSettingsTabRoles.de })).toBeInTheDocument();
  });
});

describe('App routing — before sign-in', () => {
  it('opens a legal page under any spelling the router matches (/Privacy), signed out', async () => {
    window.history.replaceState(null, '', '/Privacy');
    render(<App />);
    expect(await heading('privacyPolicyTitle')).toBeInTheDocument();
  });

  it('opens a legal page from its URL without signing in', async () => {
    window.history.replaceState(null, '', '/terms');
    render(<App />);
    expect(await heading('termsOfUseTitle')).toBeInTheDocument();
  });

  it('puts the legal page in the URL when its footer link is used', async () => {
    render(<App />);
    await userEvent.click(await screen.findByRole('link', { name: translations.accessibility.de }));
    await heading('accessibilityTitle');
    expect(path()).toBe('/accessibility');
  });

  it('returns to the requested page after single sign-on', async () => {
    // 1. A signed-out visitor opens a topic link and presses the SSO button.
    window.history.replaceState(null, '', KB_URL);
    const first = render(<App />);
    const sso = await screen.findByRole('link', { name: 'Mit JLU-Account anmelden' });
    // The navigation itself is the browser's; only the parking is ours.
    sso.addEventListener('click', (e) => e.preventDefault());
    fireEvent.click(sso);
    expect(sessionStorage.getItem(POST_LOGIN_PATH_KEY)).toBe(KB_URL);
    first.unmount();

    // 2. The identity provider sends them back to "/" with the token in the fragment.
    const payload = btoa(JSON.stringify({ token: 'sso-token', user: { id: 'user-1', username: 'grace', role: 'user' } }));
    window.history.replaceState(null, '', `/#oidc=${payload}`);
    render(<App />);

    // 3. They land on the topic they asked for, and the parked path is gone.
    expect(await topicOpen()).toBeInTheDocument();
    expect(path()).toBe(KB_URL);
    expect(window.location.hash).toBe('');
    expect(sessionStorage.getItem(POST_LOGIN_PATH_KEY)).toBeNull();
  });
});

describe('Atlas agent chat in the shell', () => {
  const agent = { id: 'atlas', name: 'Atlas Agent', description: '' };
  const entry = { ...CHAT(C9, 'Atlas-Frage'), type: 'agent', kbId: '', kbName: '', kbVisibility: '', kbRole: '', agentId: agent.id, agentName: agent.name, canSend: true };
  const enable = (extra?: (url: string) => unknown) => {
    const fallback = mockedGet.getMockImplementation()!;
    mockedGet.mockImplementation(async (url: string, config: unknown) => {
      const result = extra?.(url);
      if (result !== undefined) return { data: result };
      if (url.endsWith('/api/agents')) return { data: [agent] };
      if (url.endsWith('/api/chats')) return { data: { chats: [entry], nextCursor: null } };
      if (url.endsWith('/api/kb')) return { data: [KB1] };
      if (url.endsWith(`/api/chats/${C9}`)) return { data: entry };
      return fallback(url, config);
    });
  };
  beforeEach(() => signIn());

  it('keeps the overview and its new-topic action when discovery is empty', async () => {
    window.history.replaceState(null, '', '/chat');
    render(<App />);
    await heading('myTopics');
    expect(path()).toBe('/');
    expect(screen.queryByRole('textbox', { name: translations.agentPrompt.de })).toBeNull();
    expect(mockedGet.mock.calls.some(([url]) => url.endsWith('/api/agents/atlas/chats'))).toBe(false);
  });

  it.each([false, true])('starts from New Chat and sends a question (attach a topic: %s)', async attach => {
    const rows = [
      { id: 'q', role: 'user', content: 'Was bedeutet das?' },
      { id: 'a', parentMessageId: 'q', role: 'ai', content: '', turnStatus: 'running' },
    ];
    enable(url => url.endsWith(`/api/chats/${C8}/messages`) ? rows : undefined);
    const fallback = globalThis.fetch;
    const posts: RequestInit[] = [];
    let admit!: () => void;
    const pending = new Promise<void>(resolve => { admit = resolve; });
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/api/agents/atlas/agui/chat')) {
        posts.push(init!);
        const body = new ReadableStream<Uint8Array>({ start(controller) {
          controller.enqueue(new TextEncoder().encode('id: 1\ndata: {"type":"TEXT_MESSAGE_CONTENT","messageId":"a","delta":"Atlas antwortet."}\n\n'));
        } });
        return pending.then(() => new Response(body, { headers: { 'X-Chat-Id': C8, 'X-Chat-Turn-Id': 'turn' } }));
      }
      if (url.includes(`/api/chats/${C8}/turns`)) return Promise.resolve(Response.json([{ id: 'turn', chatId: C8,
        questionMessageId: 'q', answerMessageId: 'a', cursor: 0, content: '', status: 'running',
        completionRevision: 0, stateSnapshot: { snapshot: {} } }]));
      return fallback(url, init);
    });
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: translations.newChat.de }, SLOW));
    const input = await screen.findByRole('textbox', { name: translations.agentPrompt.de });
    expect(path()).toBe('/chat');
    if (attach) {
      await openTopicPicker();
      await userEvent.click(await screen.findByRole('option', { name: KB1.name }));
    }
    await userEvent.type(input, 'Was bedeutet das?{Enter}');
    await waitFor(() => expect(posts).toHaveLength(1));
    await userEvent.type(input, 'Nächste Frage');
    await act(async () => admit());
    await waitFor(() => expect(path()).toBe(chatUrl(C8)));
    expect(screen.getByRole('textbox', { name: translations.agentPrompt.de })).toBe(input);
    expect(input).toHaveValue('Nächste Frage');
    expect(await screen.findByText('Atlas antwortet.')).toBeVisible();
    expect(within(screen.getByRole('main')).getAllByText('Was bedeutet das?')).toHaveLength(1);
    const data = JSON.parse(posts[0].body as string);
    expect(data.threadId).toBeUndefined();
    expect(data.messages).toEqual([{ id: expect.any(String), role: 'user', content: 'Was bedeutet das?' }]);
    expect(data.forwardedProps).toEqual(attach ? { language: 'de', topicIds: [KB_ID] } : { language: 'de' });
    if (attach) {
      // The admitted chat keeps the topic as the user's, a chip in the composer.
      expect(await screen.findByRole('button', { name: translations.agentTopicStopNamed.de.replace('{name}', KB1.name) })).toBeInTheDocument();
    }
    await userEvent.click(screen.getByText(entry.title, { selector: '[data-testid="history-item-title"] > span' }));
    expect(await screen.findByText(ANSWERS[C9])).toBeVisible();
    expect(screen.getByRole('textbox', { name: translations.agentPrompt.de })).toHaveValue('');
    await goBack();
    expect(await screen.findByDisplayValue('Nächste Frage')).toBeVisible();
    await userEvent.click(screen.getByRole('button', { name: translations.newChat.de }));
    await waitFor(() => expect(path()).toBe('/chat'));
    expect(await screen.findByRole('textbox', { name: translations.agentPrompt.de })).toHaveValue('');
  });

  it('opens the follow-up in the saved agent chat after navigating away before admission', async () => {
    const saved = { ...entry, id: C8, title: 'Neuer Agentenchat' };
    enable(url => {
      if (url.endsWith('/api/chats')) return { chats: [entry, saved], nextCursor: null };
      if (url.endsWith(`/api/chats/${C8}`)) return saved;
    });
    let admit!: (response: Response) => void;
    const fallback = globalThis.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/api/agents/atlas/agui/chat')) return new Promise<Response>(resolve => { admit = resolve; });
      return fallback(url, init);
    });
    window.history.replaceState(null, '', '/chat');
    render(<App />);
    const textbox = () => screen.findByRole('textbox', { name: translations.agentPrompt.de }, SLOW);
    const input = await textbox();
    fireEvent.change(input, { target: { value: 'Erste Frage' } });
    await userEvent.type(input, '{Enter}');
    await waitFor(() => expect(admit).toBeDefined());
    fireEvent.change(input, { target: { value: 'Nächste Frage' } });
    const open = async (row: typeof entry) => {
      fireEvent.click(await screen.findByText(row.title, { selector: '[data-testid="history-item-title"] > span' }));
      await screen.findByText(ANSWERS[row.id]);
    };
    await open(entry);
    await act(async () => admit(new Response(null, { headers: { 'X-Chat-Id': C8, 'X-Chat-Turn-Id': 'turn' } })));
    expect(path()).toBe(chatUrl(C9));
    expect(await textbox()).toHaveValue('');
    await open(saved);
    expect(await textbox()).toHaveValue('Nächste Frage');
    fireEvent.click(screen.getByRole('button', { name: translations.newChat.de }));
    await waitFor(() => expect(path()).toBe('/chat'));
    expect(await textbox()).toHaveValue('');
  });

  it('keeps new-agent, saved-agent and topic drafts across navigation and session expiry', async () => {
    const second = { ...entry, id: C8, title: 'Zweiter Agentenchat' };
    const topic = CHATS[0];
    enable(url => {
      if (url.endsWith('/api/chats')) return { chats: [entry, second, topic], nextCursor: null };
      if (url.endsWith(`/api/kb/${KB_ID}/chats`)) return [topic];
      if (url.endsWith(`/api/chats/${C8}`)) return second;
    });
    window.history.replaceState(null, '', '/chat');
    const session = render(<App />);
    const agentInput = () => screen.findByRole('textbox', { name: translations.agentPrompt.de }, SLOW);
    const type = (input: HTMLElement, value: string) => fireEvent.change(input, { target: { value } });
    const open = async (row: { id: string; title: string }) => {
      fireEvent.click(await screen.findByText(row.title, { selector: '[data-testid="history-item-title"] > span' }));
      await screen.findByText(ANSWERS[row.id]);
      return document.getElementById('chat-message-input')!;
    };
    type(await agentInput(), 'New agent question');
    type(await open(entry), 'First agent follow-up');
    type(await open(second), 'Second agent follow-up');
    type(await open(topic), 'Topic follow-up');
    expect(await open(entry)).toHaveValue('First agent follow-up');
    expect(await open(second)).toHaveValue('Second agent follow-up');
    fireEvent.click(screen.getByRole('button', { name: translations.newChat.de }));
    expect(await agentInput()).toHaveValue('New agent question');

    stashLiveDrafts();
    session.unmount();
    render(<App />);
    expect(await agentInput()).toHaveValue('New agent question');
    expect(await open(topic)).toHaveValue('Topic follow-up');
    expect(await open(entry)).toHaveValue('First agent follow-up');
    expect(await open(second)).toHaveValue('Second agent follow-up');
    expect(takeStashedDrafts('user-1')).toBeNull();
  });

  it('pages a large topic list and finds a topic on the last page from the keyboard', async () => {
    const topics = Array.from({ length: 450 }, (_, i) => ({ ...KB1, name: `Topic ${i}`, id: String(i) }));
    enable(url => url.endsWith('/api/kb') ? topics : undefined);
    window.history.replaceState(null, '', '/chat');
    render(<App />);
    await openTopicPicker();
    expect((await screen.findAllByRole('option')).length).toBeLessThan(40);
    const input = screen.getByRole('combobox', { name: translations.filesPickTopic.de });
    await userEvent.type(input, '449');
    expect(screen.getAllByRole('option')).toHaveLength(1);
    await userEvent.keyboard('{ArrowDown}{Enter}');
    expect(await screen.findByRole('button', { name: translations.agentTopicStopNamed.de.replace('{name}', 'Topic 449') })).toBeInTheDocument();
  });

  it('lists both kinds of chat from the paged history and opens a KB-less agent chat by its own URL', async () => {
    enable(url => url.endsWith('/api/chats') ? { chats: [entry, CHATS[0]], nextCursor: null } : undefined);
    render(<App />);
    const row = await screen.findByText(entry.title, { selector: '[data-testid="history-item-title"] > span' }, SLOW);
    expect(screen.getByText(CHATS[0].title)).toBeInTheDocument();
    await userEvent.click(row);
    expect(await screen.findByText(ANSWERS[C9])).toBeVisible();
    expect(path()).toBe(chatUrl(C9));
  });

  it('reloads a bound topic, restores its citation and reattaches to the running answer', async () => {
    const rows = [
      { id: 'q', role: 'user', content: 'Frage' },
      { id: 'a', parentMessageId: 'q', role: 'ai', content: '', turnStatus: 'running',
        sources: JSON.stringify([{ index: 1, fileName: 'Prüfungen.pdf', fileId: 'file', content: 'Beleg', pages: [4], score: 1 }]) },
    ];
    enable(url => {
      if (url.endsWith(`/api/chats/${C9}`)) return { ...entry, kbId: KB_ID };
      if (url.endsWith(`/api/chats/${C9}/messages`)) return rows;
    });
    const stream = new ReadableStream<Uint8Array>({ start(controller) {
      controller.enqueue(new TextEncoder().encode('id: 5\ndata: {"type":"TEXT_MESSAGE_CONTENT","messageId":"a","delta":" weiter"}\n\n'));
    } });
    const fallback = globalThis.fetch;
    const reattach = vi.fn();
    const cancel = vi.fn();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/turns/r/cancel')) { cancel(init?.method); return Promise.resolve(Response.json({ status: 'running' })); }
      if (url.includes('/turns/r/stream')) { reattach(init); return Promise.resolve(new Response(stream)); }
      if (url.includes('/turns')) return Promise.resolve(Response.json([{ id: 'r', chatId: C9, questionMessageId: 'q',
        answerMessageId: 'a', cursor: 4, content: 'Belegt [1]', status: 'running', completionRevision: 0, stateSnapshot: { snapshot: {} } }]));
      return fallback(url, init);
    });
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    expect(await screen.findByText(/weiter/, {}, SLOW)).toBeVisible();
    expect(reattach.mock.calls[0][0].headers.get('Last-Event-ID')).toBe('4');
    expect(screen.getByRole('button', { name: 'Quelle 1: Prüfungen' })).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: translations.chatTurnStop.de }));
    expect(cancel).toHaveBeenCalledWith('POST');
  });

  it('attaches a topic to a saved chat and stops using it from its chip', async () => {
    const other = { ...KB1, id: KB_GONE, name: 'Anderes Thema' };
    enable(url => url.endsWith('/api/kb') ? [KB1, other] : undefined);
    const request = vi.fn();
    const answer = (method: string) => async (url: string) => {
      request(method, url);
      return { data: { topics: [{ kbId: other.id, addedBy: 'user', ...(method === 'DELETE' && { stopped: true }) }] } };
    };
    (axios.put as unknown as Mock).mockImplementation(answer('PUT'));
    (axios.delete as unknown as Mock).mockImplementation(answer('DELETE'));
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    await screen.findByRole('textbox', { name: translations.agentPrompt.de }, SLOW);
    await openTopicPicker();
    await userEvent.click(await screen.findByRole('option', { name: other.name }));
    const stop = await screen.findByRole('button', { name: translations.agentTopicStopNamed.de.replace('{name}', other.name) });
    expect(request).toHaveBeenCalledWith('PUT', expect.stringMatching(new RegExp(`/api/chats/${C9}/topics/${other.id}$`)));
    await userEvent.click(stop);
    expect(request).toHaveBeenCalledWith('DELETE', expect.stringMatching(new RegExp(`/api/chats/${C9}/topics/${other.id}$`)));
    await waitFor(() => expect(screen.queryByRole('button', { name: translations.agentTopicStopNamed.de.replace('{name}', other.name) })).toBeNull());
  });

  it('refreshes available topics and keeps the question when the chosen topic disappears', async () => {
    let removed = false;
    enable(url => url.endsWith('/api/kb') ? (removed ? [] : [KB1]) : undefined);
    const fallback = globalThis.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (!url.endsWith('/agui/chat')) return fallback(url, init);
      removed = true;
      return Promise.resolve(Response.json({ error: 'kb_not_found' }, { status: 404 }));
    });
    window.history.replaceState(null, '', '/chat');
    render(<App />);
    await openTopicPicker();
    await userEvent.click(await screen.findByRole('option', { name: KB1.name }));
    const input = screen.getByRole('textbox', { name: translations.agentPrompt.de });
    await userEvent.type(input, 'Was nun?{Enter}');
    expect(await screen.findByText(translations.agentTopicGone.de)).toBeVisible();
    expect(input).toHaveValue('Was nun?');
    await openTopicPicker();
    expect(await screen.findByText(translations.filesNoTopicMatch.de)).toBeVisible();
    expect(screen.queryByRole('option', { name: KB1.name })).toBeNull();
  });

  it('opens the content panel on a phone and offers citations and files from the keyboard', async () => {
    stubViewport(false);
    enable();
    window.history.replaceState(null, '', '/chat');
    render(<App />);
    await screen.findByRole('textbox', { name: translations.agentPrompt.de }, SLOW);
    const toggle = screen.getByRole('button', { name: translations.sidePanelShow.de });
    toggle.focus();
    await userEvent.keyboard('{Enter}');
    const panel = await screen.findByRole('complementary', { name: translations.sidePanelLabel.de });
    const citations = within(panel).getByRole('button', { name: /Quellenangaben/ });
    expect(within(panel).getByRole('button', { name: /Dateien/ })).toBeVisible();
    citations.focus();
    await userEvent.keyboard('{Enter}');
    expect(within(panel).getByText(translations.sidePanelCitationsEmpty.de)).toBeVisible();
  });

  it('restores the draft and opens a pause reached in another tab', async () => {
    let paused = false;
    enable();
    const fallback = fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/agui/chat')) {
        paused = true;
        return Promise.resolve(Response.json({ error: 'thread_has_open_interrupt' }, { status: 409 }));
      }
      if (url.includes('/turns')) return Promise.resolve(Response.json(paused ? [{
        id: 'pause', chatId: C9, questionMessageId: C9 + '-u', answerMessageId: C9 + '-a', status: 'finished',
        content: '', cursor: 9, completionRevision: 1, approvalPending: true, stateSnapshot: { snapshot: {
          interrupts: [{ id: 'i', reason: 'no_files', message: 'Andere Sitzung wartet' }],
        } },
      }] : []));
      return fallback(url, init);
    });
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    const input = await screen.findByRole('textbox', { name: translations.agentPrompt.de }, SLOW);
    await userEvent.type(input, 'Noch eine Frage{Enter}');
    expect(await screen.findByText('Andere Sitzung wartet')).toBeVisible();
    expect(document.querySelector('.transcript')).not.toHaveTextContent('Noch eine Frage');
    expect(input).toHaveValue('Noch eine Frage');
  });

  it('restores a read-only topic prompt and resumes the offered web search from the saved chat', async () => {
    const interrupt = { id: 'suggest', reason: 'no_evidence', message: 'Im Web suchen?', metadata: { actions: [{ id: 'web', label: 'Web durchsuchen' }] } };
    const rows = [{ id: 'q', role: 'user', content: 'Frage' }, { id: 'a', parentMessageId: 'q', role: 'ai', content: '', turnStatus: 'finished' }];
    enable(url => {
      if (url.endsWith(`/api/chats/${C9}`)) return { ...entry, kbId: KB_ID, turn: { id: 'paused', status: 'finished', revision: 1, approvalPending: true } };
      if (url.endsWith(`/api/chats/${C9}/messages`)) return rows;
    });
    const resume = vi.fn();
    const fallback = globalThis.fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/agui/chat')) {
        resume(JSON.parse(String(init?.body)));
        rows.push({ id: 'a2', parentMessageId: 'q', role: 'ai', content: 'Fortgesetzte Antwort', turnStatus: 'finished' });
        return Promise.resolve(new Response(null, { headers: { 'X-Chat-Id': C9, 'X-Chat-Turn-Id': 'next' } }));
      }
      if (url.includes('/turns')) {
        const next = url.includes('turnId=next');
        return Promise.resolve(Response.json([{ id: next ? 'next' : 'paused', chatId: C9, questionMessageId: 'q',
          answerMessageId: next ? 'a2' : 'a', status: 'finished', content: next ? 'Fortgesetzte Antwort' : '',
          cursor: 2, completionRevision: next ? 2 : 1, approvalPending: !next,
          stateSnapshot: { snapshot: { interrupts: next ? [] : [interrupt] } } }]));
      }
      if (url.endsWith('/read')) return Promise.resolve(new Response(null, { status: 204 }));
      return fallback(url, init);
    });
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    const action = await screen.findByRole('button', { name: 'Web durchsuchen' }, SLOW);
    expect(screen.getByRole('textbox', { name: translations.agentPrompt.de })).toBeDisabled();
    await userEvent.click(action);
    expect(resume).toHaveBeenCalledWith({ threadId: C9, forwardedProps: { language: 'de' }, messages: [],
      resume: [{ interruptId: 'suggest', status: 'resolved', payload: { actionId: 'web' } }] });
    expect(await screen.findByText('Fortgesetzte Antwort')).toBeVisible();
    expect(screen.getByRole('textbox', { name: translations.agentPrompt.de })).toBeEnabled();
  });

  it.each([
    ['agentAllowOnce', 'agentAllowedOnce', { approved: true, scope: 'once' }],
    ['agentAllowChat', 'agentAllowedChat', { approved: true, scope: 'chat' }],
    ['agentDeny', 'agentDenied', { approved: false }],
  ] as const)('restores a Python approval, posts %s, and reconciles its optimistic result with the transcript', async (action, result, payload) => {
    const code = 'print("<b>plain text</b>")';
    const allowChat = action === 'agentAllowChat';
    const interrupt = { id: 'i1', reason: 'tool_approval', toolCallId: 'call', metadata: { tool: 'code_exec', allowChat,
      request: { originalFunctionCall: { args: { code } } } } };
    let resumed = false;
    const turn = () => ({ id: resumed ? 'resume' : 'pending', revision: resumed ? 2 : 1, status: 'finished', approvalPending: !resumed });
    const answerId = () => resumed ? 'answer2' : 'answer';
    const rows = () => [{ id: 'q', role: 'user', content: 'Rechnen', ...(resumed && { toolApprovals: [
      { runId: 'original-run', toolCallId: 'call', interruptId: 'i1', tool: 'code_exec', automatic: false, scope: 'once', ...payload },
    ] }) },
      { id: 'answer', parentMessageId: 'q', role: 'ai', content: '', turnStatus: 'finished' },
      ...(resumed ? [{ id: 'answer2', parentMessageId: 'q', role: 'ai', content: 'Fertig', turnStatus: 'finished' }] : [])];
    enable(url => {
      if (url.endsWith(`/api/chats/${C9}`)) return { ...entry, turn: turn() };
      if (url.endsWith('/messages')) return rows();
    });
    const subscription = vi.spyOn(ChatTurnStore.prototype, 'subscribeAnswers');
    let admit!: () => void;
    const waitForAdmission = new Promise<void>(resolve => { admit = resolve; });
    const post = vi.fn();
    const fallback = fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/agui/chat')) {
        post(JSON.parse(String(init?.body)));
        resumed = true;
        return waitForAdmission.then(() => new Response(null, { headers: { 'X-Chat-Id': C9, 'X-Chat-Turn-Id': turn().id } }));
      }
      if (url.includes('/turns')) return Promise.resolve(Response.json([{ ...turn(), chatId: C9, questionMessageId: 'q',
        answerMessageId: answerId(), cursor: 9, completionRevision: turn().revision, content: resumed ? 'Fertig' : '',
        stateSnapshot: { snapshot: { runId: resumed ? 'resume-run' : 'original-run', interrupts: resumed ? [] : [interrupt] } } }]));
      if (url.endsWith('/read')) return Promise.resolve(new Response(null, { status: 204 }));
      return fallback(url, init);
    });
    window.history.replaceState(null, '', chatUrl(C9));
    const app = render(<App />);
    const show = await screen.findByRole('button', { name: new RegExp('^' + translations.agentShowCode.de) }, SLOW);
    expect(screen.getByPlaceholderText(translations.workStateWaiting.de)).toBeDisabled();
    if (!allowChat) expect(screen.queryByRole('button', { name: translations.agentAllowChat.de })).toBeNull();
    show.focus();
    await userEvent.keyboard('{Enter}');
    expect(screen.getByText(code)).toBeVisible();
    expect(screen.queryByText('plain text', { selector: 'b' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: translations[action].de }));
    expect(post).toHaveBeenCalledWith(expect.objectContaining({ threadId: C9, resume: [{ interruptId: 'i1', status: 'resolved', payload }] }));
    const optimisticCard = await screen.findByText(translations[result].de);
    expect(optimisticCard).toBeVisible();
    const session = subscription.mock.contexts.at(-1)!;
    subscription.mockRestore();
    if (!(session instanceof ChatTurnStore)) throw new Error('missing signed-in turn store');
    act(() => session.receive({ chatId: C9, kbId: '', unread: true, turn: { id: 'resume', status: 'finished', reason: null, revision: 2 } }));
    await waitFor(() => expect(screen.queryByRole('button', { name: translations[action].de })).toBeNull());
    await act(async () => admit());
    expect(await screen.findByText(translations[result].de)).toBeVisible();
    await screen.findByText('Fertig');
    expect(screen.getAllByText(translations[result].de)).toEqual([optimisticCard]);
    app.unmount();
    render(<App />);
    expect(await screen.findByText(translations[result].de)).toBeVisible();
    if (!payload.approved) expect(screen.getByText(translations.agentCodeDenied.de)).toBeVisible();
  });

  it('withdraws an optimistic chat approval when the server refuses that scope', async () => {
    const interrupt = { id: 'confirm', reason: 'tool_approval', toolCallId: 'call', metadata: { tool: 'mcp_archive_lookup', allowChat: true } };
    enable();
    const fallback = fetch;
    let refuse!: (response: Response) => void;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/agui/chat')) return new Promise<Response>(resolve => { refuse = resolve; });
      if (url.includes('/turns')) return Promise.resolve(Response.json([{ id: 'pause', chatId: C9, status: 'finished',
        questionMessageId: C9 + '-u', answerMessageId: C9 + '-a', content: ANSWERS[C9], cursor: 9,
        approvalPending: true, completionRevision: 1, stateSnapshot: { snapshot: { runId: 'original', interrupts: [interrupt] } } }]));
      return fallback(url, init);
    });
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: translations.agentAllowChat.de }, SLOW));
    expect(screen.getByText(translations.agentAllowedChat.de)).toBeVisible();
    await act(async () => refuse(Response.json({ error: 'chat_approval_disabled' }, { status: 409 })));
    expect(await screen.findByRole('button', { name: translations.agentAllowOnce.de })).toBeEnabled();
    expect(screen.queryByText(translations.agentAllowedChat.de)).toBeNull();
    expect(screen.queryByRole('button', { name: translations.agentAllowChat.de })).toBeNull();
    expect(screen.getByText(translations.agentChatApprovalDisabled.de)).toBeVisible();
  });

  it('restores several approval pauses under the original question on a fresh device', async () => {
    const approvals = [
      { runId: 'r1', toolCallId: 'same', tool: 'code_exec', interruptId: 'i1', approved: true, scope: 'once', automatic: false },
      { runId: 'r2', toolCallId: 'same', tool: 'mcp_archive_lookup', interruptId: 'i2', approved: true, scope: 'chat', automatic: false },
      { runId: 'r2', toolCallId: 'next', tool: 'code_exec', approved: true, scope: 'chat', automatic: true },
      { runId: 'r3', toolCallId: 'last', tool: 'mcp_archive_lookup', interruptId: 'i3', approved: false, scope: 'once', automatic: false },
      { runId: 'r4', toolCallId: 'script', tool: 'run_skill_script', approved: true, scope: 'chat', automatic: true },
    ];
    enable(url => url.endsWith('/messages') ? [
      { id: 'prev', role: 'user', content: 'Erste Frage' },
      { id: 'q', parentMessageId: 'prev', role: 'user', content: 'Zweite Frage', toolApprovals: approvals },
    ] : undefined);
    const obsolete = 'justrag.agent.receipts.v1.old-user.old-chat';
    sessionStorage.setItem(obsolete, 'obsolete');
    sessionStorage.setItem('other-setting', 'keep');
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    const question = await screen.findByText('Zweite Frage', {}, SLOW);
    const row = within(question.closest('.transcript-row')! as HTMLElement);
    expect(row.getByText(translations.agentAllowedOnce.de)).toBeVisible();
    expect(row.getAllByText(translations.agentAllowedChat.de)).toHaveLength(3);
    expect(row.getByText(translations.pluginScriptTool.de)).toBeVisible();
    expect(row.getByText('mcp_archive_lookup')).toBeVisible();
    expect(row.getByText(translations.agentToolDenied.de.replace('{tool}', 'mcp_archive_lookup'))).toBeVisible();
    expect(row.getByText(translations.agentDenied.de)).toBeVisible();
    expect(screen.getByText('Erste Frage').closest('.transcript-row')).not.toHaveTextContent(translations.agentAllowedOnce.de);
    expect(sessionStorage.getItem(obsolete)).toBeNull();
    expect(sessionStorage.getItem('other-setting')).toBe('keep');
  });

  it.each([true, false])('pauses the composer on snapshot or admission refusal (reload: %s)', async reload => {
    let limited = reload;
    const rows = [{ id: 'q', role: 'user', content: 'Frage' }, { id: 'a', parentMessageId: 'q', role: 'ai', content: 'Antwort', turnStatus: 'finished' }];
    enable(url => url.endsWith('/messages') ? rows : undefined);
    const fallback = fetch;
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.includes('/turns')) return Promise.resolve(Response.json([{ id: 'r', chatId: C9, questionMessageId: 'q', answerMessageId: 'a',
        content: 'Antwort', status: 'finished', cursor: 5, completionRevision: 1, stateSnapshot: { snapshot: {
          ...(limited && { step_limit_reached: { limit: 25 } }) } } }]));
      if (url.endsWith('/agui/chat')) {
        limited = true;
        return Promise.resolve(Response.json({ error: 'step_limit_reached' }, { status: 409 }));
      }
      return fallback(url, init);
    });
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    if (!reload) await userEvent.type(await screen.findByRole('textbox', { name: translations.agentPrompt.de }), 'Mehr{Enter}');
    // The warning stands in the transcript; the composer stays in place, switched off.
    expect(await screen.findByText(translations.agentLimitTitle.de, {}, SLOW)).toBeVisible();
    expect(screen.getByPlaceholderText(translations.agentChatPaused.de)).toBeDisabled();
    expect(await screen.findByText(translations.agentLimitExplanation.de.replace('{n}', '25'))).toBeVisible();
    await userEvent.click(screen.getByRole('button', { name: translations.agentStartNew.de }));
    expect(await screen.findByPlaceholderText(translations.agentPrompt.de)).toBeEnabled();
    expect(path()).toBe('/chat');
  });

  it.each(['user', 'admin', 'superadmin'])('opens a saved chat with protocol access for role %s', async role => {
    signIn(role);
    enable(url => url.includes('/agent-events?') ? { chat_id: C9, steps: { atlas: 2 }, next_cursor: null, events: [
      { id: 'e', timestamp: '2026-12-07T10:42:00Z', actor: 'atlas', type: 'span.model_request_end', details: { model: 'private-model', prompt_tokens: 123 } },
    ] } : undefined);
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    await screen.findByText(ANSWERS[C9], {}, SLOW);
    await userEvent.click(screen.getByRole('button', { name: translations.sidePanelShow.de }));
    expect(screen.queryByText('private-model')).toBeNull();
    const button = screen.queryByRole('button', { name: /Agent-Protokoll/ });
    if (role === 'user') {
      expect(button).toBeNull();
      expect(mockedGet.mock.calls.some(([url]) => url.includes('/agent-events'))).toBe(false);
    } else {
      expect(within(button!).getByText('Admin')).toBeVisible();
      button!.focus();
      await userEvent.keyboard('{Enter}');
      expect(await screen.findByText('private-model')).toBeVisible();
      expect(screen.getByText('123')).toBeVisible();
    }
  });

  it('keeps an owned chat hidden when the global gate is unavailable to the user', async () => {
    const hidden = { ...entry, kbId: KB_ID, canSend: undefined, agentName: undefined };
    enable(url => {
      if (url.endsWith('/api/agents')) return [];
      if (url.endsWith('/api/chats')) return { chats: [hidden], nextCursor: null };
      if (url.endsWith(`/api/chats/${C9}`)) return hidden;
    });
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    await heading('myTopics');
    expect(path()).toBe('/');
    expect(screen.queryByText(ANSWERS[C9])).toBeNull();
    expect(screen.queryByText(entry.title)).toBeNull();
    expect(mockedGet.mock.calls.some(([url]) => url.includes('/agent-events'))).toBe(false);
  });

  it.each(['sidebar', 'url', 'admin'] as const)('opens an unavailable historical chat from %s', async origin => {
    signIn(origin === 'admin' ? 'admin' : 'user');
    const historical = { ...entry, canSend: false, agentName: 'Archiv-Agent', sendDisabledReason: 'agent_unavailable' };
    enable(url => {
      if (url.endsWith('/api/agents')) return [];
      if (url.endsWith('/api/chats')) return { chats: [historical], nextCursor: null };
      if (url.endsWith(`/api/chats/${C9}`)) return historical;
    });
    const pause = { id: 'i', reason: 'tool_approval', toolCallId: 'call', metadata: { tool: 'mcp_archive_lookup' } };
    const fallback = fetch;
    const post = vi.fn();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.endsWith('/agui/chat')) post();
      if (url.includes('/turns')) return Promise.resolve(Response.json([{ id: 'paused', chatId: C9, status: 'finished',
        questionMessageId: C9 + '-u', answerMessageId: C9 + '-a', content: ANSWERS[C9], cursor: 9, approvalPending: true, completionRevision: 1,
        stateSnapshot: { snapshot: { runId: 'run', interrupts: [pause], step_limit_reached: { limit: 1 } } } }]));
      return fallback(url, init);
    });
    if (origin !== 'sidebar') window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    if (origin === 'sidebar') {
      const row = await screen.findByText(entry.title, { selector: '[data-testid="history-item-title"] > span' }, SLOW);
      await userEvent.click(row);
    }
    expect(await screen.findByText(ANSWERS[C9], {}, SLOW)).toBeVisible();
    expect(path()).toBe(chatUrl(C9));
    expect(screen.getByText(translations.agentHistoricalReadOnly.de)).toBeVisible();
    expect(screen.queryByRole('textbox', { name: translations.agentPrompt.de })).toBeNull();
    for (const key of ['agentAllowOnce', 'agentAllowChat', 'agentDeny', 'agentTopic', 'agentStartNew', 'sendMessage'] as const) {
      expect(screen.queryByRole('button', { name: translations[key].de })).toBeNull();
    }
    expect(post).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('button', { name: translations.sidePanelShow.de }));
    expect(!!screen.queryByRole('button', { name: /Agent-Protokoll/ })).toBe(origin === 'admin');
  });

  it('refreshes an open chat and its history row when the global gate changes', async () => {
    let enabled = true;
    const chat = () => ({ ...entry, kbId: KB_ID, canSend: enabled ? false : undefined,
      agentName: enabled ? 'Archiv-Agent' : undefined, sendDisabledReason: enabled ? 'agent_unavailable' : undefined });
    enable(url => {
      if (url.endsWith('/api/agents')) return [];
      if (url.endsWith('/api/chats')) return { chats: [chat()], nextCursor: null };
      if (url.endsWith(`/api/chats/${C9}`)) return chat();
    });
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    expect(await screen.findByText(translations.agentHistoricalReadOnly.de, {}, SLOW)).toBeVisible();
    enabled = false;
    act(() => { window.dispatchEvent(new Event('justrag:agents-changed')); });
    await heading('myTopics');
    expect(path()).toBe('/');
    expect(screen.queryByText(entry.title)).toBeNull();
    expect(screen.queryByText(ANSWERS[C9])).toBeNull();
  });

  it('opens a step-limited chat on a phone using the detail policy alone', async () => {
    stubViewport(false);
    enable(url => url.endsWith(`/api/chats/${C9}`) ? { ...entry, canSend: false, sendDisabledReason: 'step_limit_reached' } : undefined);
    window.history.replaceState(null, '', chatUrl(C9));
    render(<App />);
    // After a reload the step limit is the same request card as live (KI4JLU/Atlas#361), the composer switched off.
    expect(await screen.findByText(translations.agentLimitTitle.de, {}, SLOW)).toBeVisible();
    expect(screen.getByTestId('agent-step-limit')).toBeVisible();
    expect(screen.getByRole('textbox', { name: translations.agentPrompt.de })).toBeDisabled();
    expect(screen.queryByRole('button', { name: translations.agentTopic.de })).toBeNull();
    screen.getByRole('button', { name: translations.agentStartNew.de }).focus();
    await userEvent.keyboard('{Enter}');
    expect(await screen.findByRole('textbox', { name: translations.agentPrompt.de })).toBeEnabled();
  });

  it('keeps removed and abandoned attachments out of the library', async () => {
    signIn('user', 'local-agent-draft');
    enable();
    const upload = vi.spyOn(chatAttachments, 'uploadChatAttachment');
    try {
      window.history.replaceState(null, '', '/chat');
      const app = render(<App />);
      const picker = await screen.findByLabelText('Upload files', {}, SLOW);
      const attach = () => fireEvent.change(picker, { target: { files: [new File(['42'], 'local.csv', { type: 'text/csv' })] } });
      attach();
      expect(await screen.findByText(translations.agentUploadStorageNotice.de)).toBeVisible();
      await userEvent.keyboard('{Escape}');
      await waitFor(() => expect(screen.queryByText('local.csv')).toBeNull());
      attach();
      await userEvent.click(await screen.findByRole('button', { name: translations.uploadStorageNoticeAccept.de }));
      await userEvent.click(screen.getByRole('button', { name: 'Remove attachment' }));
      expect(screen.queryByText('local.csv')).toBeNull();
      attach();
      expect(screen.getByText('local.csv')).toBeVisible();
      app.unmount();
      expect(upload).not.toHaveBeenCalled();
    } finally { upload.mockRestore(); }
  });

  it('sends an uploaded library file by id on an independent question', async () => {
    enable();
    const upload = vi.spyOn(chatAttachments, 'uploadChatAttachment').mockResolvedValue({
      id: 'owned', name: 'data.csv', mime: 'text/csv', size: 2,
    });
    const fallback = fetch;
    const post = vi.fn();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url.startsWith('blob:')) return Promise.resolve({ blob: () => Promise.resolve(new Blob(['42'])) });
      if (url.endsWith('/agui/chat')) {
        post(JSON.parse(String(init?.body)));
        return Promise.resolve(Response.json({ error: 'invalid_attachments' }, { status: 400 }));
      }
      return fallback(url, init);
    });
    try {
      window.history.replaceState(null, '', '/chat');
      render(<App />);
      const input = await screen.findByRole('textbox', { name: translations.agentPrompt.de }, SLOW);
      fireEvent.change(screen.getByLabelText('Upload files'), { target: { files: [new File(['42'], 'data.csv', { type: 'text/csv' })] } });
      expect(await screen.findByText(translations.agentUploadStorageNotice.de)).toBeVisible();
      expect(upload).not.toHaveBeenCalled();
      await userEvent.click(screen.getByRole('button', { name: translations.uploadStorageNoticeAccept.de }));
      expect(upload).not.toHaveBeenCalled();
      await userEvent.type(input, 'Summe?{Enter}');
      await waitFor(() => expect(upload).toHaveBeenCalledWith(null, expect.objectContaining({ filename: 'data.csv' }), expect.any(Function), 'de'));
      await waitFor(() => expect(post).toHaveBeenCalledWith(expect.objectContaining({ forwardedProps: { language: 'de', attachmentIds: ['owned'] } })));
      expect(await screen.findByText(translations.agentInvalidAttachments.de)).toBeVisible();
      expect(input).toHaveValue('Summe?');
      await userEvent.type(input, '{Enter}');
      await waitFor(() => expect(post).toHaveBeenCalledTimes(2));
      expect(upload).toHaveBeenCalledTimes(1);
    } finally { upload.mockRestore(); }
  });

});
