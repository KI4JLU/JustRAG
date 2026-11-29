import { useEffect, useRef, useState } from 'react';
import { Button, SettingsRow, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { Choice } from '../form/Choice';
import {
  NOTIFICATION_TYPES, fetchNotificationPreferences, requestEmailVerification, saveNotificationPreferences,
  type NotificationDelivery, type NotificationPreferences, type NotificationType,
} from '../../notifications/api';
import { TYPE_PREF_LABEL_KEYS } from '../../notifications/notificationCopy';
import { userErrorMessage } from '../../utils/userErrors';

/**
 * User settings → „Benachrichtigungen": per notification type In-App,
 * E-Mail or Aus (GET/PUT /api/notifications/preferences). Without e-mail on
 * the server or an address on the account (`emailAvailable` false) the
 * „E-Mail" option is gone and a stored „email" shows as „In-App", as the
 * contract says. Each change saves at once; a failed save puts the old
 * value back and says so.
 */
export function NotificationPreferencesSection() {
  const { t } = useTheme();
  const toast = useToast();
  const [prefs, setPrefs] = useState<NotificationPreferences | null>(null);
  const [failed, setFailed] = useState(false);
  const [sending, setSending] = useState(false);
  const latest = useRef(new Map<NotificationType, number>());

  useEffect(() => {
    let alive = true;
    fetchNotificationPreferences().then(
      (p) => { if (alive) setPrefs(p); },
      () => { if (alive) setFailed(true); },
    );
    return () => { alive = false; };
  }, []);

  if (failed) return <p className="m-0 text-sm text-on-surface-variant">{t('notifPrefsLoadFailed')}</p>;

  const deliveryOf = (type: NotificationType): NotificationDelivery => {
    const stored = prefs?.preferences.find((p) => p.type === type)?.delivery ?? 'in_app';
    return stored === 'email' && !prefs?.emailAvailable ? 'in_app' : stored;
  };

  // One type per save, reconciled per type: an answer (or a failure) of an
  // earlier save must not overwrite a type the user changed since.
  const withDelivery = (p: NotificationPreferences, type: NotificationType, delivery: NotificationDelivery) => ({
    ...p,
    preferences: p.preferences.some((x) => x.type === type)
      ? p.preferences.map((x) => (x.type === type ? { ...x, delivery } : x))
      : [...p.preferences, { type, delivery }],
  });
  const change = (type: NotificationType, delivery: NotificationDelivery) => {
    if (!prefs) return;
    const previous = prefs.preferences.find((p) => p.type === type)?.delivery ?? 'in_app';
    const seq = (latest.current.get(type) ?? 0) + 1;
    latest.current.set(type, seq);
    setPrefs((p) => (p ? withDelivery(p, type, delivery) : p));
    saveNotificationPreferences([{ type, delivery }]).then((saved) => {
      if (latest.current.get(type) !== seq) return;
      const stored = saved.preferences.find((p) => p.type === type)?.delivery ?? delivery;
      setPrefs((p) => (p ? withDelivery({ ...p, emailAvailable: saved.emailAvailable, email: saved.email, emailVerified: saved.emailVerified }, type, stored) : p));
    }, () => {
      if (latest.current.get(type) !== seq) return;
      setPrefs((p) => (p ? withDelivery(p, type, previous) : p));
      toast.error(t('notifPrefsSaveFailed'));
    });
  };

  // Double opt-in: a type set to E-Mail sends nothing until the address is confirmed.
  const needsVerification = !!prefs?.emailAvailable && !prefs.emailVerified
    && prefs.preferences.some((p) => p.delivery === 'email');
  const sendVerification = () => {
    setSending(true);
    requestEmailVerification().then(
      () => toast.success(t('notifEmailVerifySent')),
      (err) => toast.error(userErrorMessage(err, t, { fallbackKey: 'notifEmailVerifySendFailed' })),
    ).finally(() => setSending(false));
  };

  const options: (readonly [NotificationDelivery, string])[] = [
    ['in_app', t('notifDeliveryInApp')],
    ...(prefs?.emailAvailable ? [['email', t('notifDeliveryEmail')] as const] : []),
    ['off', t('notifDeliveryOff')],
  ];

  return (
    <>
      <p className="m-0 text-sm text-on-surface-variant">{t('notifPrefsIntro')}</p>
      {prefs && !prefs.emailAvailable && (
        <p className="m-0 text-sm text-on-surface-variant">{t('notifPrefsEmailUnavailable')}</p>
      )}
      {needsVerification && (
        <SettingsRow
          label={t('notifEmailVerifyLabel')}
          description={prefs?.email
            ? t('notifEmailVerifyHint').replace('{email}', prefs.email)
            : t('notifEmailVerifyHintNoAddress')}
          control={(
            <Button variant="outline" size="sm" disabled={sending} onClick={sendVerification}>
              {t('notifEmailVerifySend')}
            </Button>
          )}
        />
      )}
      {NOTIFICATION_TYPES.map((type) => {
        const labelId = `settings-notif-${type}`;
        return (
          <SettingsRow
            key={type}
            label={t(TYPE_PREF_LABEL_KEYS[type])}
            labelId={labelId}
            control={prefs
              ? <Choice<NotificationDelivery> id={labelId} value={deliveryOf(type)} onChange={(v) => change(type, v)} options={options} />
              : <Skeleton className="h-8 w-28" />}
          />
        );
      })}
    </>
  );
}
