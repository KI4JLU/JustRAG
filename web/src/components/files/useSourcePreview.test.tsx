import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, renderHook, screen } from '@testing-library/react';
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
});
