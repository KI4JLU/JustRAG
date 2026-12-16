import { memo, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { Bot, FileText, Sparkles } from 'lucide-react';
import {
    Alert, Badge, Button, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle, PanelSection, SettingsRow,
    Stack, Switch, SwitchRow, Tabs, TabsContent, TabsList, TabsTrigger,
} from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { connectorKey, usePluginRowCount, type ConnectorEdit, type PluginSnapshot, type ConnectorSetting } from '../../../hooks/useAgentPlugins';
import { FieldRow, SelectFieldRow } from '../../form/SettingsFieldRow';

type SnapshotAgent = NonNullable<PluginSnapshot['agents']>[number] & { tools?: string[] | null };
interface PluginFile { path: string; body: string }

/** Every text file of a revision, in the order of the repository's layout. */
function snapshotFiles(snapshot: PluginSnapshot): PluginFile[] {
    const files: PluginFile[] = [];
    for (const agent of snapshot.agents ?? []) files.push({ path: agent.path, body: agent.body });
    for (const skill of snapshot.skills ?? []) {
        const base = 'skills/' + skill.name + '/';
        // The whole file, frontmatter included: the agent can read all of it.
        files.push({ path: base + 'SKILL.md', body: skill.definition ?? skill.body });
        for (const [path, body] of Object.entries(skill.files ?? {})) files.push({ path: base + path, body });
    }
    if (Object.keys(snapshot.connectors ?? {}).length) {
        files.push({ path: '.mcp.json', body: JSON.stringify({ mcpServers: snapshot.connectors }, null, 2) });
    }
    if (snapshot.instruction) files.push({ path: 'AGENTS.md', body: snapshot.instruction });
    if (snapshot.manifest.name) files.push({ path: 'plugin.json', body: JSON.stringify(snapshot.manifest, null, 2) });
    return files;
}

/** One file under its folder: the folder is named once, above its first file. */
const FileButton = memo(function FileButton({ file, folder, selected, onSelect }: {
    file: PluginFile; folder: string | null; selected: boolean; onSelect: (path: string) => void;
}) {
    const name = file.path.slice(file.path.lastIndexOf('/') + 1);
    return <li>
        {folder && <div className="px-2 pt-2 pb-1 font-mono text-xs break-all text-on-surface-variant">{folder}/</div>}
        <Button type="button" variant={selected ? 'secondary' : 'ghost'} size="sm" aria-current={selected ? 'true' : undefined}
            aria-label={file.path} className="w-full justify-start" onClick={() => onSelect(file.path)}>
            <FileText aria-hidden="true" />
            <span className="min-w-0 truncate font-mono text-xs">{name}</span>
        </Button>
    </li>;
});

/** The revision's files: the list on the left, the picked file on the right. */
function FileBrowser({ snapshot }: { snapshot: PluginSnapshot }) {
    const { t } = useTheme();
    const files = useMemo(() => snapshotFiles(snapshot), [snapshot]);
    const count = usePluginRowCount(files.length);
    const [picked, setPicked] = useState<string>();
    const file = files.find(item => item.path === picked) ?? files[0];
    const hasScripts = snapshot.skills?.some(skill => Object.keys(skill.files ?? {}).length > 0);
    if (!file) return <p className="m-0 text-sm text-on-surface-variant">{t('pluginNoSkills')}</p>;
    return <Stack gap="sm">
        {hasScripts && <small className="text-on-surface-variant">{t('pluginScriptNote')}</small>}
        <div className="flex flex-col gap-4 md:flex-row">
            <nav aria-label={t('pluginFiles')} className="md:w-64 md:shrink-0">
                <ul className="m-0 flex list-none flex-col gap-0.5 p-0">
                    {files.slice(0, count).map((item, index) => {
                        const folder = item.path.slice(0, Math.max(0, item.path.lastIndexOf('/')));
                        const previous = index > 0 ? files[index - 1].path : '';
                        const shown = folder && folder !== previous.slice(0, Math.max(0, previous.lastIndexOf('/'))) ? folder : null;
                        return <FileButton key={item.path} file={item} folder={shown} selected={item.path === file.path} onSelect={setPicked} />;
                    })}
                </ul>
            </nav>
            <div className="min-w-0 flex-1 overflow-hidden rounded-xl border border-outline-variant">
                <div className="border-b border-outline-variant bg-surface-container px-3 py-2 font-mono text-xs break-all">/{file.path}</div>
                <pre className="m-0 max-h-[28rem] overflow-auto whitespace-pre-wrap break-words p-3 text-xs">{file.body}</pre>
            </div>
        </div>
    </Stack>;
}

// What a subagent without a tools list gets: its own plugin's skills (agentplugin.DefaultSubagentTools).
const DEFAULT_SUBAGENT_TOOLS = ['load_skill', 'Read', 'Glob', 'Grep'].sort().join(', ');

function toolList(agent: SnapshotAgent, t: (key: string) => string) {
    if (agent.tools == null) return `${DEFAULT_SUBAGENT_TOOLS} (${t('standard')})`;
    return [...new Set(agent.tools)].sort().join(', ') || t('admAgentNoTools');
}

const ROW = 'rounded-none border-transparent border-b-outline-variant px-0';

function AgentRow({ agent, other, otherLabel }: { agent: SnapshotAgent; other?: SnapshotAgent; otherLabel: string }) {
    const { t } = useTheme();
    const tools = toolList(agent, t);
    const otherTools = other && toolList(other, t);
    return <Item size="sm" role="listitem" className={ROW}>
        <ItemMedia><IconTile tone="neutral" size="md"><Bot aria-hidden="true" /></IconTile></ItemMedia>
        <ItemContent>
            <ItemTitle className="break-all">{agent.name}</ItemTitle>
            {agent.description && <ItemDescription>{agent.description}</ItemDescription>}
            <ItemDescription className="text-xs">{t('admAgentTools')}: {tools}
                {otherTools && otherTools !== tools && <> · {otherLabel}: {otherTools}</>}</ItemDescription>
        </ItemContent>
        <ItemActions><Badge>{agent.max_steps ? t('pluginMaxSteps').replace('{n}', String(agent.max_steps)) : t('admAgentUnlimited')}</Badge></ItemActions>
    </Item>;
}

function SkillRow({ skill }: { skill: NonNullable<PluginSnapshot['skills']>[number] }) {
    const { t } = useTheme();
    return <Item size="sm" role="listitem" className={ROW}>
        <ItemMedia><IconTile tone="neutral" size="md"><Sparkles aria-hidden="true" /></IconTile></ItemMedia>
        <ItemContent>
            <ItemTitle className="break-all font-mono text-sm">{skill.name}</ItemTitle>
            {skill.description && <ItemDescription className="line-clamp-none">{skill.description}</ItemDescription>}
        </ItemContent>
        {Object.keys(skill.files ?? {}).length > 0 && <ItemActions><Badge>{t('pluginWithScript')}</Badge></ItemActions>}
    </Item>;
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

export function PluginSnapshotView({ overview, snapshot, otherSnapshot, otherLabel, settings, edits, onChange, disabled, credentialFormRef, onTokenChange, onSave }: {
    overview: ReactNode;
    snapshot: PluginSnapshot | null; otherSnapshot: PluginSnapshot | null; otherLabel: string;
    settings: Map<string, ConnectorSetting>; edits: Record<string, ConnectorEdit>;
    onChange: (saved: ConnectorSetting, edit: ConnectorEdit) => void; disabled: boolean;
    credentialFormRef: (node: HTMLFormElement | null) => void; onTokenChange: () => void; onSave: () => void;
}) {
    const { t } = useTheme();
    const connectors = Object.entries(snapshot?.connectors ?? {});
    const fileCount = useMemo(() => snapshot ? snapshotFiles(snapshot).length : 0, [snapshot]);
    const tab = (label: string, n: number) => <>{label}<span className="text-on-surface-variant"> · {n}</span></>;
    const [shown, setShown] = useState('overview');
    return <Tabs value={shown} onValueChange={setShown}>
        <TabsList aria-label={t('pluginContent')} className="overflow-x-auto overflow-y-hidden">
            <TabsTrigger value="overview">{t('pluginOverview')}</TabsTrigger>
            {snapshot && <>
                <TabsTrigger value="content">{tab(t('pluginContent'), fileCount)}</TabsTrigger>
                <TabsTrigger value="agents">{tab(t('pluginAgents'), snapshot.agents?.length ?? 0)}</TabsTrigger>
                <TabsTrigger value="skills">{tab(t('pluginSkills'), snapshot.skills?.length ?? 0)}</TabsTrigger>
                <TabsTrigger value="connectors">{tab(t('pluginConnectors'), connectors.length)}</TabsTrigger>
            </>}
        </TabsList>
        {/* The overview keeps its typed, unsaved fields while another tab is shown. */}
        <TabsContent value="overview" forceMount hidden={shown !== 'overview'}>{overview}</TabsContent>
        {snapshot && <>
            <TabsContent value="content">
                <Stack>
                    {!!snapshot.warnings?.length && <Alert tone="warning"><strong>{t('pluginWarnings')}</strong>
                        <ul>{snapshot.warnings.map((w, index) => <li key={index}>{w === 'agent_plugin_invalid_snapshot' ? t('pluginInvalid') : w}</li>)}</ul></Alert>}
                    <FileBrowser snapshot={snapshot} />
                </Stack>
            </TabsContent>
            <TabsContent value="agents">
                {snapshot.agents?.length ? <Stack gap="sm">
                    <div role="list">{snapshot.agents.map(agent => <AgentRow key={agent.name} agent={agent}
                        other={otherSnapshot?.agents?.find(other => other.name === agent.name)} otherLabel={otherLabel} />)}</div>
                    <small className="text-on-surface-variant">{t('pluginAgentsHint')}</small>
                </Stack> : <p className="m-0 text-sm text-on-surface-variant">{t('pluginNoAgents')}</p>}
            </TabsContent>
            <TabsContent value="skills">
                {snapshot.skills?.length ? <Stack gap="sm">
                    <p className="m-0 text-sm text-on-surface-variant">{t('pluginSkillsHint')}</p>
                    <div role="list">{snapshot.skills.map(skill => <SkillRow key={skill.name} skill={skill} />)}</div>
                </Stack> : <p className="m-0 text-sm text-on-surface-variant">{t('pluginNoSkills')}</p>}
            </TabsContent>
            <TabsContent value="connectors">
                {connectors.length ? <Stack>
                    <p className="m-0 text-sm text-on-surface-variant">{t('pluginConnectorsHint')}</p>
                    <form method="post" ref={credentialFormRef} onSubmit={event => { event.preventDefault(); onSave(); }}>
                        {connectors.map(([name, { url }]) => {
                            const key = connectorKey(name, url);
                            const saved = settings.get(key) ?? { name, url, enabled: false, policy: 'always_ask', has_secret: false };
                            return <ConnectorEditor key={key} saved={saved} value={edits[key] ?? saved} disabled={disabled}
                                onTokenChange={onTokenChange} onChange={edit => onChange(saved, edit)} />;
                        })}
                    </form>
                </Stack> : <p className="m-0 text-sm text-on-surface-variant">{t('pluginNoConnectors')}</p>}
            </TabsContent>
        </>}
    </Tabs>;
}
