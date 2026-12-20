import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { LibraryPreviewDialogs, type LibraryPreviewTarget } from './LibraryPreviewDialogs';

vi.mock('../sidebar/TextSourceModal', () => ({
    TextSourceViewer: (p: { canDownload?: boolean; websiteSync?: unknown; fileId?: string }) =>
        <pre data-testid="viewer" data-download={String(p.canDownload)} data-file={p.fileId}>{JSON.stringify(p.websiteSync ?? null)}</pre>,
}));

const text: LibraryPreviewTarget = { kind: 'text', id: 'f1', name: 'Seite', content: 'x', format: 'text', extracted: false };
const sync = { lastSyncedAt: '2026-12-01T00:00:00Z', failed: false, syncing: true };

// Oracle: the stack's canDownload and development's website sync both reach the
// viewer, independently of each other.
describe('LibraryPreviewDialogs after the merge', () => {
    it.each([
        [false, sync, 'false', sync],
        [true, sync, 'true', sync],
        [undefined, null, 'true', null],
        [false, undefined, 'false', null],
    ])('canDownload %s, website %j', async (canDownload, s, download, shown) => {
        render(<LibraryPreviewDialogs open={text} onClose={() => {}} onLeave={() => {}} canDownload={canDownload}
            website={s === null ? null : s && { fileId: 'f1', sync: s }} />);
        const viewer = await screen.findByTestId('viewer');
        expect(viewer).toHaveAttribute('data-download', download);
        expect(viewer).toHaveAttribute('data-file', 'f1');
        expect(JSON.parse(viewer.textContent ?? 'null')).toEqual(shown);
    });

    it('keeps the sync of another page out', async () => {
        render(<LibraryPreviewDialogs open={text} onClose={() => {}} onLeave={() => {}} canDownload={false} website={{ fileId: 'other', sync }} />);
        const viewer = await screen.findByTestId('viewer');
        expect(viewer.textContent).toBe('null');
        expect(viewer).toHaveAttribute('data-download', 'false');
    });
});
