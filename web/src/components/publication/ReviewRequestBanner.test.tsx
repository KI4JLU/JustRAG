import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ReviewRequestBanner } from './ReviewRequestBanner';
import * as api from '../../publication/api';
import { HttpError } from '../../utils/userErrors';

const theme = vi.hoisted(() => ({ t: (k: string) => k, language: 'de' }));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => theme }));
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../publication/api', () => ({ submitReview: vi.fn() }));

const review = { id: 'r1', proposalId: 'p1', dueAt: '2026-12-20T22:59:59Z', createdAt: '2026-12-10T10:00:00Z' };

beforeEach(() => {
    vi.mocked(api.submitReview).mockReset();
    toast.error.mockClear();
});

// Oracle: API.md — a review that ended (deadline, decision) is refused with
// 409 publication_review_closed; nothing is left to send, so the banner goes.
describe('ReviewRequestBanner', () => {
    it('says the review ended and lets the banner go on publication_review_closed', async () => {
        vi.mocked(api.submitReview).mockRejectedValue(new HttpError({ status: 409, code: 'publication_review_closed' }));
        const onDone = vi.fn();
        const user = userEvent.setup();
        render(<ReviewRequestBanner kbId="kb1" kbName="Plone" review={review} onDone={onDone} />);
        await user.click(screen.getByRole('button', { name: 'revGive' }));
        await user.click(screen.getByRole('button', { name: 'revSend' }));
        await waitFor(() => expect(toast.error).toHaveBeenCalledWith('revClosedError'));
        expect(onDone).toHaveBeenCalledOnce();
    });

    it('keeps the form for another try on other failures', async () => {
        vi.mocked(api.submitReview).mockRejectedValue(new HttpError({ status: 500 }));
        const onDone = vi.fn();
        const user = userEvent.setup();
        render(<ReviewRequestBanner kbId="kb1" kbName="Plone" review={review} onDone={onDone} />);
        await user.click(screen.getByRole('button', { name: 'revGive' }));
        await user.click(screen.getByRole('button', { name: 'revSend' }));
        await waitFor(() => expect(toast.error).toHaveBeenCalledWith('revFailed'));
        expect(onDone).not.toHaveBeenCalled();
        expect(screen.getByRole('button', { name: 'revSend' })).toBeEnabled();
    });
});
