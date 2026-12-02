import { useEffect, useId, useMemo, useState, type ReactNode } from 'react';
import axios from 'axios';
import { Ban, Copy, Info, KeyRound, Lock, Pencil, Plus, Search, Trash2, UserCheck } from 'lucide-react';
import {
    ActionMenu, Alert, AlertDescription, Badge, Button, Input, InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput,
    Empty, EmptyHeader, EmptyTitle, ListToolbar, PersonList, PersonRow, SettingsRow, Spinner, Stack, SubViewHeader, useSettingsSearch,
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
    type ActionMenuItem, type BadgeProps,
} from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useModalContext } from '../../contexts/ModalContext';
import { displayName, initialsOf } from '../../utils/personName';
import { roleLabel } from '../../utils/roleLabel';
import { assignableRoles, canManageAccount, passwordLinkUrl } from '../../utils/accountManagement';
import { copyToClipboard } from '../../utils/clipboard';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';
import { Choice } from '../form/Choice';
import { FooterActions } from './FooterActions';
import { COMPACT_INPUT, FieldRow, SelectFieldRow } from '../form/SettingsFieldRow';
import { ListPagination } from '../ui/ListPagination';

// Role pill tones. Was raw hex per role (#6a1b9a, #2563eb); superadmin →
// secondary is a pick, not a spec: the DS has no purple status tone.
const ROLE_TONE: Record<string, BadgeProps['tone']> = {
    superadmin: 'secondary',
    admin: 'primary',
    'api-user': 'info',
};

const ROLES = ['user', 'api-user', 'admin', 'superadmin'] as const;
const ALL = 'all';

/** The user list is read whole (GET /api/admin/users is unpaged), so it is paged here. */
const PAGE_SIZE = 10;

/** An open setup or reset link as the list reports it (never the token). */
interface PasswordLinkState {
    purpose: 'setup' | 'reset';
    expiresAt: string;
}

/** A link just issued: the token is in the answer this once. */
interface IssuedLink extends PasswordLinkState {
    token: string;
}

export interface AdminUser {
    id: string;
    username: string;
    role: string;
    firstName?: string | null;
    lastName?: string | null;
    email?: string | null;
    createdAt?: string;
    /** `local`, `ldap` or `oidc`. */
    authMethod?: string;
    /**
     * A seed account the deployment manages (`admin`, `ilias-lfassistant`): the server refuses
     * links, disable, role change and delete (`system_account`), so none is offered.
     */
    systemAccount?: boolean;
    /** Set while an admin has the account disabled. */
    disabledAt?: string | null;
    /** False for a local account still waiting for its setup link. */
    hasPassword?: boolean;
    passwordLink?: PasswordLinkState | null;
}

interface AdminUsersTabProps {
    usersList: AdminUser[];
    currentUser: { id: string; role: string };
    handleRoleChange: (id: string, newRole: string) => void;
    handleDeleteUser: (id: string, username: string) => void;
    /** Re-reads the list after a change made here. */
    onChanged: () => void;
    loading: boolean;
    /** The dialog's footer, where this section's actions go. */
    footerSlot?: HTMLElement | null;
}

/** The sub-screen in place of the list. */
type Screen =
    | { kind: 'list' }
    | { kind: 'info'; id: string }
    | { kind: 'create' }
    | { kind: 'edit'; id: string }
    // `link` is missing while the link is being issued; `request` names that request.
    // `who` names the account with its name, so a dialog search for that name still finds the view.
    | { kind: 'link'; who: string; link?: IssuedLink; request?: symbol };

interface AccountForm {
    username: string;
    firstName: string;
    lastName: string;
    email: string;
    role: string;
}

/** „Jane Doe (jdoe)“, or the username alone for an account without a name. */
function accountLabel(u: Pick<AdminUser, 'firstName' | 'lastName' | 'username'>): string {
    const name = displayName(u.firstName, u.lastName, u.username);
    return name === u.username ? u.username : `${name} (${u.username})`;
}

const EMPTY_FORM: AccountForm = { username: '', firstName: '', lastName: '', email: '', role: 'user' };

/**
 * Whether local login is on for everyone (`GET /api/auth/providers`). Null
 * while unknown or when it could not be read: the local-account controls stay
 * hidden then, and the server refuses them anyway while the switch is off.
 */
function useLocalAuthEnabled(): boolean | null {
    const [enabled, setEnabled] = useState<boolean | null>(null);
    useEffect(() => {
        let cancelled = false;
        axios.get<{ localAuthEnabled?: boolean }>(`${API_BASE_URL}/api/auth/providers`)
            .then(res => { if (!cancelled) setEnabled(res.data.localAuthEnabled === true); })
            .catch(() => { /* stays unknown: the controls stay hidden */ });
        return () => { cancelled = true; };
    }, []);
    return enabled;
}

export default function AdminUsersTab({
    usersList, currentUser, handleRoleChange, handleDeleteUser, onChanged, loading, footerSlot,
}: AdminUsersTabProps) {
    const { t, language } = useTheme();
    const toast = useToast();
    const { showConfirm } = useModalContext();
    const formId = useId();
    const [query, setQuery] = useState('');
    // A sub-screen of the section (info, create, edit, a link just issued), as „Mitglieder
    // hinzufügen" is of the KB settings: it replaces the list and a breadcrumb leads back.
    const [screen, setScreen] = useState<Screen>({ kind: 'list' });
    const [role, setRole] = useState<string>(ALL);
    const [page, setPage] = useState(0);
    const [form, setForm] = useState<AccountForm>(EMPTY_FORM);
    const [formError, setFormError] = useState<string | undefined>();
    const [busy, setBusy] = useState(false);
    const localAuthEnabled = useLocalAuthEnabled();
    // One link request at a time: a second would spend the first, whose answer may arrive last.
    const [issuing, setIssuing] = useState(false);

    // The admin dialog's search narrows the list too (name, username, role), so a hit on a later page
    // shows; it gives way to the list's own field while that has text, and when it matches no user.
    const dialogSearch = useSettingsSearch();
    const filtered = useMemo(() => {
        const matching = (q: string) => usersList.filter(u =>
            (role === ALL || u.role === role)
            && (!q || `${displayName(u.firstName, u.lastName, u.username)} ${u.username} ${roleLabel(u.role, t)}`
                .toLocaleLowerCase().includes(q)));
        const own = query.trim().toLocaleLowerCase();
        if (own || !dialogSearch.filtering) return matching(own);
        const fromDialog = matching(dialogSearch.query);
        return fromDialog.length ? fromDialog : matching('');
    }, [usersList, query, role, dialogSearch, t]);

    // A filter that shrinks the list below the current page lands on the last page, not an empty one.
    const lastPage = Math.max(0, Math.ceil(filtered.length / PAGE_SIZE) - 1);
    const shown = Math.min(page, lastPage);
    const rows = filtered.slice(shown * PAGE_SIZE, (shown + 1) * PAGE_SIZE);

    const assignable = assignableRoles(currentUser.role);
    const isSelf = (u: AdminUser) => u.id === currentUser.id;
    const manageable = (u: AdminUser) => !isSelf(u) && canManageAccount(currentUser.role, u.role);
    const isLocal = (u: AdminUser) => u.authMethod === 'local';
    const isSystem = (u: AdminUser) => u.systemAccount === true;
    // Names, e-mail and username: also one's own (a superadmin's profile has no other editor).
    const canEditProfile = (u: AdminUser) => isLocal(u) && canManageAccount(currentUser.role, u.role);
    // The role select, as before: nobody changes a superadmin's role or their own.
    const canEditRole = (u: AdminUser) => u.role !== 'superadmin' && manageable(u) && !isSystem(u);
    // With local login off only a superadmin's account still gets links (break-glass).
    const canIssueLink = (u: AdminUser) => isLocal(u) && manageable(u) && !isSystem(u) && !u.disabledAt
        && (localAuthEnabled === true || (localAuthEnabled === false && u.role === 'superadmin'));
    const canCreate = localAuthEnabled === true && assignable.length > 0;

    const back = () => { setScreen({ kind: 'list' }); setFormError(undefined); };
    const formatDate = (iso: string) => new Date(iso).toLocaleString(language, { dateStyle: 'medium', timeStyle: 'short' });
    const purposeLabel = (p: string) => t(p === 'reset' ? 'luResetLink' : 'luSetupLink');
    const setField = (key: keyof AccountForm) => (e: React.ChangeEvent<HTMLInputElement>) => {
        setForm(f => ({ ...f, [key]: e.target.value }));
        if (key === 'username') setFormError(undefined);
    };
    // A refused username shows at its field; everything else as a toast.
    const reportFormError = (err: unknown, fallbackKey: string) => {
        const code = errorInfo(err).code;
        if (code?.startsWith('username_')) setFormError(userErrorMessage(err, t));
        else toast.error(userErrorMessage(err, t, { fallbackKey }));
    };

    const startCreate = () => {
        setForm(EMPTY_FORM);
        setFormError(undefined);
        setScreen({ kind: 'create' });
    };

    const startEdit = (u: AdminUser) => {
        setForm({ username: u.username, firstName: u.firstName ?? '', lastName: u.lastName ?? '', email: u.email ?? '', role: u.role });
        setFormError(undefined);
        setScreen({ kind: 'edit', id: u.id });
    };

    const submitCreate = async (e: React.FormEvent) => {
        e.preventDefault();
        const username = form.username.trim();
        if (!username) { setFormError(t('luUsernameRequired')); return; }
        setBusy(true);
        try {
            const res = await axios.post<{ user: AdminUser; passwordLink: IssuedLink }>(`${API_BASE_URL}/api/admin/users`, {
                username,
                firstName: form.firstName.trim(),
                lastName: form.lastName.trim(),
                email: form.email.trim(),
                role: form.role,
            });
            toast.success(t('luCreated').replace('{username}', res.data.user.username));
            setScreen({ kind: 'link', who: accountLabel(res.data.user), link: res.data.passwordLink });
            onChanged();
        } catch (err: unknown) {
            reportFormError(err, 'luCreateError');
        } finally {
            setBusy(false);
        }
    };

    const submitEdit = async (e: React.FormEvent, u: AdminUser) => {
        e.preventDefault();
        const next = {
            username: isSelf(u) ? u.username : form.username.trim(),
            firstName: form.firstName.trim(),
            lastName: form.lastName.trim(),
            email: form.email.trim(),
        };
        if (!next.username) { setFormError(t('luUsernameRequired')); return; }
        // Only what changed goes out: a username sent unchanged must not read as a rename.
        const changes = Object.fromEntries(Object.entries(next).filter(([key, value]) =>
            value !== ((u as unknown as Record<string, string | null | undefined>)[key] ?? '')));
        if (Object.keys(changes).length === 0) { back(); return; }
        setBusy(true);
        try {
            await axios.patch(`${API_BASE_URL}/api/admin/users/${u.id}`, changes);
            toast.success(t('luSaved'));
            back();
            onChanged();
        } catch (err: unknown) {
            reportFormError(err, 'luSaveError');
        } finally {
            setBusy(false);
        }
    };

    const issueLink = async (u: AdminUser) => {
        const message = u.passwordLink
            ? t('luConfirmIssueLink').replace('{username}', u.username)
            : u.hasPassword ? t('luConfirmIssueReset').replace('{username}', u.username) : null;
        if (message && !await showConfirm(message, u.hasPassword ? t('luIssueResetLink') : t('luIssueSetupLink'), { confirmLabel: t('luCreateLink') })) return;
        // The link view opens right away and waits for the link: the token comes only once, so a
        // late answer fills this view and never replaces a view opened after it.
        const request = Symbol('password-link');
        const stillWaiting = (s: Screen) => s.kind === 'link' && s.request === request;
        setIssuing(true);
        setScreen({ kind: 'link', who: accountLabel(u), request });
        try {
            const res = await axios.post<IssuedLink>(`${API_BASE_URL}/api/admin/users/${u.id}/password-link`);
            setScreen(s => stillWaiting(s) ? { kind: 'link', who: accountLabel(u), link: res.data } : s);
            onChanged();
        } catch (err: unknown) {
            setScreen(s => stillWaiting(s) ? { kind: 'list' } : s);
            toast.error(userErrorMessage(err, t, { fallbackKey: 'luLinkError' }));
        } finally {
            setIssuing(false);
        }
    };

    const setDisabled = async (u: AdminUser, disable: boolean) => {
        if (disable && !await showConfirm(
            t('luConfirmDisable').replace('{username}', u.username),
            t('luConfirmDisableTitle'),
            { tone: 'destructive', confirmLabel: t('luDisable') },
        )) return;
        try {
            await axios.post(`${API_BASE_URL}/api/admin/users/${u.id}/${disable ? 'disable' : 'enable'}`);
            toast.success(t(disable ? 'luDisabledToast' : 'luEnabledToast').replace('{username}', u.username));
            onChanged();
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: disable ? 'luDisableError' : 'luEnableError' }));
        }
    };

    const copyLink = async (token: string) => {
        if (await copyToClipboard(passwordLinkUrl(token))) toast.success(t('luLinkCopied'));
        else toast.error(t('clipboardCopyFailed'));
    };

    // Everyone can be looked at; the rest follows what the server lets this admin do.
    const actionsFor = (u: AdminUser): ActionMenuItem[] => {
        const items: ActionMenuItem[] = [
            { label: t('userInfo'), icon: <Info className="size-4" aria-hidden="true" />, onSelect: () => setScreen({ kind: 'info', id: u.id }) },
        ];
        if (canEditProfile(u)) {
            items.push({ label: t('edit'), icon: <Pencil className="size-4" aria-hidden="true" />, onSelect: () => startEdit(u) });
        }
        if (canIssueLink(u)) {
            items.push({
                label: u.hasPassword ? t('luIssueResetLink') : t('luIssueSetupLink'),
                icon: <KeyRound className="size-4" aria-hidden="true" />,
                disabled: issuing,
                onSelect: () => { void issueLink(u); },
            });
        }
        // A system account is never disabled; one disabled before can still be enabled.
        if (manageable(u) && (u.disabledAt || !isSystem(u))) {
            items.push(u.disabledAt
                ? { label: t('luEnable'), icon: <UserCheck className="size-4" aria-hidden="true" />, onSelect: () => { void setDisabled(u, false); } }
                : { label: t('luDisable'), icon: <Ban className="size-4" aria-hidden="true" />, onSelect: () => { void setDisabled(u, true); } });
        }
        // Only a superadmin deletes, and only where the role is editable too.
        if (currentUser.role === 'superadmin' && canEditRole(u)) {
            items.push({
                label: t('deleteUser'),
                icon: <Trash2 className="size-4" aria-hidden="true" />,
                destructive: true,
                separatorBefore: true,
                onSelect: () => handleDeleteUser(u.id, u.username),
            });
        }
        return items;
    };

    // The role as a label; a system account's carries a lock, named for screen readers.
    const roleBadge = (u: AdminUser) => (
        <Badge tone={ROLE_TONE[u.role] ?? 'neutral'}>
            {isSystem(u) && <Lock role="img" aria-label={t('luSystemAccount')} />}
            {roleLabel(u.role, t)}
        </Badge>
    );

    // The status a row shows beside the role: disabled wins over a pending setup.
    const statusBadge = (u: AdminUser) => {
        if (u.disabledAt) return <Badge tone="neutral">{t('luStatusDisabled')}</Badge>;
        if (isLocal(u) && u.hasPassword === false) return <Badge tone="caution">{t('luStatusPending')}</Badge>;
        return null;
    };

    const loginMethodLabel = (method?: string) =>
        method === 'local' ? t('luLoginMethodLocal') : method === 'ldap' ? t('luLoginMethodLdap') : method === 'oidc' ? t('luLoginMethodOidc') : method;

    const renderActions = (actions: ReactNode) => <FooterActions slot={footerSlot}>{actions}</FooterActions>;

    const subScreenHeader = (title: string, description?: ReactNode) => (
        // Kept while the dialog's search filters the section: the way back must not vanish.
        <SubViewHeader
            data-search-keep=""
            title={title}
            description={description}
            back={{ trail: [t('adminTabUsers')], labels: { nav: t('breadcrumbNav'), back: t('backTo') }, onClick: back }}
        />
    );

    if (screen.kind === 'link' && !screen.link) {
        return (
            <Stack gap="gutter">
                {subScreenHeader(t('luLinkPendingTitle').replace('{username}', screen.who))}
                <Stack align="center">
                    <Spinner label={t('loading')} />
                </Stack>
            </Stack>
        );
    }

    if (screen.kind === 'link' && screen.link) {
        const issued = screen.link;
        const url = passwordLinkUrl(issued.token);
        return (
            // The whole view stays while the dialog's search filters the section: the link is shown only once.
            <Stack gap="gutter" data-search-keep="">
                {subScreenHeader(t('luLinkTitle').replace('{purpose}', purposeLabel(issued.purpose)).replace('{username}', screen.who))}
                <Alert tone="info">
                    <AlertDescription>{t('luLinkOnce').replace('{date}', formatDate(issued.expiresAt))}</AlertDescription>
                </Alert>
                <SettingsRow label={t('luLinkField')} labelId={`${formId}-link`}>
                    <InputGroup>
                        <InputGroupInput
                            readOnly
                            value={url}
                            aria-labelledby={`${formId}-link`}
                            onFocus={(e) => e.currentTarget.select()}
                        />
                        <InputGroupAddon align="inline-end">
                            <InputGroupButton size="sm" onClick={() => { void copyLink(issued.token); }}>
                                <Copy aria-hidden="true" />
                                {t('luCopyLink')}
                            </InputGroupButton>
                        </InputGroupAddon>
                    </InputGroup>
                </SettingsRow>
                {renderActions(<Button type="button" onClick={back}>{t('done')}</Button>)}
            </Stack>
        );
    }

    if (screen.kind === 'create' || screen.kind === 'edit') {
        const editing = screen.kind === 'edit' ? usersList.find(u => u.id === screen.id) : undefined;
        if (screen.kind === 'edit' && !editing) return null;
        return (
            <Stack asChild gap="gutter">
            {/* Every field stays while the dialog's search filters the section (a hit on „Rolle"
              * would otherwise hide the username the form needs). */}
            <form
                id={formId}
                data-search-keep=""
                onSubmit={(e) => { if (editing) void submitEdit(e, editing); else void submitCreate(e); }}
            >
                {subScreenHeader(editing ? t('luEditTitle') : t('luCreateTitle'), editing ? undefined : t('luCreateIntro'))}
                <Stack gap="md">
                    <FieldRow
                        label={t('username')}
                        value={form.username}
                        onChange={setField('username')}
                        // A system account keeps its name (the seed finds it by it); a rename signs
                        // the account out everywhere, so one's own name is left to another superadmin.
                        readOnly={editing !== undefined && (isSystem(editing) || isSelf(editing))}
                        help={
                            editing
                                ? isSystem(editing)
                                    ? undefined
                                    : t(isSelf(editing) ? 'luUsernameSelfHelp' : 'luUsernameRenameHelp')
                                : t('luUsernameHelp')
                        }
                        error={formError}
                        autoComplete="off"
                        autoCapitalize="none"
                        spellCheck={false}
                    />
                    <FieldRow label={t('firstName')} value={form.firstName} onChange={setField('firstName')} autoComplete="off" />
                    <FieldRow label={t('lastName')} value={form.lastName} onChange={setField('lastName')} autoComplete="off" />
                    <FieldRow label={t('emailAddress')} type="email" value={form.email} onChange={setField('email')} autoComplete="off" />
                    {!editing && (
                        <SelectFieldRow
                            label={t('role')}
                            value={form.role}
                            onValueChange={(v) => setForm(f => ({ ...f, role: v }))}
                            options={assignable.map(r => ({ value: r, label: roleLabel(r, t) }))}
                        />
                    )}
                </Stack>
                {renderActions(
                    <>
                        <Button type="button" variant="outline" onClick={back}>{t('cancel')}</Button>
                        <Button type="submit" form={formId} disabled={busy}>{editing ? t('save') : t('luCreate')}</Button>
                    </>,
                )}
            </form>
            </Stack>
        );
    }

    if (loading) {
        return (
            <Stack align="center">
                <Spinner label={t('loading')} />
            </Stack>
        );
    }

    const infoUser = screen.kind === 'info' ? usersList.find(u => u.id === screen.id) : undefined;
    if (infoUser) {
        const readOnly = (value: React.ReactNode) => <span className="text-on-surface-variant">{value || '–'}</span>;
        const status = infoUser.disabledAt
            ? t('luDisabledSince').replace('{date}', formatDate(infoUser.disabledAt))
            : isLocal(infoUser) && infoUser.hasPassword === false ? t('luStatusPending') : t('luStatusActive');
        return (
            <Stack gap="md">
                {subScreenHeader(t('userInfo'))}
                {isSystem(infoUser) && (
                    <Alert tone="info">
                        <AlertDescription>
                            {t('luSystemAccountNotice')}
                            {canEditProfile(infoUser) && ` ${t('luSystemAccountEditable')}`}
                        </AlertDescription>
                    </Alert>
                )}
                <Stack gap="none">
                    <SettingsRow label={t('firstName')} control={readOnly(infoUser.firstName)} />
                    <SettingsRow label={t('lastName')} control={readOnly(infoUser.lastName)} />
                    <SettingsRow label={t('username')} control={readOnly(`@${infoUser.username}`)} />
                    <SettingsRow label={t('emailAddress')} control={readOnly(infoUser.email)} />
                    <SettingsRow label={t('role')} control={roleBadge(infoUser)} />
                    <SettingsRow label={t('luLoginMethod')} control={readOnly(loginMethodLabel(infoUser.authMethod))} />
                    <SettingsRow label={t('luStatus')} control={readOnly(status)} />
                    {isLocal(infoUser) && (
                        <SettingsRow
                            label={t('luOpenLink')}
                            control={readOnly(infoUser.passwordLink && t('luOpenLinkValue')
                                .replace('{purpose}', purposeLabel(infoUser.passwordLink.purpose))
                                .replace('{date}', formatDate(infoUser.passwordLink.expiresAt)))}
                        />
                    )}
                    <SettingsRow label={t('userInfoMemberSince')} control={readOnly(infoUser.createdAt && new Date(infoUser.createdAt).toLocaleDateString(language, { dateStyle: 'long' }))} />
                    <SettingsRow label={t('userInfoId')}>
                        <span className="break-all font-mono text-sm text-on-surface-variant">{infoUser.id}</span>
                    </SettingsRow>
                </Stack>
            </Stack>
        );
    }

    return (
        <Stack gap="md">
            {localAuthEnabled === false && (
                <Alert tone="info">
                    <AlertDescription>{t('luLocalOffNotice')}</AlertDescription>
                </Alert>
            )}
            <ListToolbar
                search={(
                    <Input
                        type="search"
                        value={query}
                        onChange={(e) => { setQuery(e.target.value); setPage(0); }}
                        placeholder={t('adminUsersSearch')}
                        aria-label={t('adminUsersSearch')}
                        leadingIcon={<Search aria-hidden="true" />}
                        className={COMPACT_INPUT}
                    />
                )}
                // A framed select, not the DS FilterMenu, in the same compact field as the search next to it.
                filters={(
                    <Select value={role} onValueChange={(v) => { setRole(v); setPage(0); }}>
                        <SelectTrigger aria-label={t('adminUsersFilterRole')} className={`${COMPACT_INPUT} w-full lg:w-52`}>
                            <SelectValue />
                        </SelectTrigger>
                        <SelectContent align="end">
                            <SelectItem value={ALL}>{t('adminUsersAllRoles')}</SelectItem>
                            {ROLES.map(r => <SelectItem key={r} value={r}>{roleLabel(r, t)}</SelectItem>)}
                        </SelectContent>
                    </Select>
                )}
            />

            {usersList.length === 0 ? (
                <Empty>
                    <EmptyHeader>
                        <EmptyTitle>{t('noUsersFound')}</EmptyTitle>
                    </EmptyHeader>
                </Empty>
            ) : rows.length === 0 ? (
                <Empty>
                    <EmptyHeader>
                        <EmptyTitle>{t('adminUsersNoMatch')}</EmptyTitle>
                    </EmptyHeader>
                </Empty>
            ) : (
                <PersonList>
                    {rows.map(u => (
                        <PersonRow
                            key={u.id}
                            data-testid={`user-row-${u.id}`}
                            name={displayName(u.firstName, u.lastName, u.username)}
                            username={u.username}
                            initials={initialsOf(u.firstName, u.lastName, u.username)}
                        >
                            {statusBadge(u)}
                            {canEditRole(u) ? (
                                <Choice
                                    label={`${t('selectRole')}: @${u.username}`}
                                    value={u.role}
                                    onChange={(v) => handleRoleChange(u.id, v)}
                                    options={assignable.map(r => [r, roleLabel(r, t)] as const)}
                                />
                            ) : roleBadge(u)}
                            <ActionMenu label={t('memberActions').replace('{username}', u.username)} actions={actionsFor(u)} align="end" />
                        </PersonRow>
                    ))}
                </PersonList>
            )}

            <ListPagination
                page={shown}
                pageSize={PAGE_SIZE}
                total={filtered.length}
                onPageChange={setPage}
                rangeLabel={({ from, to, total }) => t('paginationRange').replace('{from}', String(from)).replace('{to}', String(to)).replace('{total}', String(total))}
                previousLabel={t('previousPage')}
                nextLabel={t('nextPage')}
            />

            {canCreate && renderActions(
                <Button type="button" onClick={startCreate}>
                    <Plus size={16} aria-hidden="true" />
                    {t('luAddUser')}
                </Button>,
            )}
        </Stack>
    );
}
