import { memo, useEffect, useId, useMemo, useRef, useState } from 'react';
import axios from 'axios';
import {
    Accordion, AccordionContent, AccordionItem, AccordionTrigger, Alert, AlertDescription, Badge, Button,
    Collapsible, CollapsibleContent, CollapsibleTrigger, PanelSection, SettingsRow, Skeleton, Stack, Switch,
} from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useSearchMatches, useSearchRevealForm } from '../../hooks/useSearchReveal';
import { userErrorMessage } from '../../utils/userErrors';
import { TextareaFieldRow } from '../form/SettingsFieldRow';
import { FooterActions } from './FooterActions';
import McpServerForm, { type McpServerDraft } from './McpServerForm';
import { MCP_BUILTIN_LABELS, MCP_HEADER_MASK, parseServers, serverKey, type McpStatus, type McpTool } from './mcpServers';

const configUrl = API_BASE_URL + '/api/site-config';
const mcpUrl = API_BASE_URL + '/api/admin/mcp';
const emptyDraft: McpServerDraft = { name: '', url: '', bearer: false, token: '' };
type Config = Record<string, string>;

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
    const toast = useToast();
    const registryLabel = useId();
    const codeLabel = useId();
    const codeHelp = useId();
    const [saved, setSaved] = useState<Config | null>(null);
    const [changes, setChanges] = useState<Config>({});
    const [configError, setConfigError] = useState(false);
    const [attempt, setAttempt] = useState(0);
    const [status, setStatus] = useState<McpStatus | null>(null);
    const [statusError, setStatusError] = useState(false);
    const [checking, setChecking] = useState(true);
    const [saving, setSaving] = useState(false);
    const pendingTokens = useRef(new Map<string, string>());
    const [showJson, setShowJson] = useState(false);
    const [draft, setDraft] = useState<McpServerDraft | null>(null);

    useEffect(() => {
        const abort = new AbortController();
        const options = { signal: abort.signal };
        axios.get<Config>(configUrl, options).then(res => {
            if (!abort.signal.aborted) setSaved(res.data);
        }).catch(() => { if (!abort.signal.aborted) setConfigError(true); });
        axios.get<McpStatus>(mcpUrl + '/status', options).then(res => {
            if (!abort.signal.aborted) setStatus(res.data);
        }).catch(() => { if (!abort.signal.aborted) setStatusError(true); })
            .finally(() => { if (!abort.signal.aborted) setChecking(false); });
        return () => abort.abort();
    }, [attempt]);

    const config = { ...saved, ...changes };
    const raw = config.mcp_servers ?? '[]';
    const { servers, error } = useMemo(() => parseServers(raw), [raw]);
    const searchJson = useSearchMatches([t('admMcpServersLabel'), 'mcp_servers']);
    const searchForm = useSearchMatches(['admMcpName', 'admMcpUrl', 'admMcpAuth', 'admMcpAddServer'].map(t));
    const searchBearer = useSearchMatches([t('admMcpBearer'), t('admMcpToken')]);
    const target = saved && !error && !saving && (searchForm || searchBearer) ? (searchBearer ? 'bearer' : 'none') : null;
    useSearchRevealForm(target, draft !== null, draft,
        type => setDraft({ ...emptyDraft, bearer: type === 'bearer' }), () => setDraft(null));

    const edit = (key: string, value: string) => setChanges(prev => ({ ...prev, [key]: value }));
    function editServers(value: string) {
        // Forget removed or replaced credentials once the hand-edited JSON is valid.
        const parsed = parseServers(value);
        if (!parsed.error && pendingTokens.current.size) {
            const masked = new Set(parsed.servers.filter(s => s.headers?.Authorization === MCP_HEADER_MASK).map(serverKey));
            for (const key of pendingTokens.current.keys()) {
                if (!masked.has(key)) pendingTokens.current.delete(key);
            }
        }
        edit('mcp_servers', value);
    }
    const enabled = (key: string) => config[key] === 'true' || config[key] === '1';

    // Reload reads the saved specs and probes their tools. A request body cannot test a draft server.
    async function checkServers() {
        setChecking(true);
        setStatusError(false);
        try {
            const res = await axios.post<McpStatus>(mcpUrl + '/reload');
            setStatus(res.data);
        } catch {
            setStatusError(true);
        } finally {
            setChecking(false);
        }
    }

    async function save() {
        if (!saved || error || saving) return;
        const patch = Object.fromEntries(Object.entries(changes).filter(([key, value]) => value !== saved[key]));
        if ('mcp_servers' in patch) {
            if (pendingTokens.current.size) {
                patch.mcp_servers = JSON.stringify(servers.map(server => {
                    const token = pendingTokens.current.get(serverKey(server));
                    if (!token || server.headers?.Authorization !== MCP_HEADER_MASK) return server;
                    return { ...server, headers: { ...server.headers, Authorization: 'Bearer ' + token } };
                }), null, 2);
            } else if (!patch.mcp_servers.trim()) {
                patch.mcp_servers = '[]';
            }
        }
        setSaving(true);
        try {
            if (Object.keys(patch).length) {
                const res = await axios.post<Config>(configUrl, { configs: patch });
                // The response contains the persisted keys with credential headers masked.
                setSaved(prev => ({ ...prev, ...res.data }));
                pendingTokens.current.clear();
                setChanges({});
            }
            toast.success(t('settingsSaved'));
            if ('mcp_servers' in patch) await checkServers();
        } catch (e) {
            toast.error(userErrorMessage(e, t, { fallbackKey: 'settingsSaveError' }));
        } finally {
            setSaving(false);
        }
    }

    if (!saved) {
        if (!configError) return <LoadingRows />;
        return (
            <Alert tone="error"><AlertDescription>{t('siteConfigFetchError')}</AlertDescription>
                <FooterActions slot={footerSlot}><Button onClick={() => {
                    setConfigError(false);
                    setStatusError(false);
                    setChecking(true);
                    setAttempt(n => n + 1);
                }}>{t('refresh')}</Button></FooterActions>
            </Alert>
        );
    }

    if (draft) return <McpServerForm draft={draft} setDraft={setDraft} servers={servers} footerSlot={footerSlot}
        onCancel={() => setDraft(null)} onAdd={(server, token) => {
            if (token) pendingTokens.current.set(serverKey(server), token);
            edit('mcp_servers', JSON.stringify([...servers, server], null, 2));
            setDraft(null);
        }} />;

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
                {changes.mcp_servers !== undefined && changes.mcp_servers !== saved.mcp_servers && <p>{t('admMcpPending')}</p>}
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
                <Button type="button" variant="outline" disabled={saving || Boolean(error)} onClick={() => setDraft(emptyDraft)}>{t('admMcpAddServer')}</Button>
                <Button type="button" disabled={saving || checking || Boolean(error)} onClick={save}>{t('saveSettings')}</Button>
            </FooterActions>
        </Stack>
    );
}
