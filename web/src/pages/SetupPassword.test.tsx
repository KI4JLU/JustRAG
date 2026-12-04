import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios, { AxiosError, AxiosHeaders } from 'axios';
import SetupPassword from './SetupPassword';
import { tokenFromHash } from '../utils/accountManagement';
import { withRouter } from '../test/withRouter';
import { translations } from '../i18n/translations';

vi.mock('axios', async (importOriginal) => {
    const actual = await importOriginal<typeof import('axios')>();
    return { ...actual, default: { ...actual.default, get: vi.fn(), post: vi.fn() } };
});
const t = (k: string) => (translations as Record<string, { en: string }>)[k]?.en ?? k;
const theme = vi.hoisted(() => ({ language: 'en' as const, setLanguage: () => {}, t: (k: string) => k }));
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => ({ ...theme, t }) }));

const post = vi.mocked(axios.post);

function refusal(status: number, code: string) {
    const headers = new AxiosHeaders();
    return new AxiosError('refused', 'ERR_BAD_REQUEST', { headers }, null, {
        status, statusText: '', headers: {}, config: { headers }, data: { error: 'raw backend text', code },
    });
}

function open(hash = '#token=tok-1', session: { signedInAs?: string; onSignOut?: () => void } = {}) {
    window.history.pushState({}, '', `/setup-password${hash}`);
    return render(withRouter(<SetupPassword siteConfigs={{}} {...session} />, '/setup-password'));
}

const CHECKED = { data: { username: 'jdoe', purpose: 'setup', expiresAt: '2026-12-03T12:00:00Z' } };

beforeEach(() => {
    post.mockReset();
    window.history.pushState({}, '', '/');
});

// Oracle: API.md (POST /auth/password-setup/check and /auth/password-setup) — the token
// travels in the body, the page reads it from the fragment; refusals map by `code`.
describe('SetupPassword', () => {
    it('reads the token from the fragment only', () => {
        expect(tokenFromHash('#token=abc')).toBe('abc');
        expect(tokenFromHash('#other=1')).toBeNull();
        expect(tokenFromHash('')).toBeNull();
    });

    it('checks the link, then sets the password with the token in the body', async () => {
        post.mockResolvedValueOnce(CHECKED).mockResolvedValueOnce({ data: null, status: 204 });
        open();
        expect(await screen.findByRole('heading', { level: 1, name: t('spTitleSetup') })).toBeInTheDocument();
        expect(post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/auth\/password-setup\/check$/), { token: 'tok-1' });
        expect(await screen.findByLabelText(t('spNewPassword'))).toBeInTheDocument();
        expect(screen.getByText('@jdoe')).toBeInTheDocument();
        expect(screen.getByText(t('spBadgeNew'))).toBeInTheDocument();

        await userEvent.type(screen.getByLabelText(t('spNewPassword')), 'correct horse');
        await userEvent.type(screen.getByLabelText(t('spRepeatPassword')), 'correct horse');
        await userEvent.click(screen.getByRole('button', { name: t('spSubmit') }));

        expect(post).toHaveBeenLastCalledWith(expect.stringMatching(/\/api\/auth\/password-setup$/), { token: 'tok-1', password: 'correct horse' });
        expect(await screen.findByRole('heading', { level: 1, name: t('spDoneTitle') })).toBeInTheDocument();
        expect(screen.getByRole('button', { name: t('spToLogin') })).toBeInTheDocument();
    });

    it('names a reset link as such', async () => {
        post.mockResolvedValueOnce({ data: { ...CHECKED.data, purpose: 'reset' } });
        open();
        expect(await screen.findByRole('heading', { level: 1, name: t('spTitleReset') })).toBeInTheDocument();
        expect(screen.getByText(t('spBadgeReset'))).toBeInTheDocument();
        expect(screen.queryByText(t('spBadgeNew'))).not.toBeInTheDocument();
    });

    it('shows whose account it is: name with the username, e-mail and the link expiry', async () => {
        post.mockResolvedValueOnce({ data: { ...CHECKED.data, firstName: 'Jane', lastName: 'Doe', email: 'jane@example.org' } });
        open();
        await screen.findByLabelText(t('spNewPassword'));
        expect(screen.getByText('Jane Doe', { exact: false })).toHaveTextContent('Jane Doe (@jdoe)');
        expect(screen.getByText('jane@example.org')).toBeInTheDocument();
        expect(screen.getByText(/Single use, valid until /)).toBeInTheDocument();
    });

    it('refuses a short or mismatched password before sending it', async () => {
        post.mockResolvedValueOnce(CHECKED);
        open();
        const pw = await screen.findByLabelText(t('spNewPassword'));
        await userEvent.type(pw, 'short');
        await userEvent.click(screen.getByRole('button', { name: t('spSubmit') }));
        expect(screen.getByText(t('spTooShort'))).toBeInTheDocument();

        await userEvent.clear(pw);
        await userEvent.type(pw, 'long enough');
        await userEvent.type(screen.getByLabelText(t('spRepeatPassword')), 'long enougH');
        await userEvent.click(screen.getByRole('button', { name: t('spSubmit') }));
        expect(screen.getByText(t('spMismatch'))).toBeInTheDocument();
        expect(post).toHaveBeenCalledTimes(1);
    });

    it.each([
        ['setup_link_used', 410, 'errorSetupLinkUsed'],
        ['setup_link_expired', 410, 'errorSetupLinkExpired'],
        ['setup_link_invalid', 404, 'errorSetupLinkInvalid'],
        ['local_auth_disabled', 409, 'errorLocalAuthDisabled'],
    ])('a %s link says so, not the raw text', async (code, status, key) => {
        post.mockRejectedValueOnce(refusal(status, code));
        open();
        expect(await screen.findByText(t(key))).toBeInTheDocument();
        expect(screen.queryByText('raw backend text')).toBeNull();
        expect(screen.queryByLabelText(t('spNewPassword'))).toBeNull();
        expect(screen.queryByRole('button', { name: t('spRetry') })).toBeNull();
    });

    it.each([
        ['no answer', new AxiosError('Network Error', 'ERR_NETWORK')],
        ['a 503', refusal(503, 'unavailable')],
    ])('after %s, offers to check the same link again', async (_case, err) => {
        post.mockRejectedValueOnce(err).mockResolvedValueOnce(CHECKED);
        open();
        expect(await screen.findByText(t('spCheckFailedTitle'))).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: t('spRetry') }));
        expect(await screen.findByLabelText(t('spNewPassword'))).toBeInTheDocument();
        expect(post).toHaveBeenCalledTimes(2);
        expect(post).toHaveBeenLastCalledWith(expect.stringMatching(/\/check$/), { token: 'tok-1' });
    });

    const setPassword = async () => {
        await userEvent.type(await screen.findByLabelText(t('spNewPassword')), 'correct horse');
        await userEvent.type(screen.getByLabelText(t('spRepeatPassword')), 'correct horse');
        await userEvent.click(screen.getByRole('button', { name: t('spSubmit') }));
    };

    it('signed in as someone else (an admin trying a link), leads back to the app and keeps that session', async () => {
        const onSignOut = vi.fn();
        post.mockResolvedValueOnce(CHECKED).mockResolvedValueOnce({ data: null, status: 204 });
        open('#token=tok-1', { signedInAs: 'root', onSignOut });
        await setPassword();
        expect(await screen.findByRole('button', { name: t('spBackToApp') })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: t('spToLogin') })).toBeNull();
        expect(onSignOut).not.toHaveBeenCalled();
    });

    it('signed in as the link\'s own account, ends that session: the server revoked it', async () => {
        const onSignOut = vi.fn();
        post.mockResolvedValueOnce(CHECKED).mockResolvedValueOnce({ data: null, status: 204 });
        open('#token=tok-1', { signedInAs: 'JDoe', onSignOut });
        await setPassword();
        await screen.findByRole('heading', { level: 1, name: t('spDoneTitle') });
        expect(onSignOut).toHaveBeenCalledTimes(1);
    });

    it('opens the legal pages in a new tab, so the form and its link stay', async () => {
        const opened = vi.spyOn(window, 'open').mockReturnValue(null);
        post.mockResolvedValueOnce(CHECKED);
        open();
        await screen.findByLabelText(t('spNewPassword'));
        await userEvent.click(screen.getByRole('button', { name: t('termsOfUse') }));
        expect(opened).toHaveBeenCalledWith(expect.stringMatching(/\/terms$/), '_blank', 'noopener');
        expect(screen.getByLabelText(t('spNewPassword'))).toBeInTheDocument();
        opened.mockRestore();
    });

    it('without a token in the URL, says the link is invalid and asks nothing', async () => {
        open('');
        expect(await screen.findByText(t('errorSetupLinkInvalid'))).toBeInTheDocument();
        expect(post).not.toHaveBeenCalled();
    });

    it('starts over for a second link opened in the same tab', async () => {
        post.mockResolvedValueOnce(CHECKED).mockResolvedValueOnce({ data: { ...CHECKED.data, username: 'other' } });
        open();
        await userEvent.type(await screen.findByLabelText(t('spNewPassword')), 'typed for jdoe');
        window.location.hash = '#token=tok-2';
        expect(await screen.findByText('@other')).toBeInTheDocument();
        expect(post).toHaveBeenLastCalledWith(expect.stringMatching(/\/check$/), { token: 'tok-2' });
        expect(screen.getByLabelText(t('spNewPassword'))).toHaveValue('');
    });

    it('shows a refused password at its field', async () => {
        post.mockResolvedValueOnce(CHECKED).mockRejectedValueOnce(refusal(400, 'password_invalid'));
        open();
        await userEvent.type(await screen.findByLabelText(t('spNewPassword')), 'long enough');
        await userEvent.type(screen.getByLabelText(t('spRepeatPassword')), 'long enough');
        await userEvent.click(screen.getByRole('button', { name: t('spSubmit') }));
        expect(await screen.findByText(t('errorPasswordInvalid'))).toBeInTheDocument();
        expect(screen.getByLabelText(t('spNewPassword'))).toBeInTheDocument();
    });
});
