import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import axios from 'axios';
import type { FileEntry, KnowledgeBase, SyncSchedule, WebSource } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useToast } from '../contexts/ToastContext';
import { isForbidden } from '../utils/apiError';
import { userErrorMessage } from '../utils/userErrors';
import { unlistableKbId } from '../utils/kbAccess';

const SYNC_REFRESH_MS = 3000;
// A sync that has not reported back by then stops spinning.
const SYNC_WAIT_MS = 300_000;
// A retry's failure looks like the one before it, unless the run was seen: wait less for it.
const RETRY_WAIT_MS = 120_000;
// A sync started elsewhere (the nightly one, another member) and a changed
// page's new copy taking over are followed at leisure, for ten minutes.
const FOLLOW_REFRESH_MS = 10_000;
const FOLLOW_MAX = 60;

/** A started sync: the source as it was (`since`, `failed`), and whether it was seen running since. */
type Syncs = Record<string, { since: string | null; failed: boolean; seen: boolean; until: number }>;

/** Drops the syncs that have landed (a newer lastSyncedAt and not syncing, or the source is gone) or timed out. */
function settledSyncs(prev: Syncs, sources: WebSource[] | null): Syncs {
    const now = Date.now();
    let changed = false;
    const next: Syncs = {};
    for (const [id, s] of Object.entries(prev)) {
        const src = sources?.find(x => x.id === id);
        const landed = sources !== null && (!src || (src.status !== 'syncing' && (src.lastSyncedAt !== s.since || (src.status === 'error' && (s.seen || !s.failed)))));
        if (landed || now > s.until) { changed = true; continue; }
        if (src?.status === 'syncing' && !s.seen) {
            changed = true;
            next[id] = { ...s, seen: true, until: now + SYNC_WAIT_MS };
            continue;
        }
        next[id] = s;
    }
    return changed ? next : prev;
}

interface UseWebSourcesParams {
    currentKb: KnowledgeBase | null;
    /** The topic's files: a page's copy names its web source, so a new one shows up here. */
    files: FileEntry[];
    fetchFiles: (kbId: string) => Promise<void>;
}

/**
 * The open topic's web sources (crawls and fetched pages), managed like its
 * RSS feeds: schedule, pause, sync now, remove.
 */
export function useWebSources({ currentKb, files, fetchFiles }: UseWebSourcesParams) {
    const { t } = useTheme();
    const toast = useToast();
    const [webSources, setWebSources] = useState<WebSource[]>([]);
    const [syncs, setSyncs] = useState<Syncs>({});
    const unlistable = unlistableKbId(currentKb);
    const kbId = currentKb?.id;
    // The open topic: a response for another one (a late poll) is dropped.
    const openKb = useRef(kbId);
    useEffect(() => { openKb.current = kbId; }, [kbId]);

    const fetchWebSources = useCallback(async (id?: string, signal?: AbortSignal) => {
        const kb = id || kbId;
        if (!kb) return;
        // No seeSources there: its list is never asked for (and shows empty).
        if (kb === unlistable) return;
        try {
            const res = await axios.get(`${API_BASE_URL}/api/kb/${kb}/web-sources`, { signal });
            if (kb !== openKb.current) return;
            const list: WebSource[] = Array.isArray(res.data) ? res.data : [];
            setWebSources(list);
            setSyncs(prev => settledSyncs(prev, list));
        } catch (err: unknown) {
            if (axios.isCancel(err)) return;
            if (isForbidden(err)) { setWebSources([]); return; }
            console.error('Failed to fetch web sources:', err);
        }
    }, [kbId, unlistable]);

    // The sources follow the files: a page added, removed or replaced names
    // its source, so the list is read again when that set changes.
    const sourceIds = useMemo(
        () => [...new Set(files.map(f => f.webSourceId).filter((x): x is string => !!x))].sort().join(','),
        [files],
    );
    useEffect(() => {
        if (!kbId || kbId === unlistable) return;
        const ctl = new AbortController();
        axios.get(`${API_BASE_URL}/api/kb/${kbId}/web-sources`, { signal: ctl.signal })
            .then(res => {
                if (kbId !== openKb.current) return;
                const list: WebSource[] = Array.isArray(res.data) ? res.data : [];
                setWebSources(list);
                setSyncs(prev => settledSyncs(prev, list));
            })
            .catch((err: unknown) => {
                if (!axios.isCancel(err) && !isForbidden(err)) console.error('Failed to fetch web sources:', err);
            });
        return () => ctl.abort();
    }, [kbId, unlistable, sourceIds]);

    const updateWebSource = useCallback(async (id: string, updates: { syncSchedule?: SyncSchedule; status?: 'active' | 'paused' }) => {
        if (!kbId) return;
        setWebSources(prev => prev.map(s => s.id === id ? { ...s, ...updates } : s));
        try {
            const res = await axios.patch(`${API_BASE_URL}/api/kb/${kbId}/web-sources/${id}`, updates);
            setWebSources(prev => prev.map(s => s.id === id ? res.data : s));
            toast.success(t('webSourceUpdated'));
        } catch (err: unknown) {
            await fetchWebSources();
            toast.error(userErrorMessage(err, t, { fallbackKey: 'webSourceUpdateFailed' }));
        }
    }, [kbId, fetchWebSources, t, toast]);

    // Deletes without asking: the remove mode asked once for the batch.
    const deleteWebSources = useCallback(async (ids: string[]) => {
        if (!kbId || ids.length === 0) return;
        const gone = new Set(ids);
        setWebSources(prev => prev.filter(s => !gone.has(s.id)));
        const results = await Promise.allSettled(ids.map(id => axios.delete(`${API_BASE_URL}/api/kb/${kbId}/web-sources/${id}`)));
        const failure = results.find((r): r is PromiseRejectedResult => r.status === 'rejected');
        if (failure) {
            await fetchWebSources();
            toast.error(userErrorMessage(failure.reason, t, { fallbackKey: 'webSourceDeleteFailed' }));
        }
        await fetchFiles(kbId);
    }, [kbId, fetchFiles, fetchWebSources, t, toast]);

    const syncWebSourceNow = useCallback(async (id: string) => {
        if (!kbId) return;
        try {
            await axios.post(`${API_BASE_URL}/api/kb/${kbId}/web-sources/${id}/sync`);
            toast.success(t('webSourceSyncTriggered'));
            const source = webSources.find(s => s.id === id);
            const failed = source?.status === 'error';
            setSyncs(prev => ({ ...prev, [id]: { since: source?.lastSyncedAt ?? null, failed, seen: false, until: Date.now() + (failed ? RETRY_WAIT_MS : SYNC_WAIT_MS) } }));
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'webSourceSyncFailed' }));
        }
    }, [kbId, webSources, t, toast]);

    // While a sync is in flight, the sources and files are re-read, so the
    // row's spinner stops when it lands and replaced pages show.
    const refreshMs = Object.keys(syncs).length > 0 ? SYNC_REFRESH_MS
        : webSources.some(s => s.kbId === kbId && (s.status === 'syncing'
            // `pageCount` leaves new copies out that do not replace their page yet.
            || files.filter(f => f.webSourceId === s.id && f.status !== 'error').length > s.pageCount)) ? FOLLOW_REFRESH_MS : 0;
    useEffect(() => {
        if (refreshMs === 0 || !kbId) return;
        let reads = 0;
        const timer = setInterval(() => {
            if (refreshMs === FOLLOW_REFRESH_MS && ++reads >= FOLLOW_MAX) clearInterval(timer);
            setSyncs(prev => settledSyncs(prev, null));
            void fetchWebSources();
            void fetchFiles(kbId);
        }, refreshMs);
        return () => clearInterval(timer);
    }, [refreshMs, kbId, fetchWebSources, fetchFiles]);

    const syncingWebSourceIds = useMemo(() => new Set(Object.keys(syncs)), [syncs]);
    // Another topic's list never shows while this one's loads.
    const current = useMemo(
        () => (kbId === unlistable ? [] : webSources.filter(s => s.kbId === kbId)),
        [webSources, kbId, unlistable],
    );
    return { webSources: current, fetchWebSources, updateWebSource, deleteWebSources, syncWebSourceNow, syncingWebSourceIds };
}
