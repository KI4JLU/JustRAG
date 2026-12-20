import { act, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { TopicModals } from './TopicModals';

// The preview dialogs themselves are stubbed: this test only reads which
// `canDownload` TopicModals hands them.
vi.mock('../preview/PdfPreviewModal', () => ({
    PdfPreviewModal: ({ fileId, canDownload }: { fileId: string; canDownload: boolean }) => (
        <div data-testid="pdf" data-file={fileId} data-can-download={String(canDownload)} />
    ),
}));

vi.mock('../sidebar/TextSourceModal', () => ({
    TextSourceViewer: ({ websiteSync }: { websiteSync?: { lastSyncedAt: string; failed: boolean; syncing: boolean; onSync?: () => void } }) => (
        // eslint-disable-next-line design-system/no-raw-ui-elements -- a stub in a test
        <button data-testid="text" data-sync={JSON.stringify(websiteSync)} onClick={websiteSync?.onSync} />
    ),
}));

let downloadSources = true;
let manageSources = false;
let files: { id: string; webSourceId?: string; createdAt?: string }[] = [];
let webSources: { id: string; status: string; lastSyncedAt: string; pageCount: number }[] = [];
let syncingWebSourceIds = new Set<string>();
let previewPage: { fileId: string; title: string; content: string; websiteId?: string } | null = null;
const refreshWebsitePreview = vi.fn(async () => true);
const syncWebSourceNow = vi.fn();
let pdfPreview: { fileId: string; fileName: string; page: number; downloadPath?: string } | null = null;

vi.mock('../../hooks/useKbSourceRights', () => ({
    useKbSourceRights: () => ({ seeSources: true, addSources: false, previewSources: true, downloadSources, seeCitations: true, manageSources }),
}));
vi.mock('../../contexts/KbCoreContext', () => ({ useKbCore: () => ({ currentKb: { id: 'kb-2' } }) }));
vi.mock('../../contexts/KbDataContext', () => ({
    useKbData: () => ({
        fileMgmt: { files }, webSources, syncingWebSourceIds, syncWebSourceNow,
        webTools: {
            showPreviewModal: previewPage != null, previewPage, refreshWebsitePreview, showWebResults: false,
            showPdfPreview: pdfPreview != null, pdfPreview, setShowPdfPreview: vi.fn(),
            mediaPreview: null, showTabularModal: false,
        },
    }),
}));

// Oracle (Sten, 2026-11-24): a preview's download needs downloadSources of the
// file's OWN topic. A preview stays open across a topic switch, so the open
// topic's right may only count for a file in that topic's list; the caller's
// own library file is always downloadable.
describe('TopicModals — the preview download follows the file\'s topic', () => {
    beforeEach(() => {
        downloadSources = true;
        files = [{ id: 'f-here' }];
        pdfPreview = null;
    });

    it('offers the download for a file of the open topic with downloadSources', async () => {
        pdfPreview = { fileId: 'f-here', fileName: 'a.pdf', page: 1 };
        render(<TopicModals />);
        expect(await screen.findByTestId('pdf')).toHaveAttribute('data-can-download', 'true');
    });

    it('offers none for a preview left over from another topic', async () => {
        pdfPreview = { fileId: 'f-elsewhere', fileName: 'a.pdf', page: 1 };
        render(<TopicModals />);
        expect(await screen.findByTestId('pdf')).toHaveAttribute('data-can-download', 'false');
    });

    it('offers none without downloadSources (preview only)', async () => {
        downloadSources = false;
        pdfPreview = { fileId: 'f-here', fileName: 'a.pdf', page: 1 };
        render(<TopicModals />);
        expect(await screen.findByTestId('pdf')).toHaveAttribute('data-can-download', 'false');
    });

    it('always offers it for the caller\'s own library file', async () => {
        downloadSources = false;
        pdfPreview = { fileId: 'u-1', fileName: 'mine.pdf', page: 1, downloadPath: '/api/library/files/u-1/download' };
        render(<TopicModals />);
        expect(await screen.findByTestId('pdf')).toHaveAttribute('data-can-download', 'true');
    });
});

// Oracle: the review's finding — an open website preview is no snapshot: it
// shows its source's state as it is now, and the new copy of a changed page.
describe('TopicModals — a website preview follows its source', () => {
    const page = { id: 'p1', webSourceId: 'w1', createdAt: '2026-12-01T09:00:00Z' };
    const shown = async () => JSON.parse((await screen.findByTestId('text')).dataset.sync ?? 'null');
    beforeEach(() => {
        vi.clearAllMocks();
        pdfPreview = null;
        manageSources = true;
        files = [page];
        webSources = [{ id: 'w1', status: 'active', lastSyncedAt: '2026-12-01T09:00:00Z', pageCount: 1 }];
        syncingWebSourceIds = new Set();
        previewPage = { fileId: 'p1', title: 'A', content: 'alt', websiteId: 'w1' };
        return () => { previewPage = null; manageSources = false; };
    });

    it('shows the sync running, landed and failed', async () => {
        const { rerender } = render(<TopicModals />);
        expect(await shown()).toEqual({ lastSyncedAt: '2026-12-01T09:00:00Z', failed: false, syncing: false });
        screen.getByTestId('text').click();
        expect(syncWebSourceNow).toHaveBeenCalledWith('w1');
        syncingWebSourceIds = new Set(['w1']);
        rerender(<TopicModals />);
        expect((await shown()).syncing).toBe(true);
        syncingWebSourceIds = new Set();
        webSources = [{ ...webSources[0], status: 'error', lastSyncedAt: '2026-12-17T09:00:00Z' }];
        rerender(<TopicModals />);
        expect(await shown()).toEqual({ lastSyncedAt: '2026-12-17T09:00:00Z', failed: true, syncing: false });
        // A retry locks the button too.
        syncingWebSourceIds = new Set(['w1']);
        rerender(<TopicModals />);
        expect(await shown()).toMatchObject({ failed: true, syncing: true });
    });

    it('reads the new copy once it is the page, and only once', async () => {
        const fresh = { ...page, id: 'p2', createdAt: '2026-12-17T09:00:00Z' };
        files = [fresh, page];
        const { rerender } = render(<TopicModals />);
        await shown();
        expect(refreshWebsitePreview).not.toHaveBeenCalled();
        files = [fresh];
        rerender(<TopicModals />);
        files = [{ ...fresh }];
        rerender(<TopicModals />);
        expect(refreshWebsitePreview.mock.calls).toEqual([['p1', expect.objectContaining({ id: 'p2' })]]);
    });

    it('reads the new copy again when it could not be read, until the preview closes', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        try {
            const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
            files = [{ ...page, id: 'p2' }];
            refreshWebsitePreview.mockResolvedValueOnce(false);
            const { rerender } = render(<TopicModals />);
            await shown();
            expect(refreshWebsitePreview).toHaveBeenCalledTimes(1);
            await tick(5100);
            expect(refreshWebsitePreview).toHaveBeenCalledTimes(2);
            // Read now: not asked for again.
            await tick(20_000);
            expect(refreshWebsitePreview).toHaveBeenCalledTimes(2);

            files = [{ ...page, id: 'p3' }];
            refreshWebsitePreview.mockResolvedValueOnce(false);
            rerender(<TopicModals />);
            await tick(100);
            expect(refreshWebsitePreview).toHaveBeenCalledTimes(3);
            previewPage = null;
            rerender(<TopicModals />);
            await tick(20_000);
            expect(refreshWebsitePreview).toHaveBeenCalledTimes(3);
        } finally {
            vi.useRealTimers();
        }
    });
});
