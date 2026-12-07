import { useEffect, useRef, useState } from 'react';
import { Button, SettingsRow, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { useToast } from '../../contexts/ToastContext';
import { Choice } from '../form/Choice';
import {
  ADMIN_NOTIFICATION_TYPES, NOTIFICATION_TYPES, fetchNotificationPreferences, saveNotificationPreferences,
  type NotificationDelivery, type NotificationPreferences, type NotificationType,
} from '../../notifications/api';
import { TYPE_PREF_LABEL_KEYS, fill } from '../../notifications/notificationCopy';
import { setSettingsDialogTab } from '../../hooks/settingsDialog';

/**
 * User settings → „Benachrichtigungen": where mail goes and, per
 * notification type, In-App, E-Mail or Aus (GET/PUT
 * /api/notifications/preferences). Mail goes to the account's address, which
 * is shown here and changed in the profile (`AccountEmailRow`). Without e-mail on the server (`emailAvailable` false) the address row and
 * the „E-Mail" option are gone and a stored „email" shows as „In-App", as
 * the contract says. Each change saves at once, one save per type at a time;
 * a failed save puts the last stored value back and says so.
 */
export function NotificationPreferencesSection() {
  const { t } = useTheme();
  const { user } = useAuth();
  const isSystemAdmin = user.role === 'admin' || user.role === 'superadmin';
  const toast = useToast();
  const [prefs, setPrefs] = useState<NotificationPreferences | null>(null);
  const [failed, setFailed] = useState(false);
  const latest = useRef(new Map<NotificationType, number>());
  // Saves of one type go out one after the other, so the server ends on the
  // last choice; `storedDelivery` is what it stored last (the rollback target).
  const queue = useRef(new Map<NotificationType, Promise<void>>());
  const storedDelivery = useRef(new Map<NotificationType, NotificationDelivery>());

  useEffect(() => {
    let alive = true;
    fetchNotificationPreferences().then(
      (p) => {
        if (!alive) return;
        p.preferences.forEach((x) => storedDelivery.current.set(x.type, x.delivery));
        setPrefs(p);
      },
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
    if (!storedDelivery.current.has(type)) storedDelivery.current.set(type, previous);
    const seq = (latest.current.get(type) ?? 0) + 1;
    latest.current.set(type, seq);
    setPrefs((p) => (p ? withDelivery(p, type, delivery) : p));
    const save = () => saveNotificationPreferences([{ type, delivery }]).then((saved) => {
      const stored = saved.preferences.find((p) => p.type === type)?.delivery ?? delivery;
      storedDelivery.current.set(type, stored);
      if (latest.current.get(type) !== seq) return;
      setPrefs((p) => (p ? withDelivery({ ...p, emailAvailable: saved.emailAvailable, email: saved.email }, type, stored) : p));
    }, () => {
      if (latest.current.get(type) !== seq) return;
      setPrefs((p) => (p ? withDelivery(p, type, storedDelivery.current.get(type) ?? previous) : p));
      toast.error(t('notifPrefsSaveFailed'));
    });
    queue.current.set(type, (queue.current.get(type) ?? Promise.resolve()).then(save));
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
          description={prefs.email
            ? fill(t('notifEmailAddressAccount'), { email: prefs.email })
            : t('notifEmailAddressMissing')}
          control={(
            <Button variant="outline" size="sm" onClick={() => setSettingsDialogTab('profile')}>
              {t('notifEmailAddressToProfile')}
            </Button>
          )}
        />
      )}
      {NOTIFICATION_TYPES.filter((type) => type !== 'tech_report_received' && type !== 'tech_report_resolved' && (isSystemAdmin || !ADMIN_NOTIFICATION_TYPES.has(type))).map((type) => {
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
