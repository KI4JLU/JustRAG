import { createContext, useContext, useEffect, useEffectEvent, useState, type FormEvent, type ReactNode } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';
import { useTheme } from './ThemeContext';
import { useToast } from './ToastContext';
import { useFormValidation } from '../hooks/useFormValidation';
import {
    agentDraft, sameDraft, trimSetting, validAgentText, validStepLimit,
    type AdminAgent, type AgentDraft, type AgentSettings,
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
    };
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

    function edit<K extends keyof AgentDraft>(key: K, value: AgentDraft[K]) {
        setDraft(prev => prev && ({ ...prev, [key]: value }));
        if (!(key in rules) || !rules[key as keyof typeof rules](value)) clearError(key);
    }

    async function save(event: FormEvent<HTMLFormElement>) {
        event.preventDefault();
        if (!dirty || saving || !flags || !savedFlags) return;
        if (agentDirty && draft && !validate(draft)) {
            const first = (Object.keys(rules) as (keyof typeof rules)[]).find(key => rules[key](draft[key]));
            event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus();
            return;
        }
        setSaving(true);
        let discoveryChanged = false;
        try {
            // The agent route still needs the old gate when this save also switches chat off.
            if (agentDirty && agent && draft) {
                const { data } = await axios.put<AgentSettings>(agentsUrl + '/' + encodeURIComponent(agent.id), {
                    ...draft, name: trimSetting(draft.name), description: trimSetting(draft.description),
                    max_steps: draft.max_steps === '' ? null : Number(draft.max_steps),
                });
                discoveryChanged = true;
                setAgent({ ...agent, settings: data });
                setDraft(agentDraft(data));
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
    return { canWriteGlobal, view, setView, flags, setFlags, enabled, agent, draft, loadError, dirty, saving, errors, save, edit, restore, discard, retry,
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
