import React, { useEffect, useRef, useState } from 'react';
import axios from 'axios';
import { useLocation, useRouter } from '@tanstack/react-router';
import { motion } from 'framer-motion';
import { Alert, AlertDescription, AuthLayout, Button, Spinner, Stack } from '@ki4jlu/design-system';
import { API_BASE_URL } from '../api';

import { useTheme } from '../contexts/ThemeContext';
import { useFormValidation } from '../hooks/useFormValidation';
import { useReducedMotion, getMotionProps } from '../hooks/useReducedMotion';
import { AppLogo } from '../components/shell/AppLogo';
import { appNameFrom } from '../utils/appName';
import { AuthPageFooter } from '../components/shell/AuthPageFooter';
import { useAuthPageLinks } from '../components/shell/useAuthPageLinks';
import { FieldRow } from '../components/form/FieldRow';
import { peekJoinToken } from '../hooks/useJoinLink';
import { parkPostLoginPath, takePostLoginPath } from '../routing/postLoginPath';
import { loginErrorKey, oidcErrorKey } from '../utils/loginErrors';

/** The login form's typed text while the visitor reads a legal page. */
const typedCredentials = { username: '', password: '' };

interface LoginProps {
    onLogin: (token: string, user: { id: string; username: string; role: string }) => void;
    siteConfigs: Record<string, string>;
    /** The login page is up because the session ended, not because the user
     * logged out: say so. */
    sessionExpired?: boolean;
}

interface PublicAuthProvider {
    id: string;
    type: string;
    name: string;
}

interface PublicAuthConfig {
    providers: PublicAuthProvider[];
    localAuthEnabled: boolean;
}

const Login: React.FC<LoginProps> = ({ onLogin, siteConfigs, sessionExpired = false }) => {
    const { t } = useTheme();
    const legalLinks = useAuthPageLinks();
    const { errors: fieldErrors, validate, clearError } = useFormValidation({
        username: (v) => !v.trim() && t('fieldRequired'),
        // Not trimmed: a password may be spaces (the backend allows it), only an empty one is missing.
        password: (v) => !v && t('fieldRequired'),
    });
    const reducedMotion = useReducedMotion();
    // Kept across a visit to a legal page (they render outside this
    // component): in memory only, cleared by a successful login.
    const [username, setUsernameState] = useState(() => typedCredentials.username);
    const [password, setPasswordState] = useState(() => typedCredentials.password);
    const setUsername = (v: string) => { typedCredentials.username = v; setUsernameState(v); };
    const setPassword = (v: string) => { typedCredentials.password = v; setPasswordState(v); };
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState('');
    // URL rewrites go through the router's history so its location stays in
    // step; a bare window.history call would leave the router on the old URL.
    const router = useRouter();
    const { pathname } = useLocation();
    const [providers, setProviders] = useState<PublicAuthProvider[]>([]);
    const [localAuthEnabled, setLocalAuthEnabled] = useState(false);
    const [authConfigLoaded, setAuthConfigLoaded] = useState(false);
    // Deliberately without the KB's name: naming it would need an
    // unauthenticated preview endpoint that hands KB names to anyone holding
    // a token.
    const hasPendingJoin = peekJoinToken() !== null;
    const hasPendingGlossaryJoin = peekJoinToken('glossary') !== null;

    // The /admin path is the superadmin breakglass: it always shows the local
    // username/password form and never the SSO button.
    const isAdminRoute = pathname === '/admin';

    // Discover the public auth config so the page renders only the methods that
    // are actually enabled.
    useEffect(() => {
        let cancelled = false;
        axios.get<PublicAuthConfig>(`${API_BASE_URL}/api/auth/providers`)
            .then(res => {
                if (cancelled) return;
                setProviders(res.data.providers ?? []);
                setLocalAuthEnabled(!!res.data.localAuthEnabled);
                setAuthConfigLoaded(true);
            })
            .catch(() => {
                // On failure, fall back to showing the local form so a backend
                // hiccup never strands users at a button-less screen.
                if (cancelled) return;
                setLocalAuthEnabled(true);
                setAuthConfigLoaded(true);
            });
        return () => { cancelled = true; };
    }, []);

    const appName = appNameFrom(siteConfigs);
    const oidcProvider = providers.find(p => p.type === 'oidc') ?? null;
    const ldapActive = providers.some(p => p.type === 'ldap');
    const showPasswordForm = isAdminRoute || (authConfigLoaded && (localAuthEnabled || ldapActive));
    const showOidcButton = !isAdminRoute && authConfigLoaded && oidcProvider !== null;

    // OIDC callback drops the JWT + user JSON into the URL fragment so they
    // never reach server logs. Read it on mount, hand off to onLogin, and
    // strip the fragment from the URL. Once only: the router flushes the
    // replace a tick later, so a re-run (StrictMode, a new onLogin) would still
    // see the fragment, log in twice and replace the restored path with "/".
    const oidcHandled = useRef(false);
    useEffect(() => {
        if (oidcHandled.current) return;
        const hash = window.location.hash;
        if (!hash.startsWith('#oidc=')) {
            const params = new URLSearchParams(window.location.search);
            const oidcErr = params.get('oidc_error');
            if (oidcErr) {
                oidcHandled.current = true;
                // The SSO attempt is over: its parked path must not apply to a later login.
                takePostLoginPath();
                setError(t(oidcErrorKey(oidcErr)));
                params.delete('oidc_error');
                const newSearch = params.toString();
                router.history.replace(window.location.pathname + (newSearch ? '?' + newSearch : ''));
            }
            return;
        }
        oidcHandled.current = true;
        try {
            const encoded = hash.slice('#oidc='.length);
            // atob yields bytes as latin-1 chars; the JSON is UTF-8.
            const bytes = Uint8Array.from(atob(encoded.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
            const json = new TextDecoder().decode(bytes);
            const payload = JSON.parse(json) as { token: string; user: { id: string; username: string; role: string } };
            // Back to where the SSO button was pressed (parked before the
            // round trip), else the callback's own path without the fragment.
            router.history.replace(takePostLoginPath() ?? window.location.pathname);
            onLogin(payload.token, payload.user);
        } catch (decodeErr) {
            console.error('OIDC fragment decode failed:', decodeErr);
            setError(t('oidcLoginFailed'));
        }
    }, [onLogin, t, router]);

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!validate({ username, password })) return;
        setLoading(true);
        setError('');

        try {
            const response = await axios.post(`${API_BASE_URL}/api/auth/login`, {
                username,
                password,
            });

            const { token, user } = response.data;
            typedCredentials.username = '';
            typedCredentials.password = '';
            if (isAdminRoute) {
                router.history.replace('/');
            }
            onLogin(token, user);
        } catch (err: unknown) {
            // Never the error itself: its request config holds the password.
            console.error('Login failed:', axios.isAxiosError(err) ? err.response?.status : 'no response');
            setError(t(loginErrorKey(err)));
        } finally {
            setLoading(false);
        }
    };

    /* -----------------------------------------------------------------------
     * Shell: the design system's AuthLayout template (card KI-693, the first
     * TEMPLATE adoption in this repo — stages 3a/3b only swapped controls).
     *
     * The template's real slot API, read off the installed package
     * (@ki4jlu/design-system 0.23.1, dist/templates/auth-layout.d.ts; the
     * package ships no MDX for templates):
     *
     *   logo?       -> centered above the card, in a `flex justify-center` div
     *   title       -> REQUIRED, rendered inside <CardTitle>
     *   description?-> <CardDescription> under the title
     *   children    -> <CardContent>
     *   footer?     -> muted centered area BELOW the card
     *   className / ...HTMLAttributes -> the viewport-filling root <div>
     *
     * The root supplies `flex min-h-dvh flex-col items-center justify-center
     * bg-surface px-gutter py-margin-page` and the inner Stack `w-full
     * max-w-md`, which is where the page frame, the centring, the card, the
     * heading and the 400px column all come from — every inline style that
     * used to produce them is deleted rather than carried across.
     *
     * Three consequences of the template that are NOT free, recorded here
     * because they are visual and only the developer's both-theme QA can
     * accept them:
     *   1. `max-w-md` (448px) sits on the template's inner Stack, not on the
     *      root, so it is NOT reachable through `className`. The card width is
     *      the template's to decide.
     *   2. `min-h-dvh` replaces this file's `viewportHeight('100dvh','100vh')`
     *      feature test. A browser without `dvh` (pre-Safari 15.4) now gets no
     *      min-height at all and the card sits top-aligned instead of centred.
     *   3. The logo moves from inside the card to above it, because that is
     *      what the `logo` slot is.
     *
     * The page-entry animation keeps its opacity fade but LOSES the 20px
     * y-slide: the animated element is now the viewport-filling page root
     * rather than a 400px card, and a downward transform on it would produce
     * transient document overflow.
     * TODO: not visually confirmed — no browser in this pass.
     * --------------------------------------------------------------------- */
    return (
        <motion.main
            {...getMotionProps(reducedMotion)}
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            transition={{ duration: 0.5 }}
        >
            <AuthLayout
                /* The design system's wordmark, built from the configured app
                 * name (utils/appName.ts): real text on the brand tokens, so
                 * it is readable content and scales with the type system.
                 * There is no uploaded-logo override any more. `xxl` is the
                 * wordmark's size above an auth card. */
                logo={<AppLogo siteConfigs={siteConfigs} size="xxl" />}
                /* CardTitle renders a <div>, so the page's only <h1> has to
                 * come from the call site or be lost outright. `m-0` and
                 * `text-headline-md`/`font-semibold` are not a re-skin: they
                 * neutralise index.css's `@layer base { h1 { font-size:
                 * revert; font-weight: revert; margin: revert } }`
                 * counterweight, which would otherwise render the heading at
                 * the UA's 2em/700 with UA margins. The values restate
                 * CardTitle's own, and 24px/600 is also what this page's
                 * `font: var(--type-h1)` resolved to before.
                 * TODO: raise as a design-system gap — AuthLayout's title
                 * should be a heading, or CardTitle should take `asChild`.
                 * Not yet filed. */
                title={<h1 className="m-0 text-headline-md font-semibold">{t('loginWelcome')}</h1>}
                description={t('loginSubtitle')}
                footer={<AuthPageFooter />}
                links={legalLinks}
                linksLabel={t('legalLinks')}
            >
                <Stack gap="md">
                    {error && (
                        /* Form-level failure, announced once on insertion
                         * (`live="assertive"` renders role="alert").
                         *
                         * `id="login-error"` is gone with the two
                         * `aria-describedby` references that used to point at
                         * it: FieldRow's props type forbids `aria-describedby`
                         * and `aria-invalid` at a call site, because
                         * FormControl derives both from the row's own `error`.
                         * The old wiring additionally marked BOTH credential
                         * fields invalid for a failure that names neither. */
                        <Alert tone="error" live="assertive">
                            <AlertDescription>{error}</AlertDescription>
                        </Alert>
                    )}

                    {sessionExpired && !error && (
                        <Alert tone="info" live="polite">
                            <AlertDescription>{t('sessionExpired')}</AlertDescription>
                        </Alert>
                    )}

                    {(hasPendingJoin || hasPendingGlossaryJoin) && (
                        <p className="text-sm text-on-surface-variant">
                            {t(hasPendingJoin ? 'joinLinkLoginHint' : 'joinGlossaryLoginHint')}
                        </p>
                    )}

                    {showPasswordForm && (
                        <Stack asChild gap="md">
                            <form onSubmit={handleSubmit}>
                                {/* No leading icons: FieldRow omits
                                  * `leadingIcon` from its props on purpose. */}
                                <FieldRow
                                    label={t('username')}
                                    type="text"
                                    name="username"
                                    autoComplete="username"
                                    autoCapitalize="none"
                                    autoCorrect="off"
                                    spellCheck={false}
                                    value={username}
                                    onChange={(e) => { setUsername(e.target.value); clearError('username'); }}
                                    error={fieldErrors.username}
                                />
                                <FieldRow
                                    label={t('password')}
                                    type="password"
                                    name="password"
                                    autoComplete="current-password"
                                    value={password}
                                    onChange={(e) => { setPassword(e.target.value); clearError('password'); }}
                                    error={fieldErrors.password}
                                />
                                <Button type="submit" disabled={loading} className="w-full">
                                    <span className="icon-swap" key={loading ? 'loading' : 'login'}>
                                        {loading ? (
                                            <Spinner size="sm" label={t('loading')} />
                                        ) : (
                                            t('login')
                                        )}
                                    </span>
                                </Button>
                            </form>
                        </Stack>
                    )}

                    {showOidcButton && (
                        /* `asChild` is the DS's documented way to style a link
                         * as a button — the href, and with it the OIDC flow,
                         * is untouched. The label names the institution, not
                         * the provider: an admin-set provider name („Login
                         * JLU") is not written for the person signing in. */
                        <Button asChild variant="default" className="w-full">
                            <a
                                href={`${API_BASE_URL}/api/auth/oidc/login`}
                                onClick={() => parkPostLoginPath(window.location.pathname + window.location.search)}
                            >
                                {t('loginWithSso').replace('{institution}', appName.prefix)}
                            </a>
                        </Button>
                    )}
                </Stack>
            </AuthLayout>
        </motion.main>
    );
};

export default Login;
