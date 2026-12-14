import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import axios from 'axios';
import { ChevronDown } from 'lucide-react';
import { Button, Collapsible, CollapsibleContent, CollapsibleTrigger, NoticeDialog, NoticeDialogLink } from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../api';
import { useAuth } from '../../contexts/AuthContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';
import { PolicyClearedContext } from './policyCleared';
import { LEGAL_PATHS } from '../../routing/legal';
import { formatDate } from '../../utils/dates';

const POLICY_URL = `${API_BASE_URL}/api/user/policy-acceptance`;


/** GET/POST /api/user/policy-acceptance (API.md § Usage-policy acceptance). */
interface PolicyState {
    version: string;
    required: boolean;
    acceptedAt?: string;
    /** While `required`: the user's newest acceptance of an earlier version, if any. */
    previousVersion?: string;
    previousAcceptedAt?: string;
    /** While `required`: the admin's note on what changed, if set. */
    changeNote?: string;
}

/** Re-check at most this often when the tab comes back, so a long-open tab picks up a new version. */
const RECHECK_MIN_INTERVAL_MS = 30_000;

/** A state request that hangs counts as failed, so the user gets the retry prompt instead of a blank app. */
const STATE_TIMEOUT_MS = 10_000;

/**
 * The AI-use notice every signed-in user has to accept once per
 * `policy_acceptance_version` before using the web app. It cannot be closed:
 * the only ways out are accepting or signing out.
 *
 * The gate wraps the app and fails closed: until a state request has
 * answered, the app is rendered but `inert`, and if the request fails or
 * hangs, a prompt to try again (or sign out) stays over it. Once a state is
 * known, a failed re-check keeps it. The state is checked again whenever the
 * tab comes back into view (at most every 30 seconds), so a version an admin
 * sets while the app is open reaches open tabs too.
 *
 * The gate is the web app's only: the backend stores acceptances but refuses
 * nothing to a user who has not accepted, so API keys, /owui and MCP clients
 * are not gated.
 */
export function PolicyAcceptanceGate({ children }: { children: ReactNode }) {
    const [state, setState] = useState<PolicyState | null>(null);
    // The newest request failed. Shown only while no state is known yet.
    const [failed, setFailed] = useState(false);
    const lastCheck = useRef(0);
    // Bumped by every request and by an acceptance: an answer that is no longer
    // the newest (a re-check sent before the user accepted) is dropped.
    const generation = useRef(0);

    const load = useCallback(() => {
        lastCheck.current = Date.now();
        const mine = ++generation.current;
        return axios.get<PolicyState>(POLICY_URL, { timeout: STATE_TIMEOUT_MS })
            .then(res => {
                if (mine !== generation.current) return;
                setState(res.data);
                setFailed(false);
            })
            .catch((err: unknown) => {
                console.error('Failed to load policy acceptance:', err);
                // A failed re-check keeps the last known state.
                if (mine === generation.current) setFailed(true);
            });
    }, []);

    useEffect(() => { void load(); }, [load]);

    useEffect(() => {
        const recheck = () => {
            if (document.visibilityState !== 'visible') return;
            if (Date.now() - lastCheck.current < RECHECK_MIN_INTERVAL_MS) return;
            void load();
        };
        document.addEventListener('visibilitychange', recheck);
        window.addEventListener('focus', recheck);
        return () => {
            document.removeEventListener('visibilitychange', recheck);
            window.removeEventListener('focus', recheck);
        };
    }, [load]);

    // A check that started while the acceptance was in flight may have read
    // the state before it, or a newer version after it; its answer and this
    // one cannot be ordered, so the state is loaded once more instead.
    const accept = useCallback(async (version: string) => {
        const startedAt = generation.current;
        const res = await axios.post<PolicyState>(POLICY_URL, { version });
        if (startedAt !== generation.current) {
            void load();
            return;
        }
        generation.current++;
        setState(res.data);
    }, [load]);

    const unknown = state === null;
    const cleared = state !== null && !state.required;
    return (
        <PolicyClearedContext.Provider value={cleared}>
            <div className="contents" inert={unknown} aria-busy={unknown && !failed}>
                {children}
            </div>
            {unknown && failed && <PolicyLoadFailedDialog onRetry={load} />}
            {state?.required && (
                <PolicyAcceptanceDialog
                    key={state.version}
                    version={state.version}
                    previousAcceptedAt={state.previousAcceptedAt}
                    changeNote={state.changeNote}
                    onAccept={accept}
                    onStale={() => void load()}
                />
            )}
        </PolicyClearedContext.Provider>
    );
}

/** The state could not be loaded: the app stays blocked until a retry succeeds. */
function PolicyLoadFailedDialog({ onRetry }: { onRetry: () => Promise<void> }) {
    const { t } = useTheme();
    const { logout } = useAuth();
    const [retrying, setRetrying] = useState(false);
    const retry = async () => {
        setRetrying(true);
        await onRetry();
        setRetrying(false);
    };
    return (
        <NoticeDialog
            open
            title={t('policyNoticeLoadFailedTitle')}
            acceptLabel={t('policyNoticeRetry')}
            declineLabel={t('logout')}
            onAccept={retry}
            onDecline={logout}
            pending={retrying}
        >
            <p>{t('policyNoticeLoadFailedText')}</p>
        </NoticeDialog>
    );
}

interface PolicyAcceptanceDialogProps {
    version: string;
    /**
     * When the user accepted an earlier version. Set, the notice opens with
     * why they are asked again: the documents changed since then.
     */
    previousAcceptedAt?: string;
    /** The admin's note on what changed; shown to returning users only. */
    changeNote?: string;
    /** Stores the acceptance of `version`; rejects with the request's error. */
    onAccept: (version: string) => Promise<void>;
    /** The version changed while the notice was open: load the current one. */
    onStale: () => void;
}

export function PolicyAcceptanceDialog({ version, previousAcceptedAt, changeNote, onAccept, onStale }: PolicyAcceptanceDialogProps) {
    const { t, language } = useTheme();
    const { logout } = useAuth();
    const toast = useToast();
    const [saving, setSaving] = useState(false);
    // "… in den {terms} und der {privacy} …" — the links sit in the sentence,
    // in whatever order the translation puts them.
    const withLegalLinks = (text: string) =>
        text.split(/(\{terms\}|\{privacy\})/).map((part, i) => {
            if (part === '{terms}') return <NoticeDialogLink key={i} href={LEGAL_PATHS.terms}>{t('termsOfUseTitle')}</NoticeDialogLink>;
            if (part === '{privacy}') return <NoticeDialogLink key={i} href={LEGAL_PATHS.privacy}>{t('privacyPolicyTitle')}</NoticeDialogLink>;
            return part;
        });
    const notice = (
        <>
            <p>{t('policyNoticeAiSystem')}</p>
            <p>{t('policyNoticeCheckOutput')}</p>
            <p>{withLegalLinks(t('policyNoticeResponsibility'))}</p>
        </>
    );

    const accept = async () => {
        setSaving(true);
        try {
            await onAccept(version);
        } catch (err) {
            if (errorInfo(err).code === 'policy_version_changed') {
                toast.info(t('policyNoticeUpdated'));
                onStale();
            } else {
                toast.error(userErrorMessage(err, t));
            }
        } finally {
            setSaving(false);
        }
    };

    return (
        // `open` stays set until the notice is answered; the legal pages open
        // in a new tab, where the gate stays off.
        <NoticeDialog
            open
            title={t('policyNoticeTitle')}
            newTabLabel={t('opensInNewTab')}
            confirmLabel={t(previousAcceptedAt ? 'policyNoticeConfirmChanged' : 'policyNoticeConfirm')}
            acceptLabel={t('policyNoticeAccept')}
            declineLabel={t('logout')}
            onAccept={accept}
            onDecline={logout}
            pending={saving}
            // Outside the dialog's description: a screen reader reaches the
            // toggle as a control instead of hearing it with the text.
            details={previousAcceptedAt ? (
                <Collapsible>
                    <CollapsibleTrigger asChild>
                        <Button variant="link" size="sm" className="group h-auto gap-1 p-0">
                            {/* The DS button does not wrap; the German label is wider than a 320 px dialog. */}
                            <span className="whitespace-normal text-left">{t('policyNoticeReadAgain')}</span>
                            <ChevronDown aria-hidden className="size-4 transition-transform group-data-[state=open]:rotate-180" />
                        </Button>
                    </CollapsibleTrigger>
                    <CollapsibleContent className="mt-3 flex flex-col gap-3 [&>p]:m-0">{notice}</CollapsibleContent>
                </Collapsible>
            ) : undefined}
        >
            {previousAcceptedAt ? (
                // A returning user read the notice before: they get what
                // changed, and the notice itself only on request.
                <>
                    <p className="text-on-surface-variant">
                        {t('policyNoticeChangedText').replace('{date}', formatDate(previousAcceptedAt, language))}
                    </p>
                    {changeNote && <p className="whitespace-pre-line">{changeNote}</p>}
                    <p>{withLegalLinks(t('policyNoticeChangedDocs'))}</p>
                </>
            ) : notice}
        </NoticeDialog>
    );
}
