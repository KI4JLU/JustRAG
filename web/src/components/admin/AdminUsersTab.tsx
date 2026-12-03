import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import axios from 'axios';
import { Ban, Copy, Info, KeyRound, Lock, Mail, Pencil, Plus, Search, Trash2, UserCheck } from 'lucide-react';
import {
    ActionMenu, Alert, AlertDescription, Badge, Button, Input,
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
import { CheckboxFieldRow, COMPACT_INPUT, FieldRow, SelectFieldRow } from '../form/SettingsFieldRow';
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

/**
 * Where mailing the link on screen stands: `to` is the address the server sent it to; a failure
 * keeps the HTTP status (undefined: no answer) and the backend's `code`, which decide what the
 * view still offers, and the message to show.
 */
type MailState =
    | { status: 'sending' }
    | { status: 'sent'; to: string }
    | { status: 'failed'; httpStatus?: number; code?: string; message: string };

/**
 * What a failed mail means for the link on screen:
 * - `stale`: the link is no longer open (used, replaced, expired) — nothing to copy or send;
 * - `delivery`: the mail server did not take the mail — the link is fine, copy it;
 * - `unknown`: no answer arrived — the mail may or may not have gone out, the link is fine;
 * - `refused`: the request was refused (no permission, no address, …) — its message alone.
 */
type MailFailure = 'stale' | 'delivery' | 'unknown' | 'refused';

function mailFailure(f: { httpStatus?: number; code?: string }): MailFailure {
    if (f.code === 'password_link_stale') return 'stale';
    if (f.code === 'email_send_failed') return 'delivery';
    if (f.httpStatus === undefined) return 'unknown';
    return 'refused';
}

/** Refusals after which sending again cannot work: the server says so about the account or itself. */
const NO_RESEND_CODES = new Set(['password_link_stale', 'account_no_email', 'email_invalid', 'email_unavailable']);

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
    // `email` is the account's address the link can be mailed to; `mail` the state of that mail.
    | { kind: 'link'; who: string; userId: string; email?: string | null; link?: IssuedLink; request?: symbol; mail?: MailState };

interface AccountForm {
    username: string;
    firstName: string;
    lastName: string;
    email: string;
    role: string;
    /** „Einladung per E-Mail senden“ as the admin set it; unset follows the default (on with an address). */
    sendEmail?: boolean;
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

/**
 * Whether the server can mail setup and reset links (`GET /api/admin/users/mail-status`). Null
 * while unknown or when it could not be read: the mail controls stay hidden then.
 */
function useLinkMailAvailable(): boolean | null {
    const [available, setAvailable] = useState<boolean | null>(null);
    useEffect(() => {
        let cancelled = false;
        axios.get<{ available?: boolean }>(`${API_BASE_URL}/api/admin/users/mail-status`)
            .then(res => { if (!cancelled) setAvailable(res.data.available === true); })
            .catch(() => { /* stays unknown: the mail controls stay hidden */ });
        return () => { cancelled = true; };
    }, []);
    return available;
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
    // The screen last shown, for a request that ends after the admin may have moved on.
    const screenRef = useRef(screen);
    useEffect(() => { screenRef.current = screen; }, [screen]);
    const [role, setRole] = useState<string>(ALL);
    const [page, setPage] = useState(0);
    const [form, setForm] = useState<AccountForm>(EMPTY_FORM);
    const [formError, setFormError] = useState<string | undefined>();
    const [busy, setBusy] = useState(false);
    const localAuthEnabled = useLocalAuthEnabled();
    const mailAvailable = useLinkMailAvailable() === true;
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

    // The invitation mail of the create form: offered while the server can send mail and an address
    // is entered, and on by default then.
    const hasFormEmail = form.email.trim() !== '';
    const sendInvite = mailAvailable && hasFormEmail && (form.sendEmail ?? true);

    const submitCreate = async (e: React.FormEvent) => {
        e.preventDefault();
        const username = form.username.trim();
        if (!username) { setFormError(t('luUsernameRequired')); return; }
        // This form, by identity: a late answer opens the link view only while it is still shown.
        const formScreen = screenRef.current;
        setBusy(true);
        try {
            const res = await axios.post<{ user: AdminUser; passwordLink: IssuedLink; email?: { sent: boolean; to?: string; code?: string } }>(`${API_BASE_URL}/api/admin/users`, {
                username,
                firstName: form.firstName.trim(),
                lastName: form.lastName.trim(),
                email: form.email.trim(),
                role: form.role,
                ...(sendInvite ? { sendEmail: true } : {}),
            });
            const created = res.data.user;
            toast.success(t('luCreated').replace('{username}', created.username));
            // A failed mail keeps the account and its link: the link view shows why and the link to copy.
            const sent = res.data.email;
            const mail: MailState | undefined = !sent ? undefined : sent.sent
                ? { status: 'sent', to: sent.to ?? '' }
                : { status: 'failed', httpStatus: 502, code: sent.code, message: userErrorMessage({ status: 0, code: sent.code }, t, { fallbackKey: 'luMailError' }) };
            if (screenRef.current === formScreen) {
                const linkScreen: Screen = { kind: 'link', who: accountLabel(created), userId: created.id, email: created.email, link: res.data.passwordLink, mail };
                setScreen(s => s === formScreen ? linkScreen : s);
            } else if (mail?.status === 'sent') {
                // The admin moved on: the result goes to a toast; the link itself is not shown again.
                toast.success(t('luMailSent').replace('{email}', mail.to));
            } else {
                toast.info(t('luCreatedLinkLater').replace('{username}', created.username));
            }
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
        setScreen({ kind: 'link', who: accountLabel(u), userId: u.id, email: u.email, request });
        try {
            const res = await axios.post<IssuedLink>(`${API_BASE_URL}/api/admin/users/${u.id}/password-link`);
            setScreen(s => stillWaiting(s) ? { kind: 'link', who: accountLabel(u), userId: u.id, email: u.email, link: res.data } : s);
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

    // Mails the link on screen; nothing new is issued, so the link stays the one shown. The answer
    // updates only the view of that same link.
    const mailLink = async (userId: string, token: string) => {
        const sameLink = (s: Screen): s is Extract<Screen, { kind: 'link' }> => s.kind === 'link' && s.link?.token === token;
        const setMail = (mail: MailState) => setScreen(s => sameLink(s) ? { ...s, mail } : s);
        setMail({ status: 'sending' });
        try {
            const res = await axios.post<{ to: string }>(`${API_BASE_URL}/api/admin/users/${userId}/password-link/email`, { token });
            setMail({ status: 'sent', to: res.data.to });
        } catch (err: unknown) {
            const info = errorInfo(err);
            setMail({ status: 'failed', httpStatus: info.status, code: info.code, message: userErrorMessage(err, t, { fallbackKey: 'luMailError' }) });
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
        const { mail, email, userId } = screen;
        const failed = mail?.status === 'failed' ? mail : undefined;
        const failure = failed ? mailFailure(failed) : undefined;
        // A stale link is dead: the view says to create a new one and offers nothing else.
        const stale = failure === 'stale';
        const canMail = mailAvailable && !!email && !(failed?.code && NO_RESEND_CODES.has(failed.code));
        const failureText = !failed ? '' : failure === 'delivery'
            ? t('luMailFailed').replace('{reason}', failed.message)
            : failure === 'unknown' ? t('luMailUnknown') : failed.message;
        return (
            // The whole view stays while the dialog's search filters the section: the link is shown only once.
            <Stack gap="gutter" data-search-keep="">
                {subScreenHeader(t('luLinkTitle').replace('{purpose}', purposeLabel(issued.purpose)).replace('{username}', screen.who))}
                {!stale && (
                    <Alert tone="info">
                        <AlertDescription>{t('luLinkOnce').replace('{date}', formatDate(issued.expiresAt))}</AlertDescription>
                    </Alert>
                )}
                {mail?.status === 'sent' && (
                    <Alert tone="success">
                        <AlertDescription>{t('luMailSent').replace('{email}', mail.to)}</AlertDescription>
                    </Alert>
                )}
                {failed && (
                    <Alert tone="error">
                        <AlertDescription>{failureText}</AlertDescription>
                    </Alert>
                )}
                {!stale && (
                    <SettingsRow label={t('luLinkField')} labelId={`${formId}-link`}>
                        <Input
                            readOnly
                            value={url}
                            aria-labelledby={`${formId}-link`}
                            onFocus={(e) => e.currentTarget.select()}
                            className={COMPACT_INPUT}
                        />
                    </SettingsRow>
                )}
                {renderActions(
                    <>
                        {!stale && (
                            <Button type="button" variant="outline" onClick={() => { void copyLink(issued.token); }}>
                                <Copy aria-hidden="true" />
                                {t('luCopyLink')}
                            </Button>
                        )}
                        {canMail && (
                            <Button
                                type="button"
                                variant="outline"
                                disabled={mail?.status === 'sending'}
                                onClick={() => { void mailLink(userId, issued.token); }}
                            >
                                <Mail aria-hidden="true" />
                                {mail?.status === 'sending' ? t('luMailSending') : t('luMailLink')}
                            </Button>
                        )}
                        <Button type="button" onClick={back}>{t('done')}</Button>
                    </>,
                )}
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
                    <FieldRow
                        label={t('emailAddress')}
                        type="email"
                        value={form.email}
                        onChange={setField('email')}
                        // The server spends the open link with a new address: it may have gone to the old one.
                        help={editing?.passwordLink ? t('luEmailChangeSpendsLink') : undefined}
                        autoComplete="off"
                    />
                    {!editing && mailAvailable && hasFormEmail && (
                        <CheckboxFieldRow
                            label={t('luSendInvite')}
                            help={t('luSendInviteHelp')}
                            checked={sendInvite}
                            onCheckedChange={(next) => setForm(f => ({ ...f, sendEmail: next }))}
                        />
                    )}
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
