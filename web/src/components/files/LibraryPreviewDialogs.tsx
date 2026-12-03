import { lazy, Suspense } from 'react';

const PdfPreviewModal = lazy(() => import('../preview/PdfPreviewModal').then(m => ({ default: m.PdfPreviewModal })));
const MediaPreviewModal = lazy(() => import('../preview/MediaPreviewModal').then(m => ({ default: m.MediaPreviewModal })));
const TablePreviewDialog = lazy(() => import('../tablePreview/TablePreviewDialog').then(m => ({ default: m.TablePreviewDialog })));
const TextSourceViewer = lazy(() => import('../sidebar/TextSourceModal').then(m => ({ default: m.TextSourceViewer })));

export type LibraryPreviewTarget =
    | { kind: 'pdf'; id: string; name: string; downloadPath?: string }
    // `kbFile`: a topic's file (a synced source's entry), not a library file.
    | { kind: 'image' | 'audio' | 'video'; id: string; name: string; kbFile?: boolean }
    | {
        kind: 'text'; id: string; name: string; content: string; format: 'markdown' | 'text'; extracted: boolean;
        /** Where the original downloads from; the library row by default (a source's entry: its topic copy). */
        downloadPath?: string;
    }
    | { kind: 'sheet'; name: string; kbId: string; copyId: string };

/**
 * The dialogs of a library file's preview (useLibraryPreview opens them):
 * the sources list's own, reading the owner-only library routes.
 */
export function LibraryPreviewDialogs({ open, onClose: close }: { open: LibraryPreviewTarget | null; onClose: () => void }) {
    return (
        <Suspense fallback={null}>
        {open?.kind === 'pdf' && (
            <PdfPreviewModal show onClose={close} fileId={open.id} fileName={open.name} page={1}
                downloadPath={open.downloadPath ?? `/api/library/files/${open.id}/download`} canDownload />
        )}
        {(open?.kind === 'image' || open?.kind === 'audio' || open?.kind === 'video') && (
            <MediaPreviewModal show onClose={close} fileId={open.id} fileName={open.name} kind={open.kind} userFileId={open.kbFile ? undefined : open.id} canDownload />
        )}
        {open?.kind === 'text' && (
            <TextSourceViewer show onClose={close} fileName={open.name} content={open.content} format={open.format}
                extractedFrom={open.extracted ? open.id : undefined}
                downloadPath={open.downloadPath ?? `/api/library/files/${open.id}/download`} canDownload />
        )}
        {/* The topic's tables; the original downloads from the library row, not from here. */}
        {open?.kind === 'sheet' && (
            <TablePreviewDialog show onClose={close} kbId={open.kbId} fileId={open.copyId} fileName={open.name} canDownload={false} />
        )}
        </Suspense>
    );
}
