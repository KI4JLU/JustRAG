import { useState, useCallback } from 'react';
import axios from 'axios';
import type { KnowledgeBase, GitRepoSource, SyncSchedule } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useToast } from '../contexts/ToastContext';
import { isForbidden } from '../utils/apiError';
import { userErrorMessage } from '../utils/userErrors';
import { unlistableKbId } from '../utils/kbAccess';
import { useSyncedSourcePolling } from './useSyncedSourcePolling';

interface UseGitRepoSourcesParams {
    currentKb: KnowledgeBase | null;
    fetchFiles: (kbId: string) => Promise<void>;
}

export function useGitRepoSources({ currentKb, fetchFiles }: UseGitRepoSourcesParams) {
    const { t } = useTheme();
    const toast = useToast();
    const [rawSources, setGitRepoSources] = useState<GitRepoSource[]>([]);
    const [gitRepoLoading, setGitRepoLoading] = useState(false);
    // No seeSources on the open KB: its git sources are never requested.
    const unlistable = unlistableKbId(currentKb);
    const fetchGitRepoSources = useCallback(async (kbId?: string) => {
        const id = kbId || currentKb?.id;
        if (!id) return;
        if (id === unlistable) {
            setGitRepoSources([]);
            return;
        }
        try {
            const res = await axios.get(`${API_BASE_URL}/api/kb/${id}/git-repos`);
            setGitRepoSources(Array.isArray(res.data) ? res.data : []);
        } catch (err: unknown) {
            if (axios.isCancel(err)) return;
            // No seeSources on this KB: no list (and not the previous KB's).
            if (isForbidden(err)) {
                setGitRepoSources([]);
                return;
            }
            console.error('Failed to fetch git repo sources:', err);
        }
    }, [currentKb?.id, unlistable]);

    const { sources: gitRepoSources, awaitSync, forget } = useSyncedSourcePolling({
        sources: rawSources, kbId: currentKb?.id, fetchSources: fetchGitRepoSources, fetchFiles,
    });

    const addGitRepoSource = useCallback(async (data: {
        repoUrl: string;
        isPrivate: boolean;
        accessToken?: string;
        branch?: string;
        syncSchedule?: SyncSchedule;
    }) => {
        if (!currentKb) return;
        setGitRepoLoading(true);
        try {
            const res = await axios.post<GitRepoSource | undefined>(`${API_BASE_URL}/api/kb/${currentKb.id}/git-repos`, data);
            toast.success(t('gitRepoSourceAdded'));
            if (res.data?.id) awaitSync(res.data.id, res.data.lastSyncedAt ?? null);
            await fetchGitRepoSources(currentKb.id);
            await fetchFiles(currentKb.id);
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'gitRepoAddFailed' }));
        } finally {
            setGitRepoLoading(false);
        }
    }, [currentKb, awaitSync, fetchGitRepoSources, fetchFiles, t, toast]);

    const updateGitRepoSource = useCallback(async (sourceId: string, updates: { syncSchedule?: SyncSchedule; status?: 'active' | 'paused' }) => {
        if (!currentKb) return;
        setGitRepoSources(prev => prev.map(s => s.id === sourceId ? { ...s, ...updates } : s));
        try {
            const res = await axios.patch(`${API_BASE_URL}/api/kb/${currentKb.id}/git-repos/${sourceId}`, updates);
            setGitRepoSources(prev => prev.map(s => s.id === sourceId ? res.data : s));
            toast.success(t('gitRepoSourceUpdated'));
        } catch (err: unknown) {
            await fetchGitRepoSources(currentKb.id);
            toast.error(userErrorMessage(err, t, { fallbackKey: 'gitRepoUpdateFailed' }));
        }
    }, [currentKb, fetchGitRepoSources, t, toast]);

    /** Deletes the given git sources with their files. No confirmation of its
     *  own: the source list's remove selection asks once for everything ticked. */
    const deleteGitRepoSources = useCallback(async (sourceIds: string[]) => {
        if (!currentKb || sourceIds.length === 0) return;
        const ids = new Set(sourceIds);
        forget(sourceIds);
        setGitRepoSources(prev => prev.filter(s => !ids.has(s.id)));
        const results = await Promise.allSettled(sourceIds.map(id => axios.delete(`${API_BASE_URL}/api/kb/${currentKb.id}/git-repos/${id}`)));
        const failure = results.find((r): r is PromiseRejectedResult => r.status === 'rejected');
        if (failure) {
            await fetchGitRepoSources(currentKb.id);
            toast.error(userErrorMessage(failure.reason, t, { fallbackKey: 'gitRepoDeleteFailed' }));
        } else {
            toast.success(t('gitRepoSourceDeleted'));
        }
        await fetchFiles(currentKb.id);
    }, [currentKb, fetchFiles, fetchGitRepoSources, forget, t, toast]);

    const syncGitRepoNow = useCallback(async (sourceId: string) => {
        if (!currentKb) return;
        try {
            await axios.post(`${API_BASE_URL}/api/kb/${currentKb.id}/git-repos/${sourceId}/sync`);
            toast.success(t('gitRepoSyncTriggered'));
            awaitSync(sourceId);
            await fetchGitRepoSources(currentKb.id);
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'gitRepoSyncFailed' }));
        }
    }, [currentKb, awaitSync, fetchGitRepoSources, t, toast]);

    return {
        gitRepoSources,
        gitRepoLoading,
        fetchGitRepoSources,
        addGitRepoSource,
        updateGitRepoSource,
        deleteGitRepoSources,
        syncGitRepoNow,
    };
}
