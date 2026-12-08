import { useState, useCallback } from 'react';
import axios from 'axios';
import type { KnowledgeBase, ConfluenceSource, ConfluenceConnectionInfo, ConfluenceSpace, ConfluencePage, ConfluencePageWithPath, SyncSchedule } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useToast } from '../contexts/ToastContext';
import { isForbidden } from '../utils/apiError';
import { userErrorMessage } from '../utils/userErrors';
import { unlistableKbId } from '../utils/kbAccess';
import { useSyncedSourcePolling } from './useSyncedSourcePolling';

interface UseConfluenceSourcesParams {
    currentKb: KnowledgeBase | null;
    fetchFiles: (kbId: string) => Promise<void>;
}

export function useConfluenceSources({ currentKb, fetchFiles }: UseConfluenceSourcesParams) {
    const { t } = useTheme();
    const toast = useToast();
    const [rawSources, setConfluenceSources] = useState<ConfluenceSource[]>([]);
    const [confluenceConnection, setConfluenceConnection] = useState<ConfluenceConnectionInfo | null>(null);
    const [confluenceLoading, setConfluenceLoading] = useState(false);

    const fetchConnectionInfo = useCallback(async () => {
        try {
            const res = await axios.get(`${API_BASE_URL}/api/confluence/connections`);
            setConfluenceConnection(res.data);
        } catch (err: unknown) {
            if (axios.isCancel(err)) return;
            console.error('Failed to fetch Confluence connection info:', err);
        }
    }, []);

    const saveConnection = useCallback(async (token: string, displayName?: string) => {
        setConfluenceLoading(true);
        try {
            // PUT when an existing connection is in the DB (even if status is
            // 'error' — that's the failsafe-reconnect path), POST otherwise.
            // The backend rejects POST when a connection already exists for
            // the user, so the distinction is load-bearing here.
            // Both answer the bare connection, not the GET's {connection,
            // baseUrl, enabled} wrapper, so it is merged into the info. A save
            // only succeeds while the integration is enabled.
            const existing = confluenceConnection?.connection;
            const res = existing
                ? await axios.put(`${API_BASE_URL}/api/confluence/connections/${existing.id}`, { token, displayName })
                : await axios.post(`${API_BASE_URL}/api/confluence/connections`, { token, displayName });
            setConfluenceConnection(prev => ({ baseUrl: null, ...prev, enabled: true, connection: res.data }));
            toast.success(t('confluenceConnected'));
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'confluenceProfileSaveError' }));
            throw err;
        } finally {
            setConfluenceLoading(false);
        }
    }, [confluenceConnection, t, toast]);

    // No seeSources on the open KB: its Confluence sources are never requested.
    const unlistable = unlistableKbId(currentKb);
    const fetchSources = useCallback(async (kbId?: string, signal?: AbortSignal) => {
        const id = kbId || currentKb?.id;
        if (!id) return;
        if (id === unlistable) {
            setConfluenceSources([]);
            return;
        }
        try {
            const res = await axios.get(`${API_BASE_URL}/api/kb/${id}/confluence-sources`, { signal });
            setConfluenceSources(Array.isArray(res.data) ? res.data : []);
        } catch (err: unknown) {
            if (axios.isCancel(err)) return;
            // No seeSources on this KB: no list (and not the previous KB's).
            if (isForbidden(err)) {
                setConfluenceSources([]);
                return;
            }
            console.error('Failed to fetch Confluence sources:', err);
        }
    }, [currentKb?.id, unlistable]);

    const { sources: confluenceSources, awaitSync, forget } = useSyncedSourcePolling({
        sources: rawSources, kbId: currentKb?.id, fetchSources, fetchFiles,
    });

    const addSource = useCallback(async (data: { spaceKey: string; spaceName?: string; rootPageId?: string; rootPageTitle?: string; includeAttachments?: boolean; syncSchedule?: SyncSchedule }) => {
        const connectionId = confluenceConnection?.connection?.id;
        if (!currentKb || !connectionId) return;
        setConfluenceLoading(true);
        try {
            const res = await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/confluence-sources`, { ...data, connectionId });
            // Reads "syncing" until the worker's sync has landed (it sets the status only when it starts).
            awaitSync(res.data.id, res.data);
            setConfluenceSources(prev => [res.data, ...prev]);
            toast.success(t('confluenceSourceAdded'));
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'confluenceSourceAddFailed' }));
        } finally {
            setConfluenceLoading(false);
        }
    }, [currentKb, confluenceConnection, awaitSync, t, toast]);

    const updateSource = useCallback(async (sourceId: string, updates: { syncSchedule?: SyncSchedule; status?: 'active' | 'paused'; includeAttachments?: boolean; displayName?: string }) => {
        if (!currentKb) return;
        setConfluenceSources(prev => prev.map(s => s.id === sourceId ? { ...s, ...updates } : s));
        try {
            const res = await axios.patch(`${API_BASE_URL}/api/kb/${currentKb.id}/confluence-sources/${sourceId}`, updates);
            setConfluenceSources(prev => prev.map(s => s.id === sourceId ? res.data : s));
            toast.success(t('confluenceSourceUpdated'));
        } catch (err: unknown) {
            await fetchSources();
            toast.error(userErrorMessage(err, t, { fallbackKey: 'confluenceSourceUpdateFailed' }));
        }
    }, [currentKb, fetchSources, t, toast]);

    /** Deletes the given Confluence sources with their pages. No confirmation
     *  of its own: the source list's remove selection asks once for everything ticked. */
    const deleteSources = useCallback(async (sourceIds: string[]) => {
        if (!currentKb || sourceIds.length === 0) return;
        const ids = new Set(sourceIds);
        forget(sourceIds);
        setConfluenceSources(prev => prev.filter(s => !ids.has(s.id)));
        const results = await Promise.allSettled(sourceIds.map(id => axios.delete(`${API_BASE_URL}/api/kb/${currentKb.id}/confluence-sources/${id}`)));
        const failure = results.find((r): r is PromiseRejectedResult => r.status === 'rejected');
        if (failure) {
            await fetchSources();
            toast.error(userErrorMessage(failure.reason, t, { fallbackKey: 'confluenceSourceDeleteFailed' }));
        } else {
            toast.success(t('confluenceSourceDeleted'));
        }
        await fetchFiles(currentKb.id);
    }, [currentKb, fetchFiles, fetchSources, forget, t, toast]);

    const syncNow = useCallback(async (sourceId: string) => {
        if (!currentKb) return;
        try {
            await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/confluence-sources/${sourceId}/sync`);
            toast.success(t('confluenceSyncTriggered'));
            awaitSync(sourceId);
            await fetchSources();
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'confluenceSyncFailed' }));
        }
    }, [currentKb, awaitSync, fetchSources, t, toast]);

    // fetchSpaces/fetchSpacePages let errors propagate so the modal can render
    // an inline "reconnect" failsafe. Returning [] on error (the old behaviour)
    // made the modal's space-loading effect see length=0, retrigger via its
    // dep array, and spin into an infinite refresh loop whenever the stored
    // token had silently gone bad.
    const fetchSpaces = useCallback(async (): Promise<ConfluenceSpace[]> => {
        const res = await axios.get(`${API_BASE_URL}/api/confluence/spaces`);
        return Array.isArray(res.data) ? res.data : [];
    }, []);

    const fetchSpacePages = useCallback(async (spaceKey: string): Promise<ConfluencePage[]> => {
        const res = await axios.get(`${API_BASE_URL}/api/confluence/spaces/${spaceKey}/pages`);
        return Array.isArray(res.data) ? res.data : [];
    }, []);

    const fetchPageChildren = useCallback(async (pageId: string): Promise<ConfluencePage[]> => {
        try {
            const res = await axios.get(`${API_BASE_URL}/api/confluence/pages/${pageId}/children`);
            return Array.isArray(res.data) ? res.data : [];
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'confluencePagesLoadError' }));
            return [];
        }
    }, [t, toast]);

    const fetchAllSpacePages = useCallback(async (spaceKey: string): Promise<ConfluencePageWithPath[]> => {
        try {
            const res = await axios.get(`${API_BASE_URL}/api/confluence/spaces/${spaceKey}/pages/all`);
            return Array.isArray(res.data) ? res.data : [];
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'confluencePagesLoadError' }));
            return [];
        }
    }, [t, toast]);

    return {
        confluenceSources,
        confluenceConnection,
        confluenceLoading,
        fetchConnectionInfo,
        saveConnection,
        fetchSources,
        addSource,
        updateSource,
        deleteSources,
        syncNow,
        fetchSpaces,
        fetchSpacePages,
        fetchPageChildren,
        fetchAllSpacePages,
    };
}
