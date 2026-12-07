import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { FeedbackSection } from './FeedbackSection';
import * as api from '../../../publication/api';
import type { FeedbackItem, FeedbackSummary } from '../../../publication/api';

vi.mock('../../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (k: string) => k, language: 'de' }),
}));
const toast = { success: vi.fn(), error: vi.fn(), info: vi.fn() };
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../../publication/api', async (importOriginal) => ({
    ...(await importOriginal<typeof import('../../../publication/api')>()),
    fetchFeedbackSummary: vi.fn(),
    fetchFeedbackItems: vi.fn(),
}));

const summary = {
    rating: { count: 0, average: 0, distribution: [0, 0, 0, 0, 0] },
    answers: { positive: 0, negative: 0, withComment: 0 },
    open: 0, overdue: 0, causes: [], unsupported: 0,
    thresholds: { maxOpenDays: 14 },
} as unknown as FeedbackSummary;

const item = (comment: string, i = 0): FeedbackItem => ({
    id: `a:${comment}-${i}`, kind: 'answer', rating: 'negative', comment, shared: false,
    createdAt: '2026-01-01T00:00:00Z', open: true, overdue: false,
} as unknown as FeedbackItem);

function deferred<T>() {
    let resolve!: (v: T) => void;
    const promise = new Promise<T>((r) => { resolve = r; });
    return { promise, resolve };
}

beforeEach(() => {
    vi.mocked(api.fetchFeedbackSummary).mockReset().mockResolvedValue(summary);
    vi.mocked(api.fetchFeedbackItems).mockReset();
});

// Oracle: the list on screen belongs to the filter on screen. A response for
// an earlier filter (or a „Mehr laden" started before the switch) that
// arrives late is dropped, not shown.
describe('FeedbackSection filter changes', () => {
    it('ignores a late answer for the previous filter', async () => {
        const open = deferred<FeedbackItem[]>();
        const resolved = deferred<FeedbackItem[]>();
        vi.mocked(api.fetchFeedbackItems).mockImplementation((_kb, state) => (state === 'open' ? open.promise : resolved.promise));
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);

        fireEvent.click(await screen.findByRole('button', { name: 'fbStateResolved' }));
        await act(async () => { resolved.resolve([item('resolved')]); });
        await act(async () => { open.resolve([item('stale open')]); });

        expect(screen.getByText('„resolved“')).toBeInTheDocument();
        expect(screen.queryByText('„stale open“')).toBeNull();
    });

    it('drops a „Mehr laden" page that arrives after a filter switch', async () => {
        const firstPage = Array.from({ length: 50 }, (_, i) => item('open', i));
        const more = deferred<FeedbackItem[]>();
        vi.mocked(api.fetchFeedbackItems).mockImplementation((_kb, state, before) => {
            if (state === 'open') return before ? more.promise : Promise.resolve(firstPage);
            return Promise.resolve([item('resolved')]);
        });
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);
        fireEvent.click(await screen.findByRole('button', { name: 'fbLoadMore' }));
        fireEvent.click(screen.getByRole('button', { name: 'fbStateResolved' }));
        expect(await screen.findByText('„resolved“')).toBeInTheDocument();
        await act(async () => { more.resolve([item('late page')]); });

        expect(screen.queryByText('„late page“')).toBeNull();
        expect(screen.getAllByRole('listitem')).toHaveLength(1);
    });
});
