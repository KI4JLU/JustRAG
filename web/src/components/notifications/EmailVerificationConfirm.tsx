import { useEffect } from 'react';
import axios from 'axios';
import { useRouter } from '@tanstack/react-router';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { announceAccountEmail, confirmEmailChange } from '../../notifications/api';
import { userErrorMessage } from '../../utils/userErrors';
import { VERIFY_EMAIL_PARAM } from '../../notifications/verifyEmail';
import { fill } from '../../notifications/notificationCopy';


/** Tokens already sent: a remount (StrictMode, a quick re-render) must not confirm twice. */
const handled = new Set<string>();

/**
 * `#verifyEmail=<token>` — the link of the mail that confirms a new account
 * address (sent from the profile). Confirms the change, says how it went in
 * a toast, tells an open profile (`ACCOUNT_EMAIL_CHANGED`) and replaces the
 * URL without the fragment, so a reload or the back button does not send the
 * used token again. Renders nothing.
 */
export function EmailVerificationConfirm({ token }: { token: string }) {
  const router = useRouter();
  const { t } = useTheme();
  const toast = useToast();

  useEffect(() => {
    if (handled.has(token)) return;
    handled.add(token);
    const { pathname, search, hash } = router.history.location;
    const params = new URLSearchParams(hash.replace(/^#/, ''));
    params.delete(VERIFY_EMAIL_PARAM);
    const rest = params.toString();
    router.history.replace(pathname + search + (rest ? `#${rest}` : ''));
    confirmEmailChange(token).then(
      (state) => {
        announceAccountEmail(state);
        toast.success(fill(t('accountEmailChanged'), { email: state.email }));
      },
      (err) => {
        // No answer or a server error: the token may still be good, so the
        // same link may be opened again. A 4xx is final.
        const status = axios.isAxiosError(err) ? err.response?.status : undefined;
        if (status === undefined || status >= 500) handled.delete(token);
        toast.error(userErrorMessage(err, t, { fallbackKey: 'notifVerificationInvalid' }));
      },
    );
  }, [token, router, t, toast]);

  return null;
}
