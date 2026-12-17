import { memo, useId, useState } from 'react';
import { Check, ChevronRight, CircleAlert, Plus, RefreshCw, Server, Trash2 } from 'lucide-react';
import {
    ActionMenu, Alert, AlertDescription, Badge, Button, Card, Collapsible, CollapsibleContent, CollapsibleTrigger,
    IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle, PanelSection, SettingsRow,
    Skeleton, Stack, Switch,
} from '@ki4jlu/design-system';
import { useAdminMcpSettings } from '../../contexts/AdminMcpSettingsContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useSearchMatches, useSearchRevealForm } from '../../hooks/useSearchReveal';
import { TextareaFieldRow } from '../form/SettingsFieldRow';
import { FooterActions } from './FooterActions';
import McpServerForm from './McpServerForm';
import { MCP_BUILTIN_LABELS, serverKey, type McpServerSpec, type McpServerStatus, type McpTool } from './mcpServers';

type Translate = (key: string) => string;

function toolCount(t: Translate, n: number) {
    return n === 1 ? t('admMcpToolCountOne') : t('admMcpToolCount').replace('{n}', String(n));
}

function ToolList({ tools, describe }: { tools: McpTool[]; describe?: (tool: McpTool) => string | undefined }) {
    return (
        <Stack asChild gap="sm">
            <ul className="m-0 list-none p-0 text-sm">{tools.map(tool => {
                const description = describe ? describe(tool) : tool.description;
                return (
                    <li key={tool.name} className="flex min-w-0 items-baseline gap-2">
                        <Check aria-hidden="true" className="size-3 shrink-0 translate-y-px text-success" />
                        <span className="min-w-0 break-words">
                            <code className="font-semibold">{tool.name}</code>
                            {description && <span className="text-on-surface-variant"> — {description}</span>}
                        </span>
                    </li>
                );
            })}</ul>
        </Stack>
    );
}

/** One remote server: the saved entry, and what the last check found on it. */
const ServerCard = memo(function ServerCard({ spec, live, checking, onRemove, onCheck }: {
    spec: McpServerSpec; live?: McpServerStatus; checking: boolean;
    onRemove: (spec: McpServerSpec) => void; onCheck: () => void;
}) {
    const { t } = useTheme();
    const [open, setOpen] = useState(false);
    const auth = Object.keys(spec.headers ?? {}).length
        ? (Object.keys(spec.headers!).length === 1 && spec.headers!.Authorization ? 'admMcpBearer' : 'admMcpWithHeaders') : 'admMcpNone';
    const tools = live?.tools ?? [];
    return (
        <Card className="overflow-hidden p-0">
            <Collapsible open={open} onOpenChange={setOpen}>
                <Item size="sm">
                    <CollapsibleTrigger asChild>
                        <Button type="button" variant="ghost" size="icon" aria-label={t('admMcpShowTools').replace('{name}', spec.name)}>
                            <ChevronRight aria-hidden="true" className={open ? 'rotate-90 transition-transform' : 'transition-transform'} />
                        </Button>
                    </CollapsibleTrigger>
                    <ItemMedia><IconTile tone="neutral" size="md"><Server aria-hidden="true" /></IconTile></ItemMedia>
                    <ItemContent>
                        <ItemTitle>{spec.name}</ItemTitle>
                        <ItemDescription className="text-xs">
                            <code className="break-all">{spec.url}</code> · {t(auth)}{live?.reachable && <> · {toolCount(t, tools.length)}</>}
                        </ItemDescription>
                    </ItemContent>
                    <ItemActions>
                        {!live ? <Badge>{t('admMcpNotChecked')}</Badge>
                            : <Badge tone={live.reachable ? 'success' : 'error'}>
                                {live.reachable ? <Check aria-hidden="true" /> : <CircleAlert aria-hidden="true" />}
                                {t(live.reachable ? 'admMcpReachable' : 'admMcpUnreachable')}
                            </Badge>}
                        <ActionMenu label={t('admMcpMoreActions').replace('{name}', spec.name)} actions={[
                            { label: t('admMcpRemove'), icon: <Trash2 size={16} aria-hidden="true" />, destructive: true, onSelect: () => onRemove(spec) },
                        ]} />
                    </ItemActions>
                </Item>
                {live && !live.reachable && (
                    <Stack direction="row" gap="sm" align="center" wrap className="border-t border-outline-variant bg-error-container px-4 py-2 text-sm text-on-error-container">
                        <CircleAlert aria-hidden="true" className="size-4 shrink-0" />
                        <span className="min-w-0 flex-1 break-words">{live.error || t('admMcpUnreachable')}</span>
                        <Button type="button" variant="outline" size="sm" disabled={checking} onClick={onCheck}>{t('admMcpRecheck')}</Button>
                    </Stack>
                )}
                <CollapsibleContent>
                    <div className="border-t border-outline-variant px-4 py-3">
                        {live?.reachable && tools.length ? <ToolList tools={tools} />
                            : <small className="text-on-surface-variant">{t(live ? 'admMcpNoTools' : 'admMcpPending')}</small>}
                    </div>
                </CollapsibleContent>
            </Collapsible>
        </Card>
    );
});

function LoadingRows() {
    return <Stack aria-busy="true"><Skeleton className="h-10" /><Skeleton className="h-16" /></Stack>;
}

export default function AdminMCPSection({ footerSlot }: { footerSlot?: HTMLElement | null }) {
    const { t } = useTheme();
    const registryLabel = useId();
    const codeLabel = useId();
    const codeHelp = useId();
    const [showJson, setShowJson] = useState(false);
    const [showBuiltins, setShowBuiltins] = useState(false);
    const { saved, changes, configError, status, statusError, checking, saving, draft, setDraft, raw,
        servers, error, edit, editServers, enabled, checkServers, save, openForm, addServer, removeServer, retry } = useAdminMcpSettings();
    const searchJson = useSearchMatches([t('admMcpServersLabel'), 'mcp_servers']);
    // A search for one of the tools opens the list it is in.
    const searchBuiltins = useSearchMatches([...Object.keys(MCP_BUILTIN_LABELS), ...Object.values(MCP_BUILTIN_LABELS).map(t)]);
    const searchForm = useSearchMatches(['admMcpName', 'admMcpUrl', 'admMcpAuth', 'admMcpAddServer'].map(t));
    const searchBearer = useSearchMatches([t('admMcpBearer'), t('admMcpToken')]);
    const target = saved && !error && !saving && (searchForm || searchBearer) ? (searchBearer ? 'bearer' : 'none') : null;
    useSearchRevealForm(target, draft !== null, draft,
        type => openForm(type === 'bearer'), () => setDraft(null));

    if (!saved) {
        if (!configError) return <LoadingRows />;
        return (
            <Alert tone="error"><AlertDescription>{t('siteConfigFetchError')}</AlertDescription>
                <FooterActions slot={footerSlot}><Button onClick={retry}>{t('refresh')}</Button></FooterActions>
            </Alert>
        );
    }

    const builtins = [...(status?.builtins ?? [])].sort((a, b) => a.name.localeCompare(b.name));
    const live = new Map(status?.servers?.map(server => [serverKey(server), server]));
    const jsonOpen = showJson || searchJson || Boolean(error);

    return (
        <Stack gap="lg">
            <p className="m-0 text-on-surface-variant">{t('admMcpIntro')}</p>
            <SettingsRow label={t('admMcpUseRegistry')} labelId={registryLabel}
                control={<Switch aria-labelledby={registryLabel} checked={enabled('chat_use_mcp_tools')}
                    disabled={saving} onCheckedChange={v => edit('chat_use_mcp_tools', String(v))} />} />

            <PanelSection title={t('admMcpInternal')} hint={t('admMcpInternalHint')}
                aside={status && <Badge>{toolCount(t, builtins.length)}</Badge>}>
                {checking && !status ? <LoadingRows /> : (
                    <Collapsible open={showBuiltins || searchBuiltins} onOpenChange={setShowBuiltins}>
                        <CollapsibleTrigger asChild>
                            <Button type="button" variant="ghost" size="sm">
                                <ChevronRight aria-hidden="true" className={showBuiltins || searchBuiltins ? 'rotate-90 transition-transform' : 'transition-transform'} />
                                {t('admMcpShowInternal')}
                            </Button>
                        </CollapsibleTrigger>
                        <CollapsibleContent>
                            <ToolList tools={builtins} describe={tool => {
                                const key = Object.hasOwn(MCP_BUILTIN_LABELS, tool.name) && MCP_BUILTIN_LABELS[tool.name];
                                return key ? t(key) : tool.description;
                            }} />
                        </CollapsibleContent>
                    </Collapsible>
                )}
                <SettingsRow label={t('chatCodeExecEnabled')} labelId={codeLabel}
                    description={<span id={codeHelp}>{t('chatCodeExecEnabledHelp')}</span>}
                    control={<Switch aria-labelledby={codeLabel} aria-describedby={codeHelp} checked={enabled('chat_code_exec_enabled')}
                        disabled={saving} onCheckedChange={v => edit('chat_code_exec_enabled', String(v))} />} />
            </PanelSection>

            <PanelSection title={t('admMcpExternal')} hint={t('admMcpExternalHint')}
                aside={<Stack direction="row" gap="sm">
                    <Button type="button" variant="outline" size="sm" disabled={saving || checking} onClick={checkServers}>
                        <RefreshCw aria-hidden="true" />{t('admMcpCheck')}
                    </Button>
                    {!draft && <Button type="button" size="sm" disabled={saving || Boolean(error)} onClick={() => openForm(false)}>
                        <Plus aria-hidden="true" />{t('admMcpAddServer')}
                    </Button>}
                </Stack>}>
                <Stack gap="sm">
                    {draft && <McpServerForm draft={draft} setDraft={setDraft} servers={servers}
                        onCancel={() => setDraft(null)} onAdd={addServer} />}
                    {statusError && <Alert tone="error" live="polite"><AlertDescription>{t('admMcpCheckError')}</AlertDescription></Alert>}
                    {checking && !status ? <LoadingRows /> : servers.map(spec => (
                        <ServerCard key={serverKey(spec)} spec={spec} live={statusError ? undefined : live.get(serverKey(spec))}
                            checking={checking || saving} onRemove={removeServer} onCheck={checkServers} />
                    ))}
                    {!servers.length && !draft && !error && <p className="m-0 text-sm text-on-surface-variant">{t('admMcpNoServers')}</p>}
                    {changes.mcp_servers !== undefined && <small className="text-on-surface-variant">{t('admMcpPending')}</small>}
                </Stack>
            </PanelSection>

            <Collapsible open={jsonOpen} onOpenChange={setShowJson}>
                <Stack direction="row" gap="sm" align="center" wrap className="text-sm text-on-surface-variant">
                    <span>{t('admMcpAsText')}</span>
                    <CollapsibleTrigger asChild><Button type="button" variant="link" size="sm">{t('admMcpEditJson')}</Button></CollapsibleTrigger>
                    <span>(<code>mcp_servers</code>)</span>
                </Stack>
                <CollapsibleContent>
                    <TextareaFieldRow width="wide" label={t('admMcpServersLabel')} help={t('admMcpServersHelp')}
                        value={raw} disabled={saving} rows={8} spellCheck={false} error={error && t(error)}
                        onChange={event => editServers(event.target.value)} />
                </CollapsibleContent>
            </Collapsible>
            <FooterActions slot={footerSlot}>
                <Button type="button" disabled={saving || checking || Boolean(error)} onClick={save}>{t('saveSettings')}</Button>
            </FooterActions>
        </Stack>
    );
}
