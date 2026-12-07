import { useEffect } from 'react';
import { Button } from '@ki4jlu/design-system';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, act, fireEvent } from '@testing-library/react';
import axios from 'axios';
import { useLibraryPreview } from './useLibraryPreview';
import type { LibraryFile } from '../../hooks/useLibraryFiles';

vi.mock('axios');
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));
const toast = { info: vi.fn(), error: vi.fn(), success: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
// The dialogs themselves are the sources list's; this tests which one opens with what.
vi.mock('./LibraryPreviewDialogs', () => ({
    LibraryPreviewDialogs: ({ open, canDownload }: { open: unknown; canDownload?: boolean }) => <pre data-testid="target" data-download={canDownload}>{open ? JSON.stringify(open) : ''}</pre>,
}));

type Opener = (f: Pick<LibraryFile, 'id' | 'name' | 'mime' | 'kbs'>) => void;
const handle: { open: Opener } = { open: () => {} };
const opener: Opener = (f) => handle.open(f);
function Host() {
    const { openPreview, previewHost } = useLibraryPreview();
    useEffect(() => { handle.open = openPreview; }, [openPreview]);
    return <>{previewHost}</>;
}
const target = () => JSON.parse(screen.getByTestId('target').textContent || 'null');
const file = (name: string, mime: string, kbs: LibraryFile['kbs'] = []) => ({ id: 'u1', name, mime, kbs });

describe('useLibraryPreview', () => {
    beforeEach(() => { vi.mocked(axios.get).mockReset(); toast.info.mockReset(); toast.error.mockReset(); });

    it('opens a PDF and an image straight from the library file', () => {
        render(<Host />);
        act(() => opener(file('a.pdf', 'application/pdf')));
        expect(target()).toEqual({ kind: 'pdf', id: 'u1', name: 'a.pdf' });
        act(() => opener(file('b.png', 'image/png')));
        expect(target()).toEqual({ kind: 'image', id: 'u1', name: 'b.png' });
    });

    it('reads a Word file through the library text route', async () => {
        vi.mocked(axios.get).mockResolvedValue({ data: { text: 'Hallo', markdown: false } });
        render(<Host />);
        act(() => opener(file('c.docx', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document')));
        await waitFor(() => expect(target()?.kind).toBe('text'));
        expect(vi.mocked(axios.get).mock.calls[0][0]).toMatch(/\/api\/library\/files\/u1\/text$/);
        expect(target()).toMatchObject({ content: 'Hallo', format: 'text', extracted: true });
    });

    // Oracle: Atlas#142 — a spreadsheet opens through a topic copy whose
    // tables are built; without one (outside every topic, still embedding)
    // its sheets open as the text the library route renders, with a note
    // when the server cut it.
    it('shows a spreadsheet through a built topic copy, else as library text', async () => {
        vi.mocked(axios.get).mockResolvedValue({ data: { text: '| Miete | 1200 |', markdown: true, truncated: true } });
        render(<Host />);
        act(() => opener(file('d.xlsx', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', [{ kbId: 'k1', fileId: 'c1', status: 'processing' }])));
        await waitFor(() => expect(target()?.kind).toBe('text'));
        expect(vi.mocked(axios.get).mock.calls[0][0]).toMatch(/\/api\/library\/files\/u1\/text$/);
        expect(target()).toMatchObject({ format: 'markdown', extracted: true });
        expect((target() as { content: string }).content).toContain('previewTextTruncated');
        act(() => opener(file('d.xlsx', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', [
            { kbId: 'k1', fileId: 'c1', status: 'processing' }, { kbId: 'k2', fileId: 'c2', status: 'completed' },
        ])));
        expect(target()).toEqual({ kind: 'sheet', name: 'd.xlsx', kbId: 'k2', copyId: 'c2' });
    });

    // A slow text fetch must not reopen a preview after a newer one opened and closed.
    it('ignores a slow request once another preview was opened', async () => {
        let finish: (v: unknown) => void = () => {};
        vi.mocked(axios.get).mockReturnValue(new Promise(r => { finish = r; }));
        render(<Host />);
        act(() => opener(file('c.docx', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document')));
        act(() => opener(file('a.pdf', 'application/pdf')));
        await act(async () => { finish({ data: { text: 'spät', markdown: false } }); });
        expect(target()).toEqual({ kind: 'pdf', id: 'u1', name: 'a.pdf' });
    });

    it('opens the cited PDF page and highlights using preview access alone', () => {
        const focus = { pages: [4], highlights: [{ page: 4, text: 'Quelle' }] };
        function Citation() {
            const { openKbFile, previewHost } = useLibraryPreview({ canDownload: false });
            return <><Button onClick={() => openKbFile({ id: 'pdf', kbId: 'kb', name: 'Beleg.pdf', mime: '', page: 4, focus })}>Quelle</Button>{previewHost}</>;
        }
        render(<Citation />);
        fireEvent.click(screen.getByRole('button', { name: 'Quelle' }));
        expect(target()).toMatchObject({ kind: 'pdf', page: 4, focus, downloadPath: '/api/files/pdf/preview' });
        expect(screen.getByTestId('target')).toHaveAttribute('data-download', 'false');
    });

    it('only uses a topic copy where the caller may preview', () => {
        const sheet = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet';
        function Picky() {
            const { openPreview, previewHost } = useLibraryPreview({ canPreviewIn: (kb) => kb === 'k2' });
            useEffect(() => { handle.open = openPreview; }, [openPreview]);
            return <>{previewHost}</>;
        }
        render(<Picky />);
        act(() => opener(file('d.xlsx', sheet, [{ kbId: 'k1', fileId: 'c1', status: 'completed' }, { kbId: 'k2', fileId: 'c2', status: 'completed' }])));
        expect(target()).toMatchObject({ kbId: 'k2', copyId: 'c2' });
    });
});
