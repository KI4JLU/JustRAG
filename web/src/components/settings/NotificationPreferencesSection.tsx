import { useEffect, useRef, useState } from 'react';
import {
  InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput, SettingsRow, Skeleton,
} from '@ki4jlu/design-system';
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
 * User settings → „Benachrichtigungen": the notification address and, per
 * notification type, In-App, E-Mail or Aus (GET/PUT
 * /api/notifications/preferences). The address is entered here and confirmed
 * through a mailed link (double opt-in); mail goes out only once it is.
 * Without e-mail on the server (`emailAvailable` false) the address row and
 * the „E-Mail" option are gone and a stored „email" shows as „In-App", as
 * the contract says. Each change saves at once; a failed save puts the old
 * value back and says so.
 */
export function NotificationPreferencesSection() {
  const { t } = useTheme();
  const toast = useToast();
  const [prefs, setPrefs] = useState<NotificationPreferences | null>(null);
  const [failed, setFailed] = useState(false);
  const [sending, setSending] = useState(false);
  // The address being typed; null = untouched, shows the stored one.
  const [draft, setDraft] = useState<string | null>(null);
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

  // Double opt-in: nothing is mailed until the address is confirmed.
  const stored = prefs?.email ?? '';
  const address = (draft ?? stored).trim();
  const confirmed = !!prefs?.emailVerified && address === stored;
  const addressState = !stored
    ? t('notifEmailAddressNone')
    : prefs?.emailVerified
      ? t('notifEmailAddressConfirmed').replace('{email}', stored)
      : t('notifEmailAddressPending').replace('{email}', stored);
  const sendVerification = () => {
    if (!address || confirmed) return;
    setSending(true);
    requestEmailVerification(address).then(
      async () => {
        toast.success(t('notifEmailVerifySent').replace('{email}', address));
        setDraft(null);
        const fresh = await fetchNotificationPreferences().catch(() => null);
        setPrefs((p) => (p && fresh ? { ...p, email: fresh.email, emailVerified: fresh.emailVerified } : p));
      },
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
      {prefs?.emailAvailable && (
        <SettingsRow
          label={t('notifEmailAddressLabel')}
          labelId="settings-notif-email"
          description={addressState}
          control={(
            <form
              className="contents"
              onSubmit={(e) => { e.preventDefault(); sendVerification(); }}
            >
              <InputGroup className="w-80 max-w-full">
                <InputGroupInput
                  type="email"
                  autoComplete="email"
                  aria-labelledby="settings-notif-email"
                  placeholder={t('notifEmailAddressPlaceholder')}
                  value={draft ?? stored}
                  onChange={(e) => setDraft(e.target.value)}
                />
                <InputGroupAddon align="inline-end">
                  <InputGroupButton type="submit" variant="secondary" disabled={sending || !address || confirmed}>
                    {t('notifEmailVerifySend')}
                  </InputGroupButton>
                </InputGroupAddon>
              </InputGroup>
            </form>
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
