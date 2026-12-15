import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { userErrorMessage } from '../../utils/userErrors';
import type { LibraryFile, LibrarySource } from '../../hooks/useLibraryFiles';
import type { KbFileRef } from './useLibraryPreview';
import type { PreviewBack } from '../preview/PreviewHeader';
import { SourcePreviewDialogs, type SourcePreviewTarget } from './SourcePreviewDialogs';
import { canManageSources, loadSyncedSource } from './syncedSourceApi';
import { syncKey, useLibrarySourceSyncs, type SyncRead, type SyncRef } from './useLibrarySourceSyncs';
import type { SourceDetailsTarget } from '../sources/sourceDetails';
import type { FileEntry } from '../../types';

type Synced = Extract<SourcePreviewTarget, { kind: 'synced' }>;
const refOf = (o: Synced): SyncRef => ({ kbId: o.kbId, kind: o.target.kind, sourceId: o.target.source.id });

const SYNC_TOAST: Record<SourceDetailsTarget['kind'], { ok: 'rssPollTriggered' | 'confluenceSyncTriggered' | 'gitRepoSyncTriggered' | 'webSourceSyncTriggered'; fail: 'rssPollFailed' | 'confluenceSyncFailed' | 'gitRepoSyncFailed' | 'webSourceSyncFailed' }> = {
    rss: { ok: 'rssPollTriggered', fail: 'rssPollFailed' },
    confluence: { ok: 'confluenceSyncTriggered', fail: 'confluenceSyncFailed' },
    git: { ok: 'gitRepoSyncTriggered', fail: 'gitRepoSyncFailed' },
    web: { ok: 'webSourceSyncTriggered', fail: 'webSourceSyncFailed' },
};

export interface SourcePreviewOptions {
    /** The caller's library files: a crawl's pages are among them. */
    files: LibraryFile[];
    /** Opens a library file's preview (a crawled page); focus returns to `returnFocus`, `back` leads to the crawl. */
    openPreview: (file: LibraryFile, returnFocus?: HTMLElement | null, back?: PreviewBack) => void;
    /** Opens a topic file's preview (a feed, space or repository entry); `back` leads to the source. */
    openKbFile: (file: KbFileRef, returnFocus?: HTMLElement | null, back?: PreviewBack) => void;
}

/**
 * The preview of a synced source in the library, as the sources list opens
 * it: a feed, space or repository opens its details dialog (read through the
 * topic's own routes, from the first subscribing topic), with its entries,
 * as does a web source (a crawl, a fetched page). Pages crawled before
 * crawls were recorded (no source in a topic) list from the library. An
 * entry opens its own preview. Whoever may manage the topic's sources can
 * sync the source from here, as in the topic.
 */
export function useSourcePreview({ files, openPreview, openKbFile }: SourcePreviewOptions): {
    /** `returnFocus`: the control focus goes back to when the preview closes (else the focused one). */
    openSource: (source: LibrarySource, name: string, returnFocus?: HTMLElement | null) => void;
    /** Drops the open preview and any load in flight, without moving focus (another preview opens). */
    cancel: () => void;
    sourceHost: ReactNode;
} {
    const { t } = useTheme();
    const toast = useToast();
    const [open, setOpen] = useState<SourcePreviewTarget | null>(null);
    // A slow load that finishes after another open or a close shows nothing.
    const generation = useRef(0);
    // Focus goes back to the control that opened the preview, also through an entry's preview.
    const opener = useRef<HTMLElement | null>(null);
    useEffect(() => () => { generation.current += 1; }, []);
    const cancel = useCallback(() => { generation.current += 1; opener.current = null; setOpen(null); }, []);
    const close = useCallback(() => {
        const back = opener.current;
        cancel();
        if (back?.isConnected) requestAnimationFrame(() => back.focus());
    }, [cancel]);
    // Hands the opener on to an entry's preview, which closes this one.
    const handOff = useCallback(() => {
        const back = opener.current;
        cancel();
        return back;
    }, [cancel]);

    // The source last opened, as last read: Back from an entry shows it so,
    // or not at all once it is gone. Reads of other followed syncs only go to
    // the library row.
    const session = useRef<{ key: string; read: { target: SourceDetailsTarget; files: FileEntry[] }; gone: boolean } | null>(null);
    // A poll's read carries only the source: the entries shown stay until a
    // read with entries replaces them.
    const onRead = useCallback((ref: SyncRef, loaded: SyncRead) => {
        if (session.current?.key === syncKey(ref)) session.current.read = { ...session.current.read, ...loaded };
        setOpen(prev => (prev?.kind === 'synced' && syncKey(refOf(prev)) === syncKey(ref) ? { ...prev, ...loaded } : prev));
    }, []);
    const openRef = useRef(open);
    useEffect(() => { openRef.current = open; });
    const onGone = useCallback((ref: SyncRef) => {
        if (session.current?.key === syncKey(ref)) session.current.gone = true;
        const o = openRef.current;
        if (o?.kind === 'synced' && syncKey(refOf(o)) === syncKey(ref)) {
            toast.error(t('previewLoadError'));
            close();
        }
    }, [close, t, toast]);
    const { sync, follow, isSyncing } = useLibrarySourceSyncs({ onRead, onGone });
    const openSource = useCallback((source: LibrarySource, name: string, returnFocus?: HTMLElement | null) => {
        const run = ++generation.current;
        opener.current = returnFocus ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
        const sub = source.kbs.find(k => k.sourceId);
        if (source.kind === 'crawl' && !sub?.sourceId) {
            const ids = new Set(source.fileIds ?? []);
            setOpen({ kind: 'crawl', name, source, pages: files.filter(f => ids.has(f.id)) });
            return;
        }
        if (!sub?.sourceId) return;
        const kind = source.kind === 'crawl' ? 'web' as const : source.kind;
        // Read from the first subscribing topic where the caller may sync it,
        // else from the first one, without Sync. The topics are asked at
        // once, so opening waits for one round trip however many there are.
        const subs = source.kbs.filter((k): k is typeof k & { sourceId: string } => !!k.sourceId);
        const pick = async () => {
            const rights = await Promise.all(subs.map(k => canManageSources(k.kbId)));
            if (run !== generation.current) return null;
            const i = rights.indexOf(true);
            return i >= 0 ? { sub: subs[i], canSync: true } : { sub: subs[0], canSync: false };
        };
        pick().then(async (picked) => {
            if (!picked || run !== generation.current) return;
            const { sub: { kbId, sourceId }, canSync } = picked;
            const loaded = await loadSyncedSource(kbId, kind, sourceId);
            if (run !== generation.current) return;
            if (!loaded) { toast.error(t('previewLoadError')); return; }
            const ref = { kbId, kind, sourceId };
            session.current = { key: syncKey(ref), read: loaded, gone: false };
            if (loaded.target.source.status === 'syncing') follow(ref, loaded.target.source);
            setOpen({ kind: 'synced', name, source, target: loaded.target, files: loaded.files, kbId, canSync });
        }).catch((err) => { if (run === generation.current) toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })); });
    }, [files, follow, t, toast]);


    const startSync = useCallback(async () => {
        const o = openRef.current;
        if (o?.kind !== 'synced') return;
        const kind = o.target.kind;
        try {
            await sync(refOf(o), o.target.source);
            toast.success(t(SYNC_TOAST[kind].ok));
        } catch (err: unknown) {
            toast.error(userErrorMessage(err, t, { fallbackKey: SYNC_TOAST[kind].fail }));
        }
    }, [sync, t, toast]);

    // While a started sync is awaited, the source shows as syncing, without
    // the previous run's counters (the worker sets "syncing" only once it
    // picks the job up).
    const shownOpen = useMemo<SourcePreviewTarget | null>(() => {
        if (open?.kind !== 'synced' || !isSyncing(refOf(open))) return open;
        const src = open.target.source;
        if (src.status !== 'active' && src.status !== 'error') return open;
        const counters = 'syncProgress' in src ? { syncProgress: 0, syncTotal: 0 } : {};
        return { ...open, target: { ...open.target, source: { ...src, status: 'syncing', ...counters } } as SourceDetailsTarget };
    }, [open, isSyncing]);

    // An entry's preview leads back to its source („‹ Gecrawlte Seiten · Plone"),
    // as the sources list does: the list shows again as it was last read,
    // with the same opener for the final close.
    const backTo = (back: HTMLElement | null): PreviewBack | undefined => {
        if (!open) return undefined;
        const shown = open;
        return {
            trail: [shown.name],
            onBack: () => {
                generation.current += 1;
                opener.current = back;
                if (shown.kind !== 'synced') { setOpen(shown); return; }
                const last = session.current?.key === syncKey(refOf(shown)) ? session.current : null;
                if (last?.gone) {
                    // Deleted or no longer accessible while the entry was open.
                    toast.error(t('previewLoadError'));
                    opener.current = null;
                    if (back?.isConnected) requestAnimationFrame(() => back.focus());
                    return;
                }
                setOpen(last ? { ...shown, ...last.read } : shown);
            },
        };
    };
    const kbId = open?.kind === 'synced' ? open.kbId : '';
    const sourceHost = (
        <SourcePreviewDialogs
            open={shownOpen}
            onClose={close}
            onOpenEntry={(f) => { const back = handOff(); openKbFile({ id: f.id, name: f.name, mime: f.type, kbId, origin: f.origin }, back, backTo(back)); }}
            onOpenPage={(f) => { const back = handOff(); openPreview(f, back, backTo(back)); }}
            onSync={startSync}
        />
    );
    return { openSource, cancel, sourceHost };
}
