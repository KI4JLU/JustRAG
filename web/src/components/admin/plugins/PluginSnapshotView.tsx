import { memo, useId, useRef, useState } from 'react';
import { Alert, Button, PanelSection, SettingsRow, Stack, Switch, SwitchRow, Tabs, TabsContent, TabsList, TabsTrigger } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { connectorKey, usePluginRowCount, type ConnectorEdit, type PluginSnapshot, type ConnectorSetting } from '../../../hooks/useAgentPlugins';
import { FieldRow, SelectFieldRow } from '../../form/SettingsFieldRow';

const TextFile = memo(function TextFile({ path, body }: { path: string; body: string }) {
    const [expanded, setExpanded] = useState(false);
    const id = useId();
    return <Stack gap="sm" align="start">
        <Button variant="link" aria-expanded={expanded} aria-controls={expanded ? id : undefined}
            onClick={() => setExpanded(!expanded)}><span className="whitespace-normal break-all text-start">{path}</span></Button>
        {expanded && <pre id={id} className="whitespace-pre-wrap break-all">{body}</pre>}
    </Stack>;
});

function SkillFiles({ skill }: { skill: NonNullable<PluginSnapshot['skills']>[number] }) {
    const { t } = useTheme();
    const files = Object.entries(skill.files ?? {});
    const count = usePluginRowCount(files.length);
    const base = 'skills/' + skill.name + '/';
    return <PanelSection title={skill.name} hint={skill.description}>
        <TextFile path={base + 'SKILL.md'} body={skill.body} />
        {files.length > 0 && <p>{t('pluginScriptNote')}</p>}
        {files.slice(0, count).map(([path, body]) => <TextFile key={path} path={base + path} body={body} />)}
    </PanelSection>;
}

type SnapshotAgent = NonNullable<PluginSnapshot['agents']>[number] & { tools?: string[] | null };

function toolList(agent: SnapshotAgent, t: (key: string) => string) {
    if (agent.tools == null) return `load_skill (${t('standard')})`;
    return [...new Set(agent.tools)].sort().join(', ') || t('admAgentNoTools');
}

function AgentReview({ agent, other, otherLabel }: { agent: SnapshotAgent; other?: SnapshotAgent; otherLabel: string }) {
    const { t } = useTheme();
    const tools = toolList(agent, t);
    const otherTools = other && toolList(other, t);
    return <PanelSection title={agent.name} hint={agent.description}>
        <SettingsRow label={t('admAgentSteps')}>{agent.max_steps ?? t('admAgentUnlimited')}</SettingsRow>
        <SettingsRow label={t('admAgentTools')} description={otherTools && otherTools !== tools && `${otherLabel} · ${otherTools}`}>
            {tools}
        </SettingsRow>
        <TextFile path={agent.path} body={agent.body} />
    </PanelSection>;
}

function ConnectorEditor({ saved, value, disabled, onChange, onTokenChange }: {
    saved: ConnectorSetting; value: ConnectorEdit; disabled: boolean; onChange: (edit: ConnectorEdit) => void; onTokenChange: () => void;
}) {
    const { t } = useTheme();
    const id = useId();
    const tokenField = useRef<HTMLInputElement>(null);
    const clear = value.bearer_token === '';
    return <PanelSection title={saved.name} hint={<span className="break-all">{saved.url}</span>}>
        <SettingsRow label={t('enabled')} labelId={id} control={<Switch aria-labelledby={id} checked={value.enabled}
            disabled={disabled} onCheckedChange={enabled => onChange({ ...value, enabled })} />} />
        <SelectFieldRow stacked label={t('pluginPolicy')} value={value.policy} disabled={disabled}
            options={[{ value: 'always_ask', label: t('pluginAsk') }, { value: 'always_allow', label: t('pluginAllow') }]}
            onValueChange={policy => onChange({ ...value, policy: policy as ConnectorEdit['policy'] })} />
        <FieldRow type="password" autoComplete="new-password" label={t('pluginToken')} disabled={disabled || clear}
            help={saved.has_secret && t('pluginStored')} name={connectorKey(saved.name, saved.url)} ref={tokenField}
            onChange={onTokenChange} />
        {saved.has_secret && <SwitchRow label={t('pluginClear')} disabled={disabled} checked={clear}
            onCheckedChange={remove => {
                if (tokenField.current) tokenField.current.value = '';
                onTokenChange();
                onChange({ ...value, bearer_token: remove ? '' : undefined });
            }} />}
    </PanelSection>;
}

export function PluginSnapshotView({ snapshot, otherSnapshot, otherLabel, settings, edits, onChange, disabled, credentialFormRef, onTokenChange, onSave }: {
    snapshot: PluginSnapshot; otherSnapshot: PluginSnapshot | null; otherLabel: string;
    settings: Map<string, ConnectorSetting>; edits: Record<string, ConnectorEdit>;
    onChange: (saved: ConnectorSetting, edit: ConnectorEdit) => void; disabled: boolean;
    credentialFormRef: (node: HTMLFormElement | null) => void; onTokenChange: () => void; onSave: () => void;
}) {
    const { t } = useTheme();
    const connectors = Object.entries(snapshot.connectors ?? {});
    return <Stack className="break-words">
        {!!snapshot.warnings?.length && <Alert tone="warning"><strong>{t('pluginWarnings')}</strong>
            <ul>{snapshot.warnings.map((w, index) => <li key={index}>{w === 'agent_plugin_invalid_snapshot' ? t('pluginInvalid') : w}</li>)}</ul></Alert>}
        <Tabs defaultValue="agents">
            <TabsList aria-label={t('pluginContent')} className="overflow-x-auto overflow-y-hidden">
                <TabsTrigger value="agents">{t('pluginAgents')}</TabsTrigger>
                <TabsTrigger value="skills">{t('pluginSkills')}</TabsTrigger>
                <TabsTrigger value="connectors">{t('pluginConnectors')}</TabsTrigger>
                <TabsTrigger value="content">{t('pluginContent')}</TabsTrigger>
            </TabsList>
            <TabsContent value="agents">
                {snapshot.agents?.length ? snapshot.agents.map(agent => <AgentReview key={agent.name} agent={agent}
                    other={otherSnapshot?.agents?.find(other => other.name === agent.name)} otherLabel={otherLabel} />) : <p>{t('pluginNoAgents')}</p>}
            </TabsContent>
            <TabsContent value="skills">
                {snapshot.skills?.length ? snapshot.skills.map(skill => <SkillFiles key={skill.name} skill={skill} />) : <p>{t('pluginNoSkills')}</p>}
            </TabsContent>
            <TabsContent value="connectors">
                {connectors.length ? <form method="post" ref={credentialFormRef} onSubmit={event => { event.preventDefault(); onSave(); }}>
                    {connectors.map(([name, { url }]) => {
                        const key = connectorKey(name, url);
                        const saved = settings.get(key) ?? { name, url, enabled: false, policy: 'always_ask', has_secret: false };
                        return <ConnectorEditor key={key} saved={saved} value={edits[key] ?? saved} disabled={disabled}
                            onTokenChange={onTokenChange} onChange={edit => onChange(saved, edit)} />;
                    })}
                </form> : <p>{t('pluginNoConnectors')}</p>}
            </TabsContent>
            <TabsContent value="content">
                <Stack>
                    {snapshot.manifest.name && <SettingsRow label="Manifest" description={snapshot.manifest.description}>
                        {[snapshot.manifest.name, snapshot.manifest.version].filter(Boolean).join(' · ')}
                    </SettingsRow>}
                    {snapshot.instruction && <TextFile path="AGENTS.md" body={snapshot.instruction} />}
                    {snapshot.agents?.map(agent => <span key={agent.path}>{agent.path}</span>)}
                    {snapshot.skills?.map(skill => <SkillPaths key={skill.name} skill={skill} />)}
                    {connectors.length > 0 && <span>.mcp.json</span>}
                </Stack>
            </TabsContent>
        </Tabs>
    </Stack>;
}

const SkillPaths = memo(function SkillPaths({ skill }: { skill: NonNullable<PluginSnapshot['skills']>[number] }) {
    const base = 'skills/' + skill.name + '/';
    return <ul className="break-all">{['SKILL.md', ...Object.keys(skill.files ?? {})].map(path => <li key={path}>{base + path}</li>)}</ul>;
});
