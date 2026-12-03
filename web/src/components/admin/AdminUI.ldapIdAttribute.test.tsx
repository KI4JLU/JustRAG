import { describe, it, expect, beforeEach, vi, type Mock } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import { AdminHarness } from '../../test/AdminHarness';

/* ---------------------------------------------------------------------------
 * The LDAP provider's ID attribute (config.uniqueIdAttribute).
 *
 * ORACLE: the backend contract (API.md § Login providers) — the field is an
 * attribute name (descriptor or numeric OID, no options) or empty, and a save
 * sends the whole config, so editing another field must not drop it.
 * ------------------------------------------------------------------------- */

vi.mock('axios', () => ({
    default: { get: vi.fn(), post: vi.fn(), patch: vi.fn() },
}));

const themeMock = { t: (k: string) => k, language: 'en' as const };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toastMock = { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const modalMock = { showConfirm: vi.fn(), showAlert: vi.fn(), showPrompt: vi.fn() };
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => modalMock }));
vi.mock('../../hooks/useReducedMotion', () => ({
    useReducedMotion: () => false,
    getMotionProps: () => ({}),
}));

const provider = {
    id: 'p-1', type: 'ldap', name: 'Campus LDAP', isActive: true,
    config: {
        url: 'ldap://x', searchBase: 'ou=people,dc=uni', searchFilter: '(uid={{username}})', uniqueIdAttribute: 'employeeNumber',
        // A key the form does not show, set through the API.
        tlsServerName: 'ldap.uni.example',
    },
};

const footer = () => {
    const el = document.querySelector<HTMLElement>('[data-slot="settings-dialog-footer"]');
    if (!el) throw new Error('the dialog rendered no footer');
    return within(el);
};

beforeEach(() => {
    vi.clearAllMocks();
    Element.prototype.hasPointerCapture = vi.fn(() => false);
    Element.prototype.setPointerCapture = vi.fn();
    Element.prototype.releasePointerCapture = vi.fn();
    Element.prototype.scrollIntoView = vi.fn();
    (axios.get as unknown as Mock).mockImplementation((url: string) =>
        Promise.resolve({ data: String(url).includes('/admin/auth-providers') ? [provider] : [] }));
    (axios.patch as unknown as Mock).mockResolvedValue({ data: provider });
});

const editProvider = async () => {
    render(<AdminHarness userRole="superadmin" section="auth" />);
    await userEvent.click(await screen.findByRole('button', { name: 'kbActions: Campus LDAP' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: 'editProvider' }));
};

describe('AdminUI → LDAP ID attribute', () => {
    it('keeps the stored attribute and keys the form does not show when another field is edited', async () => {
        await editProvider();
        expect(screen.getByLabelText('ldapUniqueIdAttribute')).toHaveValue('employeeNumber');

        const url = screen.getByLabelText('ldapUrl');
        await userEvent.clear(url);
        await userEvent.type(url, 'ldaps://y');
        await userEvent.click(footer().getByRole('button', { name: 'saveProvider' }));

        expect(axios.patch).toHaveBeenCalledWith(
            expect.stringContaining('/api/admin/auth-providers/p-1'),
            expect.objectContaining({ config: expect.objectContaining({
                url: 'ldaps://y', uniqueIdAttribute: 'employeeNumber', tlsServerName: 'ldap.uni.example',
            }) }),
        );
    });

    it('starts from empty fields of the new protocol when the type changes', async () => {
        await editProvider();
        await userEvent.click(screen.getByRole('combobox', { name: 'providerType' }));
        await userEvent.click(await screen.findByRole('option', { name: 'OIDC' }));
        await userEvent.type(screen.getByLabelText('oidcIssuerUrl'), 'https://idp.example');
        await userEvent.type(screen.getByLabelText('oidcClientId'), 'app');
        await userEvent.type(screen.getByLabelText('oidcRedirectUri'), 'https://app.example/cb');
        await userEvent.click(footer().getByRole('button', { name: 'saveProvider' }));

        expect(axios.patch).toHaveBeenCalledTimes(1);
        const sent = (axios.patch as unknown as Mock).mock.calls[0][1] as { type: string; config: Record<string, unknown> };
        expect(sent.type).toBe('oidc');
        for (const key of ['url', 'searchBase', 'bindCredentials', 'uniqueIdAttribute', 'tlsServerName']) {
            expect(sent.config).not.toHaveProperty(key);
        }
    });

    it.each(['objectGUID;binary', '1.3.6.1.1.16.4'])('refuses %s (no attribute name), without saving', async (value) => {
        await editProvider();
        const field = screen.getByLabelText('ldapUniqueIdAttribute');
        await userEvent.clear(field);
        await userEvent.type(field, value);
        await userEvent.click(footer().getByRole('button', { name: 'saveProvider' }));

        expect(axios.patch).not.toHaveBeenCalled();
        expect(await screen.findByText('ldapUniqueIdAttributeInvalid')).toBeInTheDocument();
    });
});
