import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { PublicationSection } from './PublicationSection';
import * as api from '../../../publication/api';
import type { Checkup, CheckupRule, PublicationView } from '../../../publication/api';
import { HttpError } from '../../../utils/userErrors';

vi.mock('../../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (k: string) => k, language: 'de' }),
}));
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }));
vi.mock('../../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm: vi.fn().mockResolvedValue(true) }) }));
vi.mock('axios');
vi.mock('../../../publication/api', async (orig) => ({
    ...(await orig<typeof import('../../../publication/api')>()),
    fetchPublication: vi.fn(),
    proposePublication: vi.fn(),
    withdrawProposal: vi.fn(),
    remindRaters: vi.fn(),
}));

const mocked = vi.mocked(api);

const rule = (id: CheckupRule['id'], met: boolean, extra: Partial<CheckupRule> = {}): CheckupRule => ({
    id, met, group: ['ratings', 'average', 'open_feedback'].includes(id) ? 'testing' : 'content', ...extra,
});

function view(rules: CheckupRule[], over: Partial<PublicationView> = {}): PublicationView {
    const met = rules.filter((r) => r.met).length;
    const checkup = {
        rules, met, total: rules.length, ready: met === rules.length,
        rating: { count: 9, average: 3.8, distribution: [0, 1, 2, 4, 2] }, answers: { positive: 1, negative: 1, withComment: 0 },
        open: 0, overdue: 0, signals: { activeUsers: 3, chats: 5, members: 10, unrated: 2 },
        content: { name: 'Plone', description: 'x', headerText: '', categories: [], fileCount: 3, failedFiles: [], failedCount: 0 },
        thresholds: { minRatings: 15, minAverage: 4, maxOpenDays: 14, ratingMaxAgeDays: 365, reviewDays: 14 },
    } as Checkup;
    return { visibility: 'private', isPublished: false, checkup, proposal: null, canPropose: checkup.ready, ...over };
}

const allContent = [rule('name', true), rule('description', true), rule('documents', true, { value: 3 }), rule('failed_files', true)];

beforeEach(() => {
    vi.mocked(axios.get).mockResolvedValue({ data: [{ name: 'KI' }] });
    mocked.fetchPublication.mockReset();
    mocked.proposePublication.mockReset();
});

// Oracle: the checkup decides (API.md: every rule met, a typed new category
// counts for the category rule) — the section only follows it.
describe('PublicationSection', () => {
    it('keeps „vorschlagen" off while a testing rule fails', async () => {
        mocked.fetchPublication.mockResolvedValue(view([...allContent, rule('category', true, { detail: 'KI' }),
            rule('ratings', false, { value: 9, threshold: 15 }), rule('average', false, { value: 3.8, threshold: 4 }), rule('open_feedback', true)]));
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByRole('heading', { name: /pubGroupTesting/ })).toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'pubPropose' })).toBeDisabled();
    });

    it('counts a typed new category and sends it with the proposal', async () => {
        mocked.fetchPublication.mockResolvedValue(view([...allContent, rule('category', false),
            rule('ratings', true, { value: 15, threshold: 15 }), rule('average', true, { value: 4.2, threshold: 4 }), rule('open_feedback', true)]));
        mocked.proposePublication.mockResolvedValue({} as api.Proposal);
        const user = userEvent.setup();
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        const propose = await screen.findByRole('button', { name: 'pubPropose' });
        expect(propose).toBeDisabled();
        await user.type(screen.getByRole('combobox', { name: 'pubCategoryInput' }), 'Webredaktion');
        expect(propose).toBeEnabled();
        await user.click(propose);
        await waitFor(() => expect(mocked.proposePublication).toHaveBeenCalledWith('kb1', '', 'Webredaktion'));
    });

    // Oracle: API.md — a proposal carries `category` always and `newCategory`
    // only while no category of that name exists; a re-proposal after a decline
    // keeps the chosen one, and a catalog category is not „neu".
    it('prefills the category of a declined proposal, existing in the catalog, and sends it again', async () => {
        mocked.fetchPublication.mockResolvedValue(view([...allContent, rule('category', false),
            rule('ratings', true, { value: 15, threshold: 15 }), rule('average', true, { value: 4.2, threshold: 4 }), rule('open_feedback', true)], {
            proposal: { id: 'p1', kbId: 'kb1', kbName: 'Plone', status: 'declined', category: 'KI', createdAt: '', updatedAt: '', reviewCount: 0, reviewsSubmitted: 0 },
        }));
        mocked.proposePublication.mockResolvedValue({} as api.Proposal);
        const user = userEvent.setup();
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByRole('combobox', { name: 'pubCategoryInput' })).toHaveValue('KI');
        expect(screen.queryByText('pubCategoryNew')).toBeNull();
        await user.click(screen.getByRole('button', { name: /pubPropose/ }));
        await waitFor(() => expect(mocked.proposePublication).toHaveBeenCalledWith('kb1', '', 'KI'));
    });

    it.each([
        [409, 'publication_open_proposal', 'pubOpenProposalError'],
        [409, 'publication_not_private', 'pubNotPrivateError'],
        [422, 'publication_not_ready', 'pubNotReadyError'],
    ])('names a %i %s refusal and reads the section again', async (status, code, key) => {
        mocked.fetchPublication.mockResolvedValue(view([...allContent, rule('category', true, { detail: 'KI' }),
            rule('ratings', true, { value: 15, threshold: 15 }), rule('average', true, { value: 4.2, threshold: 4 }), rule('open_feedback', true)]));
        mocked.proposePublication.mockRejectedValue(new HttpError({ status, code }));
        toast.error.mockClear();
        const user = userEvent.setup();
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        await user.click(await screen.findByRole('button', { name: /pubPropose/ }));
        await waitFor(() => expect(toast.error).toHaveBeenCalledWith(key));
        expect(mocked.fetchPublication).toHaveBeenCalledTimes(2);
    });

    it('shows an open proposal with its withdraw action instead of the rules', async () => {
        mocked.fetchPublication.mockResolvedValue(view([...allContent, rule('category', true)], {
            proposal: { id: 'p1', kbId: 'kb1', kbName: 'Plone', status: 'in_review', createdAt: '2026-12-02T10:00:00Z', updatedAt: '', reviewCount: 0, reviewsSubmitted: 0 },
            canPropose: false,
        }));
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByRole('button', { name: 'pubWithdraw' })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'pubPropose' })).toBeNull();
        expect(screen.queryByText('pubGroupContent')).toBeNull();
    });

    it('dates a public topic by its last publication, also without an accepted proposal', async () => {
        vi.mocked(axios.get).mockImplementation((url: string) => Promise.resolve({
            data: url.endsWith('/update-interval') ? { updateIntervalMonths: 6, publishedAt: '2026-10-26T13:54:29Z' } : [],
        }));
        mocked.fetchPublication.mockResolvedValue(view(allContent, { visibility: 'public', isPublished: true }));
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByText('pubStateAcceptedOn')).toBeInTheDocument();
    });

    it('calls a private topic with other members shared and says how many people use it', async () => {
        vi.mocked(axios.get).mockImplementation((url: string) => Promise.resolve({
            data: url.endsWith('/update-interval') ? { updateIntervalMonths: 6, updateIntervalRequired: true, shared: true, userCount: 4 } : [],
        }));
        mocked.fetchPublication.mockResolvedValue(view([...allContent, rule('ratings', false)]));
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByText('pubStateShared')).toBeInTheDocument();
        expect(screen.getByText('pubUsedBy')).toBeInTheDocument();
    });

    it('keeps a topic only its owner uses private, without a usage line', async () => {
        vi.mocked(axios.get).mockImplementation((url: string) => Promise.resolve({
            data: url.endsWith('/update-interval') ? { updateIntervalMonths: null, updateIntervalRequired: false, shared: false, userCount: 1 } : [],
        }));
        mocked.fetchPublication.mockResolvedValue(view([...allContent, rule('ratings', false)]));
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByText('pubStatePrivate')).toBeInTheDocument();
        await waitFor(() => expect(screen.getByText('updateIntervalOff', { exact: false })).toBeInTheDocument());
        expect(screen.queryByText(/pubUsedBy/)).not.toBeInTheDocument();
    });

    it('says why the name cannot be published: a test marker or a person', async () => {
        mocked.fetchPublication.mockResolvedValue(view([rule('name', false, { reason: 'test', detail: 'Rollen-Test' }), ...allContent.slice(1)]));
        const { unmount } = render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByText('pubRuleNameTest')).toBeInTheDocument();
        unmount();
        mocked.fetchPublication.mockResolvedValue(view([rule('name', false, { reason: 'person', detail: 'Vorlesung Prof. Mustermann' }), ...allContent.slice(1)]));
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByText('pubRuleNamePerson')).toBeInTheDocument();
    });

    it('does not date a staged public topic as live in „Entdecken"', async () => {
        vi.mocked(axios.get).mockImplementation((url: string) => Promise.resolve({
            data: url.endsWith('/update-interval') ? { updateIntervalMonths: 6, updateIntervalRequired: true, shared: true, userCount: 2, publishedAt: '2026-10-26T13:54:29Z' } : [],
        }));
        mocked.fetchPublication.mockResolvedValue(view(allContent, { visibility: 'public', isPublished: false }));
        render(<PublicationSection kbId="kb1" footerSlot={null} onOpenSection={vi.fn()} onClose={vi.fn()} />);
        expect(await screen.findByText('pubStateStaged')).toBeInTheDocument();
        expect(screen.queryByText('pubStateAcceptedOn')).not.toBeInTheDocument();
    });
});

