import { useCallback, useEffect, useRef, useState } from 'react';
import axios from 'axios';
import type { FileEntry } from '../../types';
import { notifyLibraryChanged } from '../../hooks/useLibraryFiles';
import type { SourceDetailsTarget } from '../sources/sourceDetails';
import { loadSource, loadSyncedSource, startSync } from './syncedSourceApi';

const POLL_INTERVAL_MS = 3000;
/** How often the entries are asked for again when they cannot be read after a sync. */
const ENTRY_READ_RETRIES = 5;
/** How long a started sync is awaited to start (as the topic's poller, useSyncedSourcePolling). */
const AWAIT_SYNC_MS = 120_000;
/** How long a sync seen running is followed: a large repository takes minutes, but not forever. */
const RUNNING_MAX_MS = 30 * 60_000;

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
    /** This wait, among earlier and later ones for the same source. */
    id: number;
    /** The sync request is still on its way: nothing to poll yet, but no second click either. */
    reserved: boolean;
    /** The source as it was when the sync was asked for. */
    marker: string;
    status: string;
    /** Absolute deadline: a sync that never starts does not spin forever; one seen running gets RUNNING_MAX_MS. */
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

export const isGone = (err: unknown) => axios.isAxiosError(err) && (err.response?.status === 403 || err.response?.status === 404);

/** A fresh read: the source, and its entries when they were read too. */
export interface SyncRead { target: SourceDetailsTarget; files?: FileEntry[] }

/**
 * The syncs started from the library, followed by the library view itself
 * (not by the dialog): they keep being polled while the dialog is closed or
 * an entry's preview is open, each until its own deadline, and the library
 * is refreshed once one lands. A poll reads only the source; its entries
 * (the topic's whole file list) are read once the sync landed. A wait whose
 * read is still on its way is not polled again. `onRead` hands every fresh
 * read to the open preview; `onGone` reports a source its topic no longer lists, or one the
 * caller lost access to.
 */
export function useLibrarySourceSyncs({ onRead, onGone }: {
    onRead: (ref: SyncRef, loaded: SyncRead) => void;
    onGone: (ref: SyncRef) => void;
}) {
    const [pending, setPending] = useState<Record<string, Pending>>({});
    // The current waits, also between a change and the next render (reads check against it).
    const pendingRef = useRef(pending);
    const change = useCallback((fn: (prev: Record<string, Pending>) => Record<string, Pending>) => {
        const next = fn(pendingRef.current);
        if (next === pendingRef.current) return;
        pendingRef.current = next;
        setPending(next);
    }, []);
    const handlers = useRef({ onRead, onGone });
    useEffect(() => { handlers.current = { onRead, onGone }; });
    // Nothing is handed on, and the library not refreshed, after the view is gone.
    const alive = useRef(true);
    useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
    const nextId = useRef(0);
    // Polls overlap: per wait, an answer older than the one applied is dropped.
    const seq = useRef(new Map<number, { sent: number; applied: number; inFlight: number }>());

    /** Drops the wait `id` (not a newer one for the same source). */
    const drop = useCallback((key: string, id: number) => {
        seq.current.delete(id);
        change(prev => {
            if (prev[key]?.id !== id) return prev;
            const next = { ...prev };
            delete next[key];
            return next;
        });
    }, [change]);

    const read = useCallback((p: Pending) => {
        const key = syncKey(p);
        const current = () => alive.current && pendingRef.current[key]?.id === p.id;
        const s = seq.current.get(p.id) ?? { sent: 0, applied: 0, inFlight: 0 };
        // A slow answer (a busy server) is not stacked with more requests.
        if (s.inFlight > 0) return;
        const n = ++s.sent;
        s.inFlight += 1;
        seq.current.set(p.id, s);
        const gone = () => { drop(key, p.id); handlers.current.onGone(p); };
        loadSource(p.kbId, p.kind, p.sourceId)
            .finally(() => { s.inFlight -= 1; })
            .then(target => {
                if (!current() || n < s.applied) return;
                s.applied = n;
                if (!target) { gone(); return; }
                handlers.current.onRead(p, { target });
                const src = target.source;
                if (landed(pendingRef.current[key], src)) {
                    drop(key, p.id);
                    notifyLibraryChanged();
                    // The entries are read once, now that the sync has landed.
                    const readEntries = (retries: number) => {
                        loadSyncedSource(p.kbId, p.kind, p.sourceId)
                            .then(last => { if (alive.current && last) handlers.current.onRead(p, last); })
                            .catch((err: unknown) => {
                                // Without a retry the dialog would keep the entries from before the sync.
                                if (retries > 0 && !isGone(err)) setTimeout(() => { if (alive.current) readEntries(retries - 1); }, POLL_INTERVAL_MS);
                            });
                    };
                    readEntries(ENTRY_READ_RETRIES);
                    return;
                }
                if (src.status === 'syncing') {
                    change(prev => (prev[key]?.id === p.id && !prev[key].seen
                        ? { ...prev, [key]: { ...prev[key], seen: true, until: Date.now() + RUNNING_MAX_MS } }
                        : prev));
                }
            })
            .catch((err: unknown) => {
                if (!current() || n < s.applied) return;
                if (isGone(err)) { s.applied = n; gone(); }
                // Otherwise the next poll tries again.
            });
    }, [change, drop]);

    const active = Object.values(pending).some(p => !p.reserved);
    useEffect(() => {
        if (!active) return;
        const timer = setInterval(() => {
            const now = Date.now();
            for (const [key, p] of Object.entries(pendingRef.current)) {
                if (p.reserved) continue;
                if (now > p.until) { drop(key, p.id); notifyLibraryChanged(); } else read(p);
            }
        }, POLL_INTERVAL_MS);
        return () => clearInterval(timer);
    }, [active, read, drop]);

    const wait = (ref: SyncRef, source: Source, reserved: boolean, seen: boolean): Pending => ({
        ...ref, id: ++nextId.current, reserved, marker: markerOf(source), status: source.status,
        until: Date.now() + (seen ? RUNNING_MAX_MS : AWAIT_SYNC_MS), seen,
    });

    /**
     * Asks the topic to sync the source; `source` is how it looks now. The
     * source counts as syncing from the click, so a second click (also after
     * Back from an entry) sends nothing. Rejects as the request does.
     */
    const sync = useCallback(async (ref: SyncRef, source: Source) => {
        const key = syncKey(ref);
        if (pendingRef.current[key]) return;
        const reserved = wait(ref, source, true, false);
        change(prev => ({ ...prev, [key]: reserved }));
        try {
            await startSync(ref.kbId, ref.kind, ref.sourceId);
        } catch (err) {
            drop(key, reserved.id);
            throw err;
        }
        change(prev => (prev[key]?.id === reserved.id ? { ...prev, [key]: { ...reserved, reserved: false, until: Date.now() + AWAIT_SYNC_MS } } : prev));
    }, [change, drop]);

    /** Follows a sync that already runs (the source was read as syncing) until it lands. */
    const follow = useCallback((ref: SyncRef, source: Source) => {
        const key = syncKey(ref);
        change(prev => (key in prev ? prev : { ...prev, [key]: wait(ref, source, false, true) }));
    }, [change]);

    const isSyncing = useCallback((ref: SyncRef) => syncKey(ref) in pending, [pending]);

    return { sync, follow, isSyncing };
}
