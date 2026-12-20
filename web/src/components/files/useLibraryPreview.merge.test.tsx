import { describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import { useEffect } from 'react';
import { useLibraryPreview, type WebsitePreview } from './useLibraryPreview';

vi.mock('./LibraryPreviewDialogs', () => ({
    LibraryPreviewDialogs: (p: { canDownload?: boolean; website?: unknown }) =>
        <pre data-testid="host" data-download={String(p.canDownload)}>{JSON.stringify(p.website ?? null)}</pre>,
}));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ info: vi.fn(), error: vi.fn() }) }));

// Oracle: the hook hands the caller's canDownload and the website sync it is
// told about to the same preview host; neither replaces the other.
describe('useLibraryPreview after the merge', () => {
    it.each([[false, 'false'], [true, 'true'], [undefined, 'undefined']])('canDownload %s with a website sync', (canDownload, attr) => {
        const handle: { website?: WebsitePreview } = {};
        function Host() {
            const { website, previewHost } = useLibraryPreview({ canDownload });
            useEffect(() => { handle.website = website; }, [website]);
            return previewHost;
        }
        render(<Host />);
        const host = screen.getByTestId('host');
        expect(host).toHaveAttribute('data-download', attr);
        expect(host.textContent).toBe('null');
        const sync = { lastSyncedAt: '2026-12-01T00:00:00Z', failed: true, syncing: false };
        act(() => handle.website!.setSync('f1', sync));
        expect(JSON.parse(screen.getByTestId('host').textContent ?? '')).toEqual({ fileId: 'f1', sync });
        expect(screen.getByTestId('host')).toHaveAttribute('data-download', attr);
    });
});
