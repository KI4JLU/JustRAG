import type { Decorator, Meta, StoryObj } from '@storybook/react-vite';
import { expect, waitFor, within } from 'storybook/test';
import { AuthProvider } from '../../contexts/AuthContext';
import { translations } from '../../i18n/translations';
import KBOverviewDashboard from './KBOverviewDashboard';

/* ---------------------------------------------------------------------------
 * The admin KB overview, on the design system's `DashboardLayout` template
 * (card KI-714, Stage 4b).
 *
 * The component takes NO props. Its rendered state comes from exactly two
 * sources, and the stories set both through the real mechanism:
 *   GET /api/admin/kb-overview  -> rows (axios adapter; the queue summary it
 *                                  also carries is System Health's)
 *   useAuth().user.role         -> which row actions exist (the REAL
 *                                  AuthProvider, with a fixture user)
 *
 * `useAuth` throws outside a provider, so the decorator wraps the story in the
 * app's own `AuthProvider` rather than mocking the hook: a mocked hook would
 * render a component the app never renders. The provider is given a fixture
 * user and no-op callbacks; nothing here holds a real token.
 *
 * States covered:
 *   Superadmin   — every row action (edit / publish / transfer / delete) and
 *                  the problems notice for the topic with failed sources.
 *   Admin        — edit on global and shared topics, publish on private ones,
 *                  no transfer or delete (issue #333).
 *   Empty        — no knowledge bases at all: the table shows its single
 *                  "none" row and no notice. Zero-data is where a dashboard
 *                  looks worst and it is what hand QA forgets.
 *   Loading      — the overview request hangs, so the component sits in its
 *                  own `loading` branch.
 *
 * Nothing below asserts table STYLING — only that the shell around it is the
 * template's and which row actions each role gets.
 * ------------------------------------------------------------------------- */

/** Structural mirror of GET /api/admin/kb-overview, written out by hand. */
const ROWS = [
  {
    id: 'kb-1', name: 'Pruefungsordnungen', ownerName: 'Ada Lovelace', ownerId: 'user-1',
    ownerUsername: 'ada', isGlobal: false, isPublished: false, fileCount: 128,
    totalSizeBytes: 734_003_200, failedFileCount: 3, processingFileCount: 1, injectionFlagged: 2,
    webTurns: 412, apiTurns: 88, chatCount: 57,
    lastFileUploadAt: '2026-09-01T08:00:00Z', lastTurnAt: '2026-09-02T11:30:00Z',
    createdAt: '2026-01-14T10:00:00Z',
  },
  {
    id: 'kb-2', name: 'Zentrale Studienberatung', isGlobal: true, isPublished: true,
    fileCount: 42, totalSizeBytes: 12_582_912, failedFileCount: 0, processingFileCount: 0,
    webTurns: 1_204, apiTurns: 0, chatCount: 210,
    lastTurnAt: '2026-09-02T12:05:00Z',
    createdAt: '2025-11-02T09:00:00Z',
  },
  {
    id: 'kb-3', name: 'Ein sehr langer Wissensbasis-Name der die Namensspalte umbrechen muss',
    ownerName: 'Grace Hopper', ownerId: 'user-2', ownerUsername: 'grace',
    isGlobal: false, isPublished: false, shared: true, fileCount: 0, totalSizeBytes: 0,
    failedFileCount: 0, processingFileCount: 0, webTurns: 0, apiTurns: 0, chatCount: 0,
    createdAt: '2026-08-28T15:00:00Z',
  },
];

const QUEUE_SUMMARY = {
  'rag-quick': { waiting: 2, active: 1, failed: 0 },
  'rag-heavy': { waiting: 0, active: 0, failed: 4 },
  'rag-batch': { waiting: 11, active: 2, failed: 0 },
};

const OVERVIEW = { rows: ROWS, queueSummary: QUEUE_SUMMARY, timestamp: '2026-09-02T12:10:00Z' };

const EMPTY_OVERVIEW = { rows: [], queueSummary: {}, timestamp: '2026-09-02T12:10:00Z' };

/**
 * Accessible names, read out of `translations.ts`.
 *
 * Storybook mounts the app's REAL ThemeProvider (see .storybook/preview.tsx),
 * so `t()` resolves against that file and the controls are named in German —
 * unlike `KBOverviewDashboard.actions.test.tsx`, which mocks `useTheme` with
 * an identity `t` and therefore queries the KEYS. Naming them from the
 * translation table rather than typing the German in keeps the oracle an
 * independent data artifact instead of a transcription.
 */
const NAME = {
  edit: translations.edit.de,
  publish: translations.kbActionPublish.de,
  transfer: translations.kbActionTransfer.de,
  delete: translations.kbActionDelete.de,
  loading: translations.loading.de,
  search: translations.kbOverviewSearchPlaceholder.de,
  showProblems: translations.kbProblemsShowOnly.de,
  none: translations.kbNoKnowledgeBases.de,
} as const;

/** Fixture user. No real credential, and `token` is never read by this page. */
function authDecorator(role: string): Decorator {
  return (Story) => (
    <AuthProvider
      user={{ id: 'op-fixture', username: 'operator-fixture', role }}
      token="storybook-fixture-not-a-secret"
      logout={() => {}}
      siteConfigs={{}}
    >
      <Story />
    </AuthProvider>
  );
}

const meta = {
  title: 'Admin/KB Overview',
  component: KBOverviewDashboard,
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof KBOverviewDashboard>;

export default meta;
type Story = StoryObj<typeof meta>;

/**
 * The items of every row's ⋯ menu, one list per row (the actions are menu items, not buttons of their
 * own; the menu is portaled to the body, so it is read from the document).
 */
async function rowMenuItems(
  canvas: { getAllByRole: (role: string, o: { name: RegExp }) => HTMLElement[] },
  userEvent: { click: (el: Element) => Promise<void>; keyboard: (k: string) => Promise<void> },
): Promise<string[][]> {
  const lists: string[][] = [];
  for (const trigger of canvas.getAllByRole('button', { name: new RegExp(`^${translations.kbActions.de}: `) })) {
    await userEvent.click(trigger);
    lists.push((await within(document.body).findAllByRole('menuitem')).map((i) => i.textContent ?? ''));
    await userEvent.keyboard('{Escape}');
    await waitFor(() => expect(document.querySelector('[role="menu"]')).toBeNull());
  }
  return lists;
}

export const Superadmin: Story = {
  decorators: [authDecorator('superadmin')],
  parameters: { api: { kbOverview: OVERVIEW } },
  play: async ({ canvas, userEvent }) => {
    // ORACLE 1: the accessibility tree. The page has no heading of its own (the admin console's section
    // title names it, #333); the search field is its first control.
    await canvas.findByRole('searchbox', { name: NAME.search });
    await expect(canvas.queryByRole('heading')).toBeNull();

    // ORACLE 2: the fixture's `isGlobal` and `shared` flags. Publish is offered
    // only for a still-private KB (the endpoint answers 409 otherwise),
    // transfer/delete are superadmin-only, and the settings open where a system
    // admin may operate (global or shared), so two private + one public rows,
    // one of the private ones shared, give 2 edit, 2 publish, 2 transfer, 3 delete.
    const items = (await rowMenuItems(canvas, userEvent)).flat();
    await expect(items.filter(i => i === NAME.edit)).toHaveLength(2);
    await expect(items.filter(i => i === NAME.publish)).toHaveLength(2);
    await expect(items.filter(i => i === NAME.transfer)).toHaveLength(2);
    await expect(items.filter(i => i === NAME.delete)).toHaveLength(3);

    // ORACLE 3: kb-1's three failed sources make it the one problem topic.
    await expect(canvas.getByRole('button', { name: NAME.showProblems })).toBeVisible();
  },
};

/** A plain system admin gets edit on global and shared topics and publish on private ones. */
export const Admin: Story = {
  decorators: [authDecorator('admin')],
  parameters: { api: { kbOverview: OVERVIEW } },
  play: async ({ canvas, userEvent }) => {
    await canvas.findByRole('searchbox', { name: NAME.search });
    // ORACLE: the backend's own route gating — POST /api/admin/kb/{id}/publish
    // sits on adminChain while delete/transfer are superadmin-only, so the
    // role in the provider decides exactly this set.
    const items = (await rowMenuItems(canvas, userEvent)).flat();
    await expect(items.filter(i => i === NAME.edit)).toHaveLength(2);
    await expect(items.filter(i => i === NAME.publish)).toHaveLength(2);
    await expect(items).not.toContain(NAME.delete);
    await expect(items).not.toContain(NAME.transfer);
  },
};

/** Zero data: no KBs. The table says so in its one row, and nothing claims a problem. */
export const Empty: Story = {
  decorators: [authDecorator('superadmin')],
  parameters: { api: { kbOverview: EMPTY_OVERVIEW } },
  play: async ({ canvas }) => {
    await canvas.findByRole('searchbox', { name: NAME.search });
    await expect(await canvas.findByText(NAME.none)).toBeVisible();
    await expect(canvas.queryByRole('button', { name: NAME.showProblems })).toBeNull();
    // And no row action exists, because there is no row.
    await expect(canvas.queryByRole('button', { name: NAME.delete })).toBeNull();
  },
};

/** Loading: the overview request hangs. */
export const Loading: Story = {
  decorators: [authDecorator('superadmin')],
  parameters: { api: { pending: ['kbOverview'] } },
  play: async ({ canvas }) => {
    // ORACLE: WAI-ARIA's `status` role, carried by the DS Spinner that
    // replaced `<Loader2 className="spin">` — `.spin` is not defined in
    // index.css at all, so the old marker only animated when some other
    // component happened to inject it.
    //
    // getAllByRole, not getByRole: this page has TWO live regions while the
    // first request is in flight (the page-level loader and the spinner
    // inside the disabled Refresh button, because `refreshing` is true too),
    // and that is correct behaviour rather than a defect to assert away.
    const statuses = await canvas.findAllByRole('status');
    await expect(statuses.length).toBeGreaterThanOrEqual(1);
    await expect(statuses.some((s) => s.textContent?.includes(NAME.loading))).toBe(true);
    // The table must not exist yet.
    await expect(canvas.queryByRole('table')).toBeNull();
  },
};
