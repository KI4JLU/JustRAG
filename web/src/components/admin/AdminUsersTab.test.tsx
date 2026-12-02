import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios, { AxiosError, AxiosHeaders } from 'axios';
import AdminUsersTab, { type AdminUser } from './AdminUsersTab';
import { translations } from '../../i18n/translations';

// Real English strings, so the assertions read like the screen (and the range label's placeholders resolve).
const t = (k: string) => (translations as Record<string, { en: string }>)[k]?.en ?? k;
const themeMock = { t, language: 'en' as const };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toastMock = { success: vi.fn(), error: vi.fn(), info: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const modalMock = { showConfirm: vi.fn(async () => true) };
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => modalMock }));
const copyMock = vi.fn<(text: string) => Promise<boolean>>(async () => true);
vi.mock('../../utils/clipboard', () => ({ copyToClipboard: (text: string) => copyMock(text) }));

// Only the request methods are stubbed: axios.isAxiosError stays real, so refusals map by their code.
vi.mock('axios', async (importOriginal) => {
    const actual = await importOriginal<typeof import('axios')>();
    return { ...actual, default: { ...actual.default, get: vi.fn(), post: vi.fn(), patch: vi.fn() } };
});
const mockedAxios = vi.mocked(axios, true);

const handleRoleChange = vi.fn();
const handleDeleteUser = vi.fn();
const onChanged = vi.fn();

const user = (n: number, over: Partial<AdminUser> = {}): AdminUser => ({
    id: `id-${n}`, username: `user${n}`, role: 'user', firstName: `First${n}`, lastName: `Last${n}`, ...over,
});

const ME = { id: 'me', username: 'root', role: 'superadmin' };

/** GET /api/auth/providers: whether local login is on. */
let localAuthEnabled = true;

function renderTab(users: AdminUser[], currentUser = ME) {
    return render(
        <AdminUsersTab usersList={users} currentUser={currentUser} handleRoleChange={handleRoleChange} handleDeleteUser={handleDeleteUser} onChanged={onChanged} loading={false} />,
    );
}

/** A refusal as axios throws it, with the backend's `code`. */
function refusal(status: number, code?: string) {
    const headers = new AxiosHeaders();
    return new AxiosError('refused', 'ERR_BAD_REQUEST', { headers }, null, {
        status, statusText: '', headers: {}, config: { headers }, data: code ? { error: 'x', code } : { error: 'x' },
    });
}

beforeEach(() => {
    vi.clearAllMocks();
    localAuthEnabled = true;
    modalMock.showConfirm.mockResolvedValue(true);
    mockedAxios.get.mockImplementation(async () => ({ data: { providers: [], localAuthEnabled } }));
    // Radix's Select trigger measures and captures pointers; jsdom implements neither.
    Element.prototype.hasPointerCapture = vi.fn(() => false);
    Element.prototype.setPointerCapture = vi.fn();
    Element.prototype.releasePointerCapture = vi.fn();
    Element.prototype.scrollIntoView = vi.fn();
});

/* ORACLE for the permission cases: the rule the page had before the list moved onto the shared person
 * rows (and that the routes enforce): superadmins and oneself are never editable, an admin may not touch
 * another admin, only a superadmin hands out `admin` and deletes. */
describe('AdminUsersTab — rows', () => {
    it('shows name and @username, with a role select for an editable user', () => {
        renderTab([user(1)]);
        const row = within(screen.getByTestId('user-row-id-1'));
        expect(row.getByText('First1 Last1')).toBeInTheDocument();
        expect(row.getByText('@user1')).toBeInTheDocument();
        expect(row.getByRole('combobox', { name: 'Select role: @user1' })).toHaveTextContent('User');
    });

    it('shows a role badge instead of a select for oneself, another superadmin and (to an admin) another admin', () => {
        const users = [user(1, { role: 'superadmin' }), { ...user(2), id: 'me' }, user(3, { role: 'admin' })];
        renderTab(users, { id: 'me', username: 'root', role: 'superadmin' });
        expect(within(screen.getByTestId('user-row-id-1')).queryByRole('combobox')).toBeNull();
        expect(within(screen.getByTestId('user-row-id-1')).getByText('Superadmin')).toBeInTheDocument();
        expect(within(screen.getByTestId('user-row-me')).queryByRole('combobox')).toBeNull();
        expect(within(screen.getByTestId('user-row-id-3')).getByRole('combobox')).toBeInTheDocument();
    });

    it('lets an admin neither edit another admin nor assign admin', async () => {
        renderTab([user(1, { role: 'admin' }), user(2)], { id: 'me', username: 'ada', role: 'admin' });
        expect(within(screen.getByTestId('user-row-id-1')).queryByRole('combobox')).toBeNull();
        await userEvent.click(within(screen.getByTestId('user-row-id-2')).getByRole('combobox'));
        const options = (await screen.findAllByRole('option')).map(o => o.textContent);
        expect(options).toEqual(['User', 'API User']);
    });

    it('reports a role change with the user id and the chosen role', async () => {
        renderTab([user(1)]);
        await userEvent.click(within(screen.getByTestId('user-row-id-1')).getByRole('combobox'));
        await userEvent.click(await screen.findByRole('option', { name: 'API User' }));
        expect(handleRoleChange).toHaveBeenCalledWith('id-1', 'api-user');
    });

    it('offers delete in the actions menu to a superadmin, on users whose role is editable', async () => {
        const { unmount } = renderTab([user(1), user(2, { role: 'superadmin' })]);
        await userEvent.click(screen.getByRole('button', { name: 'Actions for user1' }));
        expect((await screen.findAllByRole('menuitem')).map(i => i.textContent)).toEqual(['User info', 'Disable', 'Delete user']);
        await userEvent.click(screen.getByRole('menuitem', { name: 'Delete user' }));
        expect(handleDeleteUser).toHaveBeenCalledWith('id-1', 'user1');
        unmount();

        // Another superadmin cannot be deleted from here; a superadmin may still disable them
        // (auth.CanManageAccount).
        renderTab([user(2, { role: 'superadmin' })]);
        await userEvent.click(screen.getByRole('button', { name: 'Actions for user2' }));
        expect((await screen.findAllByRole('menuitem')).map(i => i.textContent)).toEqual(['User info', 'Disable']);
    });

    it('offers an admin the info and disabling, but no delete', async () => {
        renderTab([user(1)], { id: 'me', username: 'ada', role: 'admin' });
        await userEvent.click(screen.getByRole('button', { name: 'Actions for user1' }));
        expect((await screen.findAllByRole('menuitem')).map(i => i.textContent)).toEqual(['User info', 'Disable']);
    });
});

describe('AdminUsersTab — user info', () => {
    // ORACLE: the fixture (what the list endpoint returns: name, username, role, id, createdAt) and the
    // sub-screen pattern of „Mitglieder hinzufügen" (breadcrumb back to the list, title).
    const withDate = { ...user(1, { firstName: 'Grace', lastName: 'Hopper', username: 'ghopper', role: 'api-user' }), createdAt: '2025-03-14T09:30:00Z' };

    it('shows the facts of the chosen user in place of the list, and returns to it', async () => {
        renderTab([withDate, user(2)]);
        await userEvent.click(screen.getByRole('button', { name: 'Actions for ghopper' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: 'User info' }));

        expect(screen.getByRole('heading', { level: 3, name: 'User info' })).toBeInTheDocument();
        expect(screen.getByText('Grace')).toBeInTheDocument();
        expect(screen.getByText('Hopper')).toBeInTheDocument();
        expect(screen.getByText('@ghopper')).toBeInTheDocument();
        expect(screen.getByText('API User')).toBeInTheDocument();
        expect(screen.getByText('id-1')).toBeInTheDocument();
        expect(screen.getByText(/2025/)).toBeInTheDocument();
        // The list is gone while the info is open.
        expect(screen.queryByTestId('user-row-id-2')).toBeNull();

        await userEvent.click(screen.getByRole('button', { name: /Back to.*Users/ }));
        expect(screen.getByTestId('user-row-id-2')).toBeInTheDocument();
    });

    it('shows a dash for what the account does not have', async () => {
        renderTab([{ id: 'x', username: 'nobody', role: 'user' }]);
        await userEvent.click(screen.getByRole('button', { name: 'Actions for nobody' }));
        await userEvent.click(await screen.findByRole('menuitem', { name: 'User info' }));
        expect(screen.getAllByText('–').length).toBeGreaterThanOrEqual(3); // first name, last name, member since
    });
});

describe('AdminUsersTab — search and filter', () => {
    const users = [
        user(1, { firstName: 'Grace', lastName: 'Hopper', username: 'ghopper' }),
        user(2, { firstName: 'Ada', lastName: 'Lovelace', username: 'alovelace', role: 'api-user' }),
        user(3, { firstName: 'Alan', lastName: 'Turing', username: 'aturing', role: 'admin' }),
    ];

    it('narrows the list by name or username, case-insensitively', async () => {
        renderTab(users);
        await userEvent.type(screen.getByRole('searchbox', { name: 'Search users' }), 'LOVE');
        expect(screen.getAllByRole('listitem')).toHaveLength(1);
        expect(screen.getByText('Ada Lovelace')).toBeInTheDocument();

        await userEvent.clear(screen.getByRole('searchbox'));
        await userEvent.type(screen.getByRole('searchbox'), 'aturing');
        expect(screen.getByText('Alan Turing')).toBeInTheDocument();
        expect(screen.getAllByRole('listitem')).toHaveLength(1);
    });

    it('says so when nothing matches', async () => {
        renderTab(users);
        await userEvent.type(screen.getByRole('searchbox'), 'zzz');
        expect(screen.queryAllByRole('listitem')).toHaveLength(0);
        expect(screen.getByText(t('adminUsersNoMatch'))).toBeInTheDocument();
    });

    it('filters by role', async () => {
        renderTab(users);
        await userEvent.click(screen.getByRole('combobox', { name: t('adminUsersFilterRole') }));
        await userEvent.click(await screen.findByRole('option', { name: 'API User' }));
        expect(screen.getAllByRole('listitem')).toHaveLength(1);
        expect(screen.getByText('Ada Lovelace')).toBeInTheDocument();
    });
});

describe('AdminUsersTab — pagination', () => {
    const many = Array.from({ length: 25 }, (_, i) => user(i + 1));

    it('pages ten at a time, with the range and previous/next', async () => {
        renderTab(many);
        expect(screen.getAllByRole('listitem')).toHaveLength(10);
        expect(screen.getByText('1–10 of 25')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled();

        await userEvent.click(screen.getByRole('button', { name: 'Next page' }));
        expect(screen.getByText('11–20 of 25')).toBeInTheDocument();
        expect(screen.getByTestId('user-row-id-11')).toBeInTheDocument();

        await userEvent.click(screen.getByRole('button', { name: 'Next page' }));
        expect(screen.getAllByRole('listitem')).toHaveLength(5);
        expect(screen.getByText('21–25 of 25')).toBeInTheDocument();
        expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();
    });

    it('returns to the first page when the search changes', async () => {
        renderTab(many);
        await userEvent.click(screen.getByRole('button', { name: 'Next page' }));
        await userEvent.type(screen.getByRole('searchbox'), 'user1');
        // user1, user10–user19: 11 matches, on page one again.
        expect(screen.getByText('1–10 of 11')).toBeInTheDocument();
    });

    it('shows no pager while everything fits on one page', () => {
        renderTab(many.slice(0, 10));
        expect(screen.queryByRole('button', { name: 'Next page' })).toBeNull();
    });
});

/* ORACLE for the local-account cases: the backend contract in API.md (admin users routes) and
 * auth.CanManageAccount — admins manage users and api-users, admin and superadmin accounts are a
 * superadmin's; nobody acts on their own account; links only for local accounts, and with local
 * login off only for superadmins. */
describe('AdminUsersTab — local accounts', () => {
    const local = (n: number, over: Partial<AdminUser> = {}) => user(n, { authMethod: 'local', hasPassword: true, ...over });
    const menuOf = async (username: string) => {
        await userEvent.click(screen.getByRole('button', { name: `Actions for ${username}` }));
        return (await screen.findAllByRole('menuitem')).map(i => i.textContent);
    };

    it('marks a disabled account and a local account waiting for its setup', () => {
        renderTab([local(1, { hasPassword: false }), local(2, { disabledAt: '2026-11-01T10:00:00Z' }), local(3)]);
        expect(within(screen.getByTestId('user-row-id-1')).getByText('Setup pending')).toBeInTheDocument();
        expect(within(screen.getByTestId('user-row-id-2')).getByText('Disabled')).toBeInTheDocument();
        expect(within(screen.getByTestId('user-row-id-3')).queryByText(/Setup pending|Disabled/)).toBeNull();
    });

    it('offers edit, a reset link and disable on a manageable local account, enable on a disabled one', async () => {
        const { unmount } = renderTab([local(1)], { id: 'me', username: 'ada', role: 'admin' });
        expect(await menuOf('user1')).toEqual(['User info', 'Edit', 'Reset password', 'Disable']);
        unmount();
        renderTab([local(2, { hasPassword: false, disabledAt: '2026-11-01T10:00:00Z' })], { id: 'me', username: 'ada', role: 'admin' });
        // A disabled account gets no link: it could not use it.
        expect(await menuOf('user2')).toEqual(['User info', 'Edit', 'Enable']);
    });

    it('offers an admin nothing but the info on another admin, or on themselves', async () => {
        const { unmount } = renderTab([local(1, { role: 'admin' })], { id: 'me', username: 'ada', role: 'admin' });
        expect(await menuOf('user1')).toEqual(['User info']);
        unmount();
        renderTab([local(2, { id: 'me', role: 'admin' })], { id: 'me', username: 'ada', role: 'admin' });
        expect(await menuOf('user2')).toEqual(['User info']);
    });

    it('lets a superadmin edit their own local account, and do nothing else to it', async () => {
        renderTab([local(2, { id: 'me', role: 'superadmin' })]);
        expect(await menuOf('user2')).toEqual(['User info', 'Edit']);
    });

    it('sends one link request at a time and waits for it in the link view', async () => {
        mockedAxios.post.mockImplementationOnce(() => new Promise(() => {}));
        renderTab([local(1, { hasPassword: false })]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Create new setup link' }));
        expect(screen.getByRole('heading', { level: 3, name: 'Creating a link for First1 Last1 (user1)' })).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: /Back to.*Users/ }));
        await menuOf('user1');
        // While the first is pending the item is disabled.
        expect(screen.getByRole('menuitem', { name: 'Create new setup link' })).toHaveAttribute('aria-disabled', 'true');
        await userEvent.keyboard('{Escape}');
        expect(mockedAxios.post).toHaveBeenCalledTimes(1);
    });

    it('shows the link when it arrives in its waiting view', async () => {
        let answer: (v: unknown) => void = () => {};
        mockedAxios.post.mockImplementationOnce(() => new Promise(r => { answer = r; }));
        renderTab([local(1, { hasPassword: false })]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Create new setup link' }));
        answer({ data: { token: 's-1', purpose: 'setup', expiresAt: '2026-12-03T12:00:00Z' } });
        expect(await screen.findByRole('textbox', { name: 'Link' })).toHaveValue(`${window.location.origin}/setup-password#token=s-1`);
    });

    it('never lets a late link answer replace a view opened after it', async () => {
        let answer: (v: unknown) => void = () => {};
        mockedAxios.post.mockImplementationOnce(() => new Promise(r => { answer = r; }));
        renderTab([local(1, { hasPassword: false }), local(2)]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Create new setup link' }));
        await userEvent.click(screen.getByRole('button', { name: /Back to.*Users/ }));
        await menuOf('user2');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Edit' }));
        await userEvent.type(screen.getByRole('textbox', { name: 'First name' }), 'Bo');
        await act(async () => { answer({ data: { token: 's-1', purpose: 'setup', expiresAt: '2026-12-03T12:00:00Z' } }); });
        expect(screen.queryByRole('textbox', { name: 'Link' })).toBeNull();
        expect(screen.getByRole('textbox', { name: 'First name' })).toHaveValue('First2Bo');
    });

    it('keeps every field of the account form while the dialog search filters the section', async () => {
        renderTab([user(1)]);
        await userEvent.click(await screen.findByRole('button', { name: 'Add account' }));
        // tokens.css hides what a filtering SettingsDialog does not match unless it sits in [data-search-keep].
        for (const name of ['Username', 'First name', 'Last name']) {
            expect(screen.getByRole('textbox', { name }).closest('[data-search-keep]')).not.toBeNull();
        }
        expect(screen.getByRole('button', { name: /Back to.*Users/ }).closest('[data-search-keep]')).not.toBeNull();
    });

    // Oracle: API.md — a system account (local seed account) refuses links, disable, role change
    // and delete (409 system_account); name, e-mail and enable stay open.
    it('marks a system account and offers only what the server allows', async () => {
        renderTab([local(1, { username: 'ilias-lfassistant', role: 'api-user', systemAccount: true })]);
        const row = await screen.findByTestId('user-row-id-1');
        // A lock in the role badge, named for screen readers; no visible text of its own.
        expect(within(row).getByRole('img', { name: 'System account' }).closest('[data-slot="badge"], span')).toHaveTextContent('API User');
        expect(within(row).queryByText('System account')).toBeNull();
        // The role is a label, not a select.
        expect(within(row).queryByRole('combobox')).toBeNull();
        expect(await menuOf('ilias-lfassistant')).toEqual(['User info', 'Edit']);
    });

    it('still lets a disabled system account be enabled', async () => {
        renderTab([local(1, { username: 'ilias-lfassistant', role: 'api-user', systemAccount: true, disabledAt: '2026-12-01T10:00:00Z' })]);
        expect(await menuOf('ilias-lfassistant')).toEqual(['User info', 'Edit', 'Enable']);
    });

    it('explains a system account in its details', async () => {
        renderTab([local(1, { username: 'admin', role: 'user', systemAccount: true })]);
        await menuOf('admin');
        await userEvent.click(screen.getByRole('menuitem', { name: 'User info' }));
        expect(screen.getByText(/The installation manages a system account.*You can change the name and e-mail\./)).toBeInTheDocument();
    });

    it('keeps a system account\'s username when editing it', async () => {
        renderTab([local(1, { username: 'admin', role: 'user', systemAccount: true })]);
        await menuOf('admin');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Edit' }));
        expect(screen.getByRole('textbox', { name: 'Username' })).toHaveAttribute('readonly');
        expect(screen.getByRole('textbox', { name: 'Email address' })).not.toHaveAttribute('readonly');
    });

    it('lets a superadmin manage an admin account', async () => {
        renderTab([local(1, { role: 'admin', hasPassword: false })]);
        expect(await menuOf('user1')).toEqual(['User info', 'Edit', 'Create new setup link', 'Disable', 'Delete user']);
    });

    it('creates an account and shows its setup link once', async () => {
        mockedAxios.post.mockResolvedValueOnce({
            data: { user: { id: 'n', username: 'jdoe', role: 'api-user' }, passwordLink: { token: 'tok-123', purpose: 'setup', expiresAt: '2026-12-03T12:00:00Z' } },
        });
        renderTab([user(1)]);
        await userEvent.click(await screen.findByRole('button', { name: 'Add account' }));
        expect(screen.getByRole('heading', { level: 3, name: 'New local account' })).toBeInTheDocument();
        await userEvent.type(screen.getByRole('textbox', { name: 'Username' }), ' jdoe ');
        await userEvent.type(screen.getByRole('textbox', { name: 'First name' }), 'Jane');
        await userEvent.click(screen.getByRole('combobox', { name: 'Role' }));
        await userEvent.click(await screen.findByRole('option', { name: 'API User' }));
        await userEvent.click(screen.getByRole('button', { name: 'Create account' }));

        expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/admin\/users$/), {
            username: 'jdoe', firstName: 'Jane', lastName: '', email: '', role: 'api-user',
        });
        expect(onChanged).toHaveBeenCalled();
        expect(await screen.findByRole('heading', { level: 3, name: 'Setup link for jdoe' })).toBeInTheDocument();
        const link = screen.getByRole('textbox', { name: 'Link' });
        expect(link).toHaveValue(`${window.location.origin}/setup-password#token=tok-123`);
        await userEvent.click(screen.getByRole('button', { name: 'Copy link' }));
        expect(copyMock).toHaveBeenCalledWith(`${window.location.origin}/setup-password#token=tok-123`);

        await userEvent.click(screen.getByRole('button', { name: 'Done' }));
        expect(screen.getByTestId('user-row-id-1')).toBeInTheDocument();
    });

    it('offers an admin only the roles an admin may assign', async () => {
        renderTab([user(1)], { id: 'me', username: 'ada', role: 'admin' });
        await userEvent.click(await screen.findByRole('button', { name: 'Add account' }));
        await userEvent.click(screen.getByRole('combobox', { name: 'Role' }));
        expect((await screen.findAllByRole('option')).map(o => o.textContent)).toEqual(['User', 'API User']);
    });

    it('shows a refused username at its field and stays on the form', async () => {
        mockedAxios.post.mockRejectedValueOnce(refusal(409, 'username_taken'));
        renderTab([user(1)]);
        await userEvent.click(await screen.findByRole('button', { name: 'Add account' }));
        await userEvent.type(screen.getByRole('textbox', { name: 'Username' }), 'user1');
        await userEvent.click(screen.getByRole('button', { name: 'Create account' }));
        expect(await screen.findByText(t('errorUsernameTaken'))).toBeInTheDocument();
        expect(screen.getByRole('heading', { level: 3, name: 'New local account' })).toBeInTheDocument();
        expect(toastMock.error).not.toHaveBeenCalled();
    });

    it('asks for a username before sending anything', async () => {
        renderTab([user(1)]);
        await userEvent.click(await screen.findByRole('button', { name: 'Add account' }));
        await userEvent.click(screen.getByRole('button', { name: 'Create account' }));
        expect(screen.getByText(t('luUsernameRequired'))).toBeInTheDocument();
        expect(mockedAxios.post).not.toHaveBeenCalled();
    });

    it('sends only the changed fields of an edit', async () => {
        mockedAxios.patch.mockResolvedValueOnce({ data: {} });
        renderTab([local(1, { email: 'a@b.de' })]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Edit' }));
        const last = screen.getByRole('textbox', { name: 'Last name' });
        await userEvent.clear(last);
        await userEvent.type(last, 'Doe');
        await userEvent.click(screen.getByRole('button', { name: 'Save' }));
        expect(mockedAxios.patch).toHaveBeenCalledWith(expect.stringMatching(/\/api\/admin\/users\/id-1$/), { lastName: 'Doe' });
        await waitFor(() => expect(screen.getByTestId('user-row-id-1')).toBeInTheDocument());
    });

    it('keeps one\'s own username read-only: a rename would sign the editor out', async () => {
        mockedAxios.patch.mockResolvedValueOnce({ data: {} });
        renderTab([local(2, { id: 'me', role: 'superadmin' })]);
        await menuOf('user2');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Edit' }));
        const username = screen.getByRole('textbox', { name: 'Username' });
        expect(username).toHaveAttribute('readonly');
        await userEvent.type(username, 'x');
        const last = screen.getByRole('textbox', { name: 'Last name' });
        await userEvent.clear(last);
        await userEvent.type(last, 'Doe');
        await userEvent.click(screen.getByRole('button', { name: 'Save' }));
        expect(mockedAxios.patch).toHaveBeenCalledWith(expect.stringMatching(/\/api\/admin\/users\/me$/), { lastName: 'Doe' });
    });

    it('asks before a reset link and shows the new link', async () => {
        mockedAxios.post.mockResolvedValueOnce({ data: { token: 'r-1', purpose: 'reset', expiresAt: '2026-12-03T12:00:00Z' } });
        renderTab([local(1)]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Reset password' }));
        expect(modalMock.showConfirm).toHaveBeenCalled();
        expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/admin\/users\/id-1\/password-link$/));
        expect(await screen.findByRole('heading', { level: 3, name: 'Reset link for First1 Last1 (user1)' })).toBeInTheDocument();
    });

    it('issues nothing when the confirmation is declined', async () => {
        modalMock.showConfirm.mockResolvedValueOnce(false);
        renderTab([local(1)]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Reset password' }));
        expect(mockedAxios.post).not.toHaveBeenCalled();
    });

    it('disables after a confirmation and enables without one', async () => {
        mockedAxios.post.mockResolvedValue({ data: {} });
        const { unmount } = renderTab([local(1)]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Disable' }));
        expect(modalMock.showConfirm).toHaveBeenCalledTimes(1);
        expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/admin\/users\/id-1\/disable$/));
        await waitFor(() => expect(onChanged).toHaveBeenCalled());
        unmount();

        modalMock.showConfirm.mockClear();
        renderTab([local(2, { disabledAt: '2026-11-01T10:00:00Z' })]);
        await menuOf('user2');
        await userEvent.click(screen.getByRole('menuitem', { name: 'Enable' }));
        expect(modalMock.showConfirm).not.toHaveBeenCalled();
        expect(mockedAxios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/admin\/users\/id-2\/enable$/));
    });

    it('with local login off: no new accounts, a notice, and links only for superadmins', async () => {
        localAuthEnabled = false;
        renderTab([local(1), local(2, { role: 'superadmin' })]);
        expect(await screen.findByText(t('luLocalOffNotice'))).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'Add account' })).toBeNull();
        expect(await menuOf('user1')).toEqual(['User info', 'Edit', 'Disable', 'Delete user']);
        await userEvent.keyboard('{Escape}');
        expect(await menuOf('user2')).toEqual(['User info', 'Edit', 'Reset password', 'Disable']);
    });

    it('shows sign-in method, status and the open link in the info', async () => {
        renderTab([local(1, { email: 'jane@example.org', hasPassword: false, passwordLink: { purpose: 'setup', expiresAt: '2026-12-03T12:00:00Z' } })]);
        await menuOf('user1');
        await userEvent.click(screen.getByRole('menuitem', { name: 'User info' }));
        expect(screen.getByText('jane@example.org')).toBeInTheDocument();
        expect(screen.getByText(t('luLoginMethodLocal'))).toBeInTheDocument();
        expect(screen.getByText('Setup pending')).toBeInTheDocument();
        expect(screen.getByText(/^Setup link, valid until/)).toBeInTheDocument();
    });
});
