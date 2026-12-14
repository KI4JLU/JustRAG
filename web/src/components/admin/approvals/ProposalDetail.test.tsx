import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import { ProposalDetail } from './ProposalDetail';
import * as api from '../../../publication/api';
import type { Checkup, Proposal } from '../../../publication/api';

const theme = vi.hoisted(() => ({ t: (k: string) => k, language: 'de' }));
vi.mock('../../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }) }));
vi.mock('../../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm: vi.fn() }) }));
vi.mock('../../../publication/api', async (orig) => ({
    ...(await orig<typeof import('../../../publication/api')>()),
    fetchProposal: vi.fn(),
    claimProposal: vi.fn(() => Promise.resolve()),
}));

const proposal = (over: Partial<Proposal>): Proposal => ({
    id: 'p1', kbId: 'kb1', kbName: 'Plone', status: 'in_review', createdAt: '2026-12-10T10:00:00Z', updatedAt: '2026-12-10T10:00:00Z',
    reviewCount: 0, reviewsSubmitted: 0, ...over,
});
const checkup = (categories: string[]): Checkup => ({
    rules: [], met: 0, total: 0, ready: true,
    rating: { count: 0, average: 0, distribution: [0, 0, 0, 0, 0] }, answers: { positive: 0, negative: 0, withComment: 0 },
    open: 0, overdue: 0, signals: { activeUsers: 0, chats: 0, members: 1, unrated: 0 },
    content: { name: 'Plone', description: 'x', headerText: '', categories, fileCount: 1, failedFiles: [], failedCount: 0 },
    thresholds: { minRatings: 15, minAverage: 4, maxOpenDays: 14, ratingMaxAgeDays: 365, reviewDays: 14 },
});

beforeEach(() => vi.mocked(api.fetchProposal).mockReset());

// Oracle: API.md — a proposal carries `category` (what accepting links as the
// topic's only category) and `newCategory` only while none of that name
// exists. The preview shows the category the topic gets; the alert says
// whenever accepting changes it.
describe('ProposalDetail category', () => {
    it('previews an existing category that replaces the current one, and says so', async () => {
        vi.mocked(api.fetchProposal).mockResolvedValue({ proposal: proposal({ category: 'Recht' }), checkup: checkup(['Alt']) });
        render(<ProposalDetail id="p1" footerSlot={null} onBack={() => {}} />);
        expect(await screen.findByText('apprChangedCategory')).toBeInTheDocument();
        expect(screen.getByText('Recht')).toBeInTheDocument();
        expect(screen.queryByText('Alt')).toBeNull();
    });

    it('says a new category is created', async () => {
        vi.mocked(api.fetchProposal).mockResolvedValue({ proposal: proposal({ category: 'Neu', newCategory: 'Neu' }), checkup: checkup([]) });
        render(<ProposalDetail id="p1" footerSlot={null} onBack={() => {}} />);
        expect(await screen.findByText('apprNewCategory')).toBeInTheDocument();
    });

    it('says nothing when the category stays', async () => {
        vi.mocked(api.fetchProposal).mockResolvedValue({ proposal: proposal({ category: 'recht' }), checkup: checkup(['Recht']) });
        render(<ProposalDetail id="p1" footerSlot={null} onBack={() => {}} />);
        expect(await screen.findByText('Recht')).toBeInTheDocument();
        expect(screen.queryByText('apprChangedCategory')).toBeNull();
        expect(screen.queryByText('apprNewCategory')).toBeNull();
    });
});
