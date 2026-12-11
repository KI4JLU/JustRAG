import { previewKindOf } from '../../utils/previewKind';
import { sourceTypeLabel } from '../sidebar/sourceIconFor';
import type { LibraryFile } from '../../hooks/useLibraryFiles';

/** The type filter chips of the Dateien view. „Web" lists fetched and crawled pages (and HTML files). */
export type FileKindFilter = 'all' | 'documents' | 'web' | 'slides' | 'sheets' | 'images';

/** The filter chip a file belongs to; null = only under „Alle". */
export function fileKindOf(file: Pick<LibraryFile, 'name' | 'mime' | 'origin'>): Exclude<FileKindFilter, 'all'> | null {
    // A fetched page is a Markdown file: its origin, not its name, makes it web.
    if (file.origin === 'url' || file.origin === 'crawl') return 'web';
    const ext = file.name.includes('.') ? file.name.split('.').pop()!.toLowerCase() : '';
    const mime = file.mime.toLowerCase();
    if (mime === 'text/html' || ext === 'html' || ext === 'htm') return 'web';
    if (ext === 'pptx' || ext === 'ppt' || ext === 'odp' || mime.includes('presentation')) return 'slides';
    const kind = previewKindOf({ name: file.name, type: file.mime });
    if (kind === 'spreadsheet') return 'sheets';
    if (kind === 'image') return 'images';
    if (kind === 'pdf' || kind === 'document' || kind === 'markdown' || kind === 'text') return 'documents';
    return null;
}

/** The grey badge text: the extension label, else the MIME subtype, else „FILE". */
export function fileBadge(file: Pick<LibraryFile, 'name' | 'mime' | 'origin'>): string {
    // A fetched or crawled page is stored as Markdown; it reads as a web page.
    if (file.origin === 'url' || file.origin === 'crawl') return 'WEB';
    return sourceTypeLabel({ name: file.name })
        ?? (file.mime.split('/').pop()?.replace(/^x-/, '').split(/[.+;]/)[0].toUpperCase().slice(0, 4) || 'FILE');
}

/**
 * The name a file shows. A fetched or crawled page is stored as
 * „<title>_<8 hex of the URL hash>.md" (the hash keeps same-titled pages'
 * blobs apart); it shows as its title.
 */
export function fileTitle(file: Pick<LibraryFile, 'name' | 'origin'>): string {
    // A research report is stored as „<goal>.md"; it shows as its goal.
    if (file.origin === 'research') return file.name.replace(/\.md$/i, '');
    if (file.origin !== 'url' && file.origin !== 'crawl') return file.name;
    return file.name.replace(/_[0-9a-f]{8}(?=\.[^.]+$|$)/, '').replace(/\.md$/i, '');
}
