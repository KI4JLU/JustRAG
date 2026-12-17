import { useId } from 'react';
import { Bot } from 'lucide-react';
import {
    Alert, AlertDescription, Badge, Button, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle,
    PanelSection, SettingsRow, Skeleton, Stack, SubViewHeader, Switch,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { userErrorMessage } from '../../utils/userErrors';
import { useSearchMatches } from '../../hooks/useSearchReveal';
import { FieldRow, SelectFieldRow, TextareaFieldRow } from '../form/SettingsFieldRow';
import { useAdminAgentSettings } from '../../contexts/AdminAgentSettingsContext';
import type { AgentSettings } from './agentSettings';
import { FooterActions } from './FooterActions';

function LoadingRows() {
    return <Stack aria-busy="true"><Skeleton className="h-12" /><Skeleton className="h-16" /></Stack>;
}

const AVAILABILITY = { all: 'admAgentAll', admins: 'admAgentAdmins', off: 'admAgentOff' } as const;
/** The labels of the Atlas Agent's own page: a dialog search for one of them opens that page. */
const FORM_KEYS = [
    'admAgentChat', 'admAgentGate', 'admAgentApproval', 'asstName', 'asstDescription', 'admAgentModel', 'admAgentTools',
    'admAgentCode', 'admAgentTopicSearch', 'admAgentSteps', 'admAgentAvailability', 'admAgentRestore',
];

export default function AdminAgentsTab({ footerSlot }: { footerSlot?: HTMLElement | null }) {
    const { t } = useTheme();
    const { view, setView } = useAdminAgentSettings();
    const searched = useSearchMatches(FORM_KEYS.map(t));
    return view === 'agent' || searched
        ? <AtlasAgentPage footerSlot={footerSlot} onBack={() => setView('list')} />
        : <AgentList onEdit={() => setView('agent')} />;
}

/** The list the section opens on: the main agent as one row. */
export function AtlasAgentRow({ onEdit, extraMeta }: { onEdit: () => void; extraMeta?: string }) {
    const { t } = useTheme();
    const { flags, enabled, agent, loadError } = useAdminAgentSettings();
    if (!flags) return loadError ? null : <LoadingRows />;
    const settings = agent?.settings;
    const name = settings?.name || t('adminAtlasAgent');
    const availability = enabled ? settings?.availability : 'off';
    const meta = agent && [
        agent.model || t('admAgentNoProvider'),
        settings?.max_steps ? t('admAgentStepsMeta').replace('{n}', String(settings.max_steps)) : t('admAgentUnlimited'),
        extraMeta,
    ].filter(Boolean).join(' · ');
    return (
        <Item size="sm" className="px-0">
            <ItemMedia><IconTile tone="solid" size="lg"><Bot aria-hidden="true" /></IconTile></ItemMedia>
            <ItemContent>
                <ItemTitle>{name}</ItemTitle>
                <ItemDescription>{!enabled ? t(flags.agent_chat_enabled ? 'admAgentEnableHint' : 'admAgentChatOff')
                    : settings?.description || t('admAgentRowHint')}</ItemDescription>
                {meta && <ItemDescription className="text-xs">{meta}</ItemDescription>}
            </ItemContent>
            <ItemActions>
                {availability && <Badge tone={availability === 'off' ? 'neutral' : 'success'}>{t(AVAILABILITY[availability])}</Badge>}
                <Button type="button" variant="outline" size="sm" aria-label={t('admAgentEditLabel').replace('{name}', name)}
                    onClick={onEdit}>{t('edit')}</Button>
            </ItemActions>
        </Item>
    );
}

function AgentList({ onEdit }: { onEdit: () => void }) {
    const { t } = useTheme();
    const { loadError, retry } = useAdminAgentSettings();
    return (
        <Stack gap="lg">
            <p className="m-0 text-on-surface-variant">{t('adminAgentsIntro')}</p>
            <PanelSection title={t('adminAtlasAgent')}>
                <AtlasAgentRow onEdit={onEdit} />
                {loadError != null && <Alert tone="error"><AlertDescription>
                    {userErrorMessage(loadError, t, { fallbackKey: 'siteConfigFetchError' })}{' '}
                    <Button type="button" variant="outline" size="sm" onClick={retry}>{t('refresh')}</Button>
                </AlertDescription></Alert>}
            </PanelSection>
        </Stack>
    );
}

/** The Atlas Agent's own page: who gets the agent chat, and the agent's settings. */
export function AtlasAgentPage({ footerSlot, onBack }: { footerSlot?: HTMLElement | null; onBack: () => void }) {
    const { t } = useTheme();
    const id = useId();
    const { canWriteGlobal, flags, setFlags, enabled, agent, draft, loadError, dirty, saving, errors, save, edit, restore, discard, retry } = useAdminAgentSettings();
    const permissionHintId = canWriteGlobal ? undefined : id + '-permission';
    return (
        <Stack gap="lg">
            <SubViewHeader title={agent?.settings.name || t('adminAtlasAgent')} description={t('admAgentRowHint')}
                back={{ trail: [t('adminTabAgents')], labels: { nav: t('breadcrumbNav'), back: t('backTo') }, onClick: onBack }} />
            <form id={id} noValidate onSubmit={save}>
                <Stack>
                    <PanelSection title={t('admAgentChat')}
                        hint={permissionHintId && <span id={permissionHintId}>{t('admAgentSwitchPermission')}</span>}>
                        {flags ? <Stack>
                            <SettingsRow label={t('admAgentGate')} labelId={id + '-gate'}
                                description={<span id={id + '-gate-help'}>{t('admAgentGateHelp')}</span>}
                                control={<Switch checked={flags.agent_chat_enabled} disabled={!canWriteGlobal || saving}
                                    aria-labelledby={id + '-gate'} aria-describedby={[id + '-gate-help', permissionHintId].filter(Boolean).join(' ')}
                                    onCheckedChange={v => setFlags({ ...flags, agent_chat_enabled: v })} />} />
                            <SettingsRow label={t('admAgentApproval')} labelId={id + '-approval'}
                                description={<span id={id + '-approval-help'}>{t('admAgentApprovalHelp')}</span>}
                                control={<Switch checked={flags.agent_chat_allow_chat_approval} disabled={!canWriteGlobal || saving}
                                    aria-labelledby={id + '-approval'} aria-describedby={[id + '-approval-help', permissionHintId].filter(Boolean).join(' ')}
                                    onCheckedChange={v => setFlags({ ...flags, agent_chat_allow_chat_approval: v })} />} />
                        </Stack> : !loadError && <LoadingRows />}
                    </PanelSection>

                    {flags && <PanelSection title={t('adminAtlasAgent')}>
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
                    {loadError != null && <Alert tone="error"><AlertDescription>
                        {userErrorMessage(loadError, t, { fallbackKey: 'siteConfigFetchError' })}
                    </AlertDescription></Alert>}
                </Stack>
                <FooterActions slot={footerSlot}>
                    {loadError != null && <Button type="button" variant="outline" disabled={saving} onClick={retry}>{t('refresh')}</Button>}
                    {agent && <Button type="button" variant="ghost" disabled={saving} onClick={restore}>{t('admAgentRestore')}</Button>}
                    <Button type="button" variant="outline" disabled={saving} onClick={() => { if (dirty) discard(); onBack(); }}>
                        {t(dirty ? 'cancel' : 'done')}
                    </Button>
                    <Button type="submit" form={id} disabled={!dirty || saving}>{t('saveSettings')}</Button>
                </FooterActions>
            </form>
        </Stack>
    );
}
