import { useEffect, useId, useState } from 'react';
import axios from 'axios';
import { SettingsRow, Switch } from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useModalContext } from '../../contexts/ModalContext';
import { userErrorMessage } from '../../utils/userErrors';

/** The global-only site_config key of the switch (go-backend/internal/localauth.EnabledKey). */
export const LOCAL_AUTH_KEY = 'local_auth_enabled';

interface State {
    /** The stored setting: on unless it is "false". */
    enabled: boolean;
    /** The deprecated env var DISABLE_LOCAL_AUTH holds local login off regardless. */
    envOverride: boolean;
}

/**
 * The local-login switch at the top of the login-providers section
 * (superadmin-only, like the section). Off, only superadmins sign in with a
 * local password; the switch saves at once, and switching it off asks first.
 * It reads the stored value from the site config and whether the env var
 * overrides it from the public providers route.
 */
export function LocalLoginSetting() {
    const { t } = useTheme();
    const toast = useToast();
    const { showConfirm } = useModalContext();
    const labelId = useId();
    const [state, setState] = useState<State | null>(null);
    const [saving, setSaving] = useState(false);

    useEffect(() => {
        let cancelled = false;
        Promise.all([
            axios.get<Record<string, string>>(`${API_BASE_URL}/api/site-config`),
            axios.get<{ localAuthEnvOverride?: boolean }>(`${API_BASE_URL}/api/auth/providers`),
        ])
            .then(([config, providers]) => {
                if (cancelled) return;
                setState({
                    enabled: config.data[LOCAL_AUTH_KEY] !== 'false',
                    envOverride: providers.data.localAuthEnvOverride === true,
                });
            })
            .catch((err: unknown) => { if (!cancelled) toast.error(userErrorMessage(err, t, { fallbackKey: 'luLocalLoginLoadError' })); });
        return () => { cancelled = true; };
    }, [t, toast]);

    const change = async (next: boolean) => {
        if (!state) return;
        if (!next && !await showConfirm(t('luConfirmLocalOff'), t('luConfirmLocalOffTitle'), { tone: 'destructive', confirmLabel: t('luSwitchOff') })) return;
        setSaving(true);
        try {
            await axios.post(`${API_BASE_URL}/api/site-config`, { configs: { [LOCAL_AUTH_KEY]: next ? 'true' : 'false' } });
            setState({ ...state, enabled: next });
            toast.success(t('settingsSaved'));
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'settingsSaveError' }));
        } finally {
            setSaving(false);
        }
    };

    return (
        <SettingsRow
            label={t('luLocalLogin')}
            labelId={labelId}
            description={state?.envOverride ? `${t('luLocalLoginHelp')} ${t('luLocalLoginEnvOverride')}` : t('luLocalLoginHelp')}
            control={(
                <Switch
                    aria-labelledby={labelId}
                    checked={!!state && state.enabled && !state.envOverride}
                    disabled={!state || state.envOverride || saving}
                    onCheckedChange={(v) => { void change(v); }}
                />
            )}
        />
    );
}
