import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';
import { useTheme } from './ThemeContext';
import { useToast } from './ToastContext';
import type { AgentEditState } from './AdminAgentSettingsContext';
import type { McpServerDraft } from '../components/admin/McpServerForm';
import { MCP_HEADER_MASK, parseServers, serverKey, type McpServerSpec, type McpStatus } from '../components/admin/mcpServers';
import { userErrorMessage } from '../utils/userErrors';

const configUrl = API_BASE_URL + '/api/site-config';
const mcpUrl = API_BASE_URL + '/api/admin/mcp';
type Config = Record<string, string>;
const flagEnabled = (value?: string) => value === 'true' || value === '1';

function useMcpSettings(active: boolean, onEditStateChange: (state: AgentEditState) => void) {
    const { t } = useTheme();
    const toast = useToast();
    const [saved, setSaved] = useState<Config | null>(null);
    const [changes, setChanges] = useState<Config>({});
    const [configError, setConfigError] = useState(false);
    const [attempt, setAttempt] = useState(0);
    const [status, setStatus] = useState<McpStatus | null>(null);
    const [statusError, setStatusError] = useState(false);
    const [checking, setChecking] = useState(true);
    const [saving, setSaving] = useState(false);
    const lifetime = useRef<AbortSignal | null>(null);
    const pendingTokens = useRef(new Map<string, string>());
    const [draft, setDraft] = useState<McpServerDraft | null>(null);

    const [initialBearer, setInitialBearer] = useState(false);
    const formDirty = draft && (draft.name !== '' || draft.url !== '' || draft.token !== '' || draft.bearer !== initialBearer);
    const dirty = Object.keys(changes).length > 0 || Boolean(formDirty);
    useEffect(() => {
        onEditStateChange(saving ? 'saving' : dirty ? 'dirty' : 'clean');
    }, [dirty, saving, onEditStateChange]);

    // Keep requests and edits alive while the dialog displays another section.
    // Leaving a clean editor releases its snapshot so the next visit reloads it.
    const retain = active || dirty || saving;
    useEffect(() => {
        if (!retain) return;
        const abort = new AbortController();
        lifetime.current = abort.signal;
        const options = { signal: abort.signal };
        axios.get<Config>(configUrl, options).then(res => {
            if (!abort.signal.aborted) setSaved(res.data);
        }).catch(() => { if (!abort.signal.aborted) setConfigError(true); });
        axios.get<McpStatus>(mcpUrl + '/status', options).then(res => {
            if (!abort.signal.aborted) setStatus(res.data);
        }).catch(() => { if (!abort.signal.aborted) setStatusError(true); })
            .finally(() => { if (!abort.signal.aborted) setChecking(false); });
        return () => {
            abort.abort();
            setSaved(null);
            setConfigError(false);
            setStatus(null);
            setStatusError(false);
            setChecking(true);
            setDraft(null);
        };
    }, [retain, attempt]);

    const config = { ...saved, ...changes };
    const raw = config.mcp_servers ?? '[]';
    const { servers, error } = useMemo(() => parseServers(raw), [raw]);
    function edit(key: string, value: string) {
        const baseline = key === 'mcp_servers' ? saved?.mcp_servers ?? '[]' : String(flagEnabled(saved?.[key]));
        // Replacing a server's token can leave its masked JSON byte-identical.
        const hasNewToken = key === 'mcp_servers' && pendingTokens.current.size > 0;
        setChanges(prev => {
            const next = { ...prev, [key]: value };
            if (value === baseline && !hasNewToken) delete next[key];
            return next;
        });
    }
    function editServers(value: string) {
        // Forget removed or replaced credentials once the hand-edited JSON is valid.
        if (pendingTokens.current.size) {
            const parsed = parseServers(value);
            if (parsed.error) {
                edit('mcp_servers', value);
                return;
            }
            const masked = new Set(parsed.servers.filter(s => s.headers?.Authorization === MCP_HEADER_MASK).map(serverKey));
            for (const key of pendingTokens.current.keys()) {
                if (!masked.has(key)) pendingTokens.current.delete(key);
            }
        }
        edit('mcp_servers', value);
    }
    const enabled = (key: string) => flagEnabled(config[key]);

    // Reload reads the saved specs and probes their tools. A request body cannot test a draft server.
    async function checkServers() {
        const signal = lifetime.current;
        if (!signal || signal.aborted) return;
        setChecking(true);
        setStatusError(false);
        try {
            const res = await axios.post<McpStatus>(mcpUrl + '/reload', undefined, { signal });
            if (!signal.aborted) setStatus(res.data);
        } catch {
            if (!signal.aborted) setStatusError(true);
        } finally {
            if (!signal.aborted) setChecking(false);
        }
    }

    async function save() {
        if (!saved || error || saving) return;
        const patch = { ...changes };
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

    function openForm(bearer: boolean) {
        setInitialBearer(bearer);
        setDraft({ name: '', url: '', bearer, token: '' });
    }
    function addServer(server: McpServerSpec, token?: string) {
        if (token) pendingTokens.current.set(serverKey(server), token);
        edit('mcp_servers', JSON.stringify([...servers, server], null, 2));
        setDraft(null);
    }
    function removeServer(server: McpServerSpec) {
        const key = serverKey(server);
        pendingTokens.current.delete(key);
        edit('mcp_servers', JSON.stringify(servers.filter(other => serverKey(other) !== key), null, 2));
    }
    return {
        saved, changes, configError, status, statusError, checking, saving, draft, setDraft, raw, servers, error,
        edit, editServers, enabled, checkServers, save, openForm, addServer, removeServer, retry: () => setAttempt(n => n + 1),
    };
}

const McpSettingsContext = createContext<ReturnType<typeof useMcpSettings> | null>(null);

export function McpSettingsProvider({ active, onEditStateChange, children }: {
    active: boolean;
    onEditStateChange: (state: AgentEditState) => void;
    children: ReactNode;
}) {
    const editor = useMcpSettings(active, onEditStateChange);
    return <McpSettingsContext.Provider value={editor}>{children}</McpSettingsContext.Provider>;
}

export function useAdminMcpSettings() {
    const editor = useContext(McpSettingsContext);
    if (!editor) throw new Error('useAdminMcpSettings requires McpSettingsProvider');
    return editor;
}
