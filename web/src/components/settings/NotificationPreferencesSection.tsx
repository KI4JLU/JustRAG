import { useEffect, useState } from 'react';
import { SettingsRow, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { Choice } from '../form/Choice';
import {
  NOTIFICATION_TYPES, fetchNotificationPreferences, saveNotificationPreferences,
  type NotificationDelivery, type NotificationPreferences, type NotificationType,
} from '../../notifications/api';
import { TYPE_PREF_LABEL_KEYS } from '../../notifications/notificationCopy';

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

  const change = (type: NotificationType, delivery: NotificationDelivery) => {
    if (!prefs) return;
    const before = prefs;
    setPrefs({ ...prefs, preferences: prefs.preferences.some((p) => p.type === type)
      ? prefs.preferences.map((p) => (p.type === type ? { ...p, delivery } : p))
      : [...prefs.preferences, { type, delivery }] });
    saveNotificationPreferences([{ type, delivery }]).then(setPrefs, () => {
      setPrefs(before);
      toast.error(t('notifPrefsSaveFailed'));
    });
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
