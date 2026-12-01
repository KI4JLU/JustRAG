import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios, { AxiosError, AxiosHeaders } from 'axios';
import { OwnPasswordForm } from './OwnPasswordForm';
import { translations } from '../../i18n/translations';

vi.mock('axios', async (importOriginal) => {
    const actual = await importOriginal<typeof import('axios')>();
    return { ...actual, default: { ...actual.default, patch: vi.fn() } };
});
const t = (k: string) => (translations as Record<string, { en: string }>)[k]?.en ?? k;
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t, language: 'en' }) }));
const toastMock = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const logout = vi.hoisted(() => vi.fn());
vi.mock('../../contexts/AuthContext', () => ({
    useAuth: () => ({ user: { id: 'u-1', username: 'jdoe', role: 'user', authMethod: 'local' }, logout }),
}));

const patch = vi.mocked(axios.patch);

function refusal(status: number) {
    const headers = new AxiosHeaders();
    return new AxiosError('refused', 'ERR_BAD_REQUEST', { headers }, null, {
        status, statusText: '', headers: {}, config: { headers }, data: { error: 'raw backend text' },
    });
}

async function fill(current: string, next: string, repeat = next) {
    if (current) await userEvent.type(screen.getByLabelText(t('pwCurrent')), current);
    await userEvent.type(screen.getByLabelText(t('spNewPassword')), next);
    await userEvent.type(screen.getByLabelText(t('spRepeatPassword')), repeat);
    await userEvent.click(screen.getByRole('button', { name: t('pwChange') }));
}

beforeEach(() => vi.clearAllMocks());

// Oracle: API.md PATCH /users/{id} — own password with currentPassword; a wrong one is a 403;
// a new password ends every session, this one included.
describe('OwnPasswordForm', () => {
    it('sends the current and the new password, then signs out', async () => {
        patch.mockResolvedValueOnce({ data: {} });
        render(<OwnPasswordForm onCancel={vi.fn()} />);
        await fill('old-secret', 'new-secret-1');
        expect(patch).toHaveBeenCalledWith(expect.stringMatching(/\/api\/users\/u-1$/), { currentPassword: 'old-secret', password: 'new-secret-1' });
        expect(toastMock.success).toHaveBeenCalledWith(t('pwChanged'));
        expect(logout).toHaveBeenCalled();
    });

    it('checks the fields before sending anything', async () => {
        render(<OwnPasswordForm onCancel={vi.fn()} />);
        await fill('', 'new-secret-1', 'new-secret-2');
        expect(screen.getByText(t('fieldRequired'))).toBeInTheDocument();
        expect(screen.getByText(t('spMismatch'))).toBeInTheDocument();
        expect(patch).not.toHaveBeenCalled();
    });

    it('says the current password is wrong on a 403 and stays signed in', async () => {
        patch.mockRejectedValueOnce(refusal(403));
        render(<OwnPasswordForm onCancel={vi.fn()} />);
        await fill('wrong-one', 'new-secret-1');
        expect(await screen.findByText(t('pwWrongCurrent'))).toBeInTheDocument();
        expect(screen.queryByText('raw backend text')).toBeNull();
        expect(logout).not.toHaveBeenCalled();
    });

    it('goes back without a change', async () => {
        const onCancel = vi.fn();
        render(<OwnPasswordForm onCancel={onCancel} />);
        await userEvent.click(screen.getByRole('button', { name: t('cancel') }));
        expect(onCancel).toHaveBeenCalled();
    });
});
