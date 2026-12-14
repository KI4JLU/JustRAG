import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ApprovalsSection } from './ApprovalsSection';
import * as api from '../../../publication/api';
import type { QueueItem } from '../../../publication/api';

vi.mock('../../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (k: string) => k, language: 'de' }),
}));
const toast = { success: vi.fn(), error: vi.fn(), info: vi.fn() };
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../../publication/api', async (importOriginal) => ({
    ...(await importOriginal<typeof import('../../../publication/api')>()),
    fetchQueue: vi.fn(),
}));

const proposal = (i: number): QueueItem => ({
    id: `p${i}`, kbId: `kb${i}`, kbName: `Thema ${i}`, status: 'submitted', createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z', reviewCount: 0, reviewsSubmitted: 0,
    checkup: { met: 8, total: 8, ready: true, rating: { count: 0, average: 0, distribution: [0, 0, 0, 0, 0] }, failed: [] },
} as unknown as QueueItem);

// Oracle: the badge counts every open proposal (GET …/count); the queue must
// reach all of them. The server pages it (API.md: nextCursor), so the list
// follows the cursor until there is none.
describe('ApprovalsSection paging', () => {
    it('loads the next page through the cursor until every open proposal is listed', async () => {
        const first = Array.from({ length: 50 }, (_, i) => proposal(i));
        const second = Array.from({ length: 30 }, (_, i) => proposal(50 + i));
        vi.mocked(api.fetchQueue).mockImplementation((_state, cursor) =>
            Promise.resolve(cursor ? { items: second } : { items: first, nextCursor: 'c1' }));
        render(<ApprovalsSection footerSlot={null} onCountChange={() => {}} onDetailChange={() => {}} />);

        expect(await screen.findAllByRole('listitem')).toHaveLength(50);
        fireEvent.click(screen.getByRole('button', { name: 'fbLoadMore' }));
        await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(80));
        expect(api.fetchQueue).toHaveBeenLastCalledWith('open', 'c1');
        expect(screen.getByText('Thema 79')).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'fbLoadMore' })).toBeNull();
    });

    // Oracle: a filter switch starts a new first-page load; the „Mehr laden"
    // still pending for the previous filter belongs to a dead generation and
    // must not keep the new list's button disabled.
    it('re-enables „Mehr laden" when the filter switches during a pending page', async () => {
        const open = Array.from({ length: 50 }, (_, i) => proposal(i));
        const decided = Array.from({ length: 50 }, (_, i) => proposal(100 + i));
        vi.mocked(api.fetchQueue).mockImplementation((state, cursor) => {
            if (cursor === 'o1') return new Promise(() => {}); // never settles
            return Promise.resolve(state === 'open' ? { items: open, nextCursor: 'o1' } : { items: decided, nextCursor: 'd1' });
        });
        render(<ApprovalsSection footerSlot={null} onCountChange={() => {}} onDetailChange={() => {}} />);

        fireEvent.click(await screen.findByRole('button', { name: 'fbLoadMore' }));
        expect(screen.getByRole('button', { name: 'fbLoadMore' })).toBeDisabled();
        fireEvent.click(screen.getByRole('button', { name: 'apprDecided' }));
        expect(await screen.findByText('Thema 100')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'fbLoadMore' })).toBeEnabled();
    });
});
