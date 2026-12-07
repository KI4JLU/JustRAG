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
const tMock = (k: string) => k;
const themeMock = { t: tMock };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));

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

    it('filters to joined topics regardless of the favorite flag', async () => {
        renderPanel(vi.fn(), vi.fn(), '', 'joined');
        expect(await screen.findByText('Rechtsfragen')).toBeVisible();
        expect(screen.queryByText('IT-Handbuch')).toBeNull();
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
        expect(within(dialog).getByText('topicNMembers')).toBeInTheDocument();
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
        await userEvent.click(screen.getByRole('button', { name: 'catalogShowMore' }));
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(11);
        expect(screen.getByText('KB 10')).toBeInTheDocument();
    });

    it('offers no expand button when everything already fits', async () => {
        mockEntries(8);
        renderPanel();

        expect(await screen.findByText('KB 0')).toBeInTheDocument();
        expect(screen.getAllByTestId('catalog-entry')).toHaveLength(8);
        expect(screen.queryByRole('button', { name: 'catalogShowMore' })).not.toBeInTheDocument();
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

        await userEvent.click(await screen.findByRole('button', { name: 'catalogShowMore' }));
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

        await userEvent.click(await screen.findByRole('button', { name: 'catalogShowMore' }));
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
