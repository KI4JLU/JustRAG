import { useCallback, useEffect, useRef, useState } from 'react';
import axios from 'axios';
import type { FileEntry } from '../../types';
import { notifyLibraryChanged } from '../../hooks/useLibraryFiles';
import type { SourceDetailsTarget } from '../sources/sourceDetails';
import { loadSyncedSource, startSync } from './syncedSourceApi';

const POLL_INTERVAL_MS = 3000;
/** How long a started sync is awaited (as the topic's poller, useSyncedSourcePolling). */
const AWAIT_SYNC_MS = 120_000;

/** One topic's copy of a synced source. */
export interface SyncRef { kbId: string; kind: SourceDetailsTarget['kind']; sourceId: string }
export const syncKey = (r: SyncRef) => `${r.kbId}:${r.kind}:${r.sourceId}`;

type Source = SourceDetailsTarget['source'];

/** What a finished sync changes: a success moves the stamp (a feed's: its last poll), a failure counts up. */
function markerOf(s: Source): string {
    const stamp = 'lastSyncedAt' in s ? s.lastSyncedAt : 'lastPolledAt' in s ? s.lastPolledAt : null;
    const failures = 'consecutiveFailures' in s ? s.consecutiveFailures : 0;
    return `${stamp ?? ''}|${failures}`;
}

interface Pending extends SyncRef {
    /** The source as it was when the sync was asked for. */
    marker: string;
    status: string;
    /** Absolute deadline: a sync that never starts does not spin forever. */
    until: number;
    /** The source was seen syncing since. */
    seen: boolean;
}

/** Whether the sync awaited in `p` has landed, judged from the source as just read. */
function landed(p: Pending, s: Source): boolean {
    if (s.status === 'syncing') return false;
    if (s.status === 'paused') return true;
    if (markerOf(s) !== p.marker) return true;
    // A web source counts no failures: a failed sync shows only as its error
    // status. An error it already had before the click proves nothing until
    // the new run was seen.
    return p.kind === 'web' && s.status === 'error' && (p.seen || p.status !== 'error');
}

const isGone = (err: unknown) => axios.isAxiosError(err) && (err.response?.status === 403 || err.response?.status === 404);

/**
 * The syncs started from the library, followed by the library view itself
 * (not by the dialog): they keep being polled while the dialog is closed or
 * an entry's preview is open, each until its own deadline, and the library
 * is refreshed once one lands. `onRead` hands every fresh read to the open
 * preview; `onGone` reports a source its topic no longer lists, or one the
 * caller lost access to.
 */
export function useLibrarySourceSyncs({ onRead, onGone }: {
    onRead: (ref: SyncRef, loaded: { target: SourceDetailsTarget; files: FileEntry[] }) => void;
    onGone: (ref: SyncRef) => void;
}) {
    const [pending, setPending] = useState<Record<string, Pending>>({});
    const pendingRef = useRef(pending);
    useEffect(() => { pendingRef.current = pending; });
    const handlers = useRef({ onRead, onGone });
    useEffect(() => { handlers.current = { onRead, onGone }; });
    // Polls overlap: per source, an answer older than the one applied is dropped.
    const seq = useRef(new Map<string, { sent: number; applied: number }>());

    const settle = useCallback((key: string) => {
        setPending(prev => {
            if (!(key in prev)) return prev;
            const next = { ...prev };
            delete next[key];
            return next;
        });
        notifyLibraryChanged();
    }, []);

    const read = useCallback((p: Pending) => {
        const key = syncKey(p);
        const s = seq.current.get(key) ?? { sent: 0, applied: 0 };
        const n = ++s.sent;
        seq.current.set(key, s);
        loadSyncedSource(p.kbId, p.kind, p.sourceId)
            .then(loaded => {
                if (n < s.applied || !(key in pendingRef.current)) return;
                s.applied = n;
                if (!loaded) { settle(key); handlers.current.onGone(p); return; }
                handlers.current.onRead(p, loaded);
                const src = loaded.target.source;
                if (landed(pendingRef.current[key] ?? p, src)) { settle(key); return; }
                if (src.status === 'syncing') {
                    setPending(prev => (prev[key] && !prev[key].seen ? { ...prev, [key]: { ...prev[key], seen: true } } : prev));
                }
            })
            .catch((err: unknown) => {
                if (n < s.applied || !(key in pendingRef.current)) return;
                if (isGone(err)) { s.applied = n; settle(key); handlers.current.onGone(p); }
                // Otherwise the next poll tries again.
            });
    }, [settle]);

    const active = Object.keys(pending).length > 0;
    useEffect(() => {
        if (!active) return;
        const timer = setInterval(() => {
            const now = Date.now();
            for (const [key, p] of Object.entries(pendingRef.current)) {
                if (now > p.until) settle(key);
                else read(p);
            }
        }, POLL_INTERVAL_MS);
        return () => clearInterval(timer);
    }, [active, read, settle]);

    /** Asks the topic to sync the source; `source` is how it looks now. Rejects as the request does. */
    const sync = useCallback(async (ref: SyncRef, source: Source) => {
        await startSync(ref.kbId, ref.kind, ref.sourceId);
        const key = syncKey(ref);
        setPending(prev => ({
            ...prev,
            [key]: { ...ref, marker: markerOf(source), status: source.status, until: Date.now() + AWAIT_SYNC_MS, seen: false },
        }));
    }, []);

    /** Follows a sync that already runs (the source was read as syncing) until it lands. */
    const follow = useCallback((ref: SyncRef, source: Source) => {
        const key = syncKey(ref);
        setPending(prev => (key in prev ? prev : {
            ...prev,
            [key]: { ...ref, marker: markerOf(source), status: source.status, until: Date.now() + AWAIT_SYNC_MS, seen: true },
        }));
    }, []);

    const isSyncing = useCallback((ref: SyncRef) => syncKey(ref) in pending, [pending]);

    return { sync, follow, isSyncing };
}
