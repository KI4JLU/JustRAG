import axios from 'axios';
import { useCallback, useEffect, useState } from 'react';
import { API_BASE_URL } from '../api';

export const adminPluginsUrl = API_BASE_URL + '/api/admin/agent-plugins';
export const userPluginsUrl = API_BASE_URL + '/api/agents/atlas/plugins';

export interface UserPlugin {
    id: string;
    name: string;
    description: string;
    enabled: boolean;
}

export type SyncSchedule = 'manual' | 'nightly';

export interface PluginSummary extends UserPlugin {
    has_credential: boolean;
    sync_schedule: SyncSchedule;
    auto_activate: boolean;
    webhook_enabled: boolean;
    webhook_path: string;
    last_sync_at: string | null;
    last_sync_trigger: 'manual' | 'nightly' | 'webhook' | 'upload' | null;
    last_sync_status: 'draft' | 'activated' | 'unchanged' | 'failed' | null;
    last_sync_error: string | null;
    /** `upload`: added as a zip; `platform`: ships with Atlas. Both have no repository and branch, and the Git settings do not apply. */
    source: 'git' | 'upload' | 'platform';
    repository_url: string | null;
    branch: string | null;
    available_to: 'all' | 'admins';
    live_commit: string | null;
    newest_commit: string | null;
    state: 'synced' | 'draft';
    agent_count: number;
    skill_count: number;
    connector_count: number;
}

export interface PluginSnapshot {
    manifest: { name: string; description: string; version: string };
    instruction: string;
    agents: { name: string; description: string; max_steps: number | null; body: string; path: string }[] | null;
    /** `definition`: the whole SKILL.md with its frontmatter, as `Read` and `Grep` return it; missing on older revisions. */
    skills: { name: string; description: string; body: string; definition?: string; files: Record<string, string> | null }[] | null;
    connectors: Record<string, { type: string; url: string }> | null;
    warnings: string[] | null;
}

export interface ConnectorSetting {
    name: string;
    url: string;
    enabled: boolean;
    policy: 'always_ask' | 'always_allow';
    has_secret: boolean;
}

export type ConnectorEdit = Pick<ConnectorSetting, 'enabled' | 'policy'> & { bearer_token?: string };
export function connectorKey(name: string, url: string) { return JSON.stringify([name, url]); }

export interface PluginDetail extends PluginSummary {
    live: PluginSnapshot | null;
    draft: PluginSnapshot | null;
    revisions: { commit: string; fetched_at: string; validation_error?: string | null }[];
    connector_settings: ConnectorSetting[] | null;
}

/** Each mounted plugin screen owns one read. Refreshes supersede earlier responses. */
export function usePluginRead<T>(url: string) {
    const [attempt, setAttempt] = useState(0);
    const [data, setData] = useState<T>();
    const [error, setError] = useState<unknown>(null);
    const reload = useCallback(() => {
        setData(undefined);
        setError(null);
        setAttempt(n => n + 1);
    }, []);
    useEffect(() => {
        const abort = new AbortController();
        axios.get<T>(url, { signal: abort.signal }).then(response => {
            if (!abort.signal.aborted) setData(response.data);
        }).catch(e => { if (!abort.signal.aborted) setError(e); });
        return () => abort.abort();
    }, [url, attempt]);
    return { data, error, reload };
}

export function usePluginRowCount(total: number) {
    const [count, setCount] = useState(24);
    useEffect(() => {
        if (count < total) {
            const timer = setTimeout(() => setCount(n => n + 32), 0);
            return () => clearTimeout(timer);
        }
    }, [count, total]);
    return count;
}
