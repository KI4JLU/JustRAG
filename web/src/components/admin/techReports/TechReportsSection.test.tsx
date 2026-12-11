import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TechReportsSection } from './TechReportsSection';
import * as reportsApi from '../../../publication/techReports';
import type { TechGroup } from '../../../publication/techReports';

const theme = vi.hoisted(() => ({ t: (k: string) => k, language: 'de' }));
vi.mock('../../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }));
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('./TechReportDetail', () => ({ TechReportDetail: () => null }));
vi.mock('../../../publication/techReports', async (importOriginal) => ({
    ...(await importOriginal<typeof import('../../../publication/techReports')>()),
    fetchTechReports: vi.fn(),
    markTechRead: vi.fn(() => Promise.resolve()),
}));

const group = (over: Partial<TechGroup>): TechGroup =>
    ({ id: 'g1', kind: 'other', model: 'm', status: 'new', reportedAt: '2026-12-10T10:00:00Z', count: 1, comment: 'Kaputt', ...over }) as TechGroup;

// Oracle: Sten, 2026-12-10 — a „Gelesen" column with „Als gelesen/ungelesen
// markieren"; one read state for all system admins; opening a report reads it.
describe('TechReportsSection read state', () => {
    it('marks a report read and unread, and reads it when opened', async () => {
        vi.mocked(reportsApi.fetchTechReports).mockResolvedValue({ groups: [group({}), group({ id: 'g2', comment: 'Alt', readAt: '2026-12-10T11:00:00Z' })], models: [], more: false });
        render(<TechReportsSection count={2} refreshCount={() => {}} />);
        expect(await screen.findByText('techUnreadState')).toBeInTheDocument();
        fireEvent.click(screen.getByRole('button', { name: 'techMarkUnread' }));
        await waitFor(() => expect(reportsApi.markTechRead).toHaveBeenCalledWith('g2', false));
        expect(screen.getAllByText('techUnreadState')).toHaveLength(2);
        fireEvent.click(screen.getByRole('button', { name: 'Kaputt' }));
        await waitFor(() => expect(reportsApi.markTechRead).toHaveBeenCalledWith('g1', true));
    });

    // Oracle: the reviewer, PR #268 — a refused mark-read puts the row back
    // and keeps the list, with the error as a toast.
    it('reverts a refused read mark and keeps the list', async () => {
        vi.mocked(reportsApi.fetchTechReports).mockResolvedValue({ groups: [group({})], models: [], more: false });
        vi.mocked(reportsApi.markTechRead).mockRejectedValueOnce(new Error('down'));
        render(<TechReportsSection count={1} refreshCount={() => {}} />);
        fireEvent.click(await screen.findByRole('button', { name: 'techMarkRead' }));
        await waitFor(() => expect(toast.error).toHaveBeenCalledWith('techSaveFailed'));
        expect(screen.getByText('techUnreadState')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'Kaputt' })).toBeInTheDocument();
    });
});
