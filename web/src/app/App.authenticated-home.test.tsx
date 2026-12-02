import { describe, it, expect, beforeEach, afterEach, vi, type Mock } from 'vitest';
import { stubViewport } from '../test/viewport';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import App from './App';
import { translations } from '../i18n/translations';
import { setSettingsDialogOpen, setSettingsDialogTab } from '../hooks/settingsDialog';

/* ---------------------------------------------------------------------------
 * The test that KI-740's lesson demands for KI-770.
 *
 * KI-770 moved 20 of `HomeView`'s 38 props onto two NEW required contexts,
 * `SharingContext` and `AppNavContext`. `SharingContext` has since been
 * deleted with the members dialog it fed; `useAppNav()` remains, throws when
 * its provider is missing, and the provider is mounted only in
 * `AuthenticatedApp`.
 *
 * Neither of the suites that guard `HomeView` can see that mount. The story
 * file supplies its own providers in a harness, and `HomeView.test.tsx`
 * supplies its own in `renderView` — so if the app forgot to mount them, or
 * mounted them below the component instead of above it, all 12 stories and all
 * 22 unit tests would stay green while the overview threw on the route every
 * signed-in user lands on. That is the KI-740 failure mode verbatim, and
 * .storybook/preview.tsx says so in as many words: "any new globally provided
 * context here needs the same kind of test rather than the assurance of a
 * green story."
 *
 * So this file asserts the WIRING, not the view: it renders the real `App`
 * with a token in storage, i.e. the real ErrorBoundary / ThemeProvider /
 * MobileProvider / ToastProvider composition, the real lazy `AuthenticatedApp`,
 * and the real overview view, and looks for the overview's
 * own heading. No provider, no context and no hook is mocked — mocking them is
 * precisely what would hide the bug.
 *
 * ONLY the network is stubbed (axios and `fetch`), plus the browser APIs jsdom
 * does not implement.
 *
 * ORACLES, all independent of the code under test: translations.ts for the
 * expected heading (`myTopics`), WAI-ARIA's mapping of `h1` to `role="heading"`
 * with `level: 1`, and ErrorBoundary's own fallback copy ("Something went
 * wrong") as the negative check — a missing provider throws, App's outermost
 * boundary catches it, and that string is the observable signature.
 * ------------------------------------------------------------------------- */

// Same shape as App.unauthenticated.test.tsx: App reaches for `defaults` and
// `interceptors` at mount, and the authenticated tree's hooks for the verbs.
vi.mock('axios', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    delete: vi.fn(),
    defaults: { headers: { common: {} as Record<string, string> } },
    interceptors: { request: { use: vi.fn(() => 2), eject: vi.fn() }, response: { use: vi.fn(() => 1), eject: vi.fn() } },
  },
}));

const mockedGet = axios.get as unknown as Mock;

/** A real in-memory Storage, installed fresh per test. */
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

/**
 * The signed-in user, written where `App` reads it.
 *
 * The SYSTEM ROLE is an axis of this file: the user menu's admin entry is
 * gated on it, so a fixture that only ever said `user` could not see that
 * control, and one that only ever said `admin` could not tell a gate from an
 * unconditional render.
 * Called from `beforeEach` with the ordinary role; the two admin tests
 * re-seed before they render.
 */
function seedUser(role: 'user' | 'admin') {
  localStorage.setItem('user', JSON.stringify({ id: 'user-1', username: 'grace', role }));
}

beforeEach(() => {
  vi.clearAllMocks();
  // The settings dialog's open state is a module store (hooks/settingsDialog.ts),
  // so it outlives a test's unmount: a test that opened it would leave the next
  // App mounting with the dialog open and the page aria-hidden behind it.
  setSettingsDialogOpen(false);
  setSettingsDialogTab('general');
  // The sidebar's user menu is a Radix dropdown: it measures and captures
  // pointers, and jsdom implements neither. Same shim the admin suites use
  // (AdminEvalTab.test.tsx:56) — it enables opening the menu with a click,
  // nothing more.
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
  stubViewport();
  vi.stubGlobal('localStorage', memoryStorage());
  vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new Error('offline'))));
  window.history.replaceState(null, '', '/');

  // A token and a user in storage are the whole authentication decision
  // App.tsx makes (App.tsx:37-55), so this is what puts the render on the
  // authenticated route.
  localStorage.setItem('token', 'test-token');
  seedUser('user');
  localStorage.setItem('language', 'de');

  // Every GET the authenticated tree fires on mount answers empty. The point
  // is the provider tree, not the data.
  mockedGet.mockResolvedValue({ data: [] });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

/**
 * The overview's own h1, waited for with an explicit timeout.
 *
 * The timeout is not flake-papering: `AuthenticatedApp` is a `lazy()` import
 * (App.tsx:24), so the first assertion in this file waits on a real dynamic
 * module load, and under the full suite's concurrency that alone exceeded
 * testing-library's 1000ms default — the file passed in isolation and failed
 * deterministically in `npm test`. What is being waited for is a module
 * fetch, not a behaviour, and a longer wait cannot make a broken provider
 * tree look correct: a missing provider throws synchronously during the
 * render and the heading never appears at all.
 *
 * ORACLE: translations.ts (`myTopics`) and WAI-ARIA's `h1` -> heading mapping.
 */
function findOverviewHeading() {
  return screen.findByRole(
    'heading',
    { level: 1, name: translations.myTopics.de },
    { timeout: 15000 },
  );
}

describe('App — the KB overview on the authenticated home route', () => {
  it('mounts every provider HomeView consumes, so the overview renders', async () => {
    render(<App />);

    // ORACLE: translations.ts + the ARIA mapping for h1. The overview reached
    // `useAppNav()` during this render; had it thrown, there would be no
    // heading to find.
    expect(await findOverviewHeading()).toBeInTheDocument();

    // ORACLE: ErrorBoundary's own fallback copy. Belt and braces — a context
    // that threw inside a child that renders nothing would be invisible above.
    expect(screen.queryByText('Something went wrong')).not.toBeInTheDocument();
  });

  it('renders the user-menu controls that read AppNavContext and AuthContext', async () => {
    render(<App />);

    await findOverviewHeading();

    /* ORACLE: translations.ts for each accessible name. These are the
     * controls whose handlers stopped being props under KI-770 — profile reads
     * `AppNavContext` and logout reads `AuthContext.logout` instead of an
     * `onLogout` prop. (The copy button, which read the since-deleted
     * `SharingContext`, is gone.) A
     * provider mounted but empty, or a handler wired to the wrong member,
     * still renders a control; what this pins is that the real app supplies
     * both sources on this route.
     *
     * WHERE THEY ARE SINCE KI-776, and why the assertions had to change SHAPE
     * while the oracle did not. The shell moved them out of a flat action row:
     * copy / profile / logout are `DropdownMenuItem`s inside
     * `SidebarUserMenu` — a CLOSED Radix dropdown, so they are not in the
     * document at all until it is opened. Opening it is therefore part of what
     * this test pins now, and it makes the check strictly stronger: the trigger
     * has to render, respond, and carry the handlers behind it.
     *
     * „MEINE AGENTEN" IS NO LONGER ONE OF THEM. KI-782 gated the row on
     * `isSystemAdmin`, and this assertion pinned its absence for the ordinary
     * `user` this file seeds. On 18.09.2026 the row was removed outright, so
     * the absence is no longer a statement about a gate and the assertion says
     * nothing about this route that the admin case would not also say. Deleted
     * rather than kept as a tautology. */

    // The trigger's accessible name is the username SidebarUserMenu shows,
    // which is the one this file seeds into localStorage above.
    await userEvent.click(screen.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    // „Benutzername kopieren" was removed from the menu (developer, 24.09.2026).
    expect(menu.queryByRole('menuitem', { name: translations.copyUsername.de })).toBeNull();
    expect(menu.getByRole('menuitem', { name: translations.profile.de })).toBeInTheDocument();
    expect(menu.getByRole('menuitem', { name: translations.logout.de })).toBeInTheDocument();
    // The admin entry KI-782 moved into this menu is gated on the same system
    // role, so an ordinary user must not find it here either.
    expect(menu.queryByRole('menuitem', { name: translations.adminSettings.de })).toBeNull();
  });

  /* -----------------------------------------------------------------------
   * KI-782, the admin side of both gates — on the REAL route.
   *
   * Why here and not only in `HomeView.test.tsx`: that suite mocks
   * `AuthContext` and supplies `AppNavContext` from a harness, so it can say
   * what `AppChrome` does with a role and a spy, and nothing about what the
   * assembled app does with a stored user. This file renders `App` with only
   * the network stubbed, which is the only place the two can be compared.
   *
   * The admin console has NO other entry point since Stage 7b deleted the
   * floating admin button, so the click path is exercised end to end rather
   * than asserted as a rendered name: the item must open the console, a
   * dialog over the current view (like the settings window), and closing it
   * must leave that view where it was.
   *
   * ORACLES, both independent of the code under change: src/i18n/translations.ts
   * for every accessible name (`adminSettings`, `adminDashboard`) and
   * WAI-ARIA's button / menuitem / dialog role mappings.
   * -------------------------------------------------------------------- */
  it('reaches the admin console from the user menu', async () => {
    seedUser('admin');
    render(<App />);

    await findOverviewHeading();

    await userEvent.click(screen.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    await userEvent.click(menu.getByRole('menuitem', { name: translations.adminSettings.de }));

    /* ORACLE: translations.ts (`adminDashboard`) + the dialog mapping. `AdminUI`
     * is a lazy import behind a Suspense boundary, hence the same generous
     * timeout `findOverviewHeading` explains — a module fetch, not a
     * behaviour, is what is being waited for. */
    const dialog = await screen.findByRole(
      'dialog',
      { name: translations.adminDashboard.de },
      { timeout: 15000 },
    );
    expect(dialog).toBeInTheDocument();

    // Over the view, not instead of it: closing returns to where the user was.
    await userEvent.click(within(dialog).getByRole('button', { name: translations.close.de }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await findOverviewHeading();
  });

  /* -----------------------------------------------------------------------
   * The appearance preferences live in the settings window (developer,
   * 24.09.2026), opened from the user menu's „Einstellungen" item: colour
   * scheme, contrast, accent and language under General (the Style row is
   * gone since the sidebar redesign), the account under Profile.
   * Asserted on the real route because this is the app's only colour-scheme
   * control — if it went missing, no type error or build step would notice.
   *
   * ORACLES: WAI-ARIA's menu/dialog/combobox roles as testing-library resolves
   * them, and src/i18n/translations.ts for every name.
   * -------------------------------------------------------------------- */
  it('opens the settings window from the user menu, with the preferences in it', async () => {
    seedUser('admin');
    render(<App />);
    await findOverviewHeading();
    expect(screen.queryByRole('group', { name: translations.colorScheme.de })).toBeNull();

    await userEvent.click(screen.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    // profile, notifications, admin settings, settings, the „Hilfe" submenu
    // trigger (legal pages — a Radix sub-trigger is a menuitem too), logout.
    expect(menu.getAllByRole('menuitem')).toHaveLength(6);
    expect(menu.getByRole('menuitem', { name: translations.help.de })).toBeInTheDocument();
    await userEvent.click(menu.getByRole('menuitem', { name: translations.settings.de }));

    const dialog = within(await screen.findByRole('dialog', { name: translations.settings.de }));
    expect(dialog.getByRole('heading', { level: 2, name: translations.settingsGeneral.de })).toBeInTheDocument();
    expect(dialog.getByRole('combobox', { name: translations.appearance.de })).toHaveTextContent(translations.themeSystemShort.de);
    expect(dialog.getByRole('combobox', { name: translations.languageLabel.de })).toHaveTextContent('Deutsch');
    expect(dialog.getByRole('combobox', { name: translations.contrast.de })).toHaveTextContent(translations.themeSystemShort.de);
    expect(dialog.getByRole('combobox', { name: translations.accentColor.de })).toHaveTextContent(translations.accent_standard.de);
    expect(dialog.getByRole('combobox', { name: translations.colorsLabel.de })).toHaveTextContent(translations.themeSystemShort.de);
    // Exactly those five choices — no Style (uiShape) row any more.
    expect(dialog.getAllByRole('combobox')).toHaveLength(5);

    await userEvent.click(dialog.getByRole('button', { name: translations.settingsProfile.de }));
    expect(dialog.getByRole('heading', { level: 2, name: translations.settingsProfile.de })).toBeInTheDocument();
    expect(dialog.getByText('@grace')).toBeInTheDocument();
  });

  // ORACLE: the server's own-profile answer (GET /api/users/{id}) and
  // translations.ts. A session stored before the login provider's profile
  // reached the app shows it after the start, without a new login.
  it('fills the profile from the server on start and names its source', async () => {
    localStorage.setItem('user', JSON.stringify({ id: 'user-1', username: 'grace', role: 'user', authMethod: 'oidc' }));
    mockedGet.mockImplementation((url: string) => Promise.resolve(url.endsWith('/api/users/user-1')
      ? { data: { id: 'user-1', username: 'grace', firstName: 'Grace', lastName: 'Hopper', email: 'grace@example.org', role: 'user' } }
      // The profile's e-mail row reads its own endpoint: an SSO address, not changeable here.
      : url.endsWith('/api/user/email')
        ? { data: { userId: 'user-1', available: true, email: 'grace@example.org', changeable: false } }
        : { data: [] }));
    render(<App />);
    await findOverviewHeading();
    await waitFor(() => expect(JSON.parse(localStorage.getItem('user')!)).toMatchObject({ firstName: 'Grace', email: 'grace@example.org', authMethod: 'oidc' }));

    await userEvent.click(screen.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    await userEvent.click(menu.getByRole('menuitem', { name: translations.settings.de }));
    const dialog = within(await screen.findByRole('dialog', { name: translations.settings.de }));
    await userEvent.click(dialog.getByRole('button', { name: translations.settingsProfile.de }));
    expect(dialog.getByText('Grace')).toBeInTheDocument();
    expect(dialog.getByText('Hopper')).toBeInTheDocument();
    expect(await dialog.findByText('grace@example.org')).toBeInTheDocument();
    expect(dialog.getByText(translations.profileProviderNotice.de)).toBeInTheDocument();
  });

  // A late answer must not land in a session another tab replaced meanwhile.
  it('drops a profile answer that arrives after another tab signed in', async () => {
    localStorage.setItem('user', JSON.stringify({ id: 'user-1', username: 'grace', role: 'user', authMethod: 'oidc' }));
    let answer: (v: unknown) => void = () => {};
    mockedGet.mockImplementation((url: string) => (url.endsWith('/api/users/user-1')
      ? new Promise((resolve) => { answer = resolve; })
      : Promise.resolve({ data: [] })));
    render(<App />);
    await findOverviewHeading();
    await waitFor(() => expect(mockedGet).toHaveBeenCalledWith(expect.stringMatching(/\/api\/users\/user-1$/)));

    localStorage.setItem('token', 'other-tab-token');
    localStorage.setItem('user', JSON.stringify({ id: 'user-2', username: 'bob', role: 'admin' }));
    answer({ data: { id: 'user-1', firstName: 'Grace', lastName: 'Hopper', email: 'grace@example.org' } });
    await new Promise((r) => setTimeout(r, 0));

    expect(JSON.parse(localStorage.getItem('user')!)).toEqual({ id: 'user-2', username: 'bob', role: 'admin' });
  });

  // ORACLE: translations.ts. „Mein Profil" used to open the standalone profile page; it is the
  // settings window's Profil tab now.
  it('opens „Mein Profil" as the settings window on its Profil tab', async () => {
    render(<App />);
    await findOverviewHeading();

    await userEvent.click(screen.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    await userEvent.click(menu.getByRole('menuitem', { name: translations.profile.de }));

    const dialog = within(await screen.findByRole('dialog', { name: translations.settings.de }));
    expect(dialog.getByRole('heading', { level: 2, name: translations.settingsProfile.de })).toBeInTheDocument();
    expect(dialog.getByText('@grace')).toBeInTheDocument();
  });

  // ORACLE: translations.ts. The seeded user is an ordinary `user` and the site config enables no
  // Confluence, so both connectors are listed but disabled, each with its reason.
  it('always shows the Konnektoren tab, with the connectors this user cannot use disabled', async () => {
    render(<App />);
    await findOverviewHeading();

    await userEvent.click(screen.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    await userEvent.click(menu.getByRole('menuitem', { name: translations.settings.de }));
    const dialog = within(await screen.findByRole('dialog', { name: translations.settings.de }));

    await userEvent.click(dialog.getByRole('button', { name: translations.settingsConnectors.de }));
    expect(dialog.getByRole('heading', { level: 2, name: translations.settingsConnectors.de })).toBeInTheDocument();
    expect(dialog.getByText(translations.connectorApiKeysUnavailable.de)).toBeInTheDocument();
    expect(dialog.getByText(translations.connectorConfluenceUnavailable.de)).toBeInTheDocument();
    expect(dialog.getAllByText(translations.connectorDisabled.de)).toHaveLength(2);
  });

  // ORACLE: translations.ts, both languages.
  it('names the settings item and window in the session language', async () => {
    localStorage.setItem('language', 'en');
    render(<App />);
    await screen.findByRole('heading', { level: 1, name: translations.myTopics.en }, { timeout: 15000 });

    await userEvent.click(screen.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    await userEvent.click(menu.getByRole('menuitem', { name: translations.settings.en }));
    const dialog = within(await screen.findByRole('dialog', { name: translations.settings.en }));
    expect(dialog.getByRole('heading', { level: 2, name: translations.settingsGeneral.en })).toBeInTheDocument();
    expect(dialog.queryByText(translations.settingsGeneral.de)).toBeNull();
  });

  /* -------------------------------------------------------------------------
   * KI-787 added a THIRD required context, `KbSearchContext`, and put its one
   * consumer in the chrome — so this file's whole reason for existing applies
   * to it verbatim. `useKbSearch()` throws without a provider; the provider is
   * mounted in exactly one place (`AuthenticatedApp`'s two view branches); and
   * `HomeView.test.tsx` and the story file both supply their own harness, so
   * both would stay green if the route forgot it. The test below is the only
   * thing in the repo that can see the real mount.
   * ---------------------------------------------------------------------- */
  it('mounts KbSearchContext on the route, so the chrome search renders and searches', async () => {
    render(<App />);
    await findOverviewHeading();

    // ORACLE: translations.ts for the accessible name, and WAI-ARIA's
    // `combobox` role (the DS Combobox, KI-837). Its presence means
    // `useKbSearch()` resolved during the real render — had the provider been
    // missing, AppChrome would have thrown and the heading above would not
    // exist either.
    await userEvent.click(screen.getByRole('button', { name: translations.searchOpen.de }));
    const field = await screen.findByRole('combobox', { name: translations.globalSearchPlaceholder.de });

    // ORACLE: ErrorBoundary's own fallback copy, as the negative check.
    expect(screen.queryByText('Something went wrong')).not.toBeInTheDocument();

    /* ORACLE: the recorded request URL. Since KI-837 the field is the GLOBAL
       search: the field, the context, `GlobalSearch` and `useGlobalSearch`'s
       debounced request are four pieces, and only the request proves they are
       connected on the real route. It replaces KI-787's assertion that typing
       reached `GET /api/kb/catalog` — the header no longer drives the catalog
       (KI-837's reversible ASSUMPTION), so that request must NOT be made. */
    await userEvent.type(field, 'Recht');
    await waitFor(
      () => {
        expect(mockedGet).toHaveBeenCalledWith(
          expect.stringMatching(/\/api\/search\?q=Recht$/),
          expect.anything(),
        );
      },
      { timeout: 2000 },
    );
    expect(mockedGet).not.toHaveBeenCalledWith(expect.stringContaining('/api/kb/catalog'));

    /* ORACLE: the request log again, counted. `userEvent.type` delivers the
       five keystrokes with no delay between them, i.e. well inside 250 ms, so
       ONE debounce means ONE request — for the final text, not for „Re",
       „Rec", „Rech". A second debounce stacked on the first, or none at all,
       changes this count. */
    const searchCalls = mockedGet.mock.calls.filter(([url]) => String(url).includes('/api/search'));
    expect(searchCalls).toHaveLength(1);

    // ...and typing no longer navigates: the overview is still the page
    // (behind the open palette, hence `hidden`).
    expect(screen.getByRole('heading', { level: 1, name: translations.myTopics.de, hidden: true })).toBeInTheDocument();
  }, 20000);

  /* KI-787 also DELETED the chrome's page label, which had rendered „Meine
   * Knowledge Bases" as a `<p>` directly above the content template's `<h1>`
   * with the same words. ORACLE: translations.ts plus the design system's own
   * rule that `pageLabel` is a `<p>` and never a heading — so „the label is
   * gone" is „no <p> carries that text", while the `<h1>` this file already
   * waits for proves the page kept its real title. */
  it('shows the page title only as the content template\'s h1, with no chrome label above it', async () => {
    render(<App />);
    await findOverviewHeading();

    const asParagraph = screen.getAllByText(translations.myTopics.de).filter(el => el.tagName === 'P');
    expect(asParagraph).toEqual([]);
  });
});
