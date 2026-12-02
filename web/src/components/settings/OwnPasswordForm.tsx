import { useId, useState, type ReactNode } from 'react';
import axios from 'axios';
import { Button, Stack, SubViewHeader } from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useAuth } from '../../contexts/AuthContext';
// The sign-in form's rows, not the settings rows: the dialog's search hides settings rows that
// miss the query, and every field of this form is needed.
import { FieldRow } from '../form/FieldRow';
import { FooterActions } from '../admin/FooterActions';
import { passwordProblem } from '../../utils/accountManagement';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';

interface OwnPasswordFormProps {
    /** Back to the profile without a change. */
    onCancel: () => void;
    /** The settings dialog's footer, where the form's actions go. */
    footerSlot?: HTMLElement | null;
}

/**
 * Changing your own local password, a sub-screen of the profile settings
 * (`PATCH /api/users/{id}` with `currentPassword`). A new password ends every
 * session of the account, this one included, so a success signs the user out.
 */
export function OwnPasswordForm({ onCancel, footerSlot }: OwnPasswordFormProps) {
    const { t } = useTheme();
    const toast = useToast();
    const { user, logout } = useAuth();
    const formId = useId();
    const [current, setCurrent] = useState('');
    const [password, setPassword] = useState('');
    const [repeat, setRepeat] = useState('');
    const [errors, setErrors] = useState<{ current?: string; password?: string; repeat?: string }>({});
    const [saving, setSaving] = useState(false);

    const submit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!user) return;
        const problem = passwordProblem(password);
        const next = {
            current: current ? undefined : t('fieldRequired'),
            password: problem ? t(problem) : undefined,
            repeat: !problem && password !== repeat ? t('spMismatch') : undefined,
        };
        setErrors(next);
        if (next.current || next.password || next.repeat) return;
        setSaving(true);
        try {
            await axios.patch(`${API_BASE_URL}/api/users/${user.id}`, { currentPassword: current, password });
            toast.success(t('pwChanged'));
            // The server ended this session with the others; sign out here too.
            logout();
        } catch (err: unknown) {
            const { status, code } = errorInfo(err);
            if (status === 403) setErrors({ current: t('pwWrongCurrent') });
            else if (status === 400 && !code) setErrors({ password: t('errorPasswordInvalid') });
            else toast.error(userErrorMessage(err, t, { fallbackKey: 'pwChangeError' }));
        } finally {
            setSaving(false);
        }
    };

    const actions: ReactNode = (
        <>
            <Button type="button" variant="outline" onClick={onCancel}>{t('cancel')}</Button>
            <Button type="submit" form={formId} disabled={saving}>{t('pwChange')}</Button>
        </>
    );

    return (
        <Stack asChild gap="gutter">
        <form id={formId} onSubmit={submit} noValidate>
            <SubViewHeader
                title={t('pwChange')}
                description={t('pwSignOutNotice')}
                back={{ trail: [t('settingsProfile')], labels: { nav: t('breadcrumbNav'), back: t('backTo') }, onClick: onCancel }}
            />
            {/* For password managers: the account the new password belongs to. */}
            {/* eslint-disable-next-line design-system/no-raw-ui-elements -- hidden username hint for password managers, never rendered */}
            <input type="text" name="username" autoComplete="username" value={user?.username ?? ''} readOnly hidden />
            <Stack gap="md">
                <FieldRow
                    label={t('pwCurrent')}
                    type="password"
                    autoComplete="current-password"
                    value={current}
                    onChange={(e) => { setCurrent(e.target.value); setErrors(x => ({ ...x, current: undefined })); }}
                    error={errors.current}
                />
                <FieldRow
                    label={t('spNewPassword')}
                    type="password"
                    autoComplete="new-password"
                    value={password}
                    help={t('spPasswordHelp')}
                    onChange={(e) => { setPassword(e.target.value); setErrors(x => ({ ...x, password: undefined })); }}
                    error={errors.password}
                />
                <FieldRow
                    label={t('spRepeatPassword')}
                    type="password"
                    autoComplete="new-password"
                    value={repeat}
                    onChange={(e) => { setRepeat(e.target.value); setErrors(x => ({ ...x, repeat: undefined })); }}
                    error={errors.repeat}
                />
            </Stack>
            <FooterActions slot={footerSlot}>{actions}</FooterActions>
        </form>
        </Stack>
    );
}
