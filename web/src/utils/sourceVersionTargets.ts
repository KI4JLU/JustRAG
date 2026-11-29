import type { SourceVersion } from '../hooks/useSourceVersion';
import { previewKindOf } from './previewKind';

/** A file the source panel opens or downloads: the cited copy itself or the copy that took its place. */
export interface SourceTarget {
    id: string;
    name: string;
    type?: string;
    /** Not the cited copy: opened without the passage marks (its pages may differ). */
    redirected: boolean;
}

export interface SourceTargets {
    preview?: SourceTarget;
    download?: SourceTarget;
    /** The copy that holds the cited one's place, offered beside a still readable old version. */
    newer?: SourceTarget;
    /** Translation key of the panel's notice, if the cited copy is not the current one. */
    notice?: 'sourceVersionOld' | 'sourceVersionReplaced' | 'sourceVersionGone';
}

/**
 * What the source panel opens and downloads for a cited copy (Atlas#242,
 * GET /api/files/{id}/version). The current copy: itself. A copy a replace
 * removed: its own bytes while the older library file exists (download
 * always; preview too, except a spreadsheet, whose tables went with the
 * copy), else the copy that took its place, by that copy's own name and
 * type (a replace may change the format). Nothing left: neither.
 */
export function sourceVersionTargets(version: SourceVersion | null, fileId: string | undefined, fileName: string, fileType?: string): SourceTargets {
    if (!fileId) return {};
    const cited: SourceTarget = { id: fileId, name: fileName, type: fileType, redirected: false };
    if (!version || version.state === 'current') return { preview: cited, download: cited };
    if (version.state === 'gone') return { notice: 'sourceVersionGone' };
    const newer: SourceTarget | undefined = version.replacedBy
        ? { id: version.replacedBy, name: version.replacedByName || fileName, type: version.replacedByMime || undefined, redirected: true }
        : undefined;
    if (version.oldVersion) {
        const sheet = previewKindOf({ name: fileName, type: fileType }) === 'spreadsheet';
        return { preview: sheet ? newer : cited, download: cited, newer: sheet ? undefined : newer, notice: 'sourceVersionOld' };
    }
    if (!newer) return { notice: 'sourceVersionGone' };
    return { preview: newer, download: newer, notice: 'sourceVersionReplaced' };
}
