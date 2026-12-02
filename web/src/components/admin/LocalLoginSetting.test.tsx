import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { LocalLoginSetting } from './LocalLoginSetting';
import { translations } from '../../i18n/translations';

vi.mock('axios', async (importOriginal) => {
    const actual = await importOriginal<typeof import('axios')>();
    return { ...actual, default: { ...actual.default, get: vi.fn(), post: vi.fn() } };
});
const t = (k: string) => (translations as Record<string, { en: string }>)[k]?.en ?? k;
const themeMock = vi.hoisted(() => ({ t: (k: string) => k, language: 'en' }));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ ...themeMock, t }) }));
const toastMock = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const modalMock = vi.hoisted(() => ({ showConfirm: vi.fn(async () => true) }));
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => modalMock }));

const get = vi.mocked(axios.get);
const post = vi.mocked(axios.post);

function serve(stored: string | undefined, envOverride = false) {
    get.mockImplementation(async (url: string) => (url.endsWith('/api/site-config')
        ? { data: stored === undefined ? {} : { local_auth_enabled: stored } }
        : { data: { providers: [], localAuthEnabled: !envOverride && stored !== 'false', localAuthEnvOverride: envOverride } }));
}

beforeEach(() => {
    vi.clearAllMocks();
    modalMock.showConfirm.mockResolvedValue(true);
    post.mockResolvedValue({ data: {} });
});

// Oracle: localauth.Enabled — unset means on, "false" means off; DISABLE_LOCAL_AUTH wins.
describe('LocalLoginSetting', () => {
    it('is on while the setting is unset', async () => {
        serve(undefined);
        render(<LocalLoginSetting />);
        await waitFor(() => expect(screen.getByRole('switch', { name: t('luLocalLogin') })).toBeEnabled());
        expect(screen.getByRole('switch')).toBeChecked();
    });

    it('asks before switching off, then saves "false"', async () => {
        serve('true');
        render(<LocalLoginSetting />);
        const sw = screen.getByRole('switch', { name: t('luLocalLogin') });
        await waitFor(() => expect(sw).toBeEnabled());
        await userEvent.click(sw);
        expect(modalMock.showConfirm).toHaveBeenCalled();
        expect(post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/site-config$/), { configs: { local_auth_enabled: 'false' } });
        await waitFor(() => expect(sw).not.toBeChecked());
    });

    it('keeps it on when the confirmation is declined', async () => {
        serve('true');
        modalMock.showConfirm.mockResolvedValueOnce(false);
        render(<LocalLoginSetting />);
        const sw = screen.getByRole('switch', { name: t('luLocalLogin') });
        await waitFor(() => expect(sw).toBeEnabled());
        await userEvent.click(sw);
        expect(post).not.toHaveBeenCalled();
        expect(sw).toBeChecked();
    });

    it('switches on without asking', async () => {
        serve('false');
        render(<LocalLoginSetting />);
        const sw = screen.getByRole('switch', { name: t('luLocalLogin') });
        await waitFor(() => expect(sw).toBeEnabled());
        expect(sw).not.toBeChecked();
        await userEvent.click(sw);
        expect(modalMock.showConfirm).not.toHaveBeenCalled();
        expect(post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/site-config$/), { configs: { local_auth_enabled: 'true' } });
    });

    it('is off and locked while the env var overrides it, and says why', async () => {
        serve(undefined, true);
        render(<LocalLoginSetting />);
        expect(await screen.findByText(new RegExp('DISABLE_LOCAL_AUTH'))).toBeInTheDocument();
        const sw = screen.getByRole('switch', { name: t('luLocalLogin') });
        expect(sw).toBeDisabled();
        expect(sw).not.toBeChecked();
    });
});
