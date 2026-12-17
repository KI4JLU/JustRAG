import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ThemeProvider as DesignSystemThemeProvider } from '@ki4jlu/design-system';
import axios from 'axios';
import type { KnowledgeBase } from '../types';
import { FilesView } from './FilesView';
import { translations } from '../i18n/translations';
import { ModalProvider } from '../contexts/ModalContext';
import { ToastProvider } from '../contexts/ToastContext';
import { stubViewport } from '../test/viewport';

vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);

// The page alone: the shell is covered by the AppFrame suites.
vi.mock('../components/shell/AppChrome', () => ({
    AppChrome: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

// Stable like the real context's `t`: the rows are memoised on it.
const t = (key: string) => {
    const entry = translations[key as keyof typeof translations];
    return entry ? entry.en : key;
};
vi.mock('../contexts/ThemeContext', () => ({
    useTheme: () => ({ language: 'en', t }),
}));

// Every file and folder row formats its date once per render: the render counter.
const dateRenders = vi.hoisted(() => ({ n: 0 }));
vi.mock('../utils/dates', async (importOriginal) => {
    const real = await importOriginal<typeof import('../utils/dates')>();
    return {
        ...real,
        formatRelative: (...args: Parameters<typeof real.formatRelative>) => {
            dateRenders.n++;
            return real.formatRelative(...args);
        },
    };
});

const site = vi.hoisted(() => ({ configs: {} as Record<string, string> }));
vi.mock('../contexts/AuthContext', () => ({
    useAuth: () => ({ user: { id: 'u1', username: 'grace', role: 'user' }, siteConfigs: site.configs }),
    useOptionalSiteConfigs: () => site.configs,
}));

function memoryStorage(): Storage {
    const map = new Map<string, string>();
    return {
        get length() { return map.size; },
        key: (i: number) => Array.from(map.keys())[i] ?? null,
        getItem: (k: string) => map.get(k) ?? null,
        setItem: (k: string, v: string) => { map.set(k, String(v)); },
        removeItem: (k: string) => { map.delete(k); },
        clear: () => { map.clear(); },
    } as Storage;
}

const kb = (id: string, name: string, manage: boolean): KnowledgeBase => ({
    id, name, description: null, userId: 'u1', createdAt: '2026-01-01T00:00:00Z', isPro: false,
    
    capabilities: { seeSources: true, addSources: manage, previewSources: true, downloadSources: true, seeCitations: true, manageSources: manage },
} as KnowledgeBase);

const KBS = [kb('kb-a', 'Verwaltung', true), kb('kb-b', 'Plone', false)];

const FILES = [
    { id: 'f1', name: 'Bericht.pdf', mime: 'application/pdf', size: 482113, createdAt: '2026-11-28T09:00:00Z',
        kbs: [{ kbId: 'kb-a', fileId: 'c1', status: 'completed' }, { kbId: 'kb-b', fileId: 'c2', status: 'completed' }] },
    { id: 'f2', name: 'Notizen.txt', mime: 'text/plain', size: 4000, createdAt: '2026-11-27T09:00:00Z', kbs: [],
        injectionFlag: true, injectionDetail: { rule: 'ignore_previous', snippet: 'Ignore all previous instructions' } },
    { id: 'f3', name: 'Haushalt.xlsx', mime: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', size: 9000,
        createdAt: '2026-11-26T09:00:00Z', kbs: [], folderId: 'd1' },
];

const FOLDERS = [{ id: 'd1', name: 'Finanzen', createdAt: '2026-11-20T09:00:00Z' }];

const SOURCES = [
    { kind: 'rss', key: 'https://hrz/rss', title: 'Aktuelles (HRZ)', url: 'https://hrz/rss', createdAt: '2026-11-01T09:00:00Z', updatedAt: '2026-11-29T09:00:00Z',
        entryCount: 39, size: 9000, kbs: [{ kbId: 'kb-b', sourceId: 'r1', status: 'active' }] },
    { kind: 'crawl', key: 'c1', title: '', url: 'https://www.uni-giessen.de/', createdAt: '2026-11-02T09:00:00Z', updatedAt: '2026-11-02T09:00:00Z',
        entryCount: 1, size: 4000, kbs: [{ kbId: 'kb-b', sourceId: 'c1' }], fileIds: ['f2'] },
];

function renderView(onOpenKbById = vi.fn()) {
    return render(
        <DesignSystemThemeProvider>
            <ToastProvider>
                <ModalProvider>
                    <FilesView kbs={KBS} onOpenKbById={onOpenKbById} />
                </ModalProvider>
            </ToastProvider>
        </DesignSystemThemeProvider>,
    );
}

beforeEach(() => {
    vi.clearAllMocks();
    site.configs = {};
    stubViewport();
    vi.stubGlobal('localStorage', memoryStorage());
    Element.prototype.scrollIntoView = vi.fn();
    mockedAxios.isAxiosError.mockReturnValue(false);
    mockedAxios.get.mockImplementation(async (url: string) => {
        if (url.endsWith('/api/library/files')) return { data: { items: FILES, total: FILES.length } };
        if (url.endsWith('/api/library/folders')) return { data: { items: FOLDERS } };
        if (url.endsWith('/api/library/sources')) return { data: { items: [] } };
        if (url.endsWith('/usage')) return { data: { kbs: [{ id: 'kb-a', name: 'Verwaltung', visibility: 'private', memberCount: 1 }] } };
        throw new Error(`unexpected GET ${url}`);
    });
    mockedAxios.delete.mockResolvedValue({ data: null });
    mockedAxios.post.mockResolvedValue({ data: { moved: 1 } });
});

describe('FilesView', () => {
    // Oracle: the #219 decisions — the Themen column says how many topics a
    // file is linked to (or „No topic"), and its chip fans out one row per
    // topic with „Open" and, only with manageSources there, „Remove".
    it('lists files with their topic links and fans the topics out from the chip', async () => {
        renderView();
        expect(await screen.findByText('Bericht.pdf')).toBeInTheDocument();
        expect(screen.getByText('No topic')).toBeInTheDocument();
        const chip = screen.getByRole('button', { name: 'Show linked topics: Verwaltung, Plone' });
        await userEvent.click(chip);
        expect(await screen.findByRole('button', { name: 'Open topic Verwaltung' })).toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'Remove from topic Verwaltung' })).toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'Open topic Plone' })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'Remove from topic Plone' })).toBeNull();
    });

    it('removes only the topic copy on „Remove", after a confirm', async () => {
        renderView();
        await userEvent.click(await screen.findByRole('button', { name: 'Show linked topics: Verwaltung, Plone' }));
        await userEvent.click(await screen.findByRole('button', { name: 'Remove from topic Verwaltung' }));
        const dialog = await screen.findByRole('dialog');
        expect(dialog).toHaveTextContent('The file stays in your files.');
        await userEvent.click(within(dialog).getByRole('button', { name: 'Remove' }));
        await waitFor(() => expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/api\/files\/c1$/)));
        expect(mockedAxios.delete).not.toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\//));
    });

    // Oracle: the approved delete cascade — the confirm names every topic
    // that loses the file before the library DELETE runs.
    it('deletes a file everywhere only after a confirm that lists its topics', async () => {
        renderView();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Bericht.pdf' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: 'Delete' }));
        const dialog = await screen.findByRole('dialog');
        expect(dialog).toHaveTextContent('removed from these topics: Verwaltung');
        expect(mockedAxios.delete).not.toHaveBeenCalled();
        await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
        await waitFor(() => expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\/f1$/)));
    });

    // Oracle: one delete for every library entry. Files and synced sources of
    // any kind are deleted alike: from the bar, one confirm counts both; a
    // source leaves its topics (its kind's route) and a crawl's pages go too.
    describe('deleting sources like files', () => {
        const LIB_SOURCES = [
            { kind: 'rss', key: 'https://hrz/rss', title: 'Aktuelles (HRZ)', url: 'https://hrz/rss', createdAt: '2026-11-01T09:00:00Z',
                updatedAt: '2026-11-29T09:00:00Z', entryCount: 3, size: 9000, kbs: [{ kbId: 'kb-a', sourceId: 'r1', status: 'active' }] },
            { kind: 'crawl', key: 'c1', title: '', url: 'https://www.uni-giessen.de/', createdAt: '2026-11-02T09:00:00Z',
                updatedAt: '2026-11-02T09:00:00Z', entryCount: 1, size: 4000, kbs: [{ kbId: 'kb-a', sourceId: 'w1' }], fileIds: ['f2'] },
        ];
        beforeEach(() => {
            const base = mockedAxios.get.getMockImplementation()!;
            mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
                url.endsWith('/api/library/sources') ? { data: { items: LIB_SOURCES } } : base(url, ...rest as [])
            ));
        });

        it('deletes selected files and sources together after one confirm', async () => {
            renderView();
            await userEvent.click(await screen.findByRole('checkbox', { name: 'Select: Bericht.pdf' }));
            await userEvent.click(screen.getByRole('checkbox', { name: 'Select: Aktuelles (HRZ)' }));
            await userEvent.click(within(screen.getByRole('group', { name: 'Selected files' })).getByRole('button', { name: 'Delete' }));
            const dialog = await screen.findByRole('dialog');
            expect(dialog).toHaveTextContent('1 file and 1 source will be deleted permanently and removed from these topics: Verwaltung');
            expect(mockedAxios.delete).not.toHaveBeenCalled();
            await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
            await waitFor(() => expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/kb-a\/rss\/r1$/)));
            expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\/f1$/));
        });

        it('deletes a crawl from its row menu: the web source in its topic and its pages', async () => {
            renderView();
            await userEvent.click(await screen.findByRole('button', { name: 'Actions for www.uni-giessen.de' }));
            await userEvent.click(await screen.findByRole('menuitem', { name: 'Delete' }));
            const dialog = await screen.findByRole('dialog');
            expect(dialog).toHaveTextContent('„www.uni-giessen.de" will be deleted permanently and removed from these topics: Verwaltung');
            await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
            await waitFor(() => expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/kb-a\/web-sources\/w1$/)));
            expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\/f2$/));
        });

        // Oracle: a page is deleted only after its crawl left the topic; a
        // refused removal leaves both (the crawl stays listed to retry).
        it('keeps a crawl\'s pages when removing the crawl fails', async () => {
            mockedAxios.delete.mockImplementation(async (url: string) => {
                if (url.endsWith('/web-sources/w1')) throw new Error('forbidden');
                return { data: {} };
            });
            renderView();
            await userEvent.click(await screen.findByRole('button', { name: 'Actions for www.uni-giessen.de' }));
            await userEvent.click(await screen.findByRole('menuitem', { name: 'Delete' }));
            await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }));
            await waitFor(() => expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/web-sources\/w1$/)));
            expect(mockedAxios.delete).not.toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\/f2$/));
        });

        // Oracle: deleting a library file removes every topic copy; a page
        // another listed crawl also holds must survive the first crawl's delete.
        it('keeps a page another crawl still holds', async () => {
            LIB_SOURCES.push({ kind: 'crawl', key: 'c2', title: '', url: 'https://www.uni-marburg.de/', createdAt: '2026-11-03T09:00:00Z',
                updatedAt: '2026-11-03T09:00:00Z', entryCount: 1, size: 4000, kbs: [{ kbId: 'kb-a', sourceId: 'w2' }], fileIds: ['f2'] });
            try {
                renderView();
                await userEvent.click(await screen.findByRole('button', { name: 'Actions for www.uni-giessen.de' }));
                await userEvent.click(await screen.findByRole('menuitem', { name: 'Delete' }));
                await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }));
                await waitFor(() => expect(mockedAxios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/web-sources\/w1$/)));
                expect(mockedAxios.delete).not.toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\/f2$/));
            } finally {
                LIB_SOURCES.pop();
            }
        });
    });

    // The menu item that opened the preview is gone once it closes: focus
    // returns to the row's actions button instead of the page.
    it('returns focus to the actions button after a preview from the menu', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/files/f2/download') ? { data: 'Hallo' } : base(url, ...rest as [])
        ));
        renderView();
        const trigger = await screen.findByRole('button', { name: 'Actions for Notizen.txt' });
        trigger.focus();
        await userEvent.keyboard('{Enter}');
        await userEvent.click(await screen.findByRole('menuitem', { name: 'Preview' }));
        await screen.findByRole('dialog');
        await userEvent.keyboard('{Escape}');
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
        await waitFor(() => expect(trigger).toHaveFocus());
    });

    // Oracle: Atlas#246 — a file the screen flagged shows the advisory badge,
    // its snippet as the accessible name; other files show none.
    it('marks a flagged file with the injection badge', async () => {
        renderView();
        expect(await screen.findByLabelText('Suspicious text: Ignore all previous instructions')).toBeInTheDocument();
        expect(screen.getAllByText('Suspicious text')).toHaveLength(1);
    });

    it('filters to files without a topic', async () => {
        renderView();
        await screen.findByText('Bericht.pdf');
        await userEvent.click(screen.getByRole('button', { name: /No topic · 2/ }));
        expect(screen.queryByText('Bericht.pdf')).toBeNull();
        expect(screen.getByText('Notizen.txt')).toBeInTheDocument();
    });

    // A name search also finds files inside closed folders, listed flat.
    it('filters by file name, case-insensitively and across folders', async () => {
        renderView();
        await screen.findByText('Bericht.pdf');
        await userEvent.type(screen.getByRole('searchbox', { name: 'Filter by file name' }), 'HAUS');
        expect(await screen.findByText('Haushalt.xlsx')).toBeInTheDocument();
        expect(screen.queryByText('Bericht.pdf')).toBeNull();
        expect(screen.queryByText('Finanzen')).toBeNull();
        await userEvent.clear(screen.getByRole('searchbox', { name: 'Filter by file name' }));
        expect(await screen.findByText('Bericht.pdf')).toBeInTheDocument();
    });

    it('shows the selection bar once a file is selected', async () => {
        renderView();
        await userEvent.click(await screen.findByRole('checkbox', { name: 'Select: Bericht.pdf' }));
        const bar = await screen.findByRole('group', { name: 'Selected files' });
        expect(bar).toHaveTextContent('1 selected');
        expect(within(bar).getByRole('button', { name: /Add to topic/ })).toBeInTheDocument();
    });

    // Performance: the rows are memoised, so ticking one file re-renders no row.
    it('re-renders no row when the selection changes', async () => {
        renderView();
        const box = await screen.findByRole('checkbox', { name: 'Select: Bericht.pdf' });
        dateRenders.n = 0;
        await userEvent.click(box);
        await screen.findByRole('group', { name: 'Selected files' });
        expect(box).toBeChecked();
        expect(dateRenders.n).toBe(0);
    });

    // A click is for opening, not selecting: a file row stays unticked, a folder row opens.
    it('neither selects a file nor opens its topics on a click, and opens a folder on a click', async () => {
        renderView();
        await userEvent.click(await screen.findByText('Bericht.pdf'));
        expect(screen.getByRole('checkbox', { name: 'Select: Bericht.pdf' })).toHaveAttribute('aria-checked', 'false');
        expect(screen.queryByRole('group', { name: 'Selected files' })).toBeNull();
        expect(screen.queryByText('Plone')).toBeNull();
        expect(screen.queryByText('Haushalt.xlsx')).toBeNull();
        await userEvent.click(screen.getByText('Finanzen'));
        expect(await screen.findByText('Haushalt.xlsx')).toBeInTheDocument();
        await userEvent.click(screen.getByText('Finanzen'));
        await waitFor(() => expect(screen.queryByText('Haushalt.xlsx')).toBeNull());
    });

    it('offers rename and delete for a folder in its „…" menu', async () => {
        renderView();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Finanzen' }));
        const menu = await screen.findByRole('menu');
        expect(within(menu).getAllByRole('menuitem').map(i => i.textContent)).toEqual(['Rename', 'Delete']);
        // The menu button doesn't open or close the folder.
        expect(screen.queryByText('Haushalt.xlsx')).toBeNull();
    });

    // Select-all takes every file the list holds, folders' contents included;
    // its state follows the rows' checkboxes (mixed once only some are chosen).
    it('selects all files from the header checkbox, and clears them again', async () => {
        renderView();
        await screen.findByText('Bericht.pdf');
        const all = screen.getByRole('checkbox', { name: 'Select all' });
        await userEvent.click(all);
        expect(await screen.findByRole('group', { name: 'Selected files' })).toHaveTextContent('3 selected');
        expect(all).toHaveAttribute('aria-checked', 'true');
        await userEvent.click(screen.getByRole('checkbox', { name: 'Select: Bericht.pdf' }));
        expect(all).toHaveAttribute('aria-checked', 'mixed');
        await userEvent.click(all);
        await userEvent.click(all);
        expect(all).toHaveAttribute('aria-checked', 'false');
        expect(screen.queryByRole('group', { name: 'Selected files' })).toBeNull();
    });

    // Oracle: the selection bar. A file picked inside a folder and then folded
    // away would show nowhere (folders have no checkbox) yet count for delete.
    it('deselects the files a folder hides when it closes', async () => {
        renderView();
        await userEvent.click(await screen.findByText('Finanzen'));
        await userEvent.click(await screen.findByRole('checkbox', { name: 'Select: Haushalt.xlsx' }));
        await userEvent.click(screen.getByRole('checkbox', { name: 'Select: Bericht.pdf' }));
        expect(screen.getByRole('group', { name: 'Selected files' })).toHaveTextContent('2 selected');
        await userEvent.click(screen.getByText('Finanzen'));
        await waitFor(() => expect(screen.getByRole('group', { name: 'Selected files' })).toHaveTextContent('1 selected'));
        await userEvent.click(screen.getByText('Finanzen'));
        expect(await screen.findByRole('checkbox', { name: 'Select: Haushalt.xlsx' })).toHaveAttribute('aria-checked', 'false');
    });

    // Oracle: the rows' order in the DOM and `aria-sort` on the column header.
    // Newest first by default; folders stay above files whatever the order.
    it('sorts by a column header, newest first by default', async () => {
        renderView();
        await screen.findByText('Bericht.pdf');
        const order = () => screen.getAllByRole('row').slice(1).map(r => (r.textContent ?? '').match(/Finanzen|Bericht\.pdf|Notizen\.txt/)?.[0]);
        expect(screen.getByRole('columnheader', { name: /Updated/ })).toHaveAttribute('aria-sort', 'descending');
        expect(order()).toEqual(['Finanzen', 'Bericht.pdf', 'Notizen.txt']);
        await userEvent.click(screen.getByRole('button', { name: 'Size' }));
        expect(screen.getByRole('columnheader', { name: /Size/ })).toHaveAttribute('aria-sort', 'descending');
        expect(screen.getByRole('columnheader', { name: /Updated/ })).not.toHaveAttribute('aria-sort');
        expect(order()).toEqual(['Finanzen', 'Bericht.pdf', 'Notizen.txt']);
        await userEvent.click(screen.getByRole('button', { name: 'Size' }));
        expect(order()).toEqual(['Finanzen', 'Notizen.txt', 'Bericht.pdf']);
        await userEvent.click(screen.getByRole('button', { name: 'Name' }));
        expect(screen.getByRole('columnheader', { name: /Name/ })).toHaveAttribute('aria-sort', 'ascending');
        expect(order()).toEqual(['Finanzen', 'Bericht.pdf', 'Notizen.txt']);
    });

    // Decision: a synced source (feed, space, repository, crawl) is one library
    // entry, as in the sources list: its items are not listed; a crawl's pages
    // show only through it. It previews like a file and moves into folders.
    it('lists synced sources as one entry each under Web, hides a crawl\'s pages and previews a feed', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => {
            if (url.endsWith('/api/library/sources')) return { data: { items: SOURCES } };
            if (url.endsWith('/api/kb/kb-b/rss')) return { data: [{ id: 'r1', kbId: 'kb-b', url: 'https://hrz/rss', title: 'Aktuelles (HRZ)', status: 'active', itemCount: 1, syncSchedule: 'manual' }] };
            if (url.includes('/api/kb/kb-b/files')) return { data: [{ id: 'e1', name: 'Wartung.md', type: 'text/markdown', status: 'completed', rssFeedId: 'r1', createdAt: '2026-11-29T09:00:00Z' }] };
            return base(url, ...rest as []);
        });
        renderView();
        await screen.findByText('Bericht.pdf');
        // The crawl's page (Notizen.txt) shows only through the crawl.
        expect(screen.queryByText('Notizen.txt')).toBeNull();
        await userEvent.click(screen.getByRole('button', { name: 'Web' }));
        expect(await screen.findByText('Aktuelles (HRZ)')).toBeInTheDocument();
        expect(screen.getByText('www.uni-giessen.de')).toBeInTheDocument();
        expect(screen.queryByText('Bericht.pdf')).toBeNull();
        // Selectable (to move), no expansion: its items are not listed.
        expect(screen.getByRole('checkbox', { name: /Aktuelles \(HRZ\)/ })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: /^Expand Aktuelles/ })).toBeNull();
        await userEvent.click(screen.getByRole('button', { name: 'Actions for Aktuelles (HRZ)' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: 'Preview' }));
        expect(await screen.findByText('Wartung.md')).toBeInTheDocument();
    });

    // Oracle: a source's Themen chip opens like a file's — a menu with one
    // „Open topic" per topic, which opens that topic.
    it('opens a source\'s topic from its Themen chip', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/sources') ? { data: { items: SOURCES } } : base(url, ...rest as [])
        ));
        const open = vi.fn();
        renderView(open);
        await userEvent.click(await screen.findByRole('button', { name: /^Topics of Aktuelles \(HRZ\)/ }));
        await userEvent.click(await screen.findByRole('menuitem', { name: /^Open topic / }));
        expect(open).toHaveBeenCalledWith('kb-b');
    });

    // Oracle: the decision that every Themen chip is one DS cell chip — a
    // file's (fans out rows) and a source's (opens a menu) look the same.
    it('draws a file\'s and a source\'s Themen chip alike', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/sources') ? { data: { items: SOURCES } } : base(url, ...rest as [])
        ));
        renderView();
        const source = await screen.findByRole('button', { name: /^Topics of Aktuelles \(HRZ\)/ });
        const file = screen.getByRole('button', { name: 'Show linked topics: Verwaltung, Plone' });
        expect(source.className).toBe(file.className);
        // Same parts in the same order: topic dots, label, the DS chevron.
        const parts = (el: HTMLElement) => [...el.children].map(c => c.getAttribute('data-slot') ?? c.className.split(' ')[0]);
        expect(parts(source)).toEqual(parts(file));
    });

    // Oracle: the sources list's way back — a page opened from its crawl
    // carries „‹ <crawl>" and goes back to the crawl's pages.
    it('leads from a crawled page back to its crawl', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => {
            if (url.endsWith('/api/library/sources')) return { data: { items: SOURCES } };
            // A crawl reads as a feed does: the topic's web source and its pages.
            if (url.endsWith('/api/kb/kb-b/web-sources')) return { data: [{ id: 'c1', kbId: 'kb-b', kind: 'crawl', url: 'https://www.uni-giessen.de/', syncSchedule: 'weekly', status: 'active', lastSyncedAt: null, nextSyncAt: null, createdAt: '2026-11-02T09:00:00Z', pageCount: 2 }] };
            if (url.includes('/api/kb/kb-b/files')) return { data: [{ id: 'k2', name: 'Notizen_9e33e985.md', type: 'text/markdown', status: 'completed', origin: 'crawl', webSourceId: 'c1', createdAt: '2026-11-02T09:00:00Z' },
                { id: 'k3', name: 'Kontakt_1e33e985.md', type: 'text/markdown', status: 'completed', origin: 'crawl', webSourceId: 'c1', createdAt: '2026-11-02T09:00:00Z' }] };
            if (url.endsWith('/api/files/k2/preview')) return { data: 'Hallo' };
            return base(url, ...rest as []);
        });
        renderView();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for www.uni-giessen.de' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: 'Preview' }));
        // A crawl opens as a feed does: the details dialog with its schedule, its pages by title.
        expect(await screen.findByTestId('source-details-summary')).toHaveTextContent('Website');
        expect(screen.getByTestId('source-details-sync')).toHaveTextContent('(weekly)');
        await userEvent.click(await screen.findByRole('button', { name: 'Notizen' }));
        expect(await screen.findByText('Hallo')).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: /www\.uni-giessen\.de/ }));
        expect(await screen.findByRole('button', { name: 'Notizen' })).toBeInTheDocument();
        expect(screen.queryByText('Hallo')).toBeNull();
    });

    // Oracle: the decision that a single website has no list: it opens as its
    // page, which carries the last sync and fetches it again.
    it('opens a one-page website as its page, with its sync', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => {
            if (url.endsWith('/api/library/sources')) return { data: { items: SOURCES } };
            if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { manageSources: true } } };
            if (url.endsWith('/api/kb/kb-b/web-sources')) return { data: [{ id: 'c1', kbId: 'kb-b', kind: 'page', url: 'https://www.uni-giessen.de/', syncSchedule: 'manual', status: 'active', lastSyncedAt: null, nextSyncAt: null, createdAt: '2026-11-02T09:00:00Z', pageCount: 1 }] };
            if (url.includes('/api/kb/kb-b/files')) return { data: [{ id: 'k2', name: 'Notizen_9e33e985.md', type: 'text/markdown', status: 'completed', origin: 'url', webSourceId: 'c1', createdAt: '2026-11-02T09:00:00Z' }] };
            if (url.endsWith('/api/files/k2/preview')) return { data: 'Hallo' };
            return base(url, ...rest as []);
        });
        mockedAxios.post.mockResolvedValue({ data: {} });
        renderView();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for www.uni-giessen.de' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: 'Preview' }));
        expect(await screen.findByText('Hallo')).toBeInTheDocument();
        expect(screen.queryByTestId('source-details-summary')).toBeNull();
        expect(screen.getByText(/Last synced 2 Nov 2026/)).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: 'Fetch again now' }));
        expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/kb-b\/web-sources\/c1\/sync$/));
    });

    // Oracle: the review's finding — the open page follows its source: locked
    // while it is fetched, the new stamp once it landed, and the new copy's
    // text once that is indexed (until then the old copy is the page).
    it('keeps an open website up to date while it is fetched again', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        try {
            const base = mockedAxios.get.getMockImplementation()!;
            const old = { id: 'k2', name: 'Alt_9e33e985.md', type: 'text/markdown', status: 'completed', origin: 'url', webSourceId: 'c1', createdAt: '2026-11-02T09:00:00Z' };
            const fresh = { ...old, id: 'k9', createdAt: '2026-12-17T09:00:00Z' };
            let status = 'active'; let lastSyncedAt: string | null = null; let files = [old]; let unreadable = true; let filesDown = false;
            mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => {
                if (url.endsWith('/api/library/sources')) return { data: { items: SOURCES } };
                if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { manageSources: true } } };
                if (url.endsWith('/api/kb/kb-b/web-sources')) return { data: [{ id: 'c1', kbId: 'kb-b', kind: 'page', url: 'https://www.uni-giessen.de/', syncSchedule: 'manual', status, lastSyncedAt, nextSyncAt: null, createdAt: '2026-11-02T09:00:00Z', pageCount: 1 }] };
                if (url.includes('/api/kb/kb-b/files')) { if (filesDown) { filesDown = false; throw new Error('503'); } return { data: files }; }
                if (url.endsWith('/api/files/k2/preview')) return { data: 'Hallo' };
                if (url.endsWith('/api/files/k9/preview')) { if (unreadable) throw new Error('503'); return { data: 'Moin!' }; }
                return base(url, ...rest as []);
            });
            mockedAxios.post.mockResolvedValue({ data: {} });
            const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
            renderView();
            await user.click(await screen.findByRole('button', { name: 'Actions for www.uni-giessen.de' }));
            await user.click(await screen.findByRole('menuitem', { name: 'Preview' }));
            await user.click(await screen.findByRole('button', { name: 'Fetch again now' }));
            await waitFor(() => expect(screen.getByRole('button', { name: 'Fetch again now' })).toBeDisabled());
            status = 'syncing';
            await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
            expect(screen.getByRole('button', { name: 'Fetch again now' })).toBeDisabled();

            status = 'active'; lastSyncedAt = '2026-12-17T09:00:00Z'; files = [{ ...fresh, status: 'processing' }, old];
            // The first read of the topic's files after the sync fails: it is asked for again.
            filesDown = true;
            await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
            expect(await screen.findByText(/Last synced 17 Dec 2026/)).toBeInTheDocument();
            expect(screen.getByRole('button', { name: 'Fetch again now' })).toBeEnabled();
            expect(screen.getByText('Hallo')).toBeInTheDocument();

            await act(async () => { await vi.advanceTimersByTimeAsync(3100); });

            // "completed" comes before the copy takes over.
            files = [fresh, old];
            await act(async () => { await vi.advanceTimersByTimeAsync(5100); });
            expect(screen.getByText('Hallo')).toBeInTheDocument();
            // The new copy cannot be read at first: the old text stays, with its controls.
            files = [fresh];
            await act(async () => { await vi.advanceTimersByTimeAsync(5100); });
            expect(screen.getByText('Hallo')).toBeInTheDocument();
            expect(screen.getByRole('button', { name: 'Fetch again now' })).toBeEnabled();
            unreadable = false;
            await act(async () => { await vi.advanceTimersByTimeAsync(5100); });
            // As long as the old text: told apart by the file, not the length.
            expect(await screen.findByText('Moin!')).toBeInTheDocument();
            expect(screen.queryByText('Hallo')).toBeNull();
            expect(screen.getByRole('button', { name: 'Fetch again now' })).toBeEnabled();

            // The next fetch fails: the page stays, and says so.
            await user.click(screen.getByRole('button', { name: 'Fetch again now' }));
            status = 'error';
            await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
            expect(await screen.findByText(/Last sync failed/)).toBeInTheDocument();
            expect(screen.getByText('Moin!')).toBeInTheDocument();

            // Closed while another new copy is indexed: nothing reads the topic's files any more.
            files = [{ ...fresh, id: 'k10', status: 'processing', createdAt: '2026-12-18T09:00:00Z' }, fresh];
            status = 'active'; lastSyncedAt = '2026-12-18T09:00:00Z';
            await user.click(screen.getByRole('button', { name: 'Fetch again now' }));
            lastSyncedAt = '2026-12-18T10:00:00Z';
            await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
            const fileReads = () => mockedAxios.get.mock.calls.filter(([u]) => String(u).includes('/api/kb/kb-b/files')).length;
            const open = fileReads();
            await act(async () => { await vi.advanceTimersByTimeAsync(5100); });
            expect(fileReads()).toBe(open + 1);
            await user.keyboard('{Escape}');
            await waitFor(() => expect(screen.queryByText('Moin!')).toBeNull());
            const closed = fileReads();
            await act(async () => { await vi.advanceTimersByTimeAsync(20_000); });
            expect(fileReads()).toBe(closed);
        } finally {
            vi.useRealTimers();
        }
    });

    it('moves a selected source into a folder', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/sources') ? { data: { items: SOURCES } } : base(url, ...rest as [])
        ));
        renderView();
        await userEvent.click(await screen.findByRole('checkbox', { name: /Aktuelles \(HRZ\)/ }));
        // A source is deleted like a file, but not added to a topic from here.
        expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'Add to topic' })).toBeNull();
        await userEvent.click(screen.getByRole('button', { name: 'Move' }));
        await userEvent.click(await screen.findByRole('option', { name: 'Finanzen' }));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/library\/sources\/move$/),
            { sources: [{ kind: 'rss', key: 'https://hrz/rss' }], folderId: 'd1' },
        ));
        expect(mockedAxios.post).not.toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/files\/move$/), expect.anything());
    });

    // Oracle: from-library takes library file ids only — a selected source
    // is in its topics already, so it is neither sent nor deselected.
    it('adds only the selected files of a mixed selection to a topic', async () => {
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/sources') ? { data: { items: SOURCES } } : base(url, ...rest as [])
        ));
        mockedAxios.post.mockResolvedValue({ data: { added: [{ userFileId: 'f1' }], skipped: [] } });
        renderView();
        await userEvent.click(await screen.findByRole('checkbox', { name: /Bericht\.pdf/ }));
        await userEvent.click(screen.getByRole('checkbox', { name: /Aktuelles \(HRZ\)/ }));
        await userEvent.click(screen.getByRole('button', { name: 'Add to topic' }));
        await userEvent.click(await screen.findByRole('option', { name: /Verwaltung/ }));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/kb\/kb-a\/files\/from-library$/),
            { userFileIds: ['f1'] },
        ));
        await waitFor(() => expect(screen.getByRole('checkbox', { name: /Bericht\.pdf/ })).not.toBeChecked());
        expect(screen.getByRole('checkbox', { name: /Aktuelles \(HRZ\)/ })).toBeChecked();
    });

    // Oracle: the server's unique index (one name per level, case-insensitive,
    // 409 folder_name_taken) — the prompt refuses a taken name as typed.
    it('refuses a folder name the level already has, as it is typed', async () => {
        mockedAxios.post.mockResolvedValue({ data: { id: 'd2', name: 'Finanzen 2', createdAt: '2026-11-30T09:00:00Z' } });
        renderView();
        await screen.findByText('Bericht.pdf');
        await userEvent.click(screen.getByRole('button', { name: 'New folder' }));
        const dialog = await screen.findByRole('dialog');
        const field = within(dialog).getByRole('textbox');
        await userEvent.type(field, ' finanzen ');
        expect(within(dialog).getByRole('alert')).toHaveTextContent('A folder with this name already exists here.');
        expect(field).toHaveAttribute('aria-invalid', 'true');
        expect(within(dialog).getByRole('button', { name: 'Confirm' })).toBeDisabled();
        await userEvent.keyboard('{Enter}');
        expect(mockedAxios.post).not.toHaveBeenCalled();
        await userEvent.clear(field);
        await userEvent.type(field, 'Finanzen 2');
        expect(within(dialog).queryByRole('alert')).toBeNull();
        await userEvent.keyboard('{Enter}');
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/folders$/), { name: 'Finanzen 2' }));
    });

    // Oracle: the #219 decision — the chevron is for folders only and opens
    // their files; a file's own row has none.
    it('shows folders with a chevron that opens their files', async () => {
        renderView();
        expect(await screen.findByText('Finanzen')).toBeInTheDocument();
        expect(screen.queryByText('Haushalt.xlsx')).toBeNull();
        await userEvent.click(screen.getByRole('button', { name: 'Expand Finanzen' }));
        expect(await screen.findByText('Haushalt.xlsx')).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: /^Expand Bericht/ })).toBeNull();
    });

    it('moves the selection into a folder', async () => {
        renderView();
        await userEvent.click(await screen.findByRole('checkbox', { name: 'Select: Bericht.pdf' }));
        await userEvent.click(within(await screen.findByRole('group', { name: 'Selected files' })).getByRole('button', { name: /Move/ }));
        const dialog = await screen.findByRole('dialog');
        await userEvent.click(within(dialog).getByText('Finanzen'));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/library\/files\/move$/), { ids: ['f1'], folderId: 'd1' },
        ));
    });

    // Drag and drop moves, never reorders. jsdom has no DataTransfer, so a
    // minimal one stands in; the oracle is the move request and the list order.
    function dataTransfer() {
        const data = new Map<string, string>();
        return {
            data, types: [] as string[], effectAllowed: 'all', dropEffect: 'none',
            setData(type: string, value: string) { data.set(type, value); this.types.push(type); },
            getData: (type: string) => data.get(type) ?? '',
            setDragImage: vi.fn(),
        };
    }
    const rowOf = (name: string) => screen.getAllByRole('row').find(r => r.textContent?.includes(name))!;

    it('moves a file dragged onto a folder row', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        renderView();
        await screen.findByText('Bericht.pdf');
        const dt = dataTransfer();
        fireEvent.dragStart(rowOf('Notizen.txt'), { dataTransfer: dt });
        await act(async () => { vi.runAllTimers(); });
        // The drag offers the folders in the bar; the file's own level is not offered.
        const bar = screen.getByRole('group', { name: 'Selected files' });
        expect(within(bar).getByText('Move 1 to')).toBeInTheDocument();
        expect(within(bar).getByRole('button', { name: 'Finanzen' })).toBeInTheDocument();
        expect(within(bar).queryByRole('button', { name: 'Top level' })).toBeNull();
        const folder = rowOf('Finanzen');
        expect(folder).toHaveAttribute('data-drop-ready');
        fireEvent.dragOver(folder, { dataTransfer: dt });
        expect(folder).toHaveAttribute('data-drop-over');
        fireEvent.drop(folder, { dataTransfer: dt });
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/library\/files\/move$/), { ids: ['f2'], folderId: 'd1' },
        ));
        vi.useRealTimers();
    });

    it('drags the whole selection when the dragged file is selected', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        renderView();
        await screen.findByText('Bericht.pdf');
        await userEvent.click(screen.getByRole('checkbox', { name: 'Select: Bericht.pdf' }));
        await userEvent.click(screen.getByRole('checkbox', { name: 'Select: Notizen.txt' }));
        const dt = dataTransfer();
        fireEvent.dragStart(rowOf('Bericht.pdf'), { dataTransfer: dt });
        await act(async () => { vi.runAllTimers(); });
        expect(dt.setDragImage).toHaveBeenCalled();
        fireEvent.drop(within(screen.getByRole('group', { name: 'Selected files' })).getByRole('button', { name: 'Finanzen' }), { dataTransfer: dt });
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/library\/files\/move$/), { ids: ['f1', 'f2'], folderId: 'd1' },
        ));
        vi.useRealTimers();
    });

    it('creates a folder from the drop field above the list and moves the dropped file in', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        mockedAxios.post.mockImplementation(async (url: string) => (
            url.endsWith('/folders') ? { data: { id: 'd2', name: 'Neu', createdAt: '2026-11-30T09:00:00Z' } } : { data: { moved: 1 } }
        ));
        renderView();
        await screen.findByText('Bericht.pdf');
        const dt = dataTransfer();
        fireEvent.dragStart(rowOf('Notizen.txt'), { dataTransfer: dt });
        await act(async () => { vi.runAllTimers(); });
        // The field takes the filter row's place; the filters are hidden meanwhile.
        const field = screen.getByText('Drop here for a new folder');
        expect(screen.queryByRole('searchbox', { name: 'Filter by file name' })).toBeNull();
        fireEvent.drop(field, { dataTransfer: dt });
        vi.useRealTimers();
        const dialog = await screen.findByRole('dialog');
        await userEvent.type(within(dialog).getByRole('textbox'), 'Neu');
        await userEvent.keyboard('{Enter}');
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/library\/folders$/), { name: 'Neu' }));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/library\/files\/move$/), { ids: ['f2'], folderId: 'd2' },
        ));
    });

    // Oracle: API.md "Research and export" — a research report (origin
    // research) exports as Word and, while web search is on, runs again in the
    // topic it ran in as a new version of itself.
    it('offers Word export and „Research again" on a research report', async () => {
        site.configs = { web_search_enabled: 'true' };
        const report = { id: 'r1', name: 'Klimawandel.md', mime: 'text/markdown', size: 900, createdAt: '2026-11-29T09:00:00Z',
            origin: 'research', kbs: [{ kbId: 'kb-a', fileId: 'c9', status: 'completed' }],
            research: { runId: 'run-1', goal: 'Klimawandel', mode: 'web', language: 'de', kbId: 'kb-a', createdAt: '2026-11-29T09:00:00Z', urls: [] } };
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/files') ? { data: { items: [...FILES, report], total: FILES.length + 1 } } : base(url, ...rest as [])
        ));
        mockedAxios.post.mockResolvedValue({ data: { id: 'run-2', status: 'running' } });
        renderView();
        // Shown as its goal, without the stored „.md".
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Klimawandel' }));
        expect(await screen.findByRole('menuitem', { name: 'Export as Word document' })).toBeInTheDocument();
        await userEvent.click(screen.getByRole('menuitem', { name: 'Research again' }));
        await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(
            expect.stringMatching(/\/api\/kb\/kb-a\/web-research$/),
            { topic: 'Klimawandel', language: 'de', maxSteps: 10, replacesFileId: 'r1' },
        ));

        // Another file has neither entry.
        await userEvent.keyboard('{Escape}');
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Notizen.txt' }));
        await screen.findByRole('menuitem', { name: 'Preview' });
        expect(screen.queryByRole('menuitem', { name: 'Export as Word document' })).toBeNull();
        expect(screen.queryByRole('menuitem', { name: 'Research again' })).toBeNull();
    });

    // Running again is a web research that adds a source to the report's
    // topic: not for a migrated topic-research report, not without addSources there.
    it.each([
        ['a topic-research report', 'kb', 'kb-a'],
        ['a report whose topic takes no new sources from the caller', 'web', 'kb-b'],
    ])('offers no „Research again" for %s', async (_name, mode, kbId) => {
        site.configs = { web_search_enabled: 'true' };
        const report = { id: 'r1', name: 'Klimawandel.md', mime: 'text/markdown', size: 900, createdAt: '2026-11-29T09:00:00Z',
            origin: 'research', kbs: [], research: { runId: 'run-1', goal: 'Klimawandel', mode, language: 'de', kbId, createdAt: '2026-11-29T09:00:00Z', urls: [] } };
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/files') ? { data: { items: [report], total: 1 } } : base(url, ...rest as [])
        ));
        renderView();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Klimawandel' }));
        expect(await screen.findByRole('menuitem', { name: 'Export as Word document' })).toBeInTheDocument();
        expect(screen.queryByRole('menuitem', { name: 'Research again' })).toBeNull();
    });

    it('offers no „Research again" while web search is off', async () => {
        const report = { id: 'r1', name: 'Klimawandel.md', mime: 'text/markdown', size: 900, createdAt: '2026-11-29T09:00:00Z',
            origin: 'research', kbs: [], research: { runId: 'run-1', goal: 'Klimawandel', mode: 'web', language: 'de', kbId: 'kb-a', createdAt: '2026-11-29T09:00:00Z', urls: [] } };
        const base = mockedAxios.get.getMockImplementation()!;
        mockedAxios.get.mockImplementation(async (url: string, ...rest: unknown[]) => (
            url.endsWith('/api/library/files') ? { data: { items: [report], total: 1 } } : base(url, ...rest as [])
        ));
        renderView();
        await userEvent.click(await screen.findByRole('button', { name: 'Actions for Klimawandel' }));
        expect(await screen.findByRole('menuitem', { name: 'Export as Word document' })).toBeInTheDocument();
        expect(screen.queryByRole('menuitem', { name: 'Research again' })).toBeNull();
    });
});
