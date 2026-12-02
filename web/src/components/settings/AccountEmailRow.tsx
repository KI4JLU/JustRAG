import { useEffect, useRef, useState } from 'react';
import {
  Button, InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput, SettingsRow, Skeleton,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import {
  ACCOUNT_EMAIL_CHANGED, fetchAccountEmail, requestEmailChange, type AccountEmail,
} from '../../notifications/api';
import { userErrorMessage } from '../../utils/userErrors';
import { fill } from '../../notifications/notificationCopy';

/**
 * Profile → „E-Mail-Adresse" (GET /api/user/email). Notification mail goes
 * to this address. A local account changes it here: the new address gets a
 * confirmation link and replaces the old one only once the link is opened
 * (`EmailVerificationConfirm`, which fires `ACCOUNT_EMAIL_CHANGED`). LDAP and
 * SSO accounts get name and address from the login provider, read-only.
 */
export function AccountEmailRow({ fallback, userId, fromProvider }: {
  fallback?: string;
  userId?: string;
  /** LDAP or SSO account: shows the provider note before (or without) the GET's answer. */
  fromProvider?: boolean;
}) {
  const { t } = useTheme();
  const toast = useToast();
  const [state, setState] = useState<AccountEmail | null>(null);
  const [failed, setFailed] = useState(false);
  // The address being typed; null = not editing.
  const [draft, setDraft] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  // Counts confirmations: a GET that left before one must not undo it.
  const confirmations = useRef(0);
  const editing = draft !== null;
  // The field takes focus when „Ändern“ opens it, not on mount.
  useEffect(() => { if (editing) input.current?.focus(); }, [editing]);

  useEffect(() => {
    let alive = true;
    // A confirmation can land while the first GET is in flight (the mailed
    // link opens this very tab): the confirmed state wins over that answer.
    const before = confirmations.current;
    fetchAccountEmail().then(
      (s) => { if (alive && confirmations.current === before) setState(s); },
      () => { if (alive && confirmations.current === before) setFailed(true); },
    );
    const take = (next: AccountEmail | undefined) => {
      // Another account's confirmation (a tab signed in as someone else).
      if (!alive || !next || (userId && next.userId !== userId)) return;
      confirmations.current += 1;
      setFailed(false);
      setState(next);
      setDraft(null);
    };
    const onChanged = (e: Event) => take((e as CustomEvent<AccountEmail>).detail);
    window.addEventListener(ACCOUNT_EMAIL_CHANGED, onChanged);
    // The link may be opened in another tab.
    const channel = typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel(ACCOUNT_EMAIL_CHANGED);
    if (channel) channel.onmessage = (e: MessageEvent<AccountEmail>) => take(e.data);
    return () => {
      alive = false;
      window.removeEventListener(ACCOUNT_EMAIL_CHANGED, onChanged);
      channel?.close();
    };
  }, [userId]);

  const email = state ? state.email : (fallback ?? '');
  const canChange = !!state?.changeable && !!state.available;
  const address = (draft ?? '').trim();

  const send = () => {
    if (!address || sending) return;
    setSending(true);
    requestEmailChange(address).then(
      async () => {
        toast.success(fill(t('notifEmailVerifySent'), { email: address }));
        setDraft(null);
        const before = confirmations.current;
        const fresh = await fetchAccountEmail().catch(() => null);
        // A confirmation that arrived meanwhile is newer than this answer.
        if (fresh && confirmations.current === before) setState(fresh);
      },
      (err) => toast.error(userErrorMessage(err, t, { fallbackKey: 'notifEmailVerifySendFailed' })),
    ).finally(() => setSending(false));
  };

  let description: string | undefined;
  if (state ? !state.changeable : fromProvider) description = t('profileProviderNotice');
  else if (state?.pending) description = fill(t('accountEmailPending'), { pending: state.pending });
  else if (state?.changeable && !state.available) description = t('accountEmailChangeUnavailable');

  let control;
  if (!state && !failed) {
    control = <Skeleton className="h-8 w-48" />;
  } else if (draft !== null) {
    control = (
      <form className="contents" onSubmit={(e) => { e.preventDefault(); send(); }}>
        <InputGroup className="w-96 max-w-full">
          <InputGroupInput
            type="email"
            autoComplete="email"
            ref={input}
            aria-labelledby="settings-account-email"
            placeholder={t('notifEmailAddressPlaceholder')}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
          <InputGroupAddon align="inline-end">
            <InputGroupButton type="button" variant="ghost" onClick={() => setDraft(null)}>{t('cancel')}</InputGroupButton>
            <InputGroupButton type="submit" variant="secondary" disabled={sending || !address}>
              {t('notifEmailVerifySend')}
            </InputGroupButton>
          </InputGroupAddon>
        </InputGroup>
      </form>
    );
  } else {
    control = (
      <span className="inline-flex items-center gap-3">
        <span className="text-on-surface-variant">{email || '–'}</span>
        {canChange && (
          <Button type="button" variant="outline" size="sm" onClick={() => setDraft('')}>{t('accountEmailChange')}</Button>
        )}
      </span>
    );
  }

  return (
    <SettingsRow
      label={t('emailAddress')}
      labelId="settings-account-email"
      description={description}
      control={control}
    />
  );
}
