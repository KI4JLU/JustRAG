import { lazy, Suspense } from 'react';
import type { FileEntry } from '../../types';
import type { LibraryFile, LibrarySource } from '../../hooks/useLibraryFiles';
import type { SourceDetailsTarget } from '../sources/sourceDetails';

const SourceDetailsModal = lazy(() => import('../sources/SourceDetailsModal').then(m => ({ default: m.SourceDetailsModal })));

/** What useSourcePreview has open: a synced source with its entries, or older crawled pages from the library. */
export type SourcePreviewTarget =
    | { kind: 'synced'; name: string; source: LibrarySource; target: SourceDetailsTarget; files: FileEntry[]; kbId: string }
    | { kind: 'crawl'; name: string; source: LibrarySource; pages: LibraryFile[] };

/** The dialogs of a synced source's preview (useSourcePreview opens them). */
export function SourcePreviewDialogs({ open, onClose, onOpenEntry, onOpenPage }: {
    open: SourcePreviewTarget | null;
    onClose: () => void;
    onOpenEntry: (file: FileEntry) => void;
    onOpenPage: (file: LibraryFile) => void;
}) {
    return (
        <Suspense fallback={null}>
            {open?.kind === 'synced' && (
                <SourceDetailsModal target={open.target} files={open.files} onOpenFile={onOpenEntry} onClose={onClose} />
            )}
            {open?.kind === 'crawl' && <CrawlDetails open={open} onClose={onClose} onOpenPage={onOpenPage} />}
        </Suspense>
    );
}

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
