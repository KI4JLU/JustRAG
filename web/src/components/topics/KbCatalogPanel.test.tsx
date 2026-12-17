import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, within, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { legibleColor } from '@ki4jlu/design-system';
import KbCatalogPanel from './KbCatalogPanel';
import { KbSearchProvider } from '../../contexts/KbSearchContext';

vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);

// framer-motion is mocked globally in src/test/setup.ts — no per-file override.

// Real context hooks return referentially stable values across renders (see
// kbSettings/KbMembersPanel.test.tsx for the full rationale): hoisted, module-level
// singleton objects, never a fresh object literal per call, so effects keyed
// on these values don't re-fire on every render. `t` just echoes the key
// back, so tests select by data-testid/role rather than translated text.
// The show-more label keeps its count, so a test can read it.
const tMock = (k: string) => (k === 'catalogShowMore' ? 'catalogShowMore {n}' : k);
const themeMock = { t: tMock };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toastMock = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn(), info: vi.fn(), warning: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toastMock }));

/**
 * The query is driven through the CONTEXT, not through an input (card KI-787).
 *
 * The panel lost its own search field when the developer moved it into the
 * shell's top bar, so there is nothing here to type into — and that is the
 * point: this suite now tests the panel against its real interface, a `query`
 * that arrives from outside. `rerender` with a new value is exactly what the
 * chrome's field causes in production, one keystroke at a time.
 *
 * `setQuery` is a spy rather than the real `useKbSearchState`: nothing in this
 * file writes the query. Since KI-837 the panel reads `catalogQuery` — the
 * query „show all in Discover" hands over — and not the header field's text,
 * so the field's `query` is set to a DIFFERENT value here: a panel that read
 * the wrong one would send `q=header-text-not-the-catalog-query`.
 */
function providedSearch(query: string) {
    return {
        query: 'header-text-not-the-catalog-query',
        setQuery: vi.fn(),
        catalogQuery: query,
        applyCatalogQuery: vi.fn(),
        focusPendingFor: null,
        requestFocus: vi.fn(),
        consumeFocus: vi.fn(),
    };
}

function renderPanel(onJoinTopic = vi.fn(), onOpenKb = vi.fn(), query = '', topicFilter?: string) {
    const ui = (q: string) => (
        <KbSearchProvider value={providedSearch(q)}>
            <KbCatalogPanel onJoinTopic={onJoinTopic} onOpenKb={onOpenKb} topicFilter={topicFilter} />
        </KbSearchProvider>
    );
    const result = render(ui(query));
    return { ...result, setQuery: (next: string) => result.rerender(ui(next)) };
}

describe('KbCatalogPanel', () => {
    beforeEach(() => {
        vi.resetAllMocks();
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) {
                return Promise.resolve({ data: [{ id: 'c1', name: 'IT', sortOrder: 1 }] });
            }
            return Promise.resolve({
                data: [
                    { id: 'kb-1', name: 'IT-Handbuch', description: null, joined: false, myRole: null, isFavorite: false, categoryIds: ['c1'], createdBy: 'Ada Lovelace', admins: ['Ada Lovelace', 'B', 'C', 'D', 'E'], memberCount: 12 },
                    { id: 'kb-2', name: 'Rechtsfragen', description: null, joined: true, myRole: 'view', isFavorite: false, categoryIds: [], createdBy: 'Grace Hopper', admins: [] },
                ],
            });
        });
    });

    /* The empty shelf, which had no test at all before 18.09.2026.
     *
     * ORACLE: the two translation KEYS, which is what this file's `t` renders
     * — it echoes the key back (see `tMock`), so every assertion here selects
     * by key or by role rather than by translated text. The German and English
     * wording is pinned in translations.ts, not here.
     *
     * Both keys are asserted because they say different things: the title
     * states what is (nothing here), the body what will change it (somebody
     * publishing one). A rewrite that dropped the second would leave a bare
     * negative on the one page whose content other people supply — which is
     * how the old single key read, and why it was replaced.
     */
    it('says the shelf is empty and will fill, when the catalog returns nothing', async () => {
        mockedAxios.get.mockImplementation((url: string) =>
            Promise.resolve({ data: url.includes('/api/kb-categories') ? [{ id: 'c1', name: 'IT', sortOrder: 1 }] : [] }),
        );
        renderPanel();

        expect(await screen.findByText('catalogEmptyTitle')).toBeInTheDocument();
        expect(screen.getByText('catalogEmptyBody')).toBeInTheDocument();
    });

    it('lists catalog entries', async () => {
        renderPanel();
        expect(await screen.findByText('IT-Handbuch')).toBeInTheDocument();
        expect(screen.getByText('Rechtsfragen')).toBeInTheDocument();
    });

    // Oracle: the cover-band mockup — the band is the topic's start page
    // colours, the meta line names the category and the file count.
    it('draws each card with its colour band, category and file count', async () => {
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) {
                return Promise.resolve({ data: [{ id: 'c1', name: 'IT', sortOrder: 1, colorSlot: 3 }] });
            }
            return Promise.resolve({
                data: [
                    { id: 'kb-1', name: 'IT-Handbuch', description: null, joined: false, myRole: null, isFavorite: false, categoryIds: ['c1'], colors: { from: '#EE4589', to: '#B46EF7' }, fileCount: 3 },
                    { id: 'kb-2', name: 'Rechtsfragen', description: null, joined: true, myRole: 'view', isFavorite: false, categoryIds: [] },
                ],
            });
        });
        renderPanel();
        const cards = await screen.findAllByTestId('catalog-entry');
        // The hairline card takes its category's colour; without one it stays neutral.
        const accent = (i: number) => cards[i].style.getPropertyValue('--card-accent');
        expect(accent(0)).toBe(legibleColor('var(--color-category-3)'));
        expect(accent(1)).toBe('');
        expect(within(cards[0]).getByText('IT')).toBeInTheDocument();
        expect(within(cards[0]).getByText('asstNDocuments')).toBeInTheDocument();
    });

    // The card is the way in (developer, 05.12.2026): no join button and no
    // favorite star on it; joining happens in the info dialog.
    it('shows no buttons but the name, and who runs the topic, on a card', async () => {
        renderPanel();
        const unjoined = within((await screen.findByText('IT-Handbuch')).closest('[data-testid="catalog-entry"]')! as HTMLElement);
        const joined = within(screen.getByText('Rechtsfragen').closest('[data-testid="catalog-entry"]')! as HTMLElement);

        expect(unjoined.getAllByRole('button').map(b => b.getAttribute('aria-label'))).toEqual(['openKb: IT-Handbuch']);
        expect(joined.getAllByRole('button').map(b => b.getAttribute('aria-label'))).toEqual(['openKb: Rechtsfragen']);
        expect(unjoined.getByText('topicNMembers')).toBeInTheDocument();
        expect(unjoined.getByText('Ada Lovelace, B, C topicMoreAdmins')).toBeInTheDocument();
        expect(joined.getByText('topicJoined')).toBeInTheDocument();
        // No admins: the creator instead.
        expect(joined.getByText('Grace Hopper')).toBeInTheDocument();
        expect(unjoined.queryByText('topicJoined')).toBeNull();
    });

    // Oracle: API.md § catalog — the joined filter runs on the server before
    // its page limit, so the panel asks for joined=true and shows what comes
    // back, instead of filtering a first page of all topics.
    it('asks the server for joined topics only', async () => {
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            return Promise.resolve({
                data: url.includes('joined=true')
                    ? [{ id: 'kb-2', name: 'Rechtsfragen', description: null, joined: true, myRole: 'view', isFavorite: false, categoryIds: [] }]
                    : [],
            });
        });
        renderPanel(vi.fn(), vi.fn(), '', 'joined');
        expect(await screen.findByText('Rechtsfragen')).toBeVisible();
        expect(mockedAxios.get).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/catalog\?.*joined=true/), expect.any(Object));
    });

    // Oracle: API.md § catalog — a system admin or superadmin joins a
    // published topic like everyone else: without a membership the server
    // reports canOpen false, and the card leads to the same dialog with
    // „Beitreten"; the join's reply names their effective role (admin).
    it('shows a system admin who has not joined the normal join dialog', async () => {
        mockedAxios.get.mockImplementation((url: string) => Promise.resolve({
            data: url.includes('/api/kb-categories') ? [] : [
                { id: 'kb-3', name: 'Studienordnung', description: null, joined: false, myRole: null, canOpen: false, isFavorite: false, categoryIds: [] },
            ],
        }));
        const onJoinTopic = vi.fn().mockResolvedValue('admin');
        const onOpenKb = vi.fn();
        renderPanel(onJoinTopic, onOpenKb);
        const card = (await screen.findByText('Studienordnung')).closest('[data-testid="catalog-entry"]')!;
        expect(within(card as HTMLElement).queryByText('topicJoined')).toBeNull();
        await userEvent.click(card);
        const dialog = await screen.findByRole('dialog');
        expect(onOpenKb).not.toHaveBeenCalled();
        expect(within(dialog).getByText(/topicJoinDialogText/)).toBeInTheDocument();
        // The role joining grants, as a view invitation shows it.
        expect(within(dialog).getByText('joinInviteRoleViewTitle')).toBeInTheDocument();
        expect(within(dialog).getByText('joinInviteRoleMeta')).toBeInTheDocument();
        await userEvent.click(within(dialog).getByRole('button', { name: 'joinTopic' }));
        expect(onJoinTopic).toHaveBeenCalledWith('kb-3');
        await waitFor(() => expect(onOpenKb).toHaveBeenCalledWith('kb-3'));
    });

    it('opens a joined KB when the card is clicked', async () => {
        const onOpenKb = vi.fn();
        renderPanel(vi.fn(), onOpenKb);
        await userEvent.click((await screen.findByText('Rechtsfragen')).closest('[data-testid="catalog-entry"]')!);
        expect(onOpenKb).toHaveBeenCalledWith('kb-2');
    });

    it('shows an unjoined topic as a dialog; joining there opens it', async () => {
        const onJoinTopic = vi.fn().mockResolvedValue('view');
        const onOpenKb = vi.fn();
        renderPanel(onJoinTopic, onOpenKb);
        await userEvent.click((await screen.findByText('IT-Handbuch')).closest('[data-testid="catalog-entry"]')!);
        const dialog = await screen.findByRole('dialog');
        expect(onOpenKb).not.toHaveBeenCalled();
        expect(within(dialog).queryByText('topicNMembers')).not.toBeInTheDocument();
        expect(within(dialog).getByText('topicCreatedBy').nextSibling).toHaveTextContent('Ada Lovelace');
        // Three names, then the rest as a count.
        expect(within(dialog).getByText('topicAdministeredBy').nextSibling).toHaveTextContent('Ada Lovelace, B, C topicMoreAdmins');

        await userEvent.click(within(dialog).getByRole('button', { name: 'joinTopic' }));
        expect(onJoinTopic).toHaveBeenCalledWith('kb-1');
        await waitFor(() => expect(onOpenKb).toHaveBeenCalledWith('kb-1'));
    });

    it('closes the dialog of an unjoined topic without joining', async () => {
        const onJoinTopic = vi.fn();
        const onOpenKb = vi.fn();
        renderPanel(onJoinTopic, onOpenKb);
        await userEvent.click(await screen.findByRole('button', { name: 'openKb: IT-Handbuch' }));
        await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'cancel' }));
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
        expect(onJoinTopic).not.toHaveBeenCalled();
        expect(onOpenKb).not.toHaveBeenCalled();
    });

    // The taxonomy used to be fetched from /api/admin/kb-categories, which
    // answers 403 for a non-admin — so the filter was invisible to exactly
    // the users the catalog exists for.
    it('reads the categories from the authentication-only endpoint', async () => {
        renderPanel();
        await waitFor(() => {
            expect(mockedAxios.get).toHaveBeenCalledWith(expect.stringContaining('/api/kb-categories'));
        });
        expect(mockedAxios.get).not.toHaveBeenCalledWith(expect.stringContaining('/api/admin/'));
    });

    // The system categories moved into the page's chip row (developer,
    // 30.10.2026): the panel draws no tab strip of its own, and a system
    // category's chip filters on the server as the tab did.
    it('draws no category tabs of its own', async () => {
        renderPanel();
        await screen.findAllByTestId('catalog-entry');
        expect(screen.queryAllByRole('tab')).toHaveLength(0);
    });

    it('asks the server for a system category chosen in the chip row', async () => {
        render(
            <KbSearchProvider value={providedSearch('')}>
                <KbCatalogPanel onJoinTopic={vi.fn()} onOpenKb={vi.fn()} topicFilter="c1" />
            </KbSearchProvider>,
        );
        await waitFor(() => {
            expect(mockedAxios.get).toHaveBeenCalledWith(expect.stringContaining('category=c1'), expect.any(Object));
        });
    });
});

// A deployment can hold far more public KBs than fit above the fold; the
// panel sits between the Favoriten section and the two below it, so an
// unbounded grid buries them.
describe('KbCatalogPanel result fold', () => {
    function entries(n: number) {
        return Array.from({ length: n }, (_, i) => ({
            id: `kb-${i}`, name: `KB ${i}`, description: null, joined: false, myRole: null, isFavorite: false, categoryIds: [],
        }));
    }

    function mockEntries(n: number) {
        mockedAxios.get.mockImplementation((url: string) =>
            Promise.resolve({ data: url.includes('/api/kb-categories') ? [] : entries(n) }));
    }

    beforeEach(() => { vi.resetAllMocks(); });

    it('shows only the first eight and offers the rest behind a button', async () => {
        mockEntries(11);
        renderPanel();

        expect(await screen.findByText('KB 0')).toBeInTheDocument();
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(8);
        expect(screen.queryByText('KB 8')).not.toBeInTheDocument();

        // The button names the number actually hidden, not a page size.
        await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(11);
        expect(screen.getByText('KB 10')).toBeInTheDocument();
    });

    it('offers no expand button when everything already fits', async () => {
        mockEntries(8);
        renderPanel();

        expect(await screen.findByText('KB 0')).toBeInTheDocument();
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(8);
        expect(screen.queryByRole('button', { name: /^catalogShowMore\b/ })).not.toBeInTheDocument();
    });

    // Ohne das Zuruecksetzen bliebe jede spaetere Ergebnisliste aufgeklappt,
    // weil `expanded` sonst ueber den Filterwechsel hinweg haengen bliebe.
    //
    // KI-787 changed WHO changes the query (the chrome's field, through the
    // context) but not this requirement — and it is the one the move could
    // have dropped silently, because the reset used to hang off a setter this
    // component no longer has. ORACLE: the number of rendered cards, read off
    // the DOM. It is 8 again only if the fold really re-closed; a component
    // that kept `expanded` would render all 11 and nothing else would notice.
    it('folds the list again when the search changes', async () => {
        mockEntries(11);
        const panel = renderPanel();

        await userEvent.click(await screen.findByRole('button', { name: /^catalogShowMore\b/ }));
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(11);

        panel.setQuery('KB');
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(8));
    });

    // The counterpart: the fold must survive a render that does NOT change the
    // filter, or „show more" would undo itself on the next unrelated update.
    // This is the failure mode the derived `expandedFor` could have introduced
    // and the boolean it replaced could not.
    it('keeps the list unfolded across a re-render with the same query', async () => {
        mockEntries(11);
        const panel = renderPanel();

        await userEvent.click(await screen.findByRole('button', { name: /^catalogShowMore\b/ }));
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(11);

        panel.setQuery('');
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(11));
    });

    // The panel renders no search field of its own since KI-787 — the whole
    // point of the card is that there is exactly one in the app, and it is in
    // the chrome. ORACLE: the accessible name the chrome's field carries; if
    // the panel still had one, this query would find it.
    it('renders no search field of its own', async () => {
        mockEntries(1);
        renderPanel();

        await screen.findByText('KB 0');
        expect(screen.queryByLabelText('catalogSearchPlaceholder')).toBeNull();
        expect(screen.queryByRole('textbox')).toBeNull();
    });
});

/* A deployment with many public topics: the catalog pages on the server and
 * renders in bounded steps (CLAUDE.md § frontend performance).
 *
 * Oracles: the server's paging contract (limit/offset, X-Total-Count) for the
 * requests and the card counts; and, for the memoised cards, the number of
 * times a card's date line is formatted — it changes only for cards that
 * mount, never when a dialog opens or the next page arrives. */
describe('KbCatalogPanel long list', () => {
    const TOTAL = 200;
    const all = Array.from({ length: TOTAL }, (_, i) => ({
        id: `kb-${String(i).padStart(3, '0')}`, name: `Thema ${String(i).padStart(3, '0')}`, description: null,
        joined: false, myRole: null, isFavorite: false, categoryIds: [], lastIngestedAt: '2026-11-01T10:00:00Z',
    }));

    beforeEach(() => {
        vi.resetAllMocks();
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            const params = new URL(url, 'http://x').searchParams;
            const offset = Number(params.get('offset') ?? 0);
            const limit = Number(params.get('limit') ?? 200);
            return Promise.resolve({ data: all.slice(offset, offset + limit), headers: { 'x-total-count': String(TOTAL) } });
        });
    });

    const catalogRequests = () => mockedAxios.get.mock.calls.map(c => String(c[0])).filter(u => u.includes('/api/kb/catalog'));

    it('pages through 200 topics in bounded steps', async () => {
        renderPanel();
        await screen.findByText('Thema 000');
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(8);
        expect(catalogRequests()).toHaveLength(1);

        const counts: number[] = [];
        while (screen.queryByRole('button', { name: /^catalogShowMore\b/ })) {
            await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
            await waitFor(() => expect(screen.getAllByTestId('catalog-entry').length).toBeGreaterThan(counts.at(-1) ?? 8));
            counts.push(screen.getAllByTestId('catalog-entry').length);
        }
        expect(counts).toEqual([32, 56, 80, 104, 128, 152, 176, 200]);
        expect(screen.getByText('Thema 199')).toBeInTheDocument();
        // One request per server page of 48, each continuing where the last ended.
        expect(catalogRequests().map(u => new URL(u, 'http://x').searchParams.get('offset') ?? '0')).toEqual(['0', '48', '96', '144', '192']);
        expect(screen.getByRole('button', { name: 'catalogShowLess' })).toBeInTheDocument();
    });

    it('re-renders no card when a dialog opens or the next page arrives', async () => {
        const dates = await import('../../utils/dates');
        const formatted = vi.spyOn(dates, 'formatRelativeCoarse');
        renderPanel();
        await screen.findByText('Thema 000');
        await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(32));

        const before = formatted.mock.calls.length;
        await userEvent.click(screen.getByText('Thema 005').closest('[data-testid="catalog-entry"]')!);
        expect(await screen.findByRole('dialog')).toBeInTheDocument();
        expect(formatted.mock.calls.length - before).toBe(0);

        await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'cancel' }));
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
        const beforePage = formatted.mock.calls.length;
        await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(56));
        // Only the 24 new cards render.
        expect(formatted.mock.calls.length - beforePage).toBe(24);
    });

    /* Oracle: the server contract (API.md GET /kb/catalog) — X-Total-Count
     * is absent on a page past the end, and the list can shrink between two
     * pages. An empty page ends the paging even though the earlier total
     * promised more, and the button goes once everything fetched shows. */
    it('stops at an empty page although the total promised more', async () => {
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            const params = new URL(url, 'http://x').searchParams;
            const offset = Number(params.get('offset') ?? 0);
            const rows = all.slice(0, 50).slice(offset, offset + Number(params.get('limit')));
            // A stale total of 60 while rows remain, no header on an empty page.
            return Promise.resolve({ data: rows, headers: rows.length ? { 'x-total-count': '60' } : {} });
        });
        renderPanel();
        await screen.findByText('Thema 000');
        for (let clicks = 0; screen.queryByRole('button', { name: /^catalogShowMore\b/ }); clicks++) {
            expect(clicks).toBeLessThan(5);
            await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
            await waitFor(() => expect(document.querySelector('[aria-busy="true"]')).toBeNull());
        }
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(50);
        expect(catalogRequests().map(u => new URL(u, 'http://x').searchParams.get('offset') ?? '0')).toEqual(['0', '48', '50']);
    });

    /* Oracle: offset = rows the server sent. A row that repeats on the next
     * page (the list shifted) is shown once, and the following page still
     * starts after everything the server sent, not at the deduplicated
     * count (which would ask for the same rows again). */
    it('continues after a repeated row at the server offset', async () => {
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            const params = new URL(url, 'http://x').searchParams;
            const offset = Number(params.get('offset') ?? 0);
            const limit = Number(params.get('limit'));
            // Every later page starts one row early: its first row repeats.
            const start = offset === 0 ? 0 : offset - 1;
            return Promise.resolve({ data: all.slice(start, start + limit), headers: { 'x-total-count': String(TOTAL) } });
        });
        renderPanel();
        await screen.findByText('Thema 000');
        for (let i = 0; i < 4; i++) {
            await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
            await waitFor(() => expect(document.querySelector('[aria-busy="true"]')).toBeNull());
        }
        expect(catalogRequests().map(u => new URL(u, 'http://x').searchParams.get('offset') ?? '0')).toEqual(['0', '48', '96']);
        const ids = screen.getAllByTestId('catalog-entry').map(e => e.textContent);
        expect(new Set(ids).size).toBe(ids.length);
    });

    /* Oracle: the server's total (50) counts rows it sends, not unique
     * topics. Its last page repeats a row, so 49 topics exist; once that page
     * is in, everything loaded shows and the button goes. */
    it('drops „Show more" after an overlapping last page', async () => {
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            const params = new URL(url, 'http://x').searchParams;
            const offset = Number(params.get('offset') ?? 0);
            const start = offset === 0 ? 0 : offset - 1;
            return Promise.resolve({ data: all.slice(0, 49).slice(start, start + Number(params.get('limit'))), headers: { 'x-total-count': '50' } });
        });
        renderPanel();
        await screen.findByText('Thema 000');
        for (let clicks = 0; screen.queryByRole('button', { name: /^catalogShowMore\b/ }); clicks++) {
            expect(clicks).toBeLessThan(5);
            await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
            await waitFor(() => expect(document.querySelector('[aria-busy="true"]')).toBeNull());
        }
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(49);
        expect(catalogRequests().map(u => new URL(u, 'http://x').searchParams.get('offset') ?? '0')).toEqual(['0', '48']);
    });

    /* Oracle: a failed page changes nothing but the error toast — the next
     * click asks for the same offset again and the later topics arrive. */
    it('retries a failed page on the next click', async () => {
        let failNext = true;
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            const params = new URL(url, 'http://x').searchParams;
            const offset = Number(params.get('offset') ?? 0);
            if (offset === 48 && failNext) {
                failNext = false;
                return Promise.reject(new Error('network down'));
            }
            return Promise.resolve({ data: all.slice(offset, offset + Number(params.get('limit'))), headers: { 'x-total-count': String(TOTAL) } });
        });
        renderPanel();
        await screen.findByText('Thema 000');
        await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(32));

        await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
        await waitFor(() => expect(toastMock.error).toHaveBeenCalledTimes(1));
        await waitFor(() => expect(document.querySelector('[aria-busy="true"]')).toBeNull());
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(32);

        await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(56));
        expect(screen.getByText('Thema 055')).toBeInTheDocument();
        expect(catalogRequests().map(u => new URL(u, 'http://x').searchParams.get('offset') ?? '0')).toEqual(['0', '48', '48']);
    });
    /* Oracle: X-Total-Count (60) minus the cards shown — the label names
     * what one click adds, never more than is left. */
    it('names the cards one click adds, capped by the total', async () => {
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            const params = new URL(url, 'http://x').searchParams;
            const offset = Number(params.get('offset') ?? 0);
            return Promise.resolve({ data: all.slice(0, 60).slice(offset, offset + Number(params.get('limit'))), headers: { 'x-total-count': '60' } });
        });
        renderPanel();
        await screen.findByText('Thema 000');
        expect(screen.getByRole('button', { name: /^catalogShowMore\b/ })).toHaveTextContent('catalogShowMore 24');
        await userEvent.click(screen.getByRole('button', { name: /^catalogShowMore\b/ }));
        await userEvent.click(await screen.findByRole('button', { name: 'catalogShowMore 24' }));
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(56));
        expect(screen.getByRole('button', { name: /^catalogShowMore\b/ })).toHaveTextContent('catalogShowMore 4');
    });

    /* Oracle: a chip of the caller's own categories filters the loaded
     * entries, so the server's total says nothing about them: the label names
     * no count, and a click fetches the next page as soon as the filtered
     * cards run out — not only once all loaded rows show. */
    it('pages on the filtered count under a client-side chip', async () => {
        const tagged = all.map((e, i) => ({ ...e, categoryIds: i % 4 === 0 ? ['mine'] : [] }));
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            const params = new URL(url, 'http://x').searchParams;
            const offset = Number(params.get('offset') ?? 0);
            return Promise.resolve({ data: tagged.slice(offset, offset + Number(params.get('limit'))), headers: { 'x-total-count': String(TOTAL) } });
        });
        renderPanel(vi.fn(), vi.fn(), '', 'mine');
        await screen.findByText('Thema 000');
        // 12 of the first 48 rows carry the chip.
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(8);
        await userEvent.click(screen.getByRole('button', { name: 'catalogShowMoreOpen' }));
        await waitFor(() => expect(screen.getAllByTestId('catalog-entry')).toHaveLength(24));
        expect(catalogRequests().map(u => new URL(u, 'http://x').searchParams.get('offset') ?? '0')).toEqual(['0', '48']);
    });

    /* Oracle: a failed first page is an error with a retry, not the empty
     * shelf („Keine weiteren Themen") that says the catalog has nothing. */
    it('offers a retry when the first page fails', async () => {
        let fail = true;
        mockedAxios.get.mockImplementation((url: string) => {
            if (url.includes('/api/kb-categories')) return Promise.resolve({ data: [] });
            if (fail) return Promise.reject(new Error('network down'));
            return Promise.resolve({ data: all.slice(0, 3), headers: { 'x-total-count': '3' } });
        });
        renderPanel();
        expect(await screen.findByText('topicsLoadFailedTitle')).toBeInTheDocument();
        expect(screen.queryByText('catalogEmptyTitle')).toBeNull();

        fail = false;
        await userEvent.click(screen.getByRole('button', { name: 'topicsLoadRetry' }));
        expect(await screen.findByText('Thema 002')).toBeInTheDocument();
        expect(screen.queryByText('topicsLoadFailedTitle')).toBeNull();
    });
});
