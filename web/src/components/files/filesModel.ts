import type { KnowledgeBase } from '../../types';
import type { LibraryFile, LibraryFolder } from '../../hooks/useLibraryFiles';
import { categoryDotColor } from '../kbSettings/assistant/startPageModel';
import { kbSourceRights } from '../../utils/kbAccess';

/** What the Dateien view knows about a topic a file is linked to. */
export interface TopicInfo {
    id: string;
    name: string;
    color: string;
    /** The caller may remove sources there (`manageSources`). */
    canRemove: boolean;
    /** The caller may add sources there (`addSources`). */
    canAdd: boolean;
    /** The caller may open sources there in the preview (`previewSources`). */
    canPreview?: boolean;
}

/** A neutral dot for a topic without a category, or one the caller no longer sees. */
const NEUTRAL = 'var(--color-outline)';

export function topicIndex(kbs: KnowledgeBase[], role?: string, userId?: string): Map<string, TopicInfo> {
    const map = new Map<string, TopicInfo>();
    for (const kb of kbs) {
        if (map.has(kb.id)) continue;
        const rights = kbSourceRights(kb, role, userId);
        map.set(kb.id, {
            id: kb.id,
            name: kb.name,
            color: kb.category ? categoryDotColor(kb.category) : NEUTRAL,
            canRemove: rights.manageSources,
            canAdd: rights.addSources,
            canPreview: rights.previewSources,
        });
    }
    return map;
}

/** A tree row: a folder, a file, or one linked topic under a file. */
export type FileRow =
    | { id: string; kind: 'folder'; folder: LibraryFolder; children: FileRow[]; fileCount: number }
    | { id: string; kind: 'file'; file: LibraryFile; children: FileRow[] }
    | { id: string; kind: 'link'; topic: TopicInfo; kbFileId: string };

export type FolderRow = Extract<FileRow, { kind: 'folder' }>;
export type FileItemRow = Extract<FileRow, { kind: 'file' }>;

/** The topic of a link; a topic the caller cannot see (left, unpublished) is named generically. */
export function topicOf(index: Map<string, TopicInfo>, kbId: string, unknownName: string): TopicInfo {
    return index.get(kbId) ?? { id: kbId, name: unknownName, color: NEUTRAL, canRemove: false, canAdd: false };
}

export function buildRows(files: LibraryFile[], index: Map<string, TopicInfo>, unknownName: string): FileItemRow[] {
    return files.map((file) => ({
        id: file.id,
        kind: 'file',
        file,
        children: file.kbs.map((link) => ({
            id: `${file.id}:${link.kbId}`,
            kind: 'link',
            topic: topicOf(index, link.kbId, unknownName),
            kbFileId: link.fileId,
        })),
    }));
}

/**
 * Folders and files as one tree: each level lists its folders (by name),
 * then its files (in the given order). A file whose folder is unknown (a
 * folder deleted meanwhile) sits at the top level. `fileCount` counts the
 * files of a folder and all its subfolders.
 */
export function buildTree(folders: LibraryFolder[], fileRows: FileItemRow[]): FileRow[] {
    const known = new Set(folders.map(f => f.id));
    const kids = new Map<string | undefined, LibraryFolder[]>();
    for (const f of folders) {
        const parent = f.parentId && known.has(f.parentId) ? f.parentId : undefined;
        kids.set(parent, [...(kids.get(parent) ?? []), f]);
    }
    const filesIn = new Map<string | undefined, FileItemRow[]>();
    for (const r of fileRows) {
        const key = r.file.folderId && known.has(r.file.folderId) ? r.file.folderId : undefined;
        filesIn.set(key, [...(filesIn.get(key) ?? []), r]);
    }
    const seen = new Set<string>();
    const level = (parent: string | undefined): FileRow[] => {
        const dirs = [...(kids.get(parent) ?? [])].sort((a, b) => a.name.localeCompare(b.name));
        const out: FileRow[] = [];
        for (const d of dirs) {
            if (seen.has(d.id)) continue; // a cycle in bad data must not loop
            seen.add(d.id);
            const children = level(d.id);
            const fileCount = children.reduce((n, c) => n + (c.kind === 'file' ? 1 : c.kind === 'folder' ? c.fileCount : 0), 0);
            out.push({ id: d.id, kind: 'folder', folder: d, children, fileCount });
        }
        return [...out, ...(filesIn.get(parent) ?? [])];
    };
    return level(undefined);
}

/** Every folder with its path („Berichte / 2026"), for pickers; sorted by path. */
export function folderPaths(folders: LibraryFolder[]): { id: string; path: string }[] {
    const byId = new Map(folders.map(f => [f.id, f]));
    const path = (f: LibraryFolder, guard = 0): string => {
        const p = f.parentId ? byId.get(f.parentId) : undefined;
        return p && guard < 50 ? `${path(p, guard + 1)} / ${f.name}` : f.name;
    };
    return folders.map(f => ({ id: f.id, path: path(f) })).sort((a, b) => a.path.localeCompare(b.path));
}

/** Bytes as „4,6 MB" in the UI language. */
export function formatSize(bytes: number, lang: 'de' | 'en'): string {
    const units = ['B', 'KB', 'MB', 'GB'];
    let v = bytes;
    let u = 0;
    while (v >= 1024 && u < units.length - 1) { v /= 1024; u++; }
    return `${new Intl.NumberFormat(lang === 'de' ? 'de-DE' : 'en-US', { maximumFractionDigits: u === 0 ? 0 : 1 }).format(v)} ${units[u]}`;
}
