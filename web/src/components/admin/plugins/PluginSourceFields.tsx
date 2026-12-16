import { useId } from 'react';
import { PanelSection, SettingsRow, Stack, Switch, SwitchRow } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { useAdminAgentSettings, type PluginForm } from '../../../contexts/AdminAgentSettingsContext';
import type { PluginSummary, SyncSchedule } from '../../../hooks/useAgentPlugins';
import type { useRepositoryCredential } from '../../../hooks/useRepositoryCredential';
import { userErrorMessage } from '../../../utils/userErrors';
import { FieldRow, SelectFieldRow } from '../../form/SettingsFieldRow';

export function PluginSourceFields({ form, detail, busy, credential }: {
    form: PluginForm; detail?: PluginSummary; busy: boolean; credential: ReturnType<typeof useRepositoryCredential>;
}) {
    const { t } = useTheme();
    const { setPluginForm } = useAdminAgentSettings();
    const id = useId();
    const { username, token, remove, reset, setRemove, setPending } = credential;
    const repository = form.repository ?? detail?.repository_url ?? '';
    const changedSource = !!detail && repository.trim() !== detail.repository_url;
    return <>
        <PanelSection title={t('pluginSource')}>
        <FieldRow required type="url" label={t('pluginRepo')} value={repository} disabled={busy}
            onChange={event => {
                const value = event.target.value;
                if (detail && !changedSource && value.trim() !== detail.repository_url) reset();
                setPluginForm(form.kind === 'edit' && detail?.repository_url === value ? { ...form, repository: undefined } : { ...form, repository: value });
            }} />
        <FieldRow required label={t('pluginBranch')} value={form.branch ?? detail?.branch ?? ''} disabled={busy}
            onChange={event => {
                const value = event.target.value;
                setPluginForm(form.kind === 'edit' && detail?.branch === value ? { ...form, branch: undefined } : { ...form, branch: value });
            }} />
        </PanelSection>
        <PanelSection title={t('pluginCredentials')} hint={t(changedSource ? 'pluginCredentialAfterMove' : 'pluginCredentialHelp')}>
            <FieldRow label={t('pluginGitUsername')} ref={username} autoComplete="off" disabled={busy || changedSource || remove} />
            <FieldRow label={t('pluginGitToken')} type="password" autoComplete="new-password" ref={token}
                disabled={busy || changedSource || remove} help={detail?.has_credential && t('pluginStored')}
                onChange={event => setPending(!!event.target.value)} />
            {detail?.has_credential && <SwitchRow label={t('pluginClearGitToken')} disabled={busy || changedSource} checked={remove}
                onCheckedChange={remove => { reset(); setRemove(remove); }} />}
        </PanelSection>
        <PanelSection title={t('pluginAutomaticSync')}>
            <SelectFieldRow stacked label={t('pluginSchedule')} value={form.schedule ?? detail?.sync_schedule ?? 'manual'} disabled={busy}
                options={[{ value: 'manual', label: t('pluginManual') }, { value: 'nightly', label: t('pluginNightly') }]}
                onValueChange={value => setPluginForm({ ...form, schedule: value === (detail?.sync_schedule ?? 'manual') ? undefined : value as SyncSchedule })} />
            <SettingsRow label={t('pluginAutoActivate')} labelId={id}
                description={<span id={id + '-help'}>{t('pluginAutoActivateHelp')}</span>}
                control={<Switch disabled={busy} aria-labelledby={id} aria-describedby={id + '-help'}
                    checked={form.autoActivate ?? detail?.auto_activate ?? false}
                    onCheckedChange={value => setPluginForm({ ...form, autoActivate: value === (detail?.auto_activate ?? false) ? undefined : value })} />} />
            {!detail && <p>{t('pluginWebhookAfterCreate')}</p>}
        </PanelSection>
    </>;
}

const triggerLabels = { manual: 'pluginManual', nightly: 'pluginNightly', webhook: 'pluginWebhook', upload: 'pluginUploaded' } as const;
const statusLabels = { draft: 'pluginDraft', activated: 'pluginActivated', unchanged: 'pluginUnchanged', failed: 'pluginFailed' } as const;

export function PluginSyncStatus({ item }: { item: PluginSummary }) {
    const { t, language } = useTheme();
    const uploaded = item.source === 'upload';
    return <SettingsRow label={t(uploaded ? 'pluginLastUpload' : 'pluginLastSync')}>
        <Stack gap="sm">
            <span>{[!uploaded && item.last_sync_trigger && t(triggerLabels[item.last_sync_trigger]), item.last_sync_status && t(statusLabels[item.last_sync_status])].filter(Boolean).join(' · ')}
                {item.last_sync_at && <> · <time dateTime={item.last_sync_at}>{new Date(item.last_sync_at).toLocaleString(language)}</time></>}
                {!item.last_sync_at && !item.last_sync_status && t('pluginNeverSynced')}</span>
            {item.last_sync_error && <small>{userErrorMessage({ code: item.last_sync_error }, t)}</small>}
        </Stack>
    </SettingsRow>;
}
