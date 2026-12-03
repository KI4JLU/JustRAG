import { lazy, Suspense } from 'react';
import { Globe } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { formatRelative } from '../../utils/dates';
import { fillTemplate } from '../../utils/sourceDisplay';
import type { FileEntry } from '../../types';
import type { LibraryFile, LibrarySource } from '../../hooks/useLibraryFiles';
import type { SourceDetailsTarget } from '../sources/sourceDetails';
import { PreviewDialog } from '../preview/PreviewDialog';
import { fileBadge } from './fileKinds';

const SourceDetailsModal = lazy(() => import('../sources/SourceDetailsModal').then(m => ({ default: m.SourceDetailsModal })));

/** What useSourcePreview has open: a feed, space or repository with its entries, or a crawl with its pages. */
export type SourcePreviewTarget =
    | { kind: 'synced'; target: SourceDetailsTarget; files: FileEntry[]; kbId: string }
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
            {open?.kind === 'crawl' && <CrawlDialog open={open} onClose={onClose} onOpenPage={onOpenPage} />}
        </Suspense>
    );
}

/** A crawl's pages: the start URL, when it ran, and each page to open. */
function CrawlDialog({ open, onClose, onOpenPage }: {
    open: Extract<SourcePreviewTarget, { kind: 'crawl' }>;
    onClose: () => void;
    onOpenPage: (file: LibraryFile) => void;
}) {
    const { t, language } = useTheme();
    const n = open.pages.length;
    return (
        <PreviewDialog
            kind="text"
            icon={Globe}
            title={open.name}
            fileTitle={false}
            subtitle={`${fillTemplate(n === 1 ? t('filesSourceOneEntry') : t('filesSourceEntries'), { n })} · ${formatRelative(open.source.createdAt, language)}`}
            onClose={onClose}
        >
            <ul className="m-0 flex list-none flex-col p-0">
                {open.pages.map(page => (
                    <li key={page.id} className="border-b border-outline-variant">
                        {/* eslint-disable-next-line design-system/no-raw-ui-elements -- a text-only list row, as the source details' entry titles */}
                        <button
                            type="button"
                            className="flex w-full cursor-pointer items-center gap-3 border-0 bg-transparent px-6 py-3 text-left text-sm text-on-surface hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:outline-none"
                            onClick={() => onOpenPage(page)}
                        >
                            <span aria-hidden="true" className="inline-flex h-5 min-w-[30px] shrink-0 items-center justify-center rounded-[5px] bg-surface-container px-1 text-[9px] font-semibold tracking-wide text-on-surface-variant">
                                {fileBadge(page)}
                            </span>
                            <span className="truncate">{page.name}</span>
                        </button>
                    </li>
                ))}
            </ul>
        </PreviewDialog>
    );
}
