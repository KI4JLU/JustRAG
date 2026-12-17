import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import axios from 'axios';
import { ChevronDown, ChevronUp, ExternalLink, SquareArrowOutUpRight } from 'lucide-react';
import { Button, buttonVariants, cn } from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import type { SourcePanelTarget } from '../../contexts/SourcePanelContext';
import { formatPageRanges } from '../../utils/citations';
import { SOURCE_KIND_LABEL_KEY, fillTemplate, originUrlOf } from '../../utils/sourceDisplay';
import { SourceExcerpt } from './SourceExcerpt';
import { SourceNumber } from './SourcePreview';
import { previewKindOf } from '../../utils/previewKind';
import { passageMarkTexts, type PdfFocus } from '../../utils/passageMarks';
import { refreshSourceVersion, useSourceVersion } from '../../hooks/useSourceVersion';
import { sourceVersionTargets, type SourceTarget } from '../../utils/sourceVersionTargets';

interface SourcePanelProps {
    target: SourcePanelTarget;
    onClose: () => void;
    /** Moves to another cited passage (an index into target.source.passages). */
    onPassage: (passage: number) => void;
    /** Shows another target — the ↑ / ↓ step to the previous / next chip of the answer. */
    onNavigate: (target: SourcePanelTarget) => void;
    /** The file's origin (`files.origin`: confluence, rss, upload, …), when the source list is visible. */
    fileOrigin?: string;
    /** The cited file's stored MIME type, when the KB's file list has it. */
    fileType?: string;
    /** Opens the document preview modal (needs previewSources): the cited pages, the passage marked. */
    onPdfOpen?: (fileId: string, fileName: string, page: number, focus?: PdfFocus) => void;
    onPreviewSource?: (fileId: string, fileName: string) => void;
    /**
     * Opens the reader's own file (a chat attachment: a source with a
     * userFileId and no KB file) from the library routes. Not gated by the
     * topic's source rights: it is the reader's own file.
     */
    onPreviewUserFile?: (file: { userFileId: string; name: string }) => void;
    /** Whether the file may be read for the in-app preview (previewSources). */
    canPreview: boolean;
    /** Whether the original may be downloaded (downloadSources). */
    canDownload: boolean;
    /**
     * Asks the chat about a keyword of a Git article's metadata header. The
     * panel closes, so the new answer is in view. Without it the keywords are
     * plain chips (a read-only chat copy).
     */
    onAskAbout?: (keyword: string) => void;
}

async function downloadFile(fileId: string, fileName: string) {
    const res = await axios.get(`${API_BASE_URL}/api/files/${fileId}/download`, { responseType: 'blob' });
    const url = URL.createObjectURL(res.data as Blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = fileName;
    a.click();
    URL.revokeObjectURL(url);
}

// Feed items and imported pages carry their origin as a "Source: <url>"
// header line in the stored text; a cited passage often is not the first
// one, so the file is read once when it may carry it.
function useOriginUrl(target: SourcePanelTarget, fileOrigin: string | undefined, canPreview: boolean): string | undefined {
    const { source } = target;
    // A web page the agent read opens at its own, server-checked address;
    // a "Source:" line in its text is page content, never a link target.
    const inPassages = useMemo(() => source.url
        ? (/^https?:\/\//i.test(source.url) ? source.url : undefined)
        : source.passages.map(p => originUrlOf(p.content ?? '')).find(Boolean), [source]);
    const mayCarry = !inPassages && canPreview && !!source.fileId
        && (fileOrigin === 'confluence' || fileOrigin === 'rss')
        && (source.kind === 'markdown' || source.kind === 'text' || source.kind === 'document');
    const [fetched, setFetched] = useState<{ fileId: string; url?: string } | null>(null);
    useEffect(() => {
        if (!mayCarry || !source.fileId) return;
        let cancelled = false;
        const fileId = source.fileId;
        axios.get(`${API_BASE_URL}/api/files/${fileId}/preview`, { responseType: 'text' })
            .then((res) => { if (!cancelled) setFetched({ fileId, url: originUrlOf(String(res.data).slice(0, 4000)) }); })
            .catch(() => { if (!cancelled) setFetched({ fileId }); });
        return () => { cancelled = true; };
    }, [mayCarry, source.fileId]);
    return inPassages ?? (fetched && fetched.fileId === source.fileId ? fetched.url : undefined);
}

/**
 * „In Quelle öffnen": one cited source beside the answer (non-modal, the
 * answer stays readable and its cited paragraph marked). It opens at the
 * passage the chip pointed at; every passage the answer cites from this
 * source is listed in document order, the active one strong, the others
 * light, with "1 von N" to step through them. ⤢ opens the full document
 * preview.
 */
export function SourcePanel({ target, onClose, onPassage, onNavigate, fileOrigin, fileType, onPdfOpen, onPreviewSource, onPreviewUserFile, canPreview, canDownload, onAskAbout }: SourcePanelProps) {
    const { t } = useTheme();
    // Git articles open with a metadata list; an unknown origin (no
    // seeSources) is let through, the list's shape is specific enough.
    const showMetadata = fileOrigin === undefined || fileOrigin === 'git';
    const askAbout = useMemo(
        () => (onAskAbout ? (keyword: string) => { onAskAbout(keyword); onClose(); } : undefined),
        [onAskAbout, onClose],
    );
    const { source, passage, spans, citing, focus } = target;
    const originUrl = useOriginUrl(target, fileOrigin, canPreview);

    // Document order where the pages say it, else the order the answer cites them.
    const order = useMemo(() => source.passages
        .map((p, i) => ({ i, page: p.pages?.[0] ?? Number.MAX_SAFE_INTEGER }))
        .sort((a, b) => a.page - b.page || a.i - b.i)
        .map(x => x.i), [source]);
    const total = order.length;

    // ↑ / ↓ walk the answer's inline chips in reading order, across sources:
    // the panel follows to that chip's source and passage, and the answer
    // marks that chip's sentence. Opened from the source list (no chip), the
    // walk starts at this source's first chip.
    const markers = target.markers ?? [];
    const markerIndex = target.occ != null
        ? markers.findIndex(m => m.occ === target.occ)
        : markers.findIndex(m => m.n === source.n);
    const stepTo = (i: number) => {
        const m = markers[i];
        const cited = m && target.model?.cited[m.n - 1];
        if (!m || !cited) return;
        onNavigate({ ...target, source: cited, passage: Math.max(0, cited.rawNumbers.indexOf(m.raw)), occ: m.occ, focus: undefined });
    };

    const refs = useRef<Map<number, HTMLElement>>(new Map());
    // Scroll to the first highlight of the active passage (the passage itself
    // when nothing is marked) — after the panel has laid out, and once more
    // when its slide-in has settled, so a tall passage does not leave the
    // mark below the fold.
    useEffect(() => {
        const go = () => {
            const section = refs.current.get(passage);
            (section?.querySelector('mark') ?? section)?.scrollIntoView?.({ block: 'center', behavior: 'smooth' });
        };
        const frame = requestAnimationFrame(go);
        const late = setTimeout(go, 350);
        return () => { cancelAnimationFrame(frame); clearTimeout(late); };
    }, [passage, source, focus]);

    const activePages = source.passages[passage]?.pages;
    // ⤢ opens the full preview when the file has one (the shared decision,
    // utils/previewKind); a file without one keeps the panel as its view.
    // A replace may have removed the cited copy since the answer (Atlas#242):
    // what opens and downloads is decided by sourceVersionTargets, and asked
    // again on each action, as a replace may finish while the panel is open.
    const { version, loading: versionLoading } = useSourceVersion(source.fileId);
    const targets = sourceVersionTargets(version, source.fileId, source.fileName, fileType);
    const versionNotice = targets.notice ? t(targets.notice) : '';
    const fresh = async () => (source.fileId
        ? sourceVersionTargets(await refreshSourceVersion(source.fileId), source.fileId, source.fileName, fileType)
        : targets);
    const viewerFor = (target: SourceTarget) => {
        const kind = previewKindOf({ name: target.name, type: target.type });
        return kind !== null && (kind === 'pdf' ? !!onPdfOpen : !!onPreviewSource) ? kind : null;
    };
    // A chat attachment has no KB file: it opens from the library (Atlas#142).
    const ownFile = !source.fileId && source.userFileId && onPreviewUserFile
        && previewKindOf({ name: source.fileName }) !== null
        ? { userFileId: source.userFileId, name: source.fileName } : null;
    const canFullView = !!ownFile || (!!targets.preview && viewerFor(targets.preview) !== null);
    const openFullView = async () => {
        if (ownFile) {
            onPreviewUserFile?.(ownFile);
            return;
        }
        const target = (await fresh()).preview;
        if (!target) return;
        const kind = viewerFor(target);
        if (kind === 'pdf' && !target.redirected) {
            // The full view shows only the passage's own pages (Sten, 2026-11-24)
            // and marks on them what the panel marks.
            const raw = source.rawNumbers[passage];
            const texts = passageMarkTexts(source.passages[passage]?.content ?? '', spans?.get(raw), focus || citing?.get(raw));
            const pages = activePages && activePages.length > 0 ? activePages : undefined;
            const highlights = pages
                ? pages.flatMap(page => texts.map(text => ({ text, page })))
                : texts.map(text => ({ text }));
            onPdfOpen?.(target.id, target.name, pages?.[0] || 1, { highlights, pages });
        }
        else if (kind === 'pdf') onPdfOpen?.(target.id, target.name, 1);
        else if (kind) onPreviewSource?.(target.id, target.name);
    };
    const canDownloadFile = canDownload && !!targets.download;
    const download = async () => {
        const target = (await fresh()).download;
        if (target) await downloadFile(target.id, target.name).catch(() => {});
    };
    const meta = `${t(SOURCE_KIND_LABEL_KEY[source.kind])} · ${t('sourcePanelReadOnly')}`;

    const headerActions = (
        <>
            {canFullView && (
                <Button type="button" variant="ghost" size="icon" aria-label={t('sourcePanelFullView')} title={t('sourcePanelFullView')} disabled={versionLoading} onClick={() => { void openFullView(); }}>
                    <SquareArrowOutUpRight className="size-4" aria-hidden="true" />
                </Button>
            )}
        </>
    );

    const title = (titleNode: ReactNode, metaNode: ReactNode) => (
        <div className="flex min-w-0 flex-1 items-center gap-3">
            <SourceNumber n={source.n} active />
            <div className="min-w-0 flex-1">
                {titleNode}
                {metaNode}
            </div>
            {headerActions}
        </div>
    );

    const body = (
        <>
            <div className="flex shrink-0 items-center gap-2 border-b border-outline-variant bg-surface-container-low px-4 py-2 text-sm text-on-surface-variant">
                <span className="min-w-0 flex-1 truncate">
                    {total === 1 ? t('sourcePanelPassagesOne') : fillTemplate(t('sourcePanelPassages'), { count: total })}
                </span>
                {markers.length > 1 && markerIndex >= 0 && (
                    <>
                        <span className="shrink-0 tabular-nums text-on-surface" aria-live="polite">
                            {fillTemplate(t('sourcePanelMarker'), { current: markerIndex + 1, total: markers.length })}
                        </span>
                        <Button type="button" variant="outline" size="icon" aria-label={t('sourcePanelPreviousMarker')} disabled={markerIndex === 0} onClick={() => stepTo(markerIndex - 1)}>
                            <ChevronUp className="size-4" aria-hidden="true" />
                        </Button>
                        <Button type="button" variant="outline" size="icon" aria-label={t('sourcePanelNextMarker')} disabled={markerIndex >= markers.length - 1} onClick={() => stepTo(markerIndex + 1)}>
                            <ChevronDown className="size-4" aria-hidden="true" />
                        </Button>
                    </>
                )}
            </div>
            {/* Mounted while empty, so the notice is announced when it arrives. */}
            <div className={cn('flex shrink-0 flex-wrap items-center gap-2 border-b border-outline-variant bg-surface-container px-4 py-2 text-sm text-on-surface', !versionNotice && 'sr-only')}>
                <span role="status" className="min-w-0 flex-1">{versionNotice}</span>
                {targets.newer && onPreviewSource && (
                    <Button type="button" variant="outline" size="sm" onClick={() => onPreviewSource(targets.newer!.id, targets.newer!.name)}>
                        {t('sourceVersionOpenNew')}
                    </Button>
                )}
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto p-4">
                <ol className="m-0 flex list-none flex-col gap-2 p-0">
                    {order.map((pi) => {
                        const p = source.passages[pi];
                        const active = pi === passage;
                        const raw = source.rawNumbers[pi];
                        return (
                            <li key={raw} className="flex flex-col gap-2">
                                <span className="px-4 text-xs text-on-surface-variant" aria-hidden="true">[…]</span>
                                <section
                                    ref={(el) => { if (el) refs.current.set(pi, el); else refs.current.delete(pi); }}
                                    aria-current={active ? 'location' : undefined}
                                    className={cn(
                                        'rounded-lg p-4 text-sm text-on-surface',
                                        active ? 'bg-surface-container-lowest' : 'cursor-pointer bg-surface-container-low',
                                    )}
                                    onClick={active ? undefined : () => onPassage(pi)}
                                    onKeyDown={active ? undefined : (e) => { if (e.key === 'Enter') onPassage(pi); }}
                                    tabIndex={active ? -1 : 0}
                                >
                                    {p.pages && p.pages.length > 0 && (
                                        <div className="mb-2 text-xs text-on-surface-variant">{t('pageAbbrev')} {formatPageRanges(p.pages)}</div>
                                    )}
                                    <SourceExcerpt
                                        content={p.content ?? ''}
                                        span={spans?.get(raw)}
                                        focus={(active && focus) || citing?.get(raw)}
                                        metadata={showMetadata}
                                        onKeyword={askAbout}
                                    />
                                </section>
                            </li>
                        );
                    })}
                    <li className="px-4 text-xs text-on-surface-variant" aria-hidden="true">[…]</li>
                </ol>
            </div>
            <div className="flex shrink-0 justify-end gap-2 border-t border-outline-variant px-4 py-3">
                <Button type="button" variant="outline" size="sm" onClick={onClose}>{t('sourcePanelBack')}</Button>
                {/* An online source (Confluence, crawl, RSS …) is opened at its origin; only a
                    file without one is offered for download. */}
                {originUrl ? (
                    <a href={originUrl} target="_blank" rel="noopener noreferrer" className={buttonVariants({ size: 'sm' })}>
                        <ExternalLink className="size-3.5" aria-hidden="true" />
                        {fileOrigin === 'confluence' ? t('openInConfluence') : t('openOriginal')}
                    </a>
                ) : canDownloadFile && (
                    <Button type="button" size="sm" disabled={versionLoading} onClick={() => { void download(); }}>
                        {t('sourcePanelDownload')}
                    </Button>
                )}
            </div>
        </>
    );

    // The content of a tab in the chat's side panel (ChatView): the panel
    // brings the column, the tab and its ✕; this is what the tab shows.
    return (
        <section aria-label={t('sourcePanelLabel')} className="flex min-h-0 flex-1 flex-col bg-surface">
            <div className="flex h-14 shrink-0 items-center gap-2 border-b border-outline-variant px-4">
                {title(
                    <div className="truncate text-base font-semibold text-on-surface">{source.title}</div>,
                    <div className="truncate text-xs text-on-surface-variant">{meta}</div>,
                )}
            </div>
            <div className="flex min-h-0 flex-1 flex-col">{body}</div>
        </section>
    );
}
