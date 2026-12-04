import { describe, it, expect, vi, beforeEach } from 'vitest';
import { stubViewport } from '../test/viewport';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ThemeProvider as DesignSystemThemeProvider } from '@ki4jlu/design-system';
import axios from 'axios';
import type { KnowledgeBase } from '../types';
import { SharedTopicsView } from './SharedTopicsView';
import { translations } from '../i18n/translations';
import { ModalProvider } from '../contexts/ModalContext';
import { ToastProvider } from '../contexts/ToastContext';
import { AppNavProvider } from '../contexts/AppNavContext';
import { KbSearchProvider } from '../contexts/KbSearchContext';
import { useKbSearchState } from '../hooks/useKbSearchState';

/** Opens the topic card's ⋮ menu; the card actions live there. */
async function kbMenu() {
  await userEvent.click(screen.getByRole('button', { name: new RegExp(`^${translations.kbActions.en}: `) }));
  return within(await screen.findByRole('menu'));
}


vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);

// Modal (behind ModalProvider) calls useReducedMotion, which reads
// window.matchMedia — jsdom doesn't implement it, so the real ModalProvider
// every render mounts needs it stubbed (see KbSettingsPanel.test.tsx for the
// same pattern).

// A real in-memory Storage, installed fresh per test.
//
// useSectionOpen persists each section's open state in localStorage, so without
// this a test that expands a section decides the starting state of every test
// after it. That is not hypothetical: it is exactly how this file broke in CI
// while passing locally — jsdom's localStorage differs between the two
// environments (locally it is a bare object with no getItem/setItem, so the
// hook's try/catch silently fell back to defaultOpen every time and hid
// the leak). Owning the implementation here removes that difference: the
// persistence path is genuinely exercised on both machines, and each test
// starts from the defaults.
function memoryStorage(): Storage {
  const map = new Map<string, string>();
  return {
    get length() { return map.size; },
    key: (i: number) => Array.from(map.keys())[i] ?? null,
    getItem: (k: string) => (map.has(k) ? map.get(k)! : null),
    setItem: (k: string, v: string) => { map.set(k, String(v)); },
    removeItem: (k: string) => { map.delete(k); },
    clear: () => { map.clear(); },
  } as Storage;
}

// Radix measures and captures pointers; jsdom implements neither. The shell
// brings the sidebar's `SidebarUserMenu` dropdown to this suite, so the same
// shim the admin suites use (AdminEvalTab.test.tsx:56) is needed here. It
// enables opening it with a click, nothing more. (`AppShell`'s mobile drawer
// was the second Radix widget behind this shim until design-system 0.30.0
// replaced it with a `BottomTabBar`.)
beforeEach(() => {
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
});

beforeEach(() => {
  stubViewport();
  vi.stubGlobal('localStorage', memoryStorage());
  // The discovery panel fetches on mount; a bare auto-mocked axios.get
  // returns undefined and its .then() would throw. Individual describes
  // override this.
  mockedAxios.get.mockResolvedValue({ data: [] });
});

// The top-level jumps the chrome around HomeView reads off AppNavContext
// (three since KI-770, five since KI-783 added the „Geteilte Knowledge Bases"
// destination and the Overview row's own handler). Module-level spies: a fresh
// object per render would only add churn.
const NAV = {
  onViewMyTopics: vi.fn(),
  onViewSharedTopics: vi.fn(),
  onViewDiscover: vi.fn(),
  onViewTranslator: vi.fn(),
  onViewFiles: () => {},
  onViewProfile: vi.fn(),
  onEditGlobalKb: vi.fn(),
  onViewLegal: vi.fn(),
  // The header search's destinations (KI-837). No test here selects a hit.
  onOpenTopic: vi.fn(),
  onOpenSource: vi.fn(),
  onOpenChat: vi.fn(),
  // „Teilen" on a topic card opens that topic's Thema-Einstellungen on
  // Mitglieder through this jump.
  onOpenTopicSettings: vi.fn(),
  onOpenRagSettings: vi.fn(),
};

// Cleared per test since KI-776: two tests now assert CALL COUNTS on these, and
// a module-level spy that is never reset would carry one test's clicks into the
// next.
beforeEach(() => {
  NAV.onViewMyTopics.mockClear();
  NAV.onViewSharedTopics.mockClear();
  NAV.onViewDiscover.mockClear();
  NAV.onViewProfile.mockClear();
  NAV.onOpenTopicSettings.mockClear();
});

/**
 * The REAL `useKbSearchState`, published on the context the chrome's search
 * field reads (cards KI-787, KI-837).
 *
 * Real, not a stub: the field's text
 * and the caret handoff live INSIDE the hook, and a stubbed
 * `{ query, setQuery }` would turn every assertion that touches the header
 * into a statement about the stub. (KI-837 removed the „KBs entdecken"
 * section flag it used to own; see `KbSearchContext`.)
 */
function KbSearchHarness({ children }: { children: React.ReactNode }) {
  const kbSearch = useKbSearchState();
  return <KbSearchProvider value={kbSearch}>{children}</KbSearchProvider>;
}

// Every render goes through the providers HomeView's subtree actually needs in
// production. ToastProvider is not optional even for tests that never mean to
// touch the discovery panel: whether that panel mounts depends on persisted
// accordion state, so a bare render would fail or pass depending on what ran
// before it.
// The DESIGN SYSTEM's ThemeProvider, on top of the app providers.
//
// It is not decoration and it is not a stub: the chrome renders a
// `ThemeToggle`, and that toggle calls the design system's own `useTheme()`,
// which throws outright without this provider — measured, it is what made all
// 30 tests in this file fail at once when the shell landed. (KI-776 hit it
// because `AppShellLayout` rendered the toggle itself; since design-system
// 0.26.0 it is `AppChrome`'s sidebar footer that does — KI-788 — so the
// dependency is unchanged.) In
// production the app mounts it inside `contexts/ThemeContext.tsx`'s
// `ThemeProvider`, which this file replaces with a `vi.mock` factory; so the
// factory's replacement has to bring it back, or the harness would be missing a
// provider the real route supplies. (`App.authenticated-home.test.tsx` is the
// test that checks the real route actually supplies it — a harness can't.)
function renderView(ui: React.ReactElement) {
  return render(
    <DesignSystemThemeProvider>
      <ToastProvider>
        <ModalProvider>
          <AppNavProvider value={NAV}>
            <KbSearchHarness>{ui}</KbSearchHarness>
          </AppNavProvider>
        </ModalProvider>
      </ToastProvider>
    </DesignSystemThemeProvider>
  );
}

vi.mock('../contexts/ThemeContext', () => ({
  useTheme: () => ({
    theme: 'light',
    language: 'en',
    setLanguage: vi.fn(),
    resolvedTheme: 'light',
    setTheme: vi.fn(),
    t: (key: string) => {
      const entry = translations[key as keyof typeof translations];
      return entry ? entry.en : key;
    },
  }),
}));

// The caller's SYSTEM role, mutable per test. It is a separate axis from the
// KB role: the advanced-settings trigger needs BOTH, so a fixed 'user' here
// would make every one of those assertions unfalsifiable in one direction.
// vi.hoisted because vi.mock's factory is hoisted above this file's top-level
// statements.
const authState = vi.hoisted(() => ({ role: 'user' }));

beforeEach(() => { authState.role = 'user'; });

// `logout` is part of the mock since KI-770: HomeView's logout button reads it
// off this context instead of taking an onLogout prop.
vi.mock('../contexts/AuthContext', () => ({
  useAuth: () => ({
    user: { id: 'user-1', username: 'grace', role: authState.role },
    siteConfigs: {},
    logout: vi.fn(),
  }),
}));

const baseKb: KnowledgeBase = {
  id: 'kb-1',
  name: 'Security Advisories',
  description: null,
  userId: 'owner-1',
  createdAt: '2026-01-01T00:00:00Z',
  isPro: false,
  aiConfigId: null,
  chatModel: null,
  embeddingModel: null,
  rerankModel: null,
  ttsModel: null,
};

const noopProps = {
  globalKbs: [] as KnowledgeBase[],
  currentKb: null,
  availableConfigs: [],
  onCreateKB: vi.fn(),
  onSelectKB: vi.fn(),
  onDeleteKB: vi.fn(),
  removingKb: false,
  onCreateGlobalKB: vi.fn(),
  onSubscriptionChange: vi.fn(),
  onOpenKbById: vi.fn(),
  onDeleteGlobalKB: vi.fn(),
  onOpenGlobalKbSettings: vi.fn(),
  onRenameKB: vi.fn(),
  onToggleFavorite: vi.fn(),
  onUpdateKBSettings: vi.fn(),
};

/* `RealRemovalSharedTopicsView` / `renderSharedTopicsView` stood here — the
   harness that wired `onDeleteKB` to the real `useKbRemoval` hook. Its only
   callers were the two public-card tests deleted above; every case left in this
   file renders through `renderView` with the noop props. */


/* ---------------------------------------------------------------------------
 * The shell KI-776 put this view on — REWRITTEN for design-system 0.30.0.
 *
 * There is no drawer any more. The shell used to render the sidebar node TWICE
 * (a sticky column from `lg` up, a Radix Dialog below it) and let CSS decide
 * which was visible; 0.30.0 replaced that with one area at a time plus a
 * `BottomTabBar`, chosen in JavaScript from `useIsDesktop`. That is the reason
 * this block could be rewritten rather than relabelled: the arrangement is now
 * decided by a value this suite can set (`stubViewport`), so the narrow case is
 * genuinely reachable here instead of being a CSS statement jsdom could not
 * make.
 *
 * ORACLES, all independent of the code under test: WAI-ARIA's `navigation` /
 * `complementary` / `button` role mappings as @testing-library implements them,
 * the DOM's own id semantics, and src/i18n/translations.ts for every accessible name.
 * ------------------------------------------------------------------------- */
/* ---------------------------------------------------------------------------
 * `SharedTopicsView` — „Geteiltes Wissen" (18.09.2026).
 *
 * WHERE THESE CASES CAME FROM. All of them were in `HomeView.test.tsx` and
 * rendered the overview's „Mit mir geteilt" section. They moved here with the
 * list itself: the overview no longer renders a shared or a global topic at
 * all, so on `MyTopicsView` every one of them asserted against an empty page
 * and passed for the wrong reason.
 *
 * ONE DELIBERATE EDIT during the move: the `expandSection('Mit mir geteilt')`
 * call is gone from each. Both sections are open on first visit here — a user
 * who navigated to this page asked for both lists — so clicking the trigger
 * would CLOSE the section and hide the card the assertion is looking for.
 * ------------------------------------------------------------------------- */


/* ---------------------------------------------------------------------------
 * „Thema hinzufügen" — the tile, which NAVIGATES rather than creating.
 *
 * WHAT IT REPLACED, because the distinction is the whole point: a „Wissen
 * teilen" tile sat here first, with a picker and a hand-off to the sharing
 * flow. All three of its tests passed and the feature was still wrong — sharing
 * a topic you own puts it in somebody ELSE's „Geteiltes Wissen", so nothing
 * reachable from this page ever added a row to it. Those tests are gone with
 * it. This one asserts the property that made the replacement acceptable: the
 * tile makes no claim about this page's list, it just leaves for the catalog.
 *
 * ORACLE: the `onViewDiscover` spy in this file's `NAV`, i.e. the callback
 * `AppNavProvider` hands down — the view cannot reach it or fake it, and it is
 * the identical handler the „Entdecken" nav row uses.
 * ------------------------------------------------------------------------- */
describe('SharedTopicsView add-topic tile', () => {
  it('sends the user to Entdecken, and changes nothing on this page', async () => {
    const shared: KnowledgeBase = { ...baseKb, id: 'kb-shared', myRole: 'edit' };
    renderView(<SharedTopicsView kbs={[shared]} {...noopProps} />);

    await userEvent.click(screen.getByRole('button', { name: translations.addTopic.en }));

    expect(NAV.onViewDiscover).toHaveBeenCalledTimes(1);
    // It is a jump, not a mutation: no dialog, and the list is untouched.
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('shows a placeholder with the same jump when nothing is shared yet', async () => {
    renderView(<SharedTopicsView kbs={[]} {...noopProps} />);

    expect(screen.getByRole('heading', { name: translations.sharedTopicsEmptyTitle.en })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: new RegExp(`^${translations.openKb.en}:`) })).toBeNull();
    // The toolbar button and the placeholder's own.
    const add = screen.getAllByRole('button', { name: translations.addTopic.en });
    expect(add).toHaveLength(2);
    await userEvent.click(add[1]);
    expect(NAV.onViewDiscover).toHaveBeenCalledTimes(1);
  });

  it('shows no placeholder while the lists are still loading', () => {
    renderView(<SharedTopicsView kbs={[]} {...noopProps} loading />);

    expect(screen.queryByRole('heading', { name: translations.sharedTopicsEmptyTitle.en })).toBeNull();
  });

  it('says the lists could not be loaded, and retries', async () => {
    const onRetryLoad = vi.fn();
    renderView(<SharedTopicsView kbs={[]} {...noopProps} loadFailed onRetryLoad={onRetryLoad} />);

    expect(screen.getByRole('heading', { name: translations.topicsLoadFailedTitle.en })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: translations.sharedTopicsEmptyTitle.en })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: translations.topicsLoadRetry.en }));
    expect(onRetryLoad).toHaveBeenCalledTimes(1);
  });

  it('shows no placeholder beside a shared topic', () => {
    const shared: KnowledgeBase = { ...baseKb, id: 'kb-shared', myRole: 'edit' };
    renderView(<SharedTopicsView kbs={[shared]} {...noopProps} />);

    expect(screen.queryByRole('heading', { name: translations.sharedTopicsEmptyTitle.en })).toBeNull();
  });
});

describe('SharedTopicsView card actions', () => {
  const renameLabel = `${translations.rename.en}…`;
  /* „Teilen" opens Thema-Einstellungen → Mitglieder, so it is offered to the
     callers who may open that window: KB admin and owner (kbAdminChain), and a
     superadmin, whom kbaccess.EffectiveRole resolves to owner on every KB.
     ORACLE: that role ladder and translations.ts. The fixture's userId
     ('owner-1') is not the caller's ('user-1'), so the legacy owner column
     decides none of these cases. */
  it('shows the share trigger for a caller whose myRole is admin', async () => {
    const kb: KnowledgeBase = { ...baseKb, myRole: 'admin' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).getByRole('menuitem', { name: `${translations.share.en}…` })).toBeInTheDocument();
  });

  it('hides the share trigger for a caller whose myRole is edit', async () => {
    const kb: KnowledgeBase = { ...baseKb, myRole: 'edit' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).queryByRole('menuitem', { name: `${translations.share.en}…` })).not.toBeInTheDocument();
  });

  it('hides the share trigger for a caller whose myRole is view', async () => {
    const kb: KnowledgeBase = { ...baseKb, myRole: 'view' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).queryByRole('menuitem', { name: `${translations.share.en}…` })).not.toBeInTheDocument();
  });

  it('shows the share trigger for a superadmin whose own KB role is only view', async () => {
    authState.role = 'superadmin';
    const kb: KnowledgeBase = { ...baseKb, myRole: 'view' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).getByRole('menuitem', { name: `${translations.share.en}…` })).toBeInTheDocument();
  });

  /* ORACLE: the NAV spy and the card's own open handler. Teilen asks for one
     destination — this topic, Mitglieder — and the click must not also reach
     the card it sits in — the settings jump opens the topic itself. */
  it('opens the topic settings on Mitglieder without also opening the card', async () => {
    const onSelectKB = vi.fn();
    const kb: KnowledgeBase = { ...baseKb, myRole: 'admin' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} onSelectKB={onSelectKB} />);
    await userEvent.click((await kbMenu()).getByRole('menuitem', { name: `${translations.share.en}…` }));
    expect(NAV.onOpenTopicSettings).toHaveBeenCalledTimes(1);
    expect(NAV.onOpenTopicSettings).toHaveBeenCalledWith(kb, 'members');
    expect(onSelectKB).not.toHaveBeenCalled();
  });

  it('offers a KB admin „Einstellungen", opening Startseite, and no RAG configuration', async () => {
    authState.role = 'admin';
    const kb: KnowledgeBase = { ...baseKb, myRole: 'admin' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    const menu = await kbMenu();
    expect(menu.queryByRole('menuitem', { name: new RegExp(translations.kbAdvancedSettings.en) })).toBeNull();
    await userEvent.click(menu.getByRole('menuitem', { name: translations.settings.en }));
    expect(NAV.onOpenTopicSettings).toHaveBeenCalledWith(kb, 'start');
  });

  it('hides the trigger from an api-user who is only an editor — the KB role still counts', async () => {
    authState.role = 'api-user';
    const kb: KnowledgeBase = { ...baseKb, myRole: 'edit' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).queryByRole('menuitem', { name: renameLabel })).not.toBeInTheDocument();
  });

  it('hides the pencil from a system admin who is only an admin member of a private KB', async () => {
    authState.role = 'admin';
    const kb: KnowledgeBase = { ...baseKb, myRole: 'admin' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).queryByRole('menuitem', { name: renameLabel })).not.toBeInTheDocument();
  });

  it('shows the pencil to a superadmin on a shared private KB', async () => {
    authState.role = 'superadmin';
    const kb: KnowledgeBase = { ...baseKb, myRole: 'admin' };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).getByRole('menuitem', { name: renameLabel })).toBeInTheDocument();
  });

  /* Two tests stood here and are deleted (18.09.2026): „shows public on a
     public KB card" and „renders the shared badge, not the old static global
     chip". Both rendered a `globalKbs` fixture through `PublicKbCard` — a
     component no view mounts any more, because global topics moved to
     „Entdecken", which draws them with the catalog's own card. The badge logic
     they pinned lives on in `visibilityBadge`; what they asserted it through
     does not. */

  it.each(['admin', 'edit', 'view'] as const)('hides the pencil from a %s member', async (role) => {
    authState.role = 'user';
    const kb: KnowledgeBase = { ...baseKb, myRole: role };
    renderView(<SharedTopicsView kbs={[kb]} {...noopProps} />);
    expect((await kbMenu()).queryByRole('menuitem', { name: renameLabel })).not.toBeInTheDocument();
  });


});

/* ---------------------------------------------------------------------------
 * Subscribed global topics (developer ruling, 03.11.2026): subscribing in
 * „Entdecken" puts a global topic here, beside the private ones shared with
 * the user. ORACLE: the `globalKbs` prop is `GET /api/kb/global`, which lists
 * exactly the subscribed topics; translations.ts for the labels.
 * ------------------------------------------------------------------------- */
describe('SharedTopicsView subscribed global topics', () => {
  const globalKb: KnowledgeBase = {
    ...baseKb, id: 'kb-global', name: 'Hochschulrecht', userId: null as unknown as string,
    visibility: 'public', isGlobal: true, myRole: null as unknown as undefined,
  };

  it('lists a subscribed global topic next to the shared ones', () => {
    const shared: KnowledgeBase = { ...baseKb, id: 'kb-shared', myRole: 'edit' };
    renderView(<SharedTopicsView {...noopProps} kbs={[shared]} globalKbs={[globalKb]} />);
    expect(screen.getByRole('button', { name: `${translations.openKb.en}: Security Advisories` })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: `${translations.openKb.en}: Hochschulrecht` })).toBeInTheDocument();
  });

  it('shows it as public, without an owner line', () => {
    renderView(<SharedTopicsView {...noopProps} kbs={[]} globalKbs={[globalKb]} />);
    expect(screen.getByText(translations.visibilityPublic.en)).toBeInTheDocument();
    expect(screen.queryByTestId('kb-meta-owner')).toBeNull();
  });

  it('offers „Unsubscribe…" as its remove action', async () => {
    renderView(<SharedTopicsView {...noopProps} kbs={[]} globalKbs={[globalKb]} />);
    const menu = await kbMenu();
    expect(menu.getByRole('menuitem', { name: `${translations.unsubscribe.en}…` })).toBeInTheDocument();
    expect(menu.queryByRole('menuitem', { name: `${translations.removeFromMyView.en}…` })).toBeNull();
  });
});

// ORACLE: the developer ruling of 2026-11-27 — „Geteiltes Wissen" has no
// access filter; every shared topic shows, its role on the card's first meta
// line (translations.ts kbCardRole + the role's name).
describe('SharedTopicsView without an access filter', () => {
  it('lists viewer and editor topics side by side, each with its role line, and offers no filter', () => {
    const viewer: KnowledgeBase = { ...baseKb, id: 'kb-view', name: 'Lesethema', myRole: 'view', effectiveRole: 'view' };
    const editor: KnowledgeBase = { ...baseKb, id: 'kb-edit', name: 'Bearbeitungsthema', myRole: 'edit', effectiveRole: 'edit' };
    renderView(<SharedTopicsView {...noopProps} kbs={[viewer, editor]} globalKbs={[]} />);
    const lines = screen.getAllByTestId('kb-meta-role').map((el) => el.textContent?.trim());
    expect(lines).toEqual(expect.arrayContaining([
      `${translations.kbCardRole.en} ${translations.kbRoleView.en}`,
      `${translations.kbCardRole.en} ${translations.kbRoleEdit.en}`,
    ]));
    expect(screen.queryByLabelText('Filter by access')).toBeNull();
    expect(screen.queryByText('I edit')).toBeNull();
  });
});
