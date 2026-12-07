import { useCallback, useId, useState } from 'react';
import { Alert, AlertDescription, Button, PanelSection, SettingsRow, Skeleton, Stack, Switch } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { userErrorMessage } from '../../utils/userErrors';
import { FieldRow, SelectFieldRow, TextareaFieldRow } from '../form/SettingsFieldRow';
import { useAdminAgentSettings, type PluginSelection } from '../../contexts/AdminAgentSettingsContext';
import type { AgentSettings } from './agentSettings';
import { AddPlugin, PluginCatalog } from './plugins/PluginCatalog';
import { PluginEditor } from './plugins/PluginEditor';
import { FooterActions } from './FooterActions';

function LoadingRows() {
    return <Stack aria-busy="true"><Skeleton className="h-12" /><Skeleton className="h-16" /></Stack>;
}

export default function AdminAgentsTab({ footerSlot, canWriteGlobal }: {
    footerSlot?: HTMLElement | null; canWriteGlobal: boolean;
}) {
    const { t } = useTheme();
    const id = useId();
    const { pluginForm, setPluginForm, flags, setFlags, enabled, agent, draft, loadError, dirty, saving, errors, save, edit, restore, retry } = useAdminAgentSettings();
    const [returnTo, setReturnTo] = useState<string>();
    const openEdit = useCallback((item: PluginSelection) => {
        setPluginForm({ kind: 'edit', item, generation: 0, connectors: {} });
    }, [setPluginForm]);
    const back = () => {
        setReturnTo(pluginForm?.kind === 'edit' ? pluginForm.item.id : 'add');
        setPluginForm(null);
    };
    if (enabled && pluginForm) {
        return pluginForm.kind === 'add'
            ? <AddPlugin form={pluginForm} onBack={back} onCreated={openEdit} footerSlot={footerSlot} />
            : <PluginEditor form={pluginForm} key={pluginForm.item.id + '/' + pluginForm.generation} onBack={back} footerSlot={footerSlot} />;
    }
    return (
        <Stack>
            {canWriteGlobal ? <form id={id} noValidate onSubmit={save}>
                <Stack>
                    <PanelSection title={t('admAgentChat')}>
                        {flags ? <Stack>
                            <SettingsRow label={t('admAgentGate')} labelId={id + '-gate'}
                                description={<span id={id + '-gate-help'}>{t('admAgentGateHelp')}</span>}
                                control={<Switch checked={flags.agent_chat_enabled} disabled={saving}
                                    aria-labelledby={id + '-gate'} aria-describedby={id + '-gate-help'}
                                    onCheckedChange={v => setFlags({ ...flags, agent_chat_enabled: v })} />} />
                            <SettingsRow label={t('admAgentApproval')} labelId={id + '-approval'}
                                description={<span id={id + '-approval-help'}>{t('admAgentApprovalHelp')}</span>}
                                control={<Switch checked={flags.agent_chat_allow_chat_approval} disabled={saving}
                                    aria-labelledby={id + '-approval'} aria-describedby={id + '-approval-help'}
                                    onCheckedChange={v => setFlags({ ...flags, agent_chat_allow_chat_approval: v })} />} />
                        </Stack> : !loadError && <LoadingRows />}
                    </PanelSection>

                    {flags && <PanelSection title={t('adminAtlasAgent')} hint={t('adminAgentsIntro')}>
                        {!enabled ? <p>{t(flags.agent_chat_enabled ? 'admAgentEnableHint' : 'admAgentChatOff')}</p>
                            : agent && draft ? <Stack>
                                <FieldRow label={t('asstName')} name="name" required value={draft.name} disabled={saving}
                                    onChange={e => edit('name', e.target.value)} error={errors.name} />
                                <TextareaFieldRow label={t('asstDescription')} name="description" value={draft.description} disabled={saving}
                                    onChange={e => edit('description', e.target.value)} error={errors.description} />
                                <SettingsRow label={t('admAgentModel')} description={t('admAgentModelHelp')}
                                    control={agent.model || t('admAgentNoProvider')} />
                                <SettingsRow label={t('admAgentTools')} description={t('admAgentToolsHelp')}>
                                    <p>{agent.tools.join(', ') || t('admAgentNoTools')}</p>
                                </SettingsRow>
                                <SettingsRow label={t('admAgentCode')}
                                    control={t(agent.code_exec_available ? 'admAgentAvailable' : 'admAgentUnavailable')} />
                                <SettingsRow label={t('admAgentTopicSearch')}
                                    control={t(agent.kb_tools_available ? 'admAgentTopicAttached' : 'admAgentUnavailable')} />
                                <FieldRow label={t('admAgentSteps')} name="max_steps" inputMode="numeric"
                                    placeholder={t('admAgentUnlimited')} help={t('admAgentStepsHelp')}
                                    value={draft.max_steps} disabled={saving} error={errors.max_steps}
                                    onChange={e => edit('max_steps', e.target.value)} />
                                <SelectFieldRow label={t('admAgentAvailability')} value={draft.availability} disabled={saving}
                                    options={[
                                        { value: 'all', label: t('admAgentAll') }, { value: 'admins', label: t('admAgentAdmins') },
                                        { value: 'off', label: t('admAgentOff') },
                                    ]} onValueChange={v => edit('availability', v as AgentSettings['availability'])} />
                            </Stack> : !loadError && <LoadingRows />}
                    </PanelSection>}
                    {enabled && flags && <TextareaFieldRow label={t('pluginSources')} help={t('pluginSourcesHelp')}
                        value={flags.agent_plugin_allowed_sources} disabled={saving} rows={3}
                        onChange={event => setFlags({ ...flags, agent_plugin_allowed_sources: event.target.value })} />}
                    {loadError != null && <Alert tone="error"><AlertDescription>
                        {userErrorMessage(loadError, t, { fallbackKey: 'siteConfigFetchError' })}
                    </AlertDescription></Alert>}
                </Stack>
                <FooterActions slot={footerSlot}>
                    {loadError != null && <Button type="button" variant="outline" disabled={saving} onClick={retry}>{t('refresh')}</Button>}
                    {agent && <Button type="button" variant="outline" disabled={saving} onClick={restore}>{t('admAgentRestore')}</Button>}
                    <Button type="submit" form={id} disabled={!dirty || saving}>{t('saveSettings')}</Button>
                </FooterActions>
            </form> : <PanelSection title={t('adminAtlasAgent')}>
                {loadError ? <Alert tone="error">{userErrorMessage(loadError, t)} <Button onClick={retry}>{t('refresh')}</Button></Alert>
                    : agent ? <SettingsRow label={agent.settings.name} description={agent.settings.description} />
                    : enabled === false ? <p>{t('admAgentChatOff')}</p> : <LoadingRows />}
            </PanelSection>}
            {enabled && <PluginCatalog returnTo={returnTo} onAdd={() => setPluginForm({ kind: 'add', name: '', branch: 'main', repository: '' })} onEdit={openEdit} footerSlot={footerSlot} />}
        </Stack>
    );
}
