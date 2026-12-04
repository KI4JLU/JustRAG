import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

const POLL_INTERVAL_MS = 3000;
/** How long a freshly triggered sync is awaited. The worker sets "syncing" a
 *  moment after the request is answered (a Confluence space lists its page
 *  tree first) and a small source is done within a second, so the list can go
 *  from "active" (before) to "active" (after) without ever saying "syncing". */
const AWAIT_SYNC_MS = 120_000;

interface SyncedSource {
    id: string;
    status: string;
    lastSyncedAt: string | null;
    consecutiveFailures: number;
}

/** What a finished sync changes: a success moves the stamp, a failure counts up. */
const markerOf = (src: SyncedSource) => `${src.lastSyncedAt ?? ''}|${src.consecutiveFailures}`;

interface Awaited { marker: string; until: number }

interface Params<T extends SyncedSource> {
    sources: T[];
    kbId: string | undefined;
    /** Re-reads the source list (called every poll while a sync runs). */
    fetchSources: () => unknown;
    fetchFiles: (kbId: string) => unknown;
}

/**
 * What a synced source (Confluence space, git repository) needs while it syncs:
 * the status "syncing" from the moment its sync is asked for until the sync
 * has landed, the polling of the source and its files meanwhile, and one more
 * read of the files when it ends.
 *
 * The backend sets "syncing" only when the worker picks the job up, and a
 * small source is done within a second, so the list read right after the
 * request still says "active" (or, for a retry, still "error").
 * `awaitSync(source)` marks the source as syncing until its sync stamp moves or
 * its failure count rises (a success or a failure of that sync), or until its
 * own AWAIT_SYNC_MS deadline passes, so a sync that never starts does not spin
 * forever.
 *
 * The effects key on booleans, not on the list: every poll replaces the list,
 * and an effect keyed on it would tear down its own timer (and its "sync
 * ended" branch) on each answer.
 */
export function useSyncedSourcePolling<T extends SyncedSource>({ sources, kbId, fetchSources, fetchFiles }: Params<T>) {
    // id → what the source looked like when its sync was asked for, and when to give up.
    const [awaiting, setAwaiting] = useState<Record<string, Awaited>>({});
    const wasPollingRef = useRef(false);
    const sourcesRef = useRef(sources);
    useEffect(() => { sourcesRef.current = sources; });

    const synced = useMemo(() => sources.map(src => {
        const wait = awaiting[src.id];
        if (!wait || (src.status !== 'active' && src.status !== 'error') || markerOf(src) !== wait.marker) return src;
        // The previous run's counters (N/N files) do not belong to the new one.
        return { ...src, status: 'syncing' as const, ...('syncProgress' in src ? { syncProgress: 0, syncTotal: 0 } : {}) };
    }), [sources, awaiting]);
    const polling = synced.some(src => src.status === 'syncing');

    const fetchSourcesRef = useRef(fetchSources);
    const fetchFilesRef = useRef(fetchFiles);
    useEffect(() => { fetchSourcesRef.current = fetchSources; fetchFilesRef.current = fetchFiles; });

    useEffect(() => {
        if (!polling || !kbId) return;
        wasPollingRef.current = true;
        const timer = setInterval(() => {
            fetchSourcesRef.current();
            fetchFilesRef.current(kbId);
        }, POLL_INTERVAL_MS);
        return () => clearInterval(timer);
    }, [polling, kbId]);

    // The wait for a triggered sync is bounded, each by its own deadline.
    useEffect(() => {
        const deadlines = Object.values(awaiting).map(w => w.until);
        if (deadlines.length === 0) return;
        const timer = setTimeout(() => {
            const now = Date.now();
            setAwaiting(prev => Object.fromEntries(Object.entries(prev).filter(([, w]) => w.until > now)));
        }, Math.max(0, Math.min(...deadlines) - Date.now()) + 50);
        return () => clearTimeout(timer);
    }, [awaiting]);

    // The sync ended: the files it wrote are fetched once more, after the list
    // that says so (the last poll asked for them before the sync was done).
    useEffect(() => {
        if (polling || !wasPollingRef.current || !kbId) return;
        wasPollingRef.current = false;
        fetchFilesRef.current(kbId);
    }, [polling, kbId]);

    /** Marks the source as syncing until its sync lands. `source` is the list's entry at that moment; omitted, the one the hook holds for `id`. */
    const awaitSync = useCallback((id: string, source?: SyncedSource) => {
        const entry = source ?? sourcesRef.current.find(src => src.id === id);
        if (!entry) return;
        setAwaiting(prev => ({ ...prev, [id]: { marker: markerOf(entry), until: Date.now() + AWAIT_SYNC_MS } }));
    }, []);

    const forget = useCallback((ids: string[]) => {
        setAwaiting(prev => {
            if (!ids.some(id => id in prev)) return prev;
            const next = { ...prev };
            for (const id of ids) delete next[id];
            return next;
        });
    }, []);

    return { sources: synced, awaitSync, forget };
}
