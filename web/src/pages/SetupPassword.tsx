import React, { useEffect, useState } from 'react';
import axios from 'axios';
import { useRouter } from '@tanstack/react-router';
import { Clock } from 'lucide-react';
import {
    Alert, AlertDescription, AlertTitle, AuthLayout, Avatar, Badge, Button, Card, Item, ItemActions, ItemContent, ItemDescription,
    ItemMedia, ItemSeparator, ItemTitle, Spinner, Stack,
} from '@ki4jlu/design-system';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { AppLogo } from '../components/shell/AppLogo';
import { AuthPageFooter } from '../components/shell/AuthPageFooter';
import { useAuthPageLinks } from '../components/shell/useAuthPageLinks';
import { FieldRow } from '../components/form/FieldRow';
import { passwordProblem, SETUP_PASSWORD_PATH, tokenFromHash } from '../utils/accountManagement';
import { initialsOf } from '../utils/personName';
import { errorInfo, userErrorMessage } from '../utils/userErrors';

interface SetupPasswordProps {
    siteConfigs: Record<string, string>;
    /**
     * Who is signed in in this browser. Someone else (an admin trying a link): the page leads
     * back to the app, not to the login. The link's own account: setting the password ended
     * that session on the server, so `onSignOut` ends it here too and the login follows.
     */
    signedInAs?: string;
    onSignOut?: () => void | Promise<void>;
}

interface LinkInfo {
    username: string;
    /** Left out when the account has none. */
    firstName?: string;
    lastName?: string;
    email?: string;
    purpose: 'setup' | 'reset';
    expiresAt: string;
}

type PageState =
    | { kind: 'checking' }
    | { kind: 'ready'; link: LinkInfo }
    // `error` is translated at render, so the message follows a language switch; null = no token.
    // `retryable`: the check itself failed (network, rate limit, server), not the link.
    | { kind: 'problem'; error: unknown; retryable: boolean }
    | { kind: 'done'; username: string };

/** Link refusals that end the page: a new link from the admin is the only way on. */
const LINK_CODES = new Set(['setup_link_invalid', 'setup_link_used', 'setup_link_expired', 'local_auth_disabled', 'account_disabled']);

/** A refusal of the link itself; anything else (no answer, 429, 5xx) is worth another try with the same token. */
function isLinkRefusal(err: unknown): boolean {
    const { code, status } = errorInfo(err);
    return Boolean(code && LINK_CODES.has(code)) || status === 400 || status === 404 || status === 409 || status === 410;
}

/**
 * The page, started over for each link: a second link opened in the same tab
 * (a hash change, no reload) gets a fresh form and its own check, and the
 * answers for the first token are dropped with the old form.
 */
export default function SetupPassword(props: SetupPasswordProps) {
    const [generation, setGeneration] = useState(0);
    useEffect(() => {
        const onHashChange = () => { if (tokenFromHash(window.location.hash)) setGeneration(g => g + 1); };
        window.addEventListener('hashchange', onHashChange);
        return () => window.removeEventListener('hashchange', onHashChange);
    }, []);
    return <SetupPasswordForm key={generation} {...props} />;
}

/**
 * The public page a setup or reset link opens (`/setup-password#token=…`,
 * made in the admin users panel). The token travels in the fragment, which
 * the browser never sends, so no server log holds it; the page reads it,
 * takes it out of the address bar, checks it and lets the account's owner set
 * a password once. Then they sign in. Shown signed in or not: AppRoot renders
 * it for this path before anything else.
 */
function SetupPasswordForm({ siteConfigs, signedInAs, onSignOut }: SetupPasswordProps) {
    const { t } = useTheme();
    const legalLinks = useAuthPageLinks(true);
    const router = useRouter();
    // Read once: the fragment is cleared right after, and a re-render must not lose the token.
    const [token] = useState(() => tokenFromHash(window.location.hash));
    const [state, setState] = useState<PageState>(() => token
        ? { kind: 'checking' }
        : { kind: 'problem', error: null, retryable: false });
    const [attempt, setAttempt] = useState(0);
    const [password, setPassword] = useState('');
    const [repeat, setRepeat] = useState('');
    const [passwordError, setPasswordError] = useState<string | undefined>();
    const [repeatError, setRepeatError] = useState<string | undefined>();
    const [formError, setFormError] = useState('');
    const [saving, setSaving] = useState(false);

    const linkProblem = (err: unknown) => err === null
        ? t('errorSetupLinkInvalid')
        : userErrorMessage(err, t, { fallbackKey: isLinkRefusal(err) ? 'errorSetupLinkInvalid' : 'errorUnexpected' });

    useEffect(() => {
        if (window.location.hash) router.history.replace(SETUP_PASSWORD_PATH);
    }, [router]);

    useEffect(() => {
        if (!token) return;
        let cancelled = false;
        axios.post<LinkInfo>(`${API_BASE_URL}/api/auth/password-setup/check`, { token })
            .then(res => { if (!cancelled) setState({ kind: 'ready', link: res.data }); })
            .catch((err: unknown) => { if (!cancelled) setState({ kind: 'problem', error: err, retryable: !isLinkRefusal(err) }); });
        return () => { cancelled = true; };
    }, [token, attempt]);

    const retry = () => { setState({ kind: 'checking' }); setAttempt(a => a + 1); };

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (state.kind !== 'ready' || !token) return;
        const problem = passwordProblem(password);
        const mismatch = !problem && password !== repeat;
        setPasswordError(problem ? t(problem) : undefined);
        setRepeatError(mismatch ? t('spMismatch') : undefined);
        if (problem || mismatch) return;
        setSaving(true);
        setFormError('');
        try {
            await axios.post(`${API_BASE_URL}/api/auth/password-setup`, { token, password });
            const own = signedInAs !== undefined && signedInAs.toLowerCase() === state.link.username.toLowerCase();
            if (own) await onSignOut?.();
            setState({ kind: 'done', username: state.link.username });
        } catch (err: unknown) {
            const code = errorInfo(err).code;
            if (code === 'password_invalid') setPasswordError(userErrorMessage(err, t));
            else if (code && LINK_CODES.has(code)) setState({ kind: 'problem', error: err, retryable: false });
            else setFormError(userErrorMessage(err, t, { fallbackKey: 'errorUnexpected' }));
        } finally {
            setSaving(false);
        }
    };

    // After a password was set, the password login (`/admin` always shows the form, also with
    // local login switched off for everyone but superadmins); else the start page. Signed in
    // (an admin who opened someone's link), back to the app: the login would not show.
    const signedIn = signedInAs !== undefined;
    const leave = () => router.history.push(state.kind === 'done' && !signedIn ? '/admin' : '/');
    const leaveLabel = t(signedIn ? 'spBackToApp' : 'spToLogin');
    const title = state.kind === 'ready' && state.link.purpose === 'reset' ? t('spTitleReset')
        : state.kind === 'done' ? t('spDoneTitle')
        : t('spTitleSetup');

    return (
        <main>
            <AuthLayout
                logo={<AppLogo siteConfigs={siteConfigs} size="xxl" />}
                // CardTitle renders a <div>; the page's one <h1> comes from here (see Login).
                title={<h1 className="m-0 text-headline-md font-semibold">{title}</h1>}
                footer={<AuthPageFooter />}
                links={legalLinks}
                linksLabel={t('legalLinks')}
            >
                <Stack gap="md">
                    {state.kind === 'checking' && (
                        <Stack align="center">
                            <Spinner label={t('spChecking')} />
                        </Stack>
                    )}

                    {state.kind === 'problem' && (
                        <>
                            <Alert tone="error" live="assertive">
                                <AlertTitle>{t(state.retryable ? 'spCheckFailedTitle' : 'spLinkProblemTitle')}</AlertTitle>
                                <AlertDescription>{linkProblem(state.error)}</AlertDescription>
                            </Alert>
                            {state.retryable && <Button type="button" className="w-full" onClick={retry}>{t('spRetry')}</Button>}
                            <Button type="button" variant="outline" className="w-full" onClick={leave}>{leaveLabel}</Button>
                        </>
                    )}

                    {state.kind === 'done' && (
                        <>
                            <Alert tone="success" live="polite">
                                <AlertDescription>{t('spDoneText').replace('{username}', state.username)}</AlertDescription>
                            </Alert>
                            <Button type="button" className="w-full" onClick={leave}>{leaveLabel}</Button>
                        </>
                    )}

                    {state.kind === 'ready' && (
                        <Stack asChild gap="md">
                            <form onSubmit={handleSubmit} noValidate>
                                {formError && (
                                    <Alert tone="error" live="assertive">
                                        <AlertDescription>{formError}</AlertDescription>
                                    </Alert>
                                )}
                                <AccountCard link={state.link} />
                                {/* For password managers: the account the new password belongs to. */}
                                {/* eslint-disable-next-line design-system/no-raw-ui-elements -- hidden username hint for password managers, never rendered */}
                                <input
                                    type="text"
                                    name="username"
                                    autoComplete="username"
                                    value={state.link.username}
                                    readOnly
                                    hidden
                                />
                                <FieldRow
                                    label={t('spNewPassword')}
                                    type="password"
                                    name="new-password"
                                    autoComplete="new-password"
                                    value={password}
                                    onChange={(e) => { setPassword(e.target.value); setPasswordError(undefined); }}
                                    help={t('spPasswordHelp')}
                                    error={passwordError}
                                />
                                <FieldRow
                                    label={t('spRepeatPassword')}
                                    type="password"
                                    name="repeat-password"
                                    autoComplete="new-password"
                                    value={repeat}
                                    onChange={(e) => { setRepeat(e.target.value); setRepeatError(undefined); }}
                                    error={repeatError}
                                />
                                <Button type="submit" disabled={saving} className="w-full">
                                    {saving ? <Spinner size="sm" label={t('loading')} /> : t('spSubmit')}
                                </Button>
                            </form>
                        </Stack>
                    )}
                </Stack>
            </AuthLayout>
        </main>
    );
}

/**
 * Whose password this is: avatar, name with the username, e-mail, whether the
 * account is new or its password is being reset, and how long the link works.
 */
function AccountCard({ link }: { link: LinkInfo }) {
    const { t, language } = useTheme();
    const name = [link.firstName, link.lastName].filter(Boolean).join(' ').trim();
    const expires = new Date(link.expiresAt).toLocaleString(language, { dateStyle: 'medium', timeStyle: 'short' });
    return (
        <Card>
            <Item size="sm">
                <ItemMedia>
                    <Avatar initials={initialsOf(link.firstName, link.lastName, link.username)} />
                </ItemMedia>
                <ItemContent className="min-w-0">
                    <ItemTitle className="w-full">
                        <span className="truncate">
                            {name ? <>{name} <span className="font-normal text-on-surface-variant">(@{link.username})</span></> : `@${link.username}`}
                        </span>
                    </ItemTitle>
                    {link.email && <ItemDescription>{link.email}</ItemDescription>}
                </ItemContent>
                <ItemActions>
                    <Badge tone={link.purpose === 'reset' ? 'info' : 'caution'}>
                        {t(link.purpose === 'reset' ? 'spBadgeReset' : 'spBadgeNew')}
                    </Badge>
                </ItemActions>
            </Item>
            <ItemSeparator />
            <Item size="sm">
                <ItemMedia>
                    <Clock aria-hidden className="size-4" />
                </ItemMedia>
                <ItemContent>
                    <ItemDescription>{t('spExpires').replace('{date}', expires)}</ItemDescription>
                </ItemContent>
            </Item>
        </Card>
    );
}
