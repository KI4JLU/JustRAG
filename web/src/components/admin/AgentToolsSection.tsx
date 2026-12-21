import { useId } from 'react';
import { PanelSection, SettingsRow } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAdminAgentSettings } from '../../contexts/AdminAgentSettingsContext';
import { Choice } from '../form/Choice';
import { FieldRow, SelectFieldRow, TextareaFieldRow } from '../form/SettingsFieldRow';
import { TOOL_GROUPS as GROUPS, TOOL_LABELS, TOOL_LEVELS, type DomainMode, type ToolLevel, type ToolStatus } from './agentSettings';

const LEVEL_LABELS: Record<ToolLevel, string> = {
    allow: 'admAgentLevelAllow', ask_chat: 'admAgentLevelAskChat', ask: 'admAgentLevelAsk', block: 'admAgentLevelBlock',
};
const STATUS_LABELS: Record<NonNullable<ToolStatus['reason'] | ToolStatus['condition']>, string> = {
    blocked: 'admAgentToolBlocked', web_search_disabled: 'admAgentToolWebOff', web_search_not_configured: 'admAgentToolWebUnconfigured',
    sandbox_unavailable: 'admAgentToolSandbox', not_available: 'admAgentToolNotWired', web_options_invalid: 'admAgentToolWebInvalid',
    needs_topic: 'admAgentToolNeedsTopic', needs_session_memory: 'admAgentToolNeedsMemory', needs_skills: 'admAgentToolNeedsSkills',
};
/** The status line of a tool: why the model cannot get it, or what a chat needs for it. */
function statusText(status: ToolStatus | undefined, level: ToolLevel, saved: ToolLevel | undefined, t: (key: string) => string) {
    // A level changed in the form, not yet saved: the server's status describes the saved level.
    if (level === 'block') return t('admAgentToolBlocked');
    if (!status || (saved === 'block' && status.reason === 'blocked')) return undefined;
    const key = status.available ? status.condition : status.reason;
    return key && t(STATUS_LABELS[key]);
}

/**
 * The Atlas Agent's tools, grouped like a connector's permissions: per tool
 * one of four levels, with a group control that sets every row of its group.
 * Only tools the server reports are listed, each with the reason it cannot
 * run on this deployment.
 */
export function AgentToolsSection() {
    const { t } = useTheme();
    const id = useId();
    const { agent, draft, saving, setToolLevels } = useAdminAgentSettings();
    if (!agent?.tool_status || !draft) return null;
    const options = TOOL_LEVELS.map(level => [level, t(LEVEL_LABELS[level])] as const);
    const groups = GROUPS.map(([group, titleKey]) => [titleKey, agent.tool_status!.filter(s => s.group === group)] as const)
        .filter(([, rows]) => rows.length > 0);
    return <>{groups.map(([titleKey, rows], index) => {
        const levelOf = (s: ToolStatus) => draft.tools[s.name] ?? s.level;
        const takes = (s: ToolStatus, level: ToolLevel) => !s.levels || s.levels.includes(level);
        // A tool that cannot take a level keeps its own and does not make the group read "mixed".
        const groupLevel = TOOL_LEVELS.find(level => rows.some(s => levelOf(s) === level) && rows.every(s => levelOf(s) === level || !takes(s, level))) ?? '';
        return (
            <PanelSection key={titleKey} title={t(titleKey)} hint={index === 0 ? t('admAgentToolsHelp') : undefined} aside={
                <Choice<ToolLevel | ''> label={t('admAgentToolsGroupLabel').replace('{group}', t(titleKey))} value={groupLevel}
                    placeholder={t('admAgentLevelMixed')} options={options} disabled={saving}
                    onChange={level => { if (level) setToolLevels(rows.filter(s => takes(s, level)).map(s => s.name), level); }} />
            }>
                {rows.map(status => {
                    const level = draft.tools[status.name] ?? status.level;
                    const labelId = `${id}-${status.name}`;
                    const label = TOOL_LABELS[status.name] ? t(TOOL_LABELS[status.name]) : status.name;
                    return (
                        <SettingsRow key={status.name} labelId={labelId} label={label}
                            description={statusText(status, level, agent.settings.tools?.[status.name], t)}
                            control={<Choice id={labelId} value={level} options={options.filter(([option]) => takes(status, option))} disabled={saving}
                                onChange={next => setToolLevels([status.name], next)} />} />
                    );
                })}
            </PanelSection>
        );
    })}</>;
}

/** Caps, domain lists and location of web_search and web_fetch. */
export function AgentWebSection() {
    const { t } = useTheme();
    const { agent, draft, saving, errors, editWeb } = useAdminAgentSettings();
    const web = draft?.web;
    if (!web) return null;
    return (
        <PanelSection title={t('admAgentWeb')} hint={agent?.web_invalid ? t('admAgentWebInvalid') : t('admAgentWebHelp')}>
            <FieldRow label={t('admAgentSearchUses')} name="search_max_uses" inputMode="numeric" width="narrow"
                help={t('admAgentUsesHelp')} value={web.search_max_uses} disabled={saving} error={errors.search_max_uses}
                onChange={e => editWeb('search_max_uses', e.target.value)} />
            <FieldRow label={t('admAgentFetchUses')} name="fetch_max_uses" inputMode="numeric" width="narrow"
                value={web.fetch_max_uses} disabled={saving} error={errors.fetch_max_uses}
                onChange={e => editWeb('fetch_max_uses', e.target.value)} />
            <SelectFieldRow label={t('admAgentDomainMode')} value={web.domain_mode} disabled={saving}
                options={[
                    { value: 'none', label: t('admAgentDomainsAll') }, { value: 'allow', label: t('admAgentDomainsOnly') },
                    { value: 'block', label: t('admAgentDomainsExcept') },
                ]} onValueChange={v => editWeb('domain_mode', v as DomainMode)} />
            {web.domain_mode !== 'none' && <TextareaFieldRow label={t('admAgentDomains')} name="domains" rows={3}
                help={t('admAgentDomainsHelp')} value={web.domains} disabled={saving} error={errors.domains}
                onChange={e => editWeb('domains', e.target.value)} />}
            <FieldRow label={t('admAgentCity')} name="city" value={web.city} disabled={saving} help={t('admAgentLocationHelp')} error={errors.city}
                onChange={e => editWeb('city', e.target.value)} />
            <FieldRow label={t('admAgentRegion')} name="region" value={web.region} disabled={saving} error={errors.region}
                onChange={e => editWeb('region', e.target.value)} />
            <FieldRow label={t('admAgentCountry')} name="country" width="narrow" maxLength={2} placeholder="DE"
                value={web.country} disabled={saving} error={errors.country} help={t('admAgentCountryHelp')}
                onChange={e => editWeb('country', e.target.value)} />
        </PanelSection>
    );
}
