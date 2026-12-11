import { lazy, Suspense, useCallback, useEffect, useMemo, useRef } from 'react';
import axios from 'axios';
import type { FileEntry } from '../../types';
import { notifyLibraryChanged, type LibraryFile, type LibrarySource } from '../../hooks/useLibraryFiles';
import type { SourceDetailsTarget } from '../sources/sourceDetails';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useSyncedSourcePolling } from '../../hooks/useSyncedSourcePolling';
import { userErrorMessage } from '../../utils/userErrors';
import { loadSyncedSource, startSync } from './syncedSourceApi';

const SourceDetailsModal = lazy(() => import('../sources/SourceDetailsModal').then(m => ({ default: m.SourceDetailsModal })));

/** What useSourcePreview has open: a synced source with its entries, or older crawled pages from the library. */
export type SourcePreviewTarget =
    | { kind: 'synced'; name: string; source: LibrarySource; target: SourceDetailsTarget; files: FileEntry[]; kbId: string;
        /** The caller may sync the source in its topic (capabilities.manageSources there). */
        canSync: boolean;
        /** A started sync is awaited until then (kept across an entry's preview). */
        syncPendingUntil?: number }
    | { kind: 'crawl'; name: string; source: LibrarySource; pages: LibraryFile[] };

/** The dialogs of a synced source's preview (useSourcePreview opens them). */
export function SourcePreviewDialogs({ open, onClose, onOpenEntry, onOpenPage, onUpdate, onGone }: {
    open: SourcePreviewTarget | null;
    onClose: () => void;
    /** A synced source's dialog re-read the source (or a sync started or ended). */
    onUpdate: (patch: SyncedPatch) => void;
    /** A synced source's topic no longer lists it, or the caller lost access. */
    onGone: () => void;
    onOpenEntry: (file: FileEntry) => void;
    onOpenPage: (file: LibraryFile) => void;
}) {
    return (
        <Suspense fallback={null}>
            {open?.kind === 'synced' && (
                <SyncedDetails key={`${open.kbId}:${open.target.source.id}`} open={open} onClose={onClose} onOpenEntry={onOpenEntry} onUpdate={onUpdate} onGone={onGone} />
            )}
            {open?.kind === 'crawl' && <CrawlDetails open={open} onClose={onClose} onOpenPage={onOpenPage} />}
        </Suspense>
    );
}

const SYNC_TOAST: Record<SourceDetailsTarget['kind'], { ok: 'rssPollTriggered' | 'confluenceSyncTriggered' | 'gitRepoSyncTriggered' | 'webSourceSyncTriggered'; fail: 'rssPollFailed' | 'confluenceSyncFailed' | 'gitRepoSyncFailed' | 'webSourceSyncFailed' }> = {
    rss: { ok: 'rssPollTriggered', fail: 'rssPollFailed' },
    confluence: { ok: 'confluenceSyncTriggered', fail: 'confluenceSyncFailed' },
    git: { ok: 'gitRepoSyncTriggered', fail: 'gitRepoSyncFailed' },
    web: { ok: 'webSourceSyncTriggered', fail: 'webSourceSyncFailed' },
};

/** Where the dialog's state lives (useSourcePreview), so Back from an entry restores it as it was last read. */
export type SyncedPatch = Partial<Pick<Extract<SourcePreviewTarget, { kind: 'synced' }>, 'target' | 'files' | 'syncPendingUntil'>>;

/** Gone for good: the topic no longer lists the source, or the caller lost access to it. */
const isGone = (err: unknown) => axios.isAxiosError(err) && (err.response?.status === 403 || err.response?.status === 404);

/** How long a started sync is awaited across Back from an entry (the poller's own wait). */
const PENDING_MS = 120_000;

/**
 * A synced source opened from the library: the topic's details dialog with
 * its Sync button (for whoever may manage the topic's sources), as the
 * topic's sources panel shows it. A started sync is followed in place: the
 * source and its entries are re-read until the sync lands. What is read goes
 * to the preview's owner (`onUpdate`), which keeps it across an entry's
 * preview.
 */
function SyncedDetails({ open, onClose, onOpenEntry, onUpdate, onGone }: {
    open: Extract<SourcePreviewTarget, { kind: 'synced' }>;
    onClose: () => void;
    onOpenEntry: (file: FileEntry) => void;
    onUpdate: (patch: SyncedPatch) => void;
    onGone: () => void;
}) {
    const { t } = useTheme();
    const toast = useToast();
    const { kbId } = open;
    const { kind, source: { id: sourceId } } = open.target;
    const alive = useRef(true);
    useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
    // Polls overlap (every 3 s); an answer older than the one applied is dropped.
    const sent = useRef(0);
    const applied = useRef(0);
    const forgetRef = useRef<(ids: string[]) => void>(() => {});

    const reload = useCallback(() => {
        const seq = ++sent.current;
        loadSyncedSource(kbId, kind, sourceId)
            .then(loaded => {
                if (!alive.current || seq < applied.current) return;
                applied.current = seq;
                if (!loaded) { onGone(); return; }
                onUpdate(loaded);
                // A web source counts no failures: a failed sync is its error status
                // (the topic's rule, useWebSources), which ends the wait.
                if (kind === 'web' && loaded.target.source.status === 'error') {
                    forgetRef.current([sourceId]);
                    onUpdate({ syncPendingUntil: undefined });
                }
            })
            .catch((err: unknown) => {
                if (alive.current && seq >= applied.current && isGone(err)) onGone();
                // Otherwise the next poll tries again; the dialog keeps what it shows.
            });
    }, [kbId, kind, sourceId, onUpdate, onGone]);

    // The poller's view of the source: a feed's stamp is its last poll.
    const s = open.target.source;
    const stamp = 'lastSyncedAt' in s ? s.lastSyncedAt : 'lastPolledAt' in s ? s.lastPolledAt : null;
    const failures = 'consecutiveFailures' in s ? s.consecutiveFailures : 0;
    const progress = 'syncProgress' in s ? { syncProgress: s.syncProgress, syncTotal: s.syncTotal } : null;
    const polled = useMemo(
        () => [{ id: s.id, status: s.status, lastSyncedAt: stamp, consecutiveFailures: failures, ...progress }],
        // eslint-disable-next-line react-hooks/exhaustive-deps -- progress is read through its two numbers
        [s.id, s.status, stamp, failures, progress?.syncProgress, progress?.syncTotal],
    );
    // One request pair re-reads source and entries, so it rides on the files
    // callback (called on every poll and once more when the sync has landed).
    const { sources: [shown], awaitSync, forget } = useSyncedSourcePolling({ sources: polled, kbId, fetchSources: noop, fetchFiles: reload });
    useEffect(() => { forgetRef.current = forget; }, [forget]);
    const target = useMemo(() => {
        if (shown.status === s.status) return open.target;
        // The optimistic "syncing" also resets the previous run's counters.
        const counters = 'syncProgress' in shown ? { syncProgress: shown.syncProgress, syncTotal: shown.syncTotal } : {};
        return { ...open.target, source: { ...open.target.source, status: shown.status, ...counters } } as SourceDetailsTarget;
    }, [open.target, shown, s.status]);

    // Back from an entry: re-read what may have changed meanwhile, and keep
    // waiting for a sync started before.
    const restored = useRef({ pending: open.syncPendingUntil, reload });
    useEffect(() => {
        const { pending, reload: first } = restored.current;
        if (pending === undefined) return;
        if (pending > Date.now()) awaitSync(sourceId);
        first();
    }, [awaitSync, sourceId]);

    const sync = useCallback(async () => {
        try {
            await startSync(kbId, kind, sourceId);
            toast.success(t(SYNC_TOAST[kind].ok));
            awaitSync(sourceId);
            onUpdate({ syncPendingUntil: Date.now() + PENDING_MS });
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: SYNC_TOAST[kind].fail }));
        }
    }, [kbId, kind, sourceId, awaitSync, onUpdate, t, toast]);

    // The sync landed: the library row (count, size, date) follows.
    const wasSyncing = useRef(false);
    useEffect(() => {
        const syncing = shown.status === 'syncing';
        if (wasSyncing.current && !syncing) {
            notifyLibraryChanged();
            onUpdate({ syncPendingUntil: undefined });
        }
        wasSyncing.current = syncing;
    }, [shown.status, onUpdate]);

    return (
        <SourceDetailsModal
            target={target}
            files={open.files}
            onOpenFile={onOpenEntry}
            onSync={open.canSync ? sync : undefined}
            onClose={onClose}
        />
    );
}

const noop = () => {};

/**
 * Pages crawled before crawls were recorded (a topic's „Gecrawlte Seiten"):
 * the web source dialog over the library files, each opening its preview.
 */
function CrawlDetails({ open, onClose, onOpenPage }: {
    open: Extract<SourcePreviewTarget, { kind: 'crawl' }>;
    onClose: () => void;
    onOpenPage: (file: LibraryFile) => void;
}) {
    const byId = new Map(open.pages.map(p => [p.id, p]));
    const entries: FileEntry[] = open.pages.map(p => ({
        id: p.id,
        name: p.name,
        type: p.mime,
        status: pageStatus(p),
        progress: 0,
        origin: p.origin ?? 'crawl',
        // Crawled when the crawl ran; a library copy made later (the library's move) is not that date.
        createdAt: open.source.createdAt,
    }));
    return (
        <SourceDetailsModal
            // No web source in a topic (crawled before crawls were recorded):
            // the same dialog, without a schedule of its own.
            target={{ kind: 'web', source: {
                id: '', kbId: open.source.kbs[0]?.kbId ?? '', kind: 'crawl', url: open.name, syncSchedule: 'manual',
                status: 'active', lastSyncedAt: null, nextSyncAt: null, createdAt: open.source.createdAt, pageCount: open.pages.length,
            } }}
            files={entries}
            onOpenFile={(f) => { const page = byId.get(f.id); if (page) onOpenPage(page); }}
            onClose={onClose}
        />
    );
}

/** A page's state, as its topic copies have it (the least finished one). */
function pageStatus(page: LibraryFile): FileEntry['status'] {
    const states = page.kbs.map(k => k.status);
    if (states.includes('error')) return 'error';
    if (states.includes('processing')) return 'processing';
    if (states.includes('pending')) return 'pending';
    return 'completed';
}
