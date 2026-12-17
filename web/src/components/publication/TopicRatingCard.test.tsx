import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AxiosError, AxiosHeaders } from 'axios';
import { TopicRatingCard } from './TopicRatingCard';
import * as api from '../../publication/api';
import { resetRatingState } from '../../publication/ratingRequest';

vi.mock('../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (k: string) => k, language: 'de' }),
}));
const toast = { success: vi.fn(), error: vi.fn(), info: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'u1' } }) }));
vi.mock('../../publication/api', () => ({ fetchMyRating: vi.fn(), saveRating: vi.fn() }));

const mocked = vi.mocked(api);

// jsdom's localStorage is unreliable on Node 25: an in-memory one per test.
beforeEach(() => {
    const store = new Map<string, string>();
    vi.stubGlobal('localStorage', {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => { store.set(k, v); },
        removeItem: (k: string) => { store.delete(k); },
        clear: () => store.clear(),
    });
    mocked.fetchMyRating.mockReset();
    resetRatingState();
    mocked.saveRating.mockReset();
});

// Oracle: the prompt rules in TopicRatingCard's doc — ask a member whose
// rating counts, after three chats, until they rated or dismissed it.
describe('TopicRatingCard', () => {
    it('asks a member who chatted three times and has not rated', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 3, counts: true, current: false });
        render(<TopicRatingCard kbId="kb1" kbName="Plone" />);
        expect(await screen.findByRole('region', { name: 'rateTitle' })).toBeInTheDocument();
    });

    // Oracle: MyRating.current — a rating too old to count is asked for again,
    // prefilled, and sending it unchanged renews it.
    it('asks to renew an expired rating, prefilled with the old one', async () => {
        mocked.fetchMyRating.mockResolvedValue({
            chatCount: 9, counts: true, current: false, stars: 4, comment: 'Gut', updatedAt: '2025-01-02T10:00:00Z',
        });
        mocked.saveRating.mockResolvedValue({ chatCount: 9, counts: true, current: true, stars: 4 });
        const user = userEvent.setup();
        render(<TopicRatingCard kbId="kb1" kbName="Plone" />);
        expect(await screen.findByRole('region', { name: 'rateRenewTitle' })).toBeInTheDocument();
        expect(screen.getAllByRole('radio')[3]).toHaveAttribute('aria-checked', 'true');
        expect(screen.getByRole('textbox')).toHaveValue('Gut');
        await user.click(screen.getByRole('button', { name: 'rateSubmit' }));
        expect(mocked.saveRating).toHaveBeenCalledWith('kb1', 4, 'Gut');
    });

    it.each([
        ['the owner or a KB admin', { chatCount: 9, counts: false, current: false }],
        ['someone with a current rating', { chatCount: 9, counts: true, current: true, stars: 4 }],
        ['someone with fewer chats', { chatCount: 2, counts: true, current: false }],
        ['someone who has not joined the public topic', { chatCount: 9, counts: true, current: false, joinRequired: true }],
        ['a self-joined reader while the topic is not published', { chatCount: 9, counts: true, current: false, notPublishedReadOnly: true }],
    ])('does not ask %s', async (_label, mine) => {
        mocked.fetchMyRating.mockResolvedValue(mine);
        render(<TopicRatingCard kbId="kb1" kbName="Plone" />);
        await waitFor(() => expect(mocked.fetchMyRating).toHaveBeenCalled());
        expect(screen.queryByRole('region')).toBeNull();
    });

    // Oracle: PUT /rating answers 403 kb_not_published_readonly once the
    // self-joined topic was staged: the card says why and goes away.
    it('goes away when the topic was staged meanwhile', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 3, counts: true, current: false });
        mocked.saveRating.mockRejectedValue(new AxiosError('refused', '403', undefined, undefined, {
            status: 403, statusText: 'Forbidden', headers: {}, config: { headers: new AxiosHeaders() },
            data: { error: 'x', code: 'kb_not_published_readonly' },
        }));
        const user = userEvent.setup();
        render(<TopicRatingCard kbId="kb1" kbName="Plone" />);
        await user.click((await screen.findAllByRole('radio'))[3]);
        await user.click(screen.getByRole('button', { name: 'rateSubmit' }));
        expect(toast.error).toHaveBeenCalledWith('errorKbNotPublishedReadOnly');
        await waitFor(() => expect(screen.queryByRole('region')).toBeNull());
    });

    it('sends the stars and comment and goes away', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 3, counts: true, current: false });
        mocked.saveRating.mockResolvedValue({ chatCount: 3, counts: true, current: true, stars: 4 });
        const user = userEvent.setup();
        render(<TopicRatingCard kbId="kb1" kbName="Plone" />);
        const submit = await screen.findByRole('button', { name: 'rateSubmit' });
        expect(submit).toBeDisabled();
        await user.click(screen.getAllByRole('radio')[3]);
        await user.type(screen.getByRole('textbox'), 'Gut');
        await user.click(submit);
        expect(mocked.saveRating).toHaveBeenCalledWith('kb1', 4, 'Gut');
        await waitFor(() => expect(screen.queryByRole('region')).toBeNull());
    });

    it('stays away after „Später"', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 3, counts: true, current: false });
        const user = userEvent.setup();
        const { unmount } = render(<TopicRatingCard kbId="kb1" kbName="Plone" />);
        await user.click(await screen.findByRole('button', { name: 'rateLater' }));
        unmount();
        render(<TopicRatingCard kbId="kb1" kbName="Plone" />);
        expect(screen.queryByRole('region')).toBeNull();
    });
});
