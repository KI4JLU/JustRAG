import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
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

vi.mock('../contexts/ThemeContext', () => ({
    useTheme: () => ({
        language: 'en',
        t: (key: string) => {
            const entry = translations[key as keyof typeof translations];
            return entry ? entry.en : key;
        },
    }),
}));

vi.mock('../contexts/AuthContext', () => ({
    useAuth: () => ({ user: { id: 'u1', username: 'grace', role: 'user' }, siteConfigs: {} }),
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
    aiConfigId: null, chatModel: null, embeddingModel: null, rerankModel: null, ttsModel: null,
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

function renderView() {
    return render(
        <DesignSystemThemeProvider>
            <ToastProvider>
                <ModalProvider>
                    <FilesView kbs={KBS} onOpenKbById={vi.fn()} />
                </ModalProvider>
            </ToastProvider>
        </DesignSystemThemeProvider>,
    );
}

beforeEach(() => {
    vi.clearAllMocks();
    stubViewport();
    vi.stubGlobal('localStorage', memoryStorage());
    Element.prototype.scrollIntoView = vi.fn();
    mockedAxios.isAxiosError.mockReturnValue(false);
    mockedAxios.get.mockImplementation(async (url: string) => {
        if (url.endsWith('/api/library/files')) return { data: { items: FILES, total: FILES.length } };
        if (url.endsWith('/api/library/folders')) return { data: { items: FOLDERS } };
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
});
