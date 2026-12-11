import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { UpdateInterval } from './UpdateInterval';
import { updateDue, type TopicFreshnessState } from './topicFreshness';
import { saveUpdateInterval, type TopicFreshness } from '../../../publication/api';
import { HttpError } from '../../../utils/userErrors';

vi.mock('../../../publication/api', () => ({ saveUpdateInterval: vi.fn() }));

vi.mock('../../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (key: string) => key, language: 'de' as const }),
}));

const segments = () => screen.getByLabelText('updateIntervalLabel').querySelectorAll('button');

const state = (data: Partial<TopicFreshness>): TopicFreshnessState => ({
    data: { updateIntervalMonths: null, updateIntervalRequired: false, shared: false, userCount: 1, ...data }, error: '', reload: vi.fn(), set: vi.fn(),
});

// Oracle: the reminder is due one interval (calendar months) after the last
// source update (notifications.SweepUpdateDue); the bar is the share of it gone.
describe('UpdateInterval', () => {
    beforeEach(() => { vi.useFakeTimers({ toFake: ['Date'] }); vi.setSystemTime(new Date('2026-12-10T12:00:00')); });
    afterEach(() => { vi.useRealTimers(); });

    it('counts the interval from the last source update', () => {
        expect(updateDue('2026-09-10T12:00:00', 6)).toEqual(new Date('2027-03-10T12:00:00'));
        // Month ends clamp as PostgreSQL does, so the card never shows a later date than the reminder.
        expect(updateDue('2027-01-31T12:00:00', 1)).toEqual(new Date('2027-02-28T12:00:00'));
        expect(updateDue('2027-08-31T12:00:00', 6)).toEqual(new Date('2028-02-29T12:00:00'));
    });

    it('shows how much of the interval has passed and when the next update is due', () => {
        render(<UpdateInterval kbId="kb1" freshness={state({ updateIntervalMonths: 6, lastUpdatedAt: '2026-09-10T12:00:00' })} />);
        const bar = screen.getByRole('progressbar', { name: 'updateIntervalProgress' });
        // 91 of 181 days.
        expect(Number(bar.getAttribute('aria-valuenow'))).toBeCloseTo(50.3, 0);
        expect(screen.getByTestId('update-progress')).toHaveTextContent('updateIntervalDue');
    });

    it('fills the bar and says since when an update is overdue', () => {
        render(<UpdateInterval kbId="kb1" freshness={state({ updateIntervalMonths: 2, lastUpdatedAt: '2026-06-01T12:00:00' })} />);
        expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('100');
        expect(screen.getByTestId('update-progress')).toHaveTextContent('updateIntervalOverdue');
    });

    it('has no bar before a source was processed', () => {
        render(<UpdateInterval kbId="kb1" freshness={state({ updateIntervalMonths: 6 })} />);
        expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
        expect(screen.getByText('updateIntervalNoSources')).toBeInTheDocument();
    });

    it('offers no interval on a private topic and shows no due date then', () => {
        render(<UpdateInterval kbId="kb1" freshness={state({ lastUpdatedAt: '2026-09-10T12:00:00' })} />);
        expect(screen.getByRole('button', { name: 'updateIntervalNone' })).toHaveAttribute('aria-pressed', 'true');
        expect(screen.queryByTestId('update-progress')).not.toBeInTheDocument();
        expect(screen.getByText(/updateIntervalOff/)).toBeInTheDocument();
    });

    it('requires an interval on a shared or public topic', () => {
        render(<UpdateInterval kbId="kb1" freshness={state({ updateIntervalMonths: 6, updateIntervalRequired: true })} />);
        expect(screen.queryByRole('button', { name: 'updateIntervalNone' })).not.toBeInTheDocument();
        expect([...segments()].map(r => r.textContent)).toEqual(['updateIntervalChoiceOne', 'updateIntervalChoice', 'updateIntervalChoice']);
        expect(screen.getByText(/updateIntervalRequired/)).toBeInTheDocument();
    });

    it('saves the picked interval at once, and none as null', async () => {
        const freshness = state({ updateIntervalMonths: 6 });
        vi.mocked(saveUpdateInterval).mockResolvedValue({ updateIntervalMonths: 3, updateIntervalRequired: false, shared: false, userCount: 1 });
        render(<UpdateInterval kbId="kb1" freshness={freshness} />);
        fireEvent.click(segments()[2]); // Ohne, 1, 3, 6
        await waitFor(() => expect(freshness.set).toHaveBeenCalled());
        expect(saveUpdateInterval).toHaveBeenLastCalledWith('kb1', 3);
        fireEvent.click(screen.getByRole('button', { name: 'updateIntervalNone' }));
        await waitFor(() => expect(saveUpdateInterval).toHaveBeenLastCalledWith('kb1', null));
    });

    it('keeps offering a stored interval outside the choices', () => {
        render(<UpdateInterval kbId="kb1" freshness={state({ updateIntervalMonths: 12, updateIntervalRequired: true })} />);
        expect(segments()).toHaveLength(4);
        expect(segments()[3]).toHaveAttribute('aria-pressed', 'true');
    });

    // Oracle: the reviewer, PR #268 — a topic shared meanwhile refuses „Ohne"
    // (409 update_interval_required): the section reads the interval again.
    it('reads the interval again when the server requires one now', async () => {
        const freshness = state({ updateIntervalMonths: 6 });
        vi.mocked(saveUpdateInterval).mockRejectedValue(new HttpError({ status: 409, code: 'update_interval_required' }));
        render(<UpdateInterval kbId="kb1" freshness={freshness} />);
        fireEvent.click(screen.getByRole('button', { name: 'updateIntervalNone' }));
        expect(await screen.findByText('updateIntervalRequiredError')).toBeInTheDocument();
        expect(freshness.reload).toHaveBeenCalledOnce();
    });
});
