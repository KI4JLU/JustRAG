import { useState } from 'react';
import axios from 'axios';
import { Alert, Button, CopyButton, PanelSection, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { useModalContext } from '../../../contexts/ModalContext';
import { useToast } from '../../../contexts/ToastContext';
import { useAdminAgentSettings } from '../../../contexts/AdminAgentSettingsContext';
import type { PluginSummary } from '../../../hooks/useAgentPlugins';
import { userErrorMessage } from '../../../utils/userErrors';
import { FieldRow } from '../../form/SettingsFieldRow';

export function PluginWebhook({ item, url, changingSource }: { item: PluginSummary; url: string; changingSource: boolean }) {
    const { t } = useTheme();
    const { showConfirm } = useModalContext();
    const toast = useToast();
    const { pluginBusy, setPluginBusy } = useAdminAgentSettings();
    const [enabled, setEnabled] = useState(item.webhook_enabled);
    const [secret, setSecret] = useState('');
    const [error, setError] = useState('');
    const disabled = pluginBusy || changingSource;
    const endpoint = window.location.origin + item.webhook_path;
    async function update(enable: boolean) {
        if (disabled) return;
        if (!enable && !await showConfirm(t('pluginWebhookDisableHelp'), t('pluginWebhookDisable'),
            { tone: 'destructive', confirmLabel: t('pluginWebhookDisable') })) return;
        setPluginBusy(true);
        setError('');
        setSecret('');
        try {
            if (enable) {
                const { data } = await axios.post<{ secret: string }>(url + '/webhook-secret');
                setSecret(data.secret);
            } else {
                await axios.delete(url + '/webhook-secret');
            }
            setEnabled(enable);
        } catch (failure) {
            setError(userErrorMessage(failure, t));
        } finally {
            setPluginBusy(false);
        }
    }
    return <PanelSection title={t('pluginWebhook')}>
        <Stack align="start" gap="sm">
            {enabled && <>
                <FieldRow label={t('pluginWebhookUrl')} value={endpoint} readOnly />
                <p>{t('pluginGitlabSetup')}</p><p>{t('pluginGithubSetup')}</p>
            </>}
            {secret && <>
                <FieldRow label={t('pluginWebhookSecret')} value={secret} readOnly help={t('pluginWebhookOnce')} />
                <CopyButton text={secret} labels={{ copy: t('copy'), copied: t('agentCopied') }}
                    onCopyError={() => toast.error(t('clipboardCopyFailed'))} />
            </>}
            <Stack direction="row" gap="sm" wrap>
                <Button variant="outline" disabled={disabled} onClick={() => void update(true)}>{t(enabled ? 'pluginWebhookRotate' : 'pluginWebhookEnable')}</Button>
                {enabled && <Button variant="outline" disabled={disabled} onClick={() => void update(false)}>{t('pluginWebhookDisable')}</Button>}
            </Stack>
            {error && <Alert tone="error">{error}</Alert>}
        </Stack>
    </PanelSection>;
}
