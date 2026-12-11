import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { FeedbackSection } from './FeedbackSection';
import * as api from '../../../publication/api';
import type { FeedbackItem, FeedbackItemsPage, FeedbackSummary } from '../../../publication/api';
import * as format from '../../../publication/format';

// One stable value, as ThemeContext memoises it: a new `t` per render would
// defeat the rows' memoisation the long-list tests measure.
const theme = { t: (k: string) => k, language: 'de' };
vi.mock('../../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
const toast = { success: vi.fn(), error: vi.fn(), info: vi.fn() };
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../../publication/api', async (importOriginal) => ({
    ...(await importOriginal<typeof import('../../../publication/api')>()),
    fetchFeedbackSummary: vi.fn(),
    fetchFeedbackItems: vi.fn(),
    resolveFeedback: vi.fn(),
}));

// formatDate runs once per rendered row: its calls count the rows a change re-renders.
vi.mock('../../../publication/format', async (importOriginal) => {
    const original = await importOriginal<typeof import('../../../publication/format')>();
    return { ...original, formatDate: vi.fn(original.formatDate) };
});

const summary = {
    rating: { count: 0, average: 0, distribution: [0, 0, 0, 0, 0] },
    answers: { positive: 0, negative: 0, withComment: 0 },
    usage: { chats: 0, messages: 0 },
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
    vi.mocked(api.resolveFeedback).mockReset();
});

const page = (items: FeedbackItem[], nextCursor?: string): FeedbackItemsPage => ({ items, nextCursor });

// Oracle: the list on screen belongs to the filter on screen. A response for
// an earlier filter (or a „Mehr laden" started before the switch) that
// arrives late is dropped, not shown.
describe('FeedbackSection filter changes', () => {
    it('ignores a late answer for the previous filter', async () => {
        const open = deferred<FeedbackItemsPage>();
        const resolved = deferred<FeedbackItemsPage>();
        vi.mocked(api.fetchFeedbackItems).mockImplementation((_kb, state) => (state === 'open' ? open.promise : resolved.promise));
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);

        fireEvent.click(await screen.findByRole('button', { name: 'fbStateResolved' }));
        await act(async () => { resolved.resolve(page([item('resolved')])); });
        await act(async () => { open.resolve(page([item('stale open')])); });

        expect(screen.getByText('„resolved“')).toBeInTheDocument();
        expect(screen.queryByText('„stale open“')).toBeNull();
    });

    it('drops a „Mehr laden" page that arrives after a filter switch', async () => {
        const firstPage = Array.from({ length: 50 }, (_, i) => item('open', i));
        const more = deferred<FeedbackItemsPage>();
        vi.mocked(api.fetchFeedbackItems).mockImplementation((_kb, state, cursor) => {
            if (state === 'open') return cursor ? more.promise : Promise.resolve(page(firstPage, 'c1'));
            return Promise.resolve(page([item('resolved')]));
        });
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);
        fireEvent.click(await screen.findByRole('button', { name: 'fbLoadMore' }));
        fireEvent.click(screen.getByRole('button', { name: 'fbStateResolved' }));
        expect(await screen.findByText('„resolved“')).toBeInTheDocument();
        await act(async () => { more.resolve(page([item('late page')])); });

        expect(screen.queryByText('„late page“')).toBeNull();
        expect(screen.getAllByRole('listitem')).toHaveLength(1);
    });

    // Oracle: a mutation refreshes the list on screen. A dismissal that
    // finishes after the filter switched reloads the current filter, not the
    // one the dismissal was started under.
    it('refreshes the current filter when a dismissal finishes after a switch', async () => {
        const dismissed = deferred<void>();
        vi.mocked(api.resolveFeedback).mockReturnValue(dismissed.promise as never);
        vi.mocked(api.fetchFeedbackItems).mockImplementation((_kb, state) =>
            Promise.resolve(page([item(state)])));
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);

        fireEvent.click(await screen.findByRole('button', { name: 'fbDismiss' }));
        fireEvent.click(screen.getByRole('button', { name: 'fbStateResolved' }));
        expect(await screen.findByText('„resolved“')).toBeInTheDocument();
        vi.mocked(api.fetchFeedbackItems).mockClear();
        await act(async () => { dismissed.resolve(); });

        expect(api.fetchFeedbackItems).toHaveBeenCalledTimes(1);
        expect(api.fetchFeedbackItems).toHaveBeenLastCalledWith('kb1', 'resolved');
        expect(await screen.findByText('„resolved“')).toBeInTheDocument();
        expect(screen.queryByText('„open“')).toBeNull();
    });

    // Oracle: one request per cursor — a double click on „Mehr laden" fetches
    // the next page once and appends it once, the button disabled meanwhile.
    it('fetches a page once on a double click', async () => {
        const firstPage = Array.from({ length: 50 }, (_, i) => item('open', i));
        const more = deferred<FeedbackItemsPage>();
        vi.mocked(api.fetchFeedbackItems).mockImplementation((_kb, _state, cursor) =>
            (cursor ? more.promise : Promise.resolve(page(firstPage, 'c1'))));
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);

        const button = await screen.findByRole('button', { name: 'fbLoadMore' });
        fireEvent.click(button);
        fireEvent.click(button);
        expect(button).toBeDisabled();
        await act(async () => { more.resolve(page([item('second', 0), item('second', 1)])); });

        expect(vi.mocked(api.fetchFeedbackItems).mock.calls.filter(([, , c]) => c === 'c1')).toHaveLength(1);
        expect(screen.getAllByRole('listitem')).toHaveLength(52);
        expect(screen.queryByRole('button', { name: 'fbLoadMore' })).toBeNull();
    });
});

// Oracle: CLAUDE.md § Frontend — one change to a long list re-renders one row,
// and a quick dismissal is sent once per item.
describe('FeedbackSection long list', () => {
    it('re-renders only the row being dismissed and sends one resolve', async () => {
        const rows = Array.from({ length: 400 }, (_, i) => item('long', i));
        const dismissed = deferred<void>();
        vi.mocked(api.resolveFeedback).mockReturnValue(dismissed.promise as never);
        vi.mocked(api.fetchFeedbackItems).mockResolvedValue(page(rows));
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);
        const buttons = await screen.findAllByRole('button', { name: 'fbDismiss' });
        expect(buttons).toHaveLength(400);
        vi.mocked(format.formatDate).mockClear();

        fireEvent.click(buttons[200]!);
        fireEvent.click(buttons[200]!);

        expect(buttons[200]).toBeDisabled();
        expect(format.formatDate).toHaveBeenCalledTimes(1);
        expect(api.resolveFeedback).toHaveBeenCalledTimes(1);
        expect(api.resolveFeedback).toHaveBeenCalledWith('kb1', expect.objectContaining({ itemIds: ['a:long-200'] }));
    });

    it('renders only the new rows when a page is appended', async () => {
        const first = Array.from({ length: 300 }, (_, i) => item('first', i));
        const more = deferred<FeedbackItemsPage>();
        vi.mocked(api.fetchFeedbackItems).mockImplementation((_kb, _state, cursor) =>
            (cursor ? more.promise : Promise.resolve(page(first, 'c1'))));
        render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);
        fireEvent.click(await screen.findByRole('button', { name: 'fbLoadMore' }));
        vi.mocked(format.formatDate).mockClear();
        await act(async () => { more.resolve(page(Array.from({ length: 50 }, (_, i) => item('second', i)))); });

        expect(screen.getAllByRole('listitem')).toHaveLength(350);
        expect(format.formatDate).toHaveBeenCalledTimes(50);
    });
});

// Oracle: the summary's `usage` (the topic's chats and messages by everyone),
// with the singular and plural label picked by the count.
describe('FeedbackSection usage', () => {
    it('shows the chats and messages of all users', async () => {
        // A label with the placeholder, so the rendered number is checked too
        // (the identity `t` would hide which count went into it).
        const identity = theme.t;
        theme.t = (k: string) => (k === 'fbUsageMessagesMany' ? '{n} Nachrichten' : k);
        try {
            vi.mocked(api.fetchFeedbackSummary).mockResolvedValue({ ...summary, usage: { chats: 1, messages: 2 } });
            vi.mocked(api.fetchFeedbackItems).mockResolvedValue(page([]));
            render(<FeedbackSection kbId="kb1" footerSlot={null} onOpenSection={() => {}} onClose={() => {}} />);
            const tile = await screen.findByTestId('fb-usage');
            await within(tile).findByText('fbUsageChatsOne');
            expect(tile).toHaveTextContent(/^fbUsage1fbUsageChatsOne2 Nachrichten$/);
        } finally {
            theme.t = identity;
        }
    });
});
