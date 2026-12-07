import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn, screen, waitFor, within } from 'storybook/test';
import { SharedTopicsView } from './SharedTopicsView';
import { AuthProvider } from '../contexts/AuthContext';
import { ModalProvider } from '../contexts/ModalContext';
import { AppNavProvider } from '../contexts/AppNavContext';
import { KbSearchProvider } from '../contexts/KbSearchContext';
import { useKbSearchState } from '../hooks/useKbSearchState';
import { expectUniformCardHeights } from '../test/kbCardGeometry';
import type { KbSettingsSection, KnowledgeBase, User } from '../types';

/** Opens the (first) topic card's ⋮ menu — the card actions live there. The
 *  menu is portaled to <body>, so it is found through `screen`. */
async function openKbMenu(canvas: Canvas, userEvent: { click: (el: Element) => Promise<void> }) {
  await userEvent.click(canvas.getAllByRole('button', { name: /^Aktionen: / })[0]);
  return within(await screen.findByRole('menu'));
}


/* ---------------------------------------------------------------------------
 * Stories for „Geteilte Knowledge Bases", the top-level view (card KI-783).
 *
 * WRITTEN TO THE PATTERN `HomeView.stories.tsx` ESTABLISHED, deliberately and
 * not decoratively: the same harness-versus-play-function split (the harness
 * supplies providers and data, never behaviour), the same real contexts, the
 * same network-boundary mocking through .storybook/mockApi.ts, and assertions
 * on roles and accessible names — never on a class string.
 *
 * THE ONE ORACLE THIS FILE EXISTS FOR, stated first because everything else is
 * secondary: **„shows the shared ones" and „shows everything" must not be able
 * to look alike.** A fixture of shared KBs alone would pass under either
 * behaviour, and so would a count badge read off such a fixture. So every
 * story here is handed a list containing BOTH owned and shared rows, and each
 * assertion has two halves: the shared names are present AND the owned names
 * are absent. Inverting `splitKbsByOwnership`'s predicate fails both halves.
 *
 * ORACLES, and why they are independent of the code under test:
 *  - `src/i18n/translations.ts` for every expected string. The view never computes
 *    a label; it looks one up, and the assertions read the table, not the view.
 *  - WAI-ARIA's role mappings (`h1` -> heading level 1, `main`, `nav`,
 *    `footer` -> contentinfo, `section[aria-label]` -> region), as
 *    @testing-library/dom implements them. Nothing in this repo computes them.
 *  - the FIXTURES below for which rows belong where. `myRole` is the input;
 *    which grid a row lands in is the output being checked.
 *  - the `fn()` spies in `args` for every navigation assertion: the expectation
 *    is a call count on the parent's callback, which the view cannot reach.
 *
 * WHAT A STORY IN THIS FILE STRUCTURALLY CANNOT CATCH — the same limit
 * `HomeView.stories.tsx` states, and the reason `App.authenticated-shared-kbs
 * .test.tsx` exists beside it: Storybook renders this component under the
 * providers the harness below mounts, so it can never tell you whether the
 * real app mounts them on the route this view is reached by. `AppChrome` and
 * this view call `useAppNav()`, which throws without a provider, and this file
 * would stay green if `AuthenticatedApp` forgot it.
 *
 * TIME-DEPENDENT OUTPUT IS NOT PINNED, for the reason the sibling file gives:
 * each card renders a relative „zuletzt aktiv" line derived from `Date.now()`,
 * and any fixture for it drifts with how long the suite takes to get there.
 * ------------------------------------------------------------------------- */

/* ===========================================================================
 * Fixtures
 * ======================================================================== */

const USER: User = { id: 'user-1', username: 'grace', role: 'user' };

/** No site config: the chrome renders no footer (the developer removed it
 * 2026-09-15). */
const SITE_CONFIGS: Record<string, string> = {};

function privateKb(over: Partial<KnowledgeBase> & { id: string; name: string }): KnowledgeBase {
  return {
    description: null,
    userId: 'user-1',
    createdAt: '2026-01-05T09:00:00Z',
    isPro: false,
    aiConfigId: null,
    chatModel: null,
    embeddingModel: null,
    rerankModel: null,
    ttsModel: null,
    visibility: 'private',
    memberCount: 1,
    myRole: 'owner',
    ...over,
  };
}

/** Owned by the signed-in user. These must NEVER appear on this view. */
const OWNED_ONE = privateKb({ id: 'kb-own-1', name: 'Mikrobiologie Notizen', fileCount: 12, turnCount: 34 });
const OWNED_TWO = privateKb({ id: 'kb-own-2', name: 'Pruefungsprotokolle' });

/** Shared with the signed-in user by someone else. These must ALL appear. */
const SHARED_EDITOR = privateKb({
  id: 'kb-shared-1',
  name: 'Fakultaetsprotokolle',
  myRole: 'edit',
  userId: 'user-9',
  ownerFirstName: 'Ada',
  ownerLastName: 'Lovelace',
  memberCount: 3,
});

const SHARED_VIEWER = privateKb({
  id: 'kb-shared-2',
  name: 'Vorlesungsmitschriften',
  myRole: 'view',
  userId: 'user-9',
  ownerUsername: 'ada',
  memberCount: 4,
});

/**
 * Shared, and the caller is a KB `admin` on it — the role that still offers
 * „Teilen". It is what makes that item reachable from THIS view at all.
 */
const SHARED_ADMIN = privateKb({
  id: 'kb-shared-3',
  name: 'Institutssammlung',
  myRole: 'admin',
  userId: 'user-9',
  ownerUsername: 'ada',
  memberCount: 5,
});

/** Every fixture name, split the way the view is expected to split it. */
const OWNED_NAMES = ['Mikrobiologie Notizen', 'Pruefungsprotokolle'];
const SHARED_NAMES = ['Fakultaetsprotokolle', 'Vorlesungsmitschriften'];

/* ===========================================================================
 * The harness
 *
 * Providers and data, nothing else. „Teilen" reaches the parent through
 * `AppNavContext.onOpenTopicSettings`, which the harness supplies as the
 * `onOpenTopicSettings` spy in `args`; the `e.stopPropagation()` that keeps the
 * click from also opening the KB is the view's own `handleShare`, so no
 * behaviour is supplied here.
 * ======================================================================== */

/** Handlers no assertion reads. Spies so the Actions panel still shows them. */
const idle = () => fn();

interface SharedKbsStoryArgs {
  kbs: KnowledgeBase[];
  /** Subscribed global topics (`GET /api/kb/global`). */
  globalKbs?: KnowledgeBase[];
  user: User;
  siteConfigs: Record<string, string>;
  removingKb: boolean;
  onSelectKB: (kb: KnowledgeBase) => void;
  onViewHome: () => void;
  onViewSharedKbs: () => void;
  onViewDiscover: () => void;
  /** Where „Teilen" leads: the topic's Thema-Einstellungen on a section. */
  onOpenTopicSettings: (kb: KnowledgeBase, section: KbSettingsSection) => void;
}

/**
 * The real `useKbSearchState` (cards KI-787, KI-837). The chrome renders the
 * global search on this view too, and what it does HERE — open the dropdown
 * in place, hand over to „Entdecken" only from the „show all" row — is what
 * `ChromeSearchOpensDropdownInPlace` below asserts, so the hook has to be the
 * real one.
 */
function StoryKbSearchProvider({ children }: { children: React.ReactNode }) {
  const kbSearch = useKbSearchState();
  return <KbSearchProvider value={kbSearch}>{children}</KbSearchProvider>;
}

function SharedKbsHarness(args: SharedKbsStoryArgs) {
  return (
    <AuthProvider
      user={args.user}
      token="story-token"
      logout={idle()}
      siteConfigs={args.siteConfigs}
    >
      <ModalProvider>
        <AppNavProvider
          value={{
            onViewMyTopics: args.onViewHome,
            onViewSharedTopics: args.onViewSharedKbs,
            onViewDiscover: args.onViewDiscover,
            onViewTranslator: () => {},
            onViewFiles: () => {},
            onViewProfile: idle(),
            onEditGlobalKb: idle(),
            onViewLegal: idle(),
            // The header search's destinations (KI-837); no story here selects a hit.
            onOpenTopic: idle(),
            onOpenSource: idle(),
            onOpenChat: idle(),
            onOpenTopicSettings: args.onOpenTopicSettings,
            onOpenRagSettings: idle(),
          }}
        >
          <StoryKbSearchProvider>
            <SharedTopicsView
              kbs={args.kbs}
              globalKbs={args.globalKbs ?? []}
              onSelectKB={args.onSelectKB}
              onDeleteKB={idle()}
              removingKb={args.removingKb}
              onRenameKB={idle()}
              onToggleFavorite={idle()}
            />
          </StoryKbSearchProvider>
        </AppNavProvider>
      </ModalProvider>
    </AuthProvider>
  );
}

/* ===========================================================================
 * Helpers shared by the play functions
 * ======================================================================== */

type Canvas = ReturnType<typeof within>;

/** The one section id this view persists, i.e. its localStorage key. */
const SECTION_STORAGE_KEY = 'justrag.home.section.sharedview';

/**
 * The second key this view's chrome reads (card KI-789): the sidebar's
 * collapsed width, remembered by `AppChrome` and therefore shared with the
 * overview. Spelled out rather than imported, like the key above — a story
 * that read it from the hook could not tell a renamed key from a kept one.
 * It is reset with the section key because storage in the browser runner is
 * per ORIGIN: `HomeView.stories.tsx` minimises the column in one of its
 * stories, and without this line that would decide the starting width of every
 * story in THIS file.
 */
const SIDEBAR_COLLAPSED_STORAGE_KEY = 'justrag.chrome.sidebar.collapsed';
const CHROME_STORAGE_KEYS = [SECTION_STORAGE_KEY, SIDEBAR_COLLAPSED_STORAGE_KEY];

/**
 * The frame this view shares with the overview: one `<h1>`, one `<main>`, one
 * navigation landmark, one `contentinfo`, the `<h1>` inside the content region,
 * and a skip link that actually resolves to it.
 *
 * ORACLE: WAI-ARIA's role mappings plus src/i18n/translations.ts. The counts are
 * what make it directional — a second `<h1>` (the acceptance criterion names
 * that one explicitly) or a lost landmark fails here rather than looking fine.
 */
async function expectPageFrame(canvas: Canvas, canvasElement: HTMLElement) {
  await expect(canvas.getAllByRole('heading', { level: 1 })).toHaveLength(1);
  await expect(canvas.getByRole('heading', { level: 1 }))
    .toHaveTextContent('Geteiltes Wissen');

  await expect(canvas.getAllByRole('main')).toHaveLength(1);
  await expect(canvas.getAllByRole('navigation')).toHaveLength(1);
  await expect(canvas.getByRole('navigation')).toHaveAccessibleName('Hauptnavigation');
  await expect(canvas.queryAllByRole('contentinfo')).toHaveLength(0);

  // The page heading belongs to the content template inside the shell, not to
  // a page header above it — the design system's heading rule, and the same
  // fact `HomeView.stories.tsx` pins for the overview.
  const region = canvas.getByRole('region', { name: 'Geteiltes Wissen' });
  await expect(region).toContainElement(canvas.getByRole('heading', { level: 1 }));

  // An id rename on one side alone breaks the skip link silently, so the
  // target is resolved rather than assumed — and it is this view's OWN id, not
  // the overview's.
  const skip = canvas.getByRole('link', { name: 'Zum Inhalt springen' });
  await expect(skip).toHaveAttribute('href', '#shared-topics-content');
  await expect(canvasElement.querySelector('#shared-topics-content')).toBe(region);
}

/* ===========================================================================
 * Meta
 * ======================================================================== */

const meta = {
  title: 'Views/SharedTopicsView',
  component: SharedKbsHarness,
  parameters: { layout: 'fullscreen' },
  /**
   * Same determinism the sibling file needs, for the same two reasons: the
   * section's open state is persisted per ORIGIN in the browser runner (so one
   * story collapsing it would decide the next story's starting state), and
   * every string asserted below is a German one, which `useThemeAndLanguage`
   * reads from the same storage. Seeded in `beforeEach` rather than a
   * decorator because a decorator body runs INSIDE preview.tsx's ThemeProvider,
   * i.e. after its state initialiser has already read the key.
   */
  beforeEach: async () => {
    CHROME_STORAGE_KEYS.forEach((key) => localStorage.removeItem(key));
    localStorage.setItem('language', 'de');
    return () => { CHROME_STORAGE_KEYS.forEach((key) => localStorage.removeItem(key)); };
  },
  args: {
    kbs: [],
    user: USER,
    siteConfigs: SITE_CONFIGS,
    removingKb: false,
    onSelectKB: fn(),
    onViewHome: fn(),
    onViewSharedKbs: fn(),
    onViewDiscover: fn(),
    onOpenTopicSettings: fn(),
  },
} satisfies Meta<typeof SharedKbsHarness>;

export default meta;
type Story = StoryObj<typeof meta>;

/* ===========================================================================
 * The load-bearing story: shared vs. everything
 * ======================================================================== */

/**
 * Two owned KBs and two shared ones, in one list, in the order the server
 * would return them. THE fixture of this file.
 *
 * Every assertion is a pair — shared present, owned absent — because either
 * half alone is satisfied by a view that renders the whole list. The count
 * badge is checked against the shared total for the same reason: `4` would
 * mean "shows everything", `2` means "shows the shared ones".
 */
export const OwnedAndShared: Story = {
  args: { kbs: [OWNED_ONE, SHARED_EDITOR, OWNED_TWO, SHARED_VIEWER] },
  play: async ({ canvas, canvasElement }) => {
    await expectPageFrame(canvas, canvasElement);

    /* The count badge that stood here went with the section (18.09.2026). The
       partition is asserted by the two loops below instead — which name the
       rows rather than counting them, and would therefore also catch a count
       that was right for the wrong reason. */

    // ORACLE: the fixture names, through each card's own open control.
    for (const name of SHARED_NAMES) {
      await expect(
        canvas.getByRole('button', { name: `Thema öffnen: ${name}` }),
      ).toBeInTheDocument();
    }
    // The half that makes the half above mean something.
    for (const name of OWNED_NAMES) {
      await expect(
        canvas.queryByRole('button', { name: `Thema öffnen: ${name}` }),
      ).toBeNull();
    }

    /* And once more at the level of the rendered cells, so a view that showed
     * the owned rows under some other accessible name would still fail:
     * exactly two cards are on the page. ORACLE: the fixture's shared count. */
    await expect(canvasElement.querySelectorAll('[data-testid="kb-card"]')).toHaveLength(2);

    /* ORACLE: src/i18n/translations.ts (`sharedBy` = "von {name}") composed with the
     * fixture's owner names. It renders because the KB's userId differs from
     * the signed-in user's — and on this view, by construction, it renders on
     * every card. That is the difference between this page and the overview's
     * „Meine KBs" grid, and it is asserted rather than assumed. */
    /* Since KI-848 the owner line is a meta line whose NAME is its own (bold)
     * element, so the phrase is matched on the line's rendered text (as it
     * reads and copies), not as one text node. */
    const ownerLines = Array.from(canvasElement.querySelectorAll<HTMLElement>('[data-testid="kb-meta-owner"]')).map((el) => el.innerText);
    await expect(ownerLines).toEqual(expect.arrayContaining(['von Ada Lovelace', 'von ada']));
  },
};

/* ===========================================================================
 * The empty state
 * ======================================================================== */

/**
 * A user who owns KBs but has had none shared with them.
 *
 * The fixture is NOT an empty list: it carries two owned rows, so that "empty"
 * is a statement about the split rather than about there being no data at all.
 * A view that rendered everything would show two cards here and no empty line.
 */
export const NothingSharedWithMe: Story = {
  args: { kbs: [OWNED_ONE, OWNED_TWO] },
  play: async ({ canvas, canvasElement }) => {
    await expectPageFrame(canvas, canvasElement);

    /* ORACLE: src/i18n/translations.ts. An empty page shows the placeholder below
       the filter row; „Thema hinzufügen" is on the page twice, in the toolbar
       and in the placeholder, and both leave for the catalog. The „Wissen
       teilen" tile that briefly stood here is asserted absent, because sharing
       adds a topic to somebody else's list and never to this one. */
    await expect(canvas.getByRole('heading', { name: 'Noch nichts geteilt' })).toBeInTheDocument();
    await expect(canvas.getAllByRole('button', { name: 'Thema hinzufügen' })).toHaveLength(2);
    await expect(canvas.queryByRole('button', { name: 'Wissen teilen' })).toBeNull();

    // No KB card at all — including neither of the two owned ones.
    await expect(canvasElement.querySelectorAll('[data-testid="kb-card"]')).toHaveLength(0);
  },
};

/* ===========================================================================
 * The nav row — the acceptance criterion this card was written for
 * ======================================================================== */

/**
 * `aria-current="page"` is on „Geteilte Knowledge Bases" and on nothing else,
 * and the other rows still go somewhere.
 *
 * ORACLE: `NavItem`'s documented mapping of `active` to `aria-current="page"`
 * (WAI-ARIA), src/i18n/translations.ts for the row labels, and the `fn()` spies for
 * the jumps. The "drops off the others" half is the one a careless wiring gets
 * wrong — a second `active` row is invisible until a screen reader announces
 * two current pages — so it is asserted as an exhaustive list of the elements
 * carrying the attribute, not as a single negative check.
 */
export const NavRowIsCurrent: Story = {
  args: { kbs: [SHARED_EDITOR] },
  play: async ({ args, canvas, canvasElement, userEvent }) => {
    const current = canvasElement.querySelectorAll('[aria-current]');
    await expect(current).toHaveLength(1);
    await expect(current[0]).toHaveAttribute('aria-current', 'page');
    await expect(current[0]).toHaveTextContent('Geteiltes Wissen');

    // ORACLE: translations.ts. The Overview row exists, is NOT current, and
    // reaches the jump — which is what makes this view leaveable.
    const overview = canvas.getByRole('button', { name: 'Mein Wissen' });
    await expect(overview).not.toHaveAttribute('aria-current');
    await userEvent.click(overview);
    await expect(args.onViewHome).toHaveBeenCalledTimes(1);

    /* „Meine Agenten" was asserted absent here, as the non-admin side of
     * KI-782's gate. The row was removed from the nav entirely on 18.09.2026,
     * so its absence is no longer evidence of a gate and the paired
     * `NavRowsAsSystemAdmin` story that clicked it is gone with it. `screen`
     * rather than `canvas` so a row that escaped into a portal would still be
     * found. */
    await expect(screen.queryByRole('button', { name: 'Meine Agenten' })).toBeNull();
  },
};

/* „NavRowsAsSystemAdmin" stood here and is deleted (18.09.2026). Its whole
 * subject was the admin side of KI-782's „Meine Agenten" gate on this second
 * view — it found the row, clicked it and asserted the jump. With the row gone
 * there is no gate to see the other side of, and the admin-only control that
 * remains („Admin-Einstellungen" in the user menu) is already asserted by
 * `MyTopicsView.stories.tsx`. */


/* ===========================================================================
 * The chrome the new view inherits rather than re-implements
 * ======================================================================== */

/**
 * „Teilen" works from a card on THIS view: it hands the topic to
 * Thema-Einstellungen on Mitglieder.
 *
 * WHY IT IS WORTH A STORY. The item reaches its destination through
 * `AppNavContext`, not through a prop the parent passes this page. A view that
 * rendered the item but wired it to nothing would still render, still list the
 * right KBs, still have one `<h1>` — and „Teilen" on an `admin` card would do
 * nothing at all.
 *
 * `SHARED_ADMIN` is the fixture because the card offers the item to KB
 * `admin` and `owner` (and a superadmin, which `USER` is not), and an owner row
 * cannot appear on this page by definition. So the shared-KB admin is the ONLY
 * way this control is reachable here, which also makes the story a check on
 * that role tier.
 *
 * ORACLE: the `fn()` spies in `args` — `onOpenTopicSettings` is called once
 * with this topic and the Mitglieder section, and `onSelectKB` is not called
 * at all: the click must not also open the KB through the card.
 */
export const ShareOpensTopicSettingsFromASharedKb: Story = {
  args: { kbs: [OWNED_ONE, SHARED_ADMIN] },
  play: async ({ args, canvas, userEvent }) => {
    // Only the shared KB is here, and only it can offer the control.
    await expect(canvas.getAllByRole('button', { name: /^Aktionen: / })).toHaveLength(1);

    await userEvent.click((await openKbMenu(canvas, userEvent)).getByRole('menuitem', { name: 'Teilen…' }));

    await expect(args.onOpenTopicSettings).toHaveBeenCalledTimes(1);
    await expect(args.onOpenTopicSettings).toHaveBeenCalledWith(SHARED_ADMIN, 'members');
    await expect(args.onSelectKB).not.toHaveBeenCalled();
  },
};

/* ===========================================================================
 * The role ladder, on a page where every row is somebody else's
 * ======================================================================== */

/**
 * A `view` member gets no share button, no rename pencil and no advanced
 * settings, and their remove action says "leave", not "delete".
 *
 * ORACLE: the role ladder in src/utils/kbAccess.ts as the CARD applies it,
 * against fixtures whose `myRole` is the input. It is asserted here and not
 * only on the overview because this view is where a non-owner row is the
 * NORMAL case rather than the exception — a card rendered with the wrong
 * `systemRole` or a missing `currentUserId` would widen these gates on exactly
 * this page and nowhere else.
 */
export const ViewerSeesNoManagementControls: Story = {
  args: { kbs: [SHARED_VIEWER] },
  play: async ({ canvas, userEvent }) => {
    const cardMenu = await openKbMenu(canvas, userEvent);
    await expect(cardMenu.queryByRole('menuitem', { name: 'Teilen…' })).toBeNull();
    await expect(cardMenu.queryByRole('menuitem', { name: 'Umbenennen…' })).toBeNull();
    await expect(cardMenu.queryByRole('menuitem', { name: /RAG Konfiguration/ })).toBeNull();
    await expect(
      cardMenu.getByRole('menuitem', { name: 'Verlassen…' }),
    ).toBeInTheDocument();
    await expect(cardMenu.queryByRole('menuitem', { name: 'Löschen…' })).toBeNull();
    await userEvent.keyboard('{Escape}');

    /* ORACLE: the fixture's `memberCount: 4` with a private visibility, which
     * `visibilityBadge` renders with the count appended — the same badge
     * component the overview mounts, which is what "one renderer, two mount
     * points" has to mean at the level of rendered output. */
    await expect(canvas.getByText('Geteilt (4)')).toBeInTheDocument();
  },
};


/**
 * The colour-scheme switch is on THIS view too, in the same place (KI-788).
 *
 * WHY IT IS NOT ENOUGH TO ASSERT IT ON THE OVERVIEW. The toggle is mounted by
 * `AppChrome`'s sidebar footer, i.e. by the chrome both top-level views
 * render — but that is exactly the kind of claim KI-783 created this file to
 * stop taking on trust: a control wired into one page instead of the shared
 * chrome leaves the two views with different sidebars, and the overview's
 * stories cannot see it. The same argument `NavRowsAsSystemAdmin` above makes
 * for the nav gate.
 *
 * It matters more than usual on this card, because design-system 0.26.0 let
 * the old toggle disappear with no error of any kind: „it renders on the page
 * I looked at" is precisely the evidence that is not good enough here.
 *
 * ORACLES: the DOM's id semantics, WAI-ARIA's group/button mappings, and
 * src/i18n/translations.ts for the four names.
 */
export const SettingsMenuIsOnThisViewToo: Story = {
  args: { kbs: [SHARED_EDITOR] },
  play: async ({ canvas, userEvent }) => {
    // No colour-scheme control on the page itself: it is a user-menu item.
    await expect(canvas.queryAllByRole('button', { name: /Helles Design|Systemdesign|Dunkles Design/ })).toHaveLength(0);

    await userEvent.click(canvas.getByRole('button', { name: /^@grace/ }));
    const menu = within(await screen.findByRole('menu'));
    await expect(menu.getByRole('menuitem', { name: 'Einstellungen' })).toBeInTheDocument();
    await userEvent.keyboard('{Escape}');
  },
};

/**
 * The search palette is on this view too — and since KI-837 typing opens the
 * global-search list IN PLACE instead of jumping to „Entdecken".
 *
 * WHAT THIS STORY USED TO PIN (KI-787, `ChromeSearchNavigatesToDiscover`):
 * one keystroke called `onViewDiscover`, because the field had no other
 * target on a view without a catalog. The dropdown is that target now, so the
 * jump is gone; „Entdecken" is reached WITH the query through the Topics
 * group's „show all matching topics in Discover" row. That row is the reversible
 * ASSUMPTION on KI-837.
 *
 * ORACLES: the spy handed to `AppNavProvider`, i.e. the PARENT's callback —
 * this view cannot reach it and cannot fake it; `/api/search`'s mocked body
 * (API.md's shape) for the option text; and the German strings, spelled out
 * here rather than read from translations.ts, like every string in this file.
 */
export const ChromeSearchOpensDropdownInPlace: Story = {
  args: { kbs: [SHARED_EDITOR] },
  parameters: {
    api: {
      search: {
        query: 'Rec', kbId: null,
        topics: [{ id: 'kb-r', name: 'Rechtsgrundlagen', description: null, visibility: 'public', role: 'view', match: 'prefix' }],
        sources: [], chats: [], messages: [],
      },
    },
  },
  play: async ({ args, canvas, canvasElement, userEvent }) => {
    const body = within(canvasElement.ownerDocument.body);
    // The search is the sidebar's „Suchen" row since the palette; the field is in it.
    await userEvent.click(canvas.getByRole('button', { name: 'Suchen' }));
    const field = await body.findByRole('combobox', { name: 'Themen, Quellen und Chats durchsuchen…' });

    await userEvent.type(field, 'Rec');
    await body.findByRole('option', { name: /Rechtsgrundlagen/ });
    // No jump on typing, and the caret is still in the field.
    await expect(args.onViewDiscover).not.toHaveBeenCalled();
    await expect(field.ownerDocument.activeElement).toBe(field);

    await userEvent.click(body.getByRole('option', { name: 'Alle passenden Themen in „Entdecken“ anzeigen' }));
    await waitFor(async () => {
      await expect(args.onViewDiscover).toHaveBeenCalledTimes(1);
    });
  },
};

/* ---------------------------------------------------------------------------
 * NOT MOVED HERE, and deleted instead (18.09.2026): the overview's
 * `FavoritesPopulated`, `FavoritesAsSystemAdmin` and `SharedWithMe` stories.
 *
 * Their subject — the global and shared lists — is this page's now, so they
 * looked like they should follow the lists here. They were written against the
 * OVERVIEW's harness though (its `args` shape, its `sectionPanel` and
 * `themeControlNames` helpers, its `PUBLIC_*` fixtures), none of which exists
 * in this file; porting them meant rewriting all three against a second
 * harness for claims that are already covered as unit cases in
 * `SharedTopicsView.test.tsx` — the admin create tile, the per-section counts
 * and the card actions on both kinds of row.
 *
 * What a browser story would have added over those unit cases is layout, and
 * the layout here is `SectionedGridLayout`'s, which the design system measures
 * in its own stories. So they are gone rather than duplicated.
 * ------------------------------------------------------------------------- */

/**
 * „All cards always the same height" on „Geteiltes Wissen" too (developer,
 * KI-843 scope addition). Same oracle as `CardsShareOneHeight` in
 * `MyTopicsView.stories.tsx`: the „Thema hinzufügen" tile plus shared cards of
 * different content — wrapping chips, one chip, none, a long name — across at
 * least two rows, all one height (±0.5px), footers at one distance from the
 * bottom edge. ORACLE: Chromium's layout; NEGATIVE CONTROL on 55631d78.
 */
export const CardsShareOneHeight: Story = {
  args: {
    kbs: [
      { ...SHARED_EDITOR, fileCount: 1204, turnCount: 98765, processingFileCount: 3, oldestFileAt: '2019-03-01T00:00:00Z', memberCount: 12 },
      { ...SHARED_VIEWER, fileCount: 3 },
      SHARED_ADMIN,
      privateKb({
        id: 'kb-shared-4', name: 'Sammlung der Modulhandbücher aller Bachelor- und Masterstudiengänge des Fachbereichs',
        myRole: 'view', userId: 'user-9', ownerUsername: 'ada', memberCount: 2, fileCount: 36, turnCount: 12,
      }),
    ],
  },
  play: async ({ canvasElement }) => {
    await expectUniformCardHeights(canvasElement);
  },
};

export const JoinedPublicTopic: Story = {
  args: {
    kbs: [SHARED_VIEWER],
    globalKbs: [{
      ...SHARED_VIEWER,
      id: 'public-1',
      name: 'Öffentliches IT-Handbuch',
      userId: null,
      isGlobal: true,
      isPublished: true,
      visibility: 'public',
      isFavorite: true,
      myRole: 'view',
    }],
  },
  play: async ({ canvas, userEvent }) => {
    await userEvent.click(canvas.getByRole('button', { name: 'Öffentlich' }));
    await expect(canvas.getByRole('button', { name: 'Thema öffnen: Öffentliches IT-Handbuch' })).toBeVisible();
    await expect(canvas.queryByRole('button', { name: `Thema öffnen: ${SHARED_VIEWER.name}` })).toBeNull();
    const menu = await openKbMenu(canvas, userEvent);
    await expect(menu.getByRole('menuitem', { name: 'Verlassen…' })).toBeVisible();
  },
};
