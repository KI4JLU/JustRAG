import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import axios from 'axios';
import { useSourcePreview } from './useSourcePreview';
import type { LibrarySource } from '../../hooks/useLibraryFiles';
// Loaded up front: the tests wait for the details dialog not to appear.
import '../sources/SourceDetailsModal';

vi.mock('axios');
const mockedAxios = vi.mocked(axios, true);
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ language: 'en', t: (k: string) => k }) }));
const toast = vi.hoisted(() => ({ error: vi.fn(), info: vi.fn(), success: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));

const FEED: LibrarySource = {
    kind: 'rss', key: 'https://hrz/rss', title: 'Aktuelles', url: 'https://hrz/rss', createdAt: '2026-11-01T09:00:00Z',
    updatedAt: '2026-11-29T09:00:00Z', entryCount: 1, size: 10, kbs: [{ kbId: 'kb-b', sourceId: 'r1', status: 'active' }],
};

function slowFeed() {
    let release!: () => void;
    const gate = new Promise<void>(r => { release = r; });
    mockedAxios.get.mockImplementation(async (url: string) => {
        if (url.endsWith('/api/kb/kb-b/rss')) { await gate; return { data: [{ id: 'r1', kbId: 'kb-b', url: 'https://hrz/rss', title: 'Aktuelles', status: 'active', itemCount: 1, syncSchedule: 'manual' }] }; }
        if (url.includes('/api/kb/kb-b/files')) return { data: [{ id: 'e1', name: 'Wartung.md', type: 'text/markdown', status: 'completed', rssFeedId: 'r1', createdAt: '2026-11-29T09:00:00Z' }] };
        throw new Error(`unexpected GET ${url}`);
    });
    return () => act(async () => { release(); await new Promise(r => setTimeout(r, 50)); });
}

beforeEach(() => { vi.clearAllMocks(); });

// Oracle: one preview at a time (FilesView cancels the other opener) — a feed
// whose details load slowly shows nothing once cancelled.
describe('useSourcePreview', () => {
    it('shows a feed\'s entries once its details load', async () => {
        const release = slowFeed();
        const { result } = renderHook(() => useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile: vi.fn() }));
        act(() => result.current.openSource(FEED, 'Aktuelles'));
        await release();
        render(<>{result.current.sourceHost}</>);
        expect(await screen.findByText('Wartung.md')).toBeInTheDocument();
    });

    it('drops a load in flight on cancel', async () => {
        const release = slowFeed();
        const { result } = renderHook(() => useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile: vi.fn() }));
        act(() => result.current.openSource(FEED, 'Aktuelles'));
        act(() => result.current.cancel());
        await release();
        render(<>{result.current.sourceHost}</>);
        await act(async () => { await new Promise(r => setTimeout(r, 50)); });
        expect(screen.queryByText('Wartung.md')).toBeNull();
        expect(toast.error).not.toHaveBeenCalled();
    });

    it('hands an entry the topic it is read from, and the opener to return focus to', async () => {
        const release = slowFeed();
        const openKbFile = vi.fn();
        const opener = document.createElement('button');
        const { result } = renderHook(() => useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile }));
        act(() => result.current.openSource(FEED, 'Aktuelles', opener));
        await release();
        render(<>{result.current.sourceHost}</>);
        (await screen.findByText('Wartung.md')).click();
        expect(openKbFile).toHaveBeenCalledWith({ id: 'e1', name: 'Wartung.md', mime: 'text/markdown', kbId: 'kb-b' }, opener, expect.objectContaining({ trail: ['Aktuelles'] }));
    });

    // Oracle: the topic's sources panel — Sync is offered exactly when the
    // topic grants capabilities.manageSources, and posts to the kind's route.
    describe('sync from the library', () => {
        function feedWithRights(manageSources: boolean) {
            let lastPolledAt = '2026-11-29T09:00:00Z';
            mockedAxios.get.mockImplementation(async (url: string) => {
                if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { seeSources: true, addSources: manageSources, previewSources: true, downloadSources: true, seeCitations: true, manageSources } } };
                if (url.endsWith('/api/kb/kb-b/rss')) return { data: [{ id: 'r1', kbId: 'kb-b', url: 'https://hrz/rss', title: 'Aktuelles', status: 'active', itemCount: 1, syncSchedule: 'manual', consecutiveFailures: 0, lastPolledAt }] };
                if (url.includes('/api/kb/kb-b/files')) return { data: [{ id: 'e1', name: 'Wartung.md', type: 'text/markdown', status: 'completed', rssFeedId: 'r1', createdAt: '2026-11-29T09:00:00Z' }] };
                throw new Error(`unexpected GET ${url}`);
            });
            mockedAxios.post.mockImplementation(async () => { lastPolledAt = '2026-12-11T10:00:00Z'; return { data: {} }; });
        }

        async function openFeed() {
            const { result } = renderHook(() => useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile: vi.fn() }));
            await act(async () => { result.current.openSource(FEED, 'Aktuelles'); await new Promise(r => setTimeout(r, 0)); });
            render(<>{result.current.sourceHost}</>);
            await screen.findByText('Wartung.md');
        }

        it('offers Sync to whoever may manage the topic\'s sources, and polls the feed', async () => {
            feedWithRights(true);
            await openFeed();
            fireEvent.click(screen.getByRole('button', { name: 'syncNow' }));
            await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/kb-b\/rss\/r1\/poll$/)));
            expect(toast.success).toHaveBeenCalledWith('rssPollTriggered');
        });

        it('shows no Sync button without the right', async () => {
            feedWithRights(false);
            await openFeed();
            expect(screen.queryByRole('button', { name: 'syncNow' })).toBeNull();
        });

        it('reads the source from the first topic that lets the caller sync it', async () => {
            mockedAxios.get.mockImplementation(async (url: string) => {
                if (url.endsWith('/api/kb/kb-a')) return { data: { id: 'kb-a', capabilities: { manageSources: false } } };
                if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { manageSources: true } } };
                if (url.endsWith('/api/kb/kb-b/rss')) return { data: [{ id: 'r1', kbId: 'kb-b', url: 'https://hrz/rss', title: 'Aktuelles', status: 'active', itemCount: 1, syncSchedule: 'manual', consecutiveFailures: 0, lastPolledAt: null }] };
                if (url.includes('/api/kb/kb-b/files')) return { data: [{ id: 'e1', name: 'Wartung.md', type: 'text/markdown', status: 'completed', rssFeedId: 'r1', createdAt: '2026-11-29T09:00:00Z' }] };
                throw new Error(`unexpected GET ${url}`);
            });
            mockedAxios.post.mockResolvedValue({ data: {} });
            const shared: LibrarySource = { ...FEED, kbs: [{ kbId: 'kb-a', sourceId: 'r0', status: 'active' }, { kbId: 'kb-b', sourceId: 'r1', status: 'active' }] };
            const { result } = renderHook(() => useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile: vi.fn() }));
            await act(async () => { result.current.openSource(shared, 'Aktuelles'); await new Promise(r => setTimeout(r, 0)); });
            render(<>{result.current.sourceHost}</>);
            await screen.findByText('Wartung.md');
            fireEvent.click(screen.getByRole('button', { name: 'syncNow' }));
            await waitFor(() => expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/kb-b\/rss\/r1\/poll$/)));
        });

        // Oracle: the PR's „asked at once" — opening waits for one round trip,
        // not one per topic: every topic's rights are asked before any answers.
        it('asks every subscribing topic for the right at once', async () => {
            let releaseA!: () => void;
            const gateA = new Promise<void>(r => { releaseA = r; });
            mockedAxios.get.mockImplementation(async (url: string) => {
                if (url.endsWith('/api/kb/kb-a')) { await gateA; return { data: { id: 'kb-a', capabilities: { manageSources: false } } }; }
                if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { manageSources: true } } };
                if (url.endsWith('/api/kb/kb-b/rss')) return { data: [{ id: 'r1', kbId: 'kb-b', url: 'https://hrz/rss', title: 'Aktuelles', status: 'active', itemCount: 1, syncSchedule: 'manual', consecutiveFailures: 0, lastPolledAt: null }] };
                if (url.includes('/api/kb/kb-b/files')) return { data: [] };
                throw new Error(`unexpected GET ${url}`);
            });
            const shared: LibrarySource = { ...FEED, kbs: [{ kbId: 'kb-a', sourceId: 'r0', status: 'active' }, { kbId: 'kb-b', sourceId: 'r1', status: 'active' }] };
            const { result } = renderHook(() => useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile: vi.fn() }));
            act(() => result.current.openSource(shared, 'Aktuelles'));
            await waitFor(() => expect(mockedAxios.get).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/kb-b$/)));
            await act(async () => { releaseA(); await new Promise(r => setTimeout(r, 0)); });
        });

        // Oracle: useWebSources — a web source counts no failures, so its error
        // status ends the wait and Sync can be retried.
        it('ends the wait when a web source\'s sync fails', async () => {
            vi.useFakeTimers({ shouldAdvanceTime: true });
            try {
                let status = 'active';
                mockedAxios.get.mockImplementation(async (url: string) => {
                    if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { manageSources: true } } };
                    if (url.endsWith('/api/kb/kb-b/web-sources')) return { data: [{ id: 'w1', kbId: 'kb-b', kind: 'crawl', url: 'https://hrz', syncSchedule: 'manual', status, lastSyncedAt: '2026-12-01T09:00:00Z', nextSyncAt: null, createdAt: '2026-11-01T09:00:00Z', pageCount: 2 }] };
                    if (url.includes('/api/kb/kb-b/files')) return { data: [{ id: 'p1', name: 'Start.md', type: 'text/markdown', status: 'completed', webSourceId: 'w1', createdAt: '2026-12-01T09:00:00Z' }, { id: 'p2', name: 'Kontakt.md', type: 'text/markdown', status: 'completed', webSourceId: 'w1', createdAt: '2026-12-01T09:00:00Z' }] };
                    throw new Error(`unexpected GET ${url}`);
                });
                mockedAxios.post.mockResolvedValue({ data: {} });
                const crawl: LibrarySource = { ...FEED, kind: 'crawl', key: 'c1', kbs: [{ kbId: 'kb-b', sourceId: 'w1', status: 'active' }] };
                // The host re-renders with the hook, as in FilesView.
                let openSource!: ReturnType<typeof useSourcePreview>['openSource'];
                function Host() {
                    const preview = useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile: vi.fn() });
                    openSource = preview.openSource;
                    return <>{preview.sourceHost}</>;
                }
                render(<Host />);
                act(() => openSource(crawl, 'HRZ'));
                // A web source's entries read as their page titles; the dialog is up once Sync is.
                await screen.findByRole('button', { name: 'syncNow' });
                fireEvent.click(screen.getByRole('button', { name: 'syncNow' }));
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeDisabled());
                status = 'error';
                await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeEnabled());
            } finally {
                vi.useRealTimers();
            }
        });

        function webSource(state: { status: string; lastSyncedAt: string }) {
            mockedAxios.get.mockImplementation(async (url: string) => {
                if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { manageSources: true } } };
                if (url.endsWith('/api/kb/kb-b/web-sources')) return { data: [{ id: 'w1', kbId: 'kb-b', kind: 'crawl', url: 'https://hrz', syncSchedule: 'manual', status: state.status, lastSyncedAt: state.lastSyncedAt, nextSyncAt: null, createdAt: '2026-11-01T09:00:00Z', pageCount: 1 }] };
                if (url.includes('/api/kb/kb-b/files')) return { data: [] };
                throw new Error(`unexpected GET ${url}`);
            });
            mockedAxios.post.mockResolvedValue({ data: {} });
        }
        const CRAWL: LibrarySource = { ...FEED, kind: 'crawl', key: 'c1', kbs: [{ kbId: 'kb-b', sourceId: 'w1', status: 'error' }] };
        function Host() {
            const preview = useSourcePreview({ files: [], openPreview: vi.fn(), openKbFile: vi.fn() });
            hostOpen = preview.openSource;
            return <>{preview.sourceHost}</>;
        }
        let hostOpen!: ReturnType<typeof useSourcePreview>['openSource'];

        // Oracle: a retry's error before the worker ran it is the old run's —
        // the wait goes on until the stamp moves.
        it('keeps waiting on a retried web source until the new run is seen', async () => {
            vi.useFakeTimers({ shouldAdvanceTime: true });
            try {
                const state = { status: 'error', lastSyncedAt: '2026-12-01T09:00:00Z' };
                webSource(state);
                render(<Host />);
                act(() => hostOpen(CRAWL, 'HRZ'));
                fireEvent.click(await screen.findByRole('button', { name: 'syncNow' }));
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeDisabled());
                await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                expect(screen.getByRole('button', { name: 'syncNow' })).toBeDisabled();
                Object.assign(state, { status: 'active', lastSyncedAt: '2026-12-11T10:00:00Z' });
                await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeEnabled());
            } finally {
                vi.useRealTimers();
            }
        });

        // Oracle: the library row follows a landed sync, also when the dialog was closed meanwhile.
        it('refreshes the library when a sync lands after the dialog closed', async () => {
            vi.useFakeTimers({ shouldAdvanceTime: true });
            const changed = vi.fn();
            window.addEventListener('jlu:library-changed', changed);
            try {
                const state = { status: 'active', lastSyncedAt: '2026-12-01T09:00:00Z' };
                webSource(state);
                render(<Host />);
                act(() => hostOpen(CRAWL, 'HRZ'));
                fireEvent.click(await screen.findByRole('button', { name: 'syncNow' }));
                await waitFor(() => expect(toast.success).toHaveBeenCalledWith('webSourceSyncTriggered'));
                fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
                await waitFor(() => expect(screen.queryByRole('button', { name: 'syncNow' })).toBeNull());
                state.lastSyncedAt = '2026-12-11T10:00:00Z';
                await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                await waitFor(() => expect(changed).toHaveBeenCalled());
            } finally {
                window.removeEventListener('jlu:library-changed', changed);
                vi.useRealTimers();
            }
        });

        // Oracle: the PR's poll — a poll reads the source list only; the
        // entries (the topic's whole file list) once on opening and once the
        // sync landed. A read still on its way is not sent again.
        it('reads the entries only on opening and once the sync landed', async () => {
            vi.useFakeTimers({ shouldAdvanceTime: true });
            try {
                const state = { status: 'active', lastSyncedAt: '2026-12-01T09:00:00Z' };
                webSource(state);
                const filesReads = () => mockedAxios.get.mock.calls.filter(([u]) => String(u).includes('/files')).length;
                render(<Host />);
                act(() => hostOpen(CRAWL, 'HRZ'));
                fireEvent.click(await screen.findByRole('button', { name: 'syncNow' }));
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeDisabled());
                state.status = 'syncing';
                for (let i = 0; i < 3; i++) await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                expect(filesReads()).toBe(1);
                Object.assign(state, { status: 'active', lastSyncedAt: '2026-12-11T10:00:00Z' });
                await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeEnabled());
                await waitFor(() => expect(filesReads()).toBe(2));
            } finally {
                vi.useRealTimers();
            }
        });

        it('does not poll again while a read is on its way', async () => {
            vi.useFakeTimers({ shouldAdvanceTime: true });
            try {
                const state = { status: 'active', lastSyncedAt: '2026-12-01T09:00:00Z' };
                let hang = false;
                const never = new Promise<never>(() => {});
                mockedAxios.get.mockImplementation(async (url: string) => {
                    if (url.endsWith('/api/kb/kb-b')) return { data: { id: 'kb-b', capabilities: { manageSources: true } } };
                    if (url.endsWith('/api/kb/kb-b/web-sources')) {
                        if (hang) await never;
                        return { data: [{ id: 'w1', kbId: 'kb-b', kind: 'crawl', url: 'https://hrz', syncSchedule: 'manual', status: state.status, lastSyncedAt: state.lastSyncedAt, nextSyncAt: null, createdAt: '2026-11-01T09:00:00Z', pageCount: 1 }] };
                    }
                    if (url.includes('/api/kb/kb-b/files')) return { data: [] };
                    throw new Error(`unexpected GET ${url}`);
                });
                mockedAxios.post.mockResolvedValue({ data: {} });
                const sourceReads = () => mockedAxios.get.mock.calls.filter(([u]) => String(u).endsWith('/web-sources')).length;
                render(<Host />);
                act(() => hostOpen(CRAWL, 'HRZ'));
                fireEvent.click(await screen.findByRole('button', { name: 'syncNow' }));
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeDisabled());
                hang = true;
                const before = sourceReads();
                for (let i = 0; i < 4; i++) await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                expect(sourceReads()).toBe(before + 1);
            } finally {
                vi.useRealTimers();
            }
        });

        // Oracle: the two-minute wait is for a sync to start; one seen running
        // is followed until it ends (a large repository takes minutes).
        it('follows a sync seen running past the start deadline', async () => {
            vi.useFakeTimers({ shouldAdvanceTime: true });
            try {
                const state = { status: 'active', lastSyncedAt: '2026-12-01T09:00:00Z' };
                webSource(state);
                render(<Host />);
                act(() => hostOpen(CRAWL, 'HRZ'));
                fireEvent.click(await screen.findByRole('button', { name: 'syncNow' }));
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeDisabled());
                state.status = 'syncing';
                await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                await act(async () => { await vi.advanceTimersByTimeAsync(150_000); });
                expect(screen.getByRole('button', { name: 'syncNow' })).toBeDisabled();
                Object.assign(state, { status: 'active', lastSyncedAt: '2026-12-11T10:00:00Z' });
                await act(async () => { await vi.advanceTimersByTimeAsync(3100); });
                await waitFor(() => expect(screen.getByRole('button', { name: 'syncNow' })).toBeEnabled());
            } finally {
                vi.useRealTimers();
            }
        });
    });
});
