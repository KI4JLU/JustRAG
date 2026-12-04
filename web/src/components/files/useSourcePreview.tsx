import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { userErrorMessage } from '../../utils/userErrors';
import type { ConfluenceSource, FileEntry, GitRepoSource, RssFeed, WebSource } from '../../types';
import type { LibraryFile, LibrarySource } from '../../hooks/useLibraryFiles';
import type { KbFileRef } from './useLibraryPreview';
import type { PreviewBack } from '../preview/PreviewHeader';
import { SourcePreviewDialogs, type SourcePreviewTarget } from './SourcePreviewDialogs';

/** Where a topic lists each kind of synced source, and the files column that points at it. */
const LIST: Record<LibrarySource['kind'], { path: string; ofFile: (f: FileEntry) => string | null | undefined }> = {
    rss: { path: 'rss', ofFile: f => f.rssFeedId },
    confluence: { path: 'confluence-sources', ofFile: f => f.confluenceSourceId },
    git: { path: 'git-repos', ofFile: f => f.gitRepoSourceId },
    // A crawl or a fetched page: the topic's web sources.
    crawl: { path: 'web-sources', ofFile: f => f.webSourceId },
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
 * entry opens its own preview.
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
        const list = LIST[source.kind];
        Promise.all([
            axios.get<unknown>(`${API_BASE_URL}/api/kb/${sub.kbId}/${list.path}`),
            axios.get<unknown>(`${API_BASE_URL}/api/kb/${sub.kbId}/files?limit=10000`),
        ]).then(([srcRes, filesRes]) => {
            if (run !== generation.current) return;
            const all = Array.isArray(srcRes.data) ? srcRes.data as { id: string }[] : [];
            const found = all.find(s => s.id === sub.sourceId);
            if (!found) { toast.error(t('previewLoadError')); return; }
            const entries = (Array.isArray(filesRes.data) ? filesRes.data as FileEntry[] : []).filter(f => list.ofFile(f) === sub.sourceId);
            const target = source.kind === 'rss' ? { kind: 'rss' as const, source: found as RssFeed }
                : source.kind === 'confluence' ? { kind: 'confluence' as const, source: found as ConfluenceSource }
                    : source.kind === 'crawl' ? { kind: 'web' as const, source: found as WebSource }
                        : { kind: 'git' as const, source: found as GitRepoSource };
            setOpen({ kind: 'synced', name, source, target, files: entries, kbId: sub.kbId });
        }).catch((err) => { if (run === generation.current) toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })); });
    }, [files, t, toast]);

    // An entry's preview leads back to its source („‹ Gecrawlte Seiten · Plone"),
    // as the sources list does: the list shows again as it was (no reload),
    // with the same opener for the final close.
    const backTo = (back: HTMLElement | null): PreviewBack | undefined => {
        if (!open) return undefined;
        const shown = open;
        return {
            trail: [shown.name],
            onBack: () => {
                generation.current += 1;
                opener.current = back;
                setOpen(shown);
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
        />
    );
    return { openSource, cancel, sourceHost };
}
