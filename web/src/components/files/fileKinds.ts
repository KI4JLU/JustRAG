import { previewKindOf } from '../../utils/previewKind';
import { sourceTypeLabel } from '../sidebar/sourceIconFor';
import type { LibraryFile } from '../../hooks/useLibraryFiles';

/** The type filter chips of the Dateien view. „Web" lists text, URL and crawl sources once they are library files. */
export type FileKindFilter = 'all' | 'documents' | 'web' | 'slides' | 'sheets' | 'images';

/** The filter chip a file belongs to; null = only under „Alle". */
export function fileKindOf(file: Pick<LibraryFile, 'name' | 'mime'>): Exclude<FileKindFilter, 'all'> | null {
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
export function fileBadge(file: Pick<LibraryFile, 'name' | 'mime'>): string {
    return sourceTypeLabel({ name: file.name })
        ?? (file.mime.split('/').pop()?.replace(/^x-/, '').split(/[.+;]/)[0].toUpperCase().slice(0, 4) || 'FILE');
}
