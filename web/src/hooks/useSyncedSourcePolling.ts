import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

const POLL_INTERVAL_MS = 3000;
/** How long a freshly triggered sync is awaited. The worker sets "syncing" a
 *  moment after the request is answered and a small source is done within a
 *  second, so the list can go from "active" (before) to "active" (after)
 *  without ever saying "syncing". */
const AWAIT_SYNC_MS = 30_000;

interface SyncedSource {
    id: string;
    status: string;
    lastSyncedAt: string | null;
}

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
 * request still says "active". `awaitSync(id, lastSyncedAt)` marks the source
 * as syncing until its `lastSyncedAt` moves past the value it had then (or
 * AWAIT_SYNC_MS pass, so a sync that never starts does not spin forever).
 *
 * The effects key on booleans, not on the list: every poll replaces the list,
 * and an effect keyed on it would tear down its own timer (and its "sync
 * ended" branch) on each answer.
 */
export function useSyncedSourcePolling<T extends SyncedSource>({ sources, kbId, fetchSources, fetchFiles }: Params<T>) {
    // id → the source's lastSyncedAt when its sync was asked for.
    const [awaiting, setAwaiting] = useState<Record<string, string | null>>({});
    const wasPollingRef = useRef(false);
    const sourcesRef = useRef(sources);
    useEffect(() => { sourcesRef.current = sources; });

    const synced = useMemo(() => sources.map(src => (
        src.status === 'active' && src.id in awaiting && src.lastSyncedAt === awaiting[src.id]
            ? { ...src, status: 'syncing' as const }
            : src
    )), [sources, awaiting]);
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

    // The wait for a triggered sync is bounded.
    useEffect(() => {
        if (Object.keys(awaiting).length === 0) return;
        const timer = setTimeout(() => setAwaiting({}), AWAIT_SYNC_MS);
        return () => clearTimeout(timer);
    }, [awaiting]);

    // The sync ended: the files it wrote are fetched once more, after the list
    // that says so (the last poll asked for them before the sync was done).
    useEffect(() => {
        if (polling || !wasPollingRef.current || !kbId) return;
        wasPollingRef.current = false;
        fetchFilesRef.current(kbId);
    }, [polling, kbId]);

    /** Marks the source as syncing until its sync stamp moves. Without a stamp, the one it has now is used. */
    const awaitSync = useCallback((id: string, lastSyncedAt?: string | null) => {
        const before = lastSyncedAt !== undefined ? lastSyncedAt : (sourcesRef.current.find(src => src.id === id)?.lastSyncedAt ?? null);
        setAwaiting(prev => ({ ...prev, [id]: before }));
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
