import type { useToast } from '../../contexts/ToastContext';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';

/**
 * Tells the user that a notification action failed, through the error-code
 * mapping (docs/user-error-messages.md). `notification_superseded` is no
 * failure to apologise for: a newer unread entry carries the updates, so it
 * is a short hint, and the entry stays read.
 */
export function notificationFailure(toast: ReturnType<typeof useToast>, t: (k: string) => string) {
  return (err: unknown) => {
    if (errorInfo(err).code === 'notification_superseded') toast.info(t('notifSupersededHint'));
    else toast.error(userErrorMessage(err, t, { fallbackKey: 'notifActionFailed' }));
  };
}
