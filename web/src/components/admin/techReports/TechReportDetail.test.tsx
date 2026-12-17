import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TechReportDetail } from './TechReportDetail';
import * as reportsApi from '../../../publication/techReports';
import type { TechGroup, TechReport } from '../../../publication/techReports';

// A stable t, as the real ThemeContext provides: the detail refetches when t changes.
const theme = vi.hoisted(() => ({ t: (k: string) => k, language: 'de' }));
vi.mock('../../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
const showConfirm = vi.hoisted(() => vi.fn());
vi.mock('../../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm }) }));
const navigate = vi.hoisted(() => vi.fn());
vi.mock('../../../routing/navigation', () => ({ useAppNavigate: () => navigate }));
vi.mock('../../../publication/techReports', async (importOriginal) => ({
    ...(await importOriginal<typeof import('../../../publication/techReports')>()),
    fetchTechGroup: vi.fn(),
}));
/* Counts report-row renders: each row formats its date once per render. */
const rowRenders = vi.hoisted(() => ({ n: 0 }));
vi.mock('../../../publication/format', async (importOriginal) => {
    const mod = await importOriginal<typeof import('../../../publication/format')>();
    return { ...mod, formatDate: (...a: Parameters<typeof mod.formatDate>) => { rowRenders.n += 1; return mod.formatDate(...a); } };
});

const group = { id: 'g1', kind: 'other', model: 'm', status: 'new', reportedAt: '2026-01-01T00:00:00Z', count: 120 } as TechGroup;
const reports = (from: number, n: number): TechReport[] =>
    Array.from({ length: n }, (_, i) => ({ id: `r${from + i}`, comment: `Bericht ${from + i}`, reportedAt: '2026-01-01T00:00:00Z' }));

// Oracle: CLAUDE.md § Frontend performance — a large group is loaded a page at
// a time (the API pages it), every report stays reachable, and typing in the
// note re-renders no report row.
describe('TechReportDetail with a large group', () => {
    it('pages the reports and keeps the rows out of note typing', async () => {
        vi.mocked(reportsApi.fetchTechGroup).mockImplementation((_id, _signal, cursor) => Promise.resolve(
            cursor === 'c1' ? { group, reports: reports(50, 50), nextCursor: 'c2' }
                : cursor === 'c2' ? { group, reports: reports(100, 20) }
                    : { group, reports: reports(0, 50), nextCursor: 'c1' }));
        render(<TechReportDetail id="g1" onClose={() => {}} onSaved={() => {}} />);
        expect(await screen.findAllByRole('listitem')).toHaveLength(50);

        const before = rowRenders.n;
        const note = screen.getByLabelText('techNote');
        for (const ch of 'Ursache gefunden') fireEvent.change(note, { target: { value: (note as HTMLTextAreaElement).value + ch } });
        expect(note).toHaveValue('Ursache gefunden');
        expect(rowRenders.n).toBe(before);

        fireEvent.click(screen.getByRole('button', { name: 'fbLoadMore' }));
        await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(100));
        fireEvent.click(screen.getByRole('button', { name: 'fbLoadMore' }));
        await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(120));
        expect(screen.getByText('Bericht 119')).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'fbLoadMore' })).toBeNull();
        expect(note).toHaveValue('Ursache gefunden');
    });
});

// Oracle: Codex review of 2026-12-10 — the copy replaces the console, so an
// unsaved note is not dropped without asking.
describe('TechReportDetail opening a copy', () => {
    it('opens at once while nothing changed, and asks first with an unsaved note', async () => {
        vi.mocked(reportsApi.fetchTechGroup).mockResolvedValue({ group, reports: reports(0, 1) });
        render(<TechReportDetail id="g1" onClose={() => {}} onSaved={() => {}} />);
        const open = await screen.findByRole('button', { name: 'feedbackOpenCopy' });
        fireEvent.click(open);
        await waitFor(() => expect(navigate).toHaveBeenCalledWith({ view: 'tech-report-copy', groupId: 'g1', reportId: 'r0' }));
        expect(showConfirm).not.toHaveBeenCalled();

        navigate.mockClear();
        showConfirm.mockResolvedValue(false);
        fireEvent.change(screen.getByLabelText('techNote'), { target: { value: 'Notiz' } });
        fireEvent.click(open);
        await waitFor(() => expect(showConfirm).toHaveBeenCalled());
        expect(navigate).not.toHaveBeenCalled();
    });
});


// Oracle: the reviewer, PR #268 — closing the dialog with an unsaved status,
// note or issue link asks first, as opening a copy does.
describe('TechReportDetail closing', () => {
    it('closes at once while nothing changed, and asks first with an unsaved note', async () => {
        vi.mocked(reportsApi.fetchTechGroup).mockResolvedValue({ group, reports: reports(0, 1) });
        showConfirm.mockReset();
        const onClose = vi.fn();
        render(<TechReportDetail id="g1" onClose={onClose} onSaved={() => {}} />);
        await screen.findByLabelText('techNote');
        const closeButton = screen.getAllByRole('button', { name: 'close' }).find((b) => b.textContent === 'close')!;
        fireEvent.click(closeButton);
        await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
        expect(showConfirm).not.toHaveBeenCalled();

        onClose.mockClear();
        showConfirm.mockResolvedValue(false);
        fireEvent.change(screen.getByLabelText('techNote'), { target: { value: 'Notiz' } });
        fireEvent.click(closeButton);
        await waitFor(() => expect(showConfirm).toHaveBeenCalledOnce());
        expect(onClose).not.toHaveBeenCalled();

        showConfirm.mockResolvedValue(true);
        fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
        await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
        expect(showConfirm).toHaveBeenCalledTimes(2);
    });
});
