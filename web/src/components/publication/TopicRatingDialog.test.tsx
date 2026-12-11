import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AxiosError, AxiosHeaders } from 'axios';
import { TopicRatingDialog } from './TopicRatingDialog';
import { TopicRatingCard } from './TopicRatingCard';
import { resetRatingState } from '../../publication/ratingRequest';
import * as api from '../../publication/api';

vi.mock('../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (k: string) => k, language: 'de' }),
}));
const toast = { success: vi.fn(), error: vi.fn(), info: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'u1' } }) }));
const nav = { onOpenTopic: vi.fn() };
vi.mock('../../contexts/AppNavContext', () => ({ useOptionalAppNav: () => nav }));
vi.mock('../../publication/api', () => ({ fetchMyRating: vi.fn(), saveRating: vi.fn() }));

const mocked = vi.mocked(api);
const request = { kbId: 'kb1', kbName: 'Plone' };

beforeEach(() => {
    vi.resetAllMocks();
    resetRatingState();
    const store = new Map<string, string>();
    vi.stubGlobal('localStorage', {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => { store.set(k, v); },
        removeItem: (k: string) => { store.delete(k); },
        clear: () => store.clear(),
    });
});

function refusal(code: string) {
    return new AxiosError('refused', '403', undefined, undefined, {
        status: 403, statusText: 'Forbidden', headers: {}, config: { headers: new AxiosHeaders() }, data: { error: 'x', code },
    });
}

// Oracle: TopicRatingDialog's doc — the reminder's dialog rates the topic for
// anyone who used it, and tells everyone else why they cannot.
describe('TopicRatingDialog', () => {
    it('rates a topic after one chat and thanks', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 1, counts: true, current: false });
        mocked.saveRating.mockResolvedValue({ chatCount: 1, counts: true, current: true, stars: 5 });
        const onClose = vi.fn();
        const user = userEvent.setup();
        render(<TopicRatingDialog request={request} onClose={onClose} />);
        const send = screen.getByRole('button', { name: 'rateSubmit' });
        expect(send).toBeDisabled();
        await waitFor(() => expect(screen.getAllByRole('radio')).toHaveLength(5));
        await user.click(screen.getAllByRole('radio')[4]);
        await user.type(screen.getByRole('textbox'), 'Sehr gut');
        await user.click(send);
        expect(mocked.saveRating).toHaveBeenCalledWith('kb1', 5, 'Sehr gut');
        expect(toast.success).toHaveBeenCalledWith('rateThanks');
        expect(onClose).toHaveBeenCalled();
    });

    it('prefills an existing rating to change it', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 4, counts: true, current: true, stars: 3, comment: 'Ok', updatedAt: '2026-11-02T10:00:00Z' });
        render(<TopicRatingDialog request={request} onClose={vi.fn()} />);
        await waitFor(() => expect(screen.getAllByRole('radio')[2]).toHaveAttribute('aria-checked', 'true'));
        expect(screen.getByRole('textbox')).toHaveValue('Ok');
        expect(screen.getByText('rateDialogChange')).toBeInTheDocument();
    });

    it('offers no form to someone who never used the topic', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 0, counts: true, current: false });
        const onClose = vi.fn();
        const user = userEvent.setup();
        render(<TopicRatingDialog request={request} onClose={onClose} />);
        expect(await screen.findByText('rateDialogUnused')).toBeInTheDocument();
        expect(screen.queryByRole('radio')).not.toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'rateSubmit' })).not.toBeInTheDocument();
        await user.click(screen.getByRole('button', { name: 'notifActionOpenTopic' }));
        expect(nav.onOpenTopic).toHaveBeenCalledWith('kb1');
        expect(onClose).toHaveBeenCalled();
    });

    it('asks someone who left a public topic to join it first', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 5, counts: true, current: false, joinRequired: true });
        render(<TopicRatingDialog request={request} onClose={vi.fn()} />);
        expect(await screen.findByText('rateDialogJoin')).toBeInTheDocument();
        expect(screen.queryByRole('radio')).not.toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'notifActionOpenTopic' })).toBeInTheDocument();
    });

    // Oracle: GET /rating's notPublishedReadOnly — a self-joined reader of a
    // staged topic rates once it is published again.
    it('says rating waits while the joined topic is not published', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 5, counts: true, current: false, notPublishedReadOnly: true });
        render(<TopicRatingDialog request={request} onClose={vi.fn()} />);
        expect(await screen.findByText('rateDialogNotPublished')).toBeInTheDocument();
        expect(screen.queryByRole('radio')).not.toBeInTheDocument();
    });

    it('switches to the not-published hint when PUT refuses as read-only', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 3, counts: true, current: false });
        mocked.saveRating.mockRejectedValue(refusal('kb_not_published_readonly'));
        const user = userEvent.setup();
        render(<TopicRatingDialog request={request} onClose={vi.fn()} />);
        await waitFor(() => expect(screen.getAllByRole('radio')).toHaveLength(5));
        await user.click(screen.getAllByRole('radio')[3]);
        await user.click(screen.getByRole('button', { name: 'rateSubmit' }));
        expect(await screen.findByText('rateDialogNotPublished')).toBeInTheDocument();
        expect(toast.error).not.toHaveBeenCalled();
    });

    it('tells the people who run the topic their rating would not count', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 9, counts: false, current: false });
        render(<TopicRatingDialog request={request} onClose={vi.fn()} />);
        expect(await screen.findByText('rateDialogManager')).toBeInTheDocument();
        expect(screen.queryByRole('radio')).not.toBeInTheDocument();
    });

    it('keeps the dialog open with an error when saving fails', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 2, counts: true, current: false });
        mocked.saveRating.mockRejectedValue(new Error('offline'));
        const onClose = vi.fn();
        const user = userEvent.setup();
        render(<TopicRatingDialog request={request} onClose={onClose} />);
        await waitFor(() => expect(screen.getAllByRole('radio')).toHaveLength(5));
        await user.click(screen.getAllByRole('radio')[0]);
        await user.click(screen.getByRole('button', { name: 'rateSubmit' }));
        expect(toast.error).toHaveBeenCalledWith('rateFailed');
        expect(toast.success).not.toHaveBeenCalled();
        expect(onClose).not.toHaveBeenCalled();
    });

    it('switches to the explanation when the server says the topic was not used', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 1, counts: true, current: false });
        mocked.saveRating.mockRejectedValue(refusal('rating_requires_use'));
        const user = userEvent.setup();
        render(<TopicRatingDialog request={request} onClose={vi.fn()} />);
        await waitFor(() => expect(screen.getAllByRole('radio')).toHaveLength(5));
        await user.click(screen.getAllByRole('radio')[3]);
        await user.click(screen.getByRole('button', { name: 'rateSubmit' }));
        expect(await screen.findByText('rateDialogUnused')).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'rateSubmit' })).not.toBeInTheDocument();
        expect(toast.error).not.toHaveBeenCalled();
    });

    it('switches to the join hint when the user left the topic meanwhile', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 3, counts: true, current: false });
        mocked.saveRating.mockRejectedValue(refusal('kb_join_required'));
        const user = userEvent.setup();
        render(<TopicRatingDialog request={request} onClose={vi.fn()} />);
        await waitFor(() => expect(screen.getAllByRole('radio')).toHaveLength(5));
        await user.click(screen.getAllByRole('radio')[3]);
        await user.click(screen.getByRole('button', { name: 'rateSubmit' }));
        expect(await screen.findByText('rateDialogJoin')).toBeInTheDocument();
        expect(toast.error).not.toHaveBeenCalled();
    });

    // Oracle: a rating saved in the dialog closes the chat's card for the
    // same topic, so the card cannot overwrite it with its older form.
    it('closes the chat card of the topic once the dialog saved a rating', async () => {
        mocked.fetchMyRating.mockResolvedValue({ chatCount: 5, counts: true, current: false });
        mocked.saveRating.mockResolvedValue({ chatCount: 5, counts: true, current: true, stars: 2 });
        const user = userEvent.setup();
        render(<><TopicRatingCard kbId="kb1" kbName="Plone" /><TopicRatingDialog request={request} onClose={vi.fn()} /></>);
        // The modal dialog hides the page behind it from the accessibility tree.
        expect(await screen.findByRole('region', { name: 'rateTitle', hidden: true })).toBeInTheDocument();
        const dialog = await screen.findByRole('dialog');
        await waitFor(() => expect(dialog.querySelectorAll('[role=radio]')).toHaveLength(5));
        await user.click(dialog.querySelectorAll<HTMLElement>('[role=radio]')[1]);
        await user.click(screen.getAllByRole('button', { name: 'rateSubmit' }).find((b) => dialog.contains(b))!);
        await waitFor(() => expect(screen.queryByRole('region', { name: 'rateTitle', hidden: true })).not.toBeInTheDocument());
    });
});
