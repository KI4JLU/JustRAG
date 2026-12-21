import { createContext, useContext, useEffect, useEffectEvent, useState, type FormEvent, type ReactNode } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';
import { useTheme } from './ThemeContext';
import { useToast } from './ToastContext';
import { useFormValidation } from '../hooks/useFormValidation';
import {
    agentDraft, sameDraft, trimSetting, validAgentText, validCountry, validDomains, validPlace, validStepLimit, validUses, webChanged, webPayload,
    type AdminAgent, type AgentDraft, type AgentSettings, type ToolLevel, type WebDraft,
} from '../components/admin/agentSettings';
import type { ConnectorEdit, PluginSummary } from '../hooks/useAgentPlugins';
import { userErrorMessage } from '../utils/userErrors';

const configUrl = API_BASE_URL + '/api/site-config';
const agentsUrl = API_BASE_URL + '/api/admin/agents';

interface Flags { agent_chat_enabled: boolean; agent_chat_allow_chat_approval: boolean; agent_plugin_allowed_sources: string }

export type PluginSelection = Pick<PluginSummary, 'id' | 'name'>;
interface SourceEdits {
    repository?: string;
    branch?: string;
    schedule?: PluginSummary['sync_schedule'];
    autoActivate?: boolean;
}

export type PluginForm = SourceEdits & (
    | { kind: 'add'; name: string; repository: string; branch: string }
    | { kind: 'edit'; item: PluginSelection; generation: number; enabled?: boolean; availability?: PluginSummary['available_to'];
        connectors: Record<string, ConnectorEdit & { name: string; url: string }> });

function configFlag(raw: string | undefined, fallback: boolean) {
    switch (raw?.trim().toLowerCase()) {
        case '1': case 'true': return true;
        case '0': case 'false': return false;
        default: return fallback;
    }
}

export type AgentEditState = 'clean' | 'dirty' | 'saving';

function useAgentSettings(active: boolean, canWriteGlobal: boolean, onEditStateChange: (state: AgentEditState) => void) {
    const { t } = useTheme();
    const toast = useToast();
    const [savedFlags, setSavedFlags] = useState<Flags | null>(null);
    const [draftFlags, setFlags] = useState<Flags | null>(null);
    const flags = canWriteGlobal ? draftFlags : savedFlags;
    const [agent, setAgent] = useState<AdminAgent | null>(null);
    const [draft, setDraft] = useState<AgentDraft | null>(null);
    const [loadError, setLoadError] = useState<unknown>(null);
    const [attempt, setAttempt] = useState(0);
    const [saving, setSaving] = useState(false);
    const [pluginForm, setPluginForm] = useState<PluginForm | null>(null);
    const [pluginBusy, setPluginBusy] = useState(false);
    const pluginDirty = pluginForm?.kind === 'add'
        ? Boolean(pluginForm.name || pluginForm.repository || pluginForm.branch !== 'main' || pluginForm.schedule === 'nightly' || pluginForm.autoActivate)
        : !!pluginForm && (pluginForm.enabled !== undefined || pluginForm.availability !== undefined
            || pluginForm.repository !== undefined || pluginForm.branch !== undefined
            || pluginForm.schedule !== undefined || pluginForm.autoActivate !== undefined || Object.keys(pluginForm.connectors).length > 0);
    // The list of agents, or the Atlas Agent's own page.
    const [view, setView] = useState<'list' | 'agent'>('list');
    const rules = {
        name: (v: string) => !validAgentText(v, 1, 100) && t('admAgentNameError'),
        description: (v: string) => !validAgentText(v, 0, 1000) && t('admAgentDescriptionError'),
        max_steps: (v: string) => !validStepLimit(v) && t('admAgentStepsError'),
        search_max_uses: (v: string) => !validUses(v) && t('admAgentUsesError'),
        fetch_max_uses: (v: string) => !validUses(v) && t('admAgentUsesError'),
        domains: (v: string) => !validDomains(v) && t('admAgentDomainsError'),
        country: (v: string) => !validCountry(v) && t('admAgentCountryError'),
        city: (v: string) => !validPlace(v) && t('admAgentPlaceError'),
        region: (v: string) => !validPlace(v) && t('admAgentPlaceError'),
    };
    /** The draft's validated fields by input name. Web fields pass while the server sends no web options. */
    const fields = (d: AgentDraft): Record<keyof typeof rules, string> => ({
        name: d.name, description: d.description, max_steps: d.max_steps,
        search_max_uses: d.web?.search_max_uses ?? '1', fetch_max_uses: d.web?.fetch_max_uses ?? '1',
        // "All domains" needs no list; the two other modes need one.
        domains: d.web && d.web.domain_mode !== 'none' ? d.web.domains : 'example.org', country: d.web?.country ?? '',
        city: d.web?.city ?? '', region: d.web?.region ?? '',
    });
    const { errors, validate, clearError, clearAll } = useFormValidation(rules);
    const enabled = savedFlags?.agent_chat_enabled;
    const loadFlags = active && !savedFlags;
    useEffect(() => {
        if (!loadFlags) return;
        const abort = new AbortController();
        axios.get<Record<string, string>>(configUrl, { signal: abort.signal }).then(({ data }) => {
            if (abort.signal.aborted) return;
            const prefixes: string[] = JSON.parse(data.agent_plugin_allowed_sources || '[]');
            const loaded = {
                agent_plugin_allowed_sources: prefixes.join('\n'),
                agent_chat_enabled: configFlag(data.agent_chat_enabled, false),
                agent_chat_allow_chat_approval: configFlag(data.agent_chat_allow_chat_approval, true),
            };
            setSavedFlags(loaded);
            setFlags(loaded);
        }).catch(e => { if (!abort.signal.aborted) setLoadError(e); });
        return () => abort.abort();
    }, [loadFlags, attempt]);

    const loadAgent = active && enabled && !agent;
    useEffect(() => {
        if (!loadAgent) return;
        const abort = new AbortController();
        axios.get<AdminAgent[]>(agentsUrl, { signal: abort.signal }).then(({ data }) => {
            if (abort.signal.aborted) return;
            const atlas = data.find(item => item.id === 'atlas');
            if (!atlas) throw new Error('Missing Atlas Agent');
            setLoadError(null);
            setAgent(atlas);
            setDraft(agentDraft(atlas.settings));
        }).catch(e => { if (!abort.signal.aborted) setLoadError(e); });
        return () => abort.abort();
    }, [loadAgent, attempt]);

    const agentDirty = !!(agent && draft && !sameDraft(draft, agentDraft(agent.settings)));
    const flagPatch: Record<string, string> = {};
    if (canWriteGlobal && flags && savedFlags) {
        for (const key of Object.keys(flags) as (keyof Flags)[]) {
            if (flags[key] === savedFlags[key]) continue;
            flagPatch[key] = key === 'agent_plugin_allowed_sources'
                ? JSON.stringify(flags[key].split('\n').map(line => line.trim()).filter(Boolean))
                : String(flags[key]);
        }
    }
    const flagsDirty = Object.keys(flagPatch).length > 0;
    const dirty = agentDirty || flagsDirty;
    useEffect(() => {
        onEditStateChange(saving || pluginBusy ? 'saving' : dirty || pluginDirty ? 'dirty' : 'clean');
    }, [dirty, saving, pluginDirty, pluginBusy, onEditStateChange]);

    // A clean revisit reads current capabilities (e.g. after enabling code execution in MCP).
    // Dirty sections keep their form in the dialog while search or navigation shows another tab.
    const releaseCleanForm = useEffectEvent(() => {
        if (dirty || saving || pluginDirty || pluginBusy || (!savedFlags && !loadError)) return;
        setPluginForm(null);
        setSavedFlags(null);
        setFlags(null);
        setAgent(null);
        setDraft(null);
        setLoadError(null);
        setView('list');
        clearAll();
    });
    useEffect(() => {
        if (active) return () => releaseCleanForm();
    }, [active]);

    function edit<K extends 'name' | 'description' | 'max_steps' | 'availability'>(key: K, value: AgentDraft[K]) {
        setDraft(prev => prev && ({ ...prev, [key]: value }));
        if (!(key in rules) || !rules[key as keyof typeof rules](value)) clearError(key);
    }
    function editWeb<K extends keyof WebDraft>(key: K, value: WebDraft[K]) {
        setDraft(prev => prev?.web ? { ...prev, web: { ...prev.web, [key]: value, touched: true } } : prev);
        const field = key === 'domain_mode' ? 'domains' : key;
        if (field in rules) clearError(field);
    }
    /** Sets the level of the named tools (one row, or every row of a group). */
    const setToolLevels = (names: readonly string[], level: ToolLevel) => {
        setDraft(prev => prev && ({ ...prev, tools: { ...prev.tools, ...Object.fromEntries(names.map(name => [name, level])) } }));
    };

    async function save(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (!dirty || saving || !flags || !savedFlags) return;
        if (agentDirty && draft && !validate(fields(draft))) {
            const values = fields(draft);
            const first = (Object.keys(rules) as (keyof typeof rules)[]).find(key => rules[key](values[key]));
            event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus();
            return;
        }
        setSaving(true);
        let discoveryChanged = false;
        try {
            // The agent route still needs the old gate when this save also switches chat off.
            if (agentDirty && agent && draft) {
                const { data } = await axios.put<AgentSettings>(agentsUrl + '/' + encodeURIComponent(agent.id), {
                    name: trimSetting(draft.name), description: trimSetting(draft.description), availability: draft.availability,
                    max_steps: draft.max_steps === '' ? null : Number(draft.max_steps),
                    // An older server without tool levels refuses unknown fields: send them only when it reported them.
                    ...(agent.settings.tools && { tools: draft.tools }),
                    // Only changed web options: stored options the server could not
                    // read stay off until an admin sets them on purpose.
                    ...(draft.web && webChanged(draft.web, agent.settings.web) && { web: webPayload(draft.web) }),
                });
                discoveryChanged = true;
                setAgent({ ...agent, settings: data });
                setDraft(agentDraft(data));
                // Which tools can run follows the saved levels: read the list again.
                // The PUT's answer stays the saved truth for the form. A failed
                // re-read keeps the old status rows; the save itself succeeded.
                try {
                    const fresh = (await axios.get<AdminAgent[]>(agentsUrl)).data.find(item => item.id === agent.id);
                    if (fresh) setAgent({ ...fresh, settings: data });
                } catch { /* status rows refresh on the next visit */ }
            }
            if (flagsDirty) {
                await axios.post(configUrl, { configs: flagPatch });
                if ('agent_chat_enabled' in flagPatch) discoveryChanged = true;
                setSavedFlags(flags);
                if (!flags.agent_chat_enabled) {
                    setAgent(null);
                    setDraft(null);
                    setLoadError(null);
                }
            }
            toast.success(t('settingsSaved'));
        } catch (e) {
            toast.error(userErrorMessage(e, t, { fallbackKey: 'settingsSaveError' }));
        } finally {
            // A successful agent update still affects discovery if the subsequent flag save fails.
            if (discoveryChanged) window.dispatchEvent(new Event('justrag:agents-changed'));
            setSaving(false);
        }
    }

    const retry = () => {
        setLoadError(null);
        setAttempt(n => n + 1);
    };
    /** Back to the saved values, on the way back to the list. */
    function discard() {
        if (agent) setDraft(agentDraft(agent.settings));
        setFlags(savedFlags);
        clearAll();
    }
    function restore() {
        if (agent) setDraft(agentDraft(agent.defaults));
        clearAll();
    }
    return { canWriteGlobal, view, setView, flags, setFlags, enabled, agent, draft, loadError, dirty, saving, errors, save, edit, editWeb, setToolLevels, restore, discard, retry,
        pluginForm, setPluginForm, pluginBusy, setPluginBusy, pluginDirty };
}

const AgentSettingsContext = createContext<ReturnType<typeof useAgentSettings> | null>(null);

export function AgentSettingsProvider({ active, canWriteGlobal, onEditStateChange, children }: {
    active: boolean;
    canWriteGlobal: boolean;
    onEditStateChange: (state: AgentEditState) => void;
    children: ReactNode;
}) {
    const editor = useAgentSettings(active, canWriteGlobal, onEditStateChange);
    return <AgentSettingsContext.Provider value={editor}>{children}</AgentSettingsContext.Provider>;
}

export function useAdminAgentSettings() {
    const editor = useContext(AgentSettingsContext);
    if (!editor) throw new Error('useAdminAgentSettings requires AgentSettingsProvider');
    return editor;
}
