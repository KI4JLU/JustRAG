import { lazy, Suspense } from 'react';
import type { PdfFocus } from '../../utils/passageMarks';
import type { PreviewBack } from '../preview/PreviewHeader';
import type { WebsiteSync } from '../sources/sourceDetails';

const PdfPreviewModal = lazy(() => import('../preview/PdfPreviewModal').then(m => ({ default: m.PdfPreviewModal })));
const MediaPreviewModal = lazy(() => import('../preview/MediaPreviewModal').then(m => ({ default: m.MediaPreviewModal })));
const TablePreviewDialog = lazy(() => import('../tablePreview/TablePreviewDialog').then(m => ({ default: m.TablePreviewDialog })));
const TextSourceViewer = lazy(() => import('../sidebar/TextSourceModal').then(m => ({ default: m.TextSourceViewer })));

export type LibraryPreviewTarget = (
    | { kind: 'pdf'; id: string; name: string; downloadPath?: string; page?: number; focus?: PdfFocus }
    // `kbFile`: a topic's file (a synced source's entry), not a library file.
    | { kind: 'image' | 'audio' | 'video'; id: string; name: string; kbFile?: boolean }
    | {
        kind: 'text'; id: string; name: string; content: string; format: 'markdown' | 'text'; extracted: boolean;
        /** Where the file came from (`files.origin` / the library's): a web page or feed item is labelled as one. */
        origin?: string;
        /** Where the original downloads from; the library row by default (a source's entry: its topic copy). */
        downloadPath?: string;
    }
    | { kind: 'sheet'; name: string; kbId: string; copyId: string }
) & {
    /** The way back to the list the file was opened from (a crawl's pages, a feed's entries). */
    back?: PreviewBack;
};

/**
 * The dialogs of a library file's preview (useLibraryPreview opens them):
 * the sources list's own, reading the owner-only library routes.
 */
export function LibraryPreviewDialogs({ open, onClose: close, onLeave, canDownload = true, website }: {
    canDownload?: boolean;
    open: LibraryPreviewTarget | null;
    onClose: () => void;
    /** Closes the preview for its way back, without returning focus (the list it goes back to takes it). */
    onLeave: () => void;
    /** The sync of the single-page website whose page is file `fileId`. */
    website?: { fileId: string; sync: WebsiteSync } | null;
}) {
    const target = open?.back;
    const back = target && { trail: target.trail, onBack: () => { onLeave(); target.onBack(); } };
    return (
        <Suspense fallback={null}>
        {open?.kind === 'pdf' && (
            <PdfPreviewModal show onClose={close} fileId={open.id} fileName={open.name} page={open.page ?? 1} highlights={open.focus?.highlights} pages={open.focus?.pages} back={back}
                downloadPath={open.downloadPath ?? `/api/library/files/${open.id}/download`} canDownload={canDownload} />
        )}
        {(open?.kind === 'image' || open?.kind === 'audio' || open?.kind === 'video') && (
            <MediaPreviewModal show onClose={close} fileId={open.id} fileName={open.name} kind={open.kind} back={back} userFileId={open.kbFile ? undefined : open.id} canDownload={canDownload} />
        )}
        {open?.kind === 'text' && (
            <TextSourceViewer show onClose={close} fileId={open.id} fileName={open.name} content={open.content} format={open.format} back={back} origin={open.origin} websiteSync={website?.fileId === open.id ? website.sync : undefined}
                extractedFrom={open.extracted ? open.id : undefined}
                downloadPath={open.downloadPath ?? `/api/library/files/${open.id}/download`} canDownload={canDownload} />
        )}
        {/* The topic's tables; the original downloads from the library row, not from here. */}
        {open?.kind === 'sheet' && (
            <TablePreviewDialog show onClose={close} kbId={open.kbId} fileId={open.copyId} fileName={open.name} back={back} canDownload={false} />
        )}
        </Suspense>
    );
}
