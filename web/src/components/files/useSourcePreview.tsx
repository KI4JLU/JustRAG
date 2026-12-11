import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { userErrorMessage } from '../../utils/userErrors';
import type { LibraryFile, LibrarySource } from '../../hooks/useLibraryFiles';
import type { KbFileRef } from './useLibraryPreview';
import type { PreviewBack } from '../preview/PreviewHeader';
import { SourcePreviewDialogs, type SourcePreviewTarget, type SyncedPatch } from './SourcePreviewDialogs';
import { canManageSources, loadSyncedSource } from './syncedSourceApi';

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
        // Read from the first subscribing topic where the caller may sync it
        // (asked one topic at a time, so the usual case costs one request),
        // else from the first one, without Sync.
        const subs = source.kbs.filter((k): k is typeof k & { sourceId: string } => !!k.sourceId);
        const pick = async () => {
            for (const k of subs) {
                if (run !== generation.current) return null;
                if (await canManageSources(k.kbId)) return { sub: k, canSync: true };
            }
            return { sub: subs[0], canSync: false };
        };
        pick().then(async (picked) => {
            if (!picked || run !== generation.current) return;
            const { sub: { kbId, sourceId }, canSync } = picked;
            const loaded = await loadSyncedSource(kbId, kind, sourceId);
            if (run !== generation.current) return;
            if (!loaded) { toast.error(t('previewLoadError')); return; }
            setOpen({ kind: 'synced', name, source, target: loaded.target, files: loaded.files, kbId, canSync });
        }).catch((err) => { if (run === generation.current) toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })); });
    }, [files, t, toast]);

    // The synced source's dialog keeps what it last read here, so Back shows that.
    const update = useCallback((patch: SyncedPatch) => {
        setOpen(prev => (prev?.kind === 'synced' ? { ...prev, ...patch } : prev));
    }, []);
    const gone = useCallback(() => {
        toast.error(t('previewLoadError'));
        close();
    }, [close, t, toast]);

    // An entry's preview leads back to its source („‹ Gecrawlte Seiten · Plone"),
    // as the sources list does: the list shows again as it was last read (a
    // synced source then re-reads it), with the same opener for the final close.
    const backTo = (back: HTMLElement | null): PreviewBack | undefined => {
        if (!open) return undefined;
        const shown = open;
        return {
            trail: [shown.name],
            onBack: () => {
                generation.current += 1;
                opener.current = back;
                // A set syncPendingUntil (0 = no sync awaited) tells the synced
                // dialog it was restored, so it re-reads the source once.
                setOpen(shown.kind === 'synced' ? { ...shown, syncPendingUntil: shown.syncPendingUntil ?? 0 } : shown);
            },
        };
    };
    const kbId = open?.kind === 'synced' ? open.kbId : '';
    const sourceHost = (
        <SourcePreviewDialogs
            open={open}
            onClose={close}
            onOpenEntry={(f) => { const back = handOff(); openKbFile({ id: f.id, name: f.name, mime: f.type, kbId, origin: f.origin }, back, backTo(back)); }}
            onOpenPage={(f) => { const back = handOff(); openPreview(f, back, backTo(back)); }}
            onUpdate={update}
            onGone={gone}
        />
    );
    return { openSource, cancel, sourceHost };
}
