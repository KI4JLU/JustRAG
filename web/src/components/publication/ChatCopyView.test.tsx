import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ChatCopyView } from './ChatCopyView';
import type { FeedbackSnapshot } from '../../publication/api';
import { HttpError } from '../../utils/userErrors';

vi.mock('../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (key: string) => key, language: 'en' as const }),
}));
vi.mock('../../contexts/ToastContext', () => ({
    useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }),
}));
vi.mock('../../contexts/AuthContext', () => ({
    useAuth: () => ({ user: null, siteConfigs: {} }),
}));
vi.mock('../../hooks/useReducedMotion', () => ({
    useReducedMotion: () => false,
    getMotionProps: () => ({}),
}));

const snapshot = (over: Partial<FeedbackSnapshot> = {}): FeedbackSnapshot => ({
    questions: 1, answers: 1, sources: 1, createdAt: '2026-12-10T10:00:00Z',
    messages: [
        { role: 'user', content: 'Was regelt das HessHG zu Gebühren?', createdAt: '2026-12-10T10:00:00Z', sources: null },
        {
            role: 'ai', content: 'Gebühren regelt § 20 [1].', createdAt: '2026-12-10T10:00:05Z',
            sources: [{ index: 1, fileName: 'hesshg.pdf', title: 'hesshg.pdf', content: 'Frozen excerpt', passages: [] } as never],
        },
    ],
    ...over,
});

describe('ChatCopyView', () => {
    it('shows the copy as a chat, read-only, with its sources', async () => {
        render(<ChatCopyView load={() => Promise.resolve(snapshot())} onBack={() => {}} />);
        expect(await screen.findByText('Was regelt das HessHG zu Gebühren?')).toBeInTheDocument();
        expect(screen.getByText(/Gebühren regelt § 20/)).toBeInTheDocument();
        // The answer's sources toggle, as in a chat.
        expect(screen.getByRole('button', { name: /1/ })).toBeInTheDocument();
        // No composer: the notice stands in its place.
        expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
        expect(screen.getByTestId('chat-copy-notice')).toHaveTextContent('feedbackCopyDescription');
        expect(screen.queryByText('feedbackCopyCitationsHidden')).not.toBeInTheDocument();
    });

    it('says when the rater saw the answers without their sources', async () => {
        render(<ChatCopyView load={() => Promise.resolve(snapshot({ citationsHidden: true }))} onBack={() => {}} />);
        expect(await screen.findByText('feedbackCopyCitationsHidden')).toBeInTheDocument();
    });

    it('goes back, and offers a retry when the copy does not load', async () => {
        const onBack = vi.fn();
        const load = vi.fn().mockRejectedValueOnce(new Error('down')).mockResolvedValue(snapshot());
        render(<ChatCopyView load={load} onBack={onBack} />);
        await userEvent.click(await screen.findByRole('button', { name: 'asstRetry' }));
        expect(await screen.findByText('Was regelt das HessHG zu Gebühren?')).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: 'back' }));
        expect(onBack).toHaveBeenCalledOnce();
    });

    it.each([403, 404])('says a %i copy is gone and offers back, not a retry', async (status) => {
        const onBack = vi.fn();
        render(<ChatCopyView load={() => Promise.reject(new HttpError({ status }))} onBack={onBack} />);
        expect(await screen.findByText('feedbackCopyNotFound')).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'asstRetry' })).not.toBeInTheDocument();
        const backs = screen.getAllByRole('button', { name: 'back' });
        await userEvent.click(backs[backs.length - 1]!);
        expect(onBack).toHaveBeenCalledOnce();
    });
});
