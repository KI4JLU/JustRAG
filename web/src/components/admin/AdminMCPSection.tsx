import { memo, useId, useState } from 'react';
import {
    Accordion, AccordionContent, AccordionItem, AccordionTrigger, Alert, AlertDescription, Badge, Button,
    Collapsible, CollapsibleContent, CollapsibleTrigger, PanelSection, SettingsRow, Skeleton, Stack, Switch,
} from '@ki4jlu/design-system';
import { useAdminMcpSettings } from '../../contexts/AdminMcpSettingsContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useSearchMatches, useSearchRevealForm } from '../../hooks/useSearchReveal';
import { TextareaFieldRow } from '../form/SettingsFieldRow';
import { FooterActions } from './FooterActions';
import McpServerForm from './McpServerForm';
import { MCP_BUILTIN_LABELS, type McpStatus, type McpTool } from './mcpServers';

function ToolList({ tools }: { tools: McpTool[] }) {
    return (
        <Stack asChild gap="sm">
            <ul>{tools.map(tool => (
                <li key={tool.name}><code>{tool.name}</code>{tool.description && <> — {tool.description}</>}</li>
            ))}</ul>
        </Stack>
    );
}

const RemoteServerList = memo(function RemoteServerList({ status }: { status: McpStatus }) {
    const { t } = useTheme();
    if (!status.servers?.length) return <p>{t('admMcpNoServers')}</p>;
    const specs = new Map(status.server_spec?.map(spec => [spec.name, spec]));
    return (
        <Accordion type="multiple">
            {status.servers.map(server => {
                const spec = specs.get(server.name);
                const auth = Object.keys(spec?.headers ?? {}).length ? 'admMcpWithHeaders' : 'admMcpNone';
                const id = JSON.stringify([server.name, server.url]);
                return (
                    <AccordionItem key={id} value={id}>
                        <AccordionTrigger>
                            <Stack asChild gap="sm" align="start">
                                <span className="min-w-0 text-start">
                                    <strong>{server.name}</strong>
                                    <span className="break-all">{server.url}</span>
                                    <Stack asChild direction="row" gap="sm" wrap>
                                        <span>
                                            {spec && <span>{t(auth)}</span>}
                                            {server.reachable && <span>{t('admMcpCount').replace('{n}', String(server.tools?.length ?? 0))}</span>}
                                            <Badge tone={server.reachable ? 'success' : 'error'}>
                                                {t(server.reachable ? 'admMcpReachable' : 'admMcpUnreachable')}
                                            </Badge>
                                        </span>
                                    </Stack>
                                </span>
                            </Stack>
                        </AccordionTrigger>
                        <AccordionContent>
                            {server.error && <p>{server.error}</p>}
                            {server.reachable && <ToolList tools={server.tools ?? []} />}
                        </AccordionContent>
                    </AccordionItem>
                );
            })}
        </Accordion>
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
    const { saved, changes, configError, status, statusError, checking, saving, draft, setDraft, raw,
        servers, error, edit, editServers, enabled, checkServers, save, openForm, addServer, retry } = useAdminMcpSettings();
    const searchJson = useSearchMatches([t('admMcpServersLabel'), 'mcp_servers']);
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

    if (draft) return <McpServerForm draft={draft} setDraft={setDraft} servers={servers} footerSlot={footerSlot}
        onCancel={() => setDraft(null)} onAdd={addServer} />;

    const builtins = [...(status?.builtins ?? [])].sort((a, b) => a.name.localeCompare(b.name));
    const codeExec = <SettingsRow key="code_exec" label={t('chatCodeExecEnabled')} labelId={codeLabel}
        description={<span id={codeHelp}>{t('chatCodeExecEnabledHelp')}</span>}
        control={<Switch aria-labelledby={codeLabel} aria-describedby={codeHelp} checked={enabled('chat_code_exec_enabled')}
            disabled={saving} onCheckedChange={v => edit('chat_code_exec_enabled', String(v))} />} />;
    const liveNames = new Set(status?.servers?.map(server => server.name));
    const unapplied = servers.filter(server => !liveNames.has(server.name));
    const jsonOpen = showJson || searchJson || Boolean(error);

    return (
        <Stack gap="lg">
            <p>{t('admMcpIntro')}</p>
            <SettingsRow label={t('admMcpUseRegistry')} labelId={registryLabel}
                control={<Switch aria-labelledby={registryLabel} checked={enabled('chat_use_mcp_tools')}
                    disabled={saving} onCheckedChange={v => edit('chat_use_mcp_tools', String(v))} />} />

            <PanelSection title={t('admMcpInternal')} aside={status && t('admMcpCount').replace('{n}', String(builtins.length))}>
                {checking && !status ? <LoadingRows /> : builtins.map(tool => {
                    if (tool.name === 'code_exec') return codeExec;
                    const labelKey = Object.hasOwn(MCP_BUILTIN_LABELS, tool.name) && MCP_BUILTIN_LABELS[tool.name];
                    return <SettingsRow key={tool.name} label={<code>{tool.name}</code>}
                        description={labelKey ? t(labelKey) : tool.description} />;
                })}
                {!builtins.some(tool => tool.name === 'code_exec') && codeExec}
            </PanelSection>

            <PanelSection title={t('admMcpExternal')} hint={t('admMcpLiveHint')}>
                {statusError && <Alert tone="error" live="polite"><AlertDescription>{t('admMcpCheckError')}</AlertDescription></Alert>}
                {checking ? <LoadingRows /> : status && !statusError && <RemoteServerList status={status} />}
                {!checking && !statusError && unapplied.map(server => (
                    <SettingsRow key={server.name + server.url} label={server.name} description={t('admMcpNotChecked')} />
                ))}
                {changes.mcp_servers !== undefined && <p>{t('admMcpPending')}</p>}
            </PanelSection>

            <Collapsible open={jsonOpen} onOpenChange={setShowJson}>
                <CollapsibleTrigger asChild><Button type="button" variant="ghost">{t('admMcpServersLabel')}</Button></CollapsibleTrigger>
                <CollapsibleContent>
                    <TextareaFieldRow width="wide" label={t('admMcpServersLabel')} help={t('admMcpServersHelp')}
                        value={raw} disabled={saving} rows={8} spellCheck={false} error={error && t(error)}
                        onChange={event => editServers(event.target.value)} />
                </CollapsibleContent>
            </Collapsible>
            <FooterActions slot={footerSlot}>
                <Button type="button" variant="outline" disabled={saving || checking} onClick={checkServers}>{t('admMcpCheck')}</Button>
                <Button type="button" variant="outline" disabled={saving || Boolean(error)} onClick={() => openForm(false)}>{t('admMcpAddServer')}</Button>
                <Button type="button" disabled={saving || checking || Boolean(error)} onClick={save}>{t('saveSettings')}</Button>
            </FooterActions>
        </Stack>
    );
}
