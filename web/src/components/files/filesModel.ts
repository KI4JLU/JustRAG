import type { KnowledgeBase } from '../../types';
import type { LibraryFile, LibraryFolder, LibrarySource } from '../../hooks/useLibraryFiles';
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

/**
 * A tree row: a folder, a file, one linked topic under a file, or a synced
 * source (an RSS feed, a Confluence space, a git repository, a crawl). A
 * source is one entry, as in the sources list: its items are not listed.
 * It can be selected and put in a folder; it lives in its topics, so it is
 * neither deleted nor added to a topic from here.
 */
export type FileRow =
    | { id: string; kind: 'folder'; folder: LibraryFolder; children: FileRow[]; fileCount: number }
    | { id: string; kind: 'file'; file: LibraryFile; children: FileRow[] }
    | { id: string; kind: 'link'; topic: TopicInfo; kbFileId: string }
    | { id: string; kind: 'source'; source: LibrarySource; name: string; topics: TopicInfo[] };

export type FolderRow = Extract<FileRow, { kind: 'folder' }>;
export type FileItemRow = Extract<FileRow, { kind: 'file' }>;
export type SourceRow = Extract<FileRow, { kind: 'source' }>;

/** A source's row id: apart from file and folder ids (uuids). */
export const sourceRowId = (s: Pick<LibrarySource, 'kind' | 'key'>) => `src:${s.kind}:${s.key}`;
export const isSourceRowId = (id: string) => id.startsWith('src:');

/** The grey type chip of a source, as the sources list shows it. */
export const SOURCE_BADGE: Record<LibrarySource['kind'], string> = { rss: 'RSS', confluence: 'COL', git: 'GIT', crawl: 'WEB' };

/** A git repository's „owner/repo @ branch"; a crawl's start URL without the scheme. */
function sourceName(s: LibrarySource, topicName: string, olderCrawl: string): string {
    switch (s.kind) {
        case 'git': {
            const [repo, branch] = [s.url ?? s.key.slice(0, s.key.lastIndexOf('@')), s.key.slice(s.key.lastIndexOf('@') + 1)];
            const name = repo.replace(/\.git$/, '').split('/').slice(-2).join('/');
            return branch ? `${name} @ ${branch}` : name;
        }
        case 'crawl':
            return s.url ? s.url.replace(/^https?:\/\//, '').replace(/\/$/, '') : olderCrawl.replace('{topic}', topicName);
        default:
            return s.title || s.url || s.key;
    }
}

/** One row per source. `olderCrawl` names a topic's pages crawled before crawls were recorded („Gecrawlte Seiten · {topic}"). */
export function buildSourceRows(sources: LibrarySource[], index: Map<string, TopicInfo>, unknownName: string, olderCrawl: string): SourceRow[] {
    return sources.map((source) => {
        const topics = source.kbs.map(k => topicOf(index, k.kbId, unknownName));
        return { id: sourceRowId(source), kind: 'source', source, topics, name: sourceName(source, topics[0]?.name ?? unknownName, olderCrawl) };
    });
}

/** The topic of a link; a topic the caller cannot see (left, unpublished) is named generically. */
export function topicOf(index: Map<string, TopicInfo>, kbId: string, unknownName: string): TopicInfo {
    return index.get(kbId) ?? { id: kbId, name: unknownName, color: NEUTRAL, canRemove: false, canAdd: false };
}

// Rows per topic index and fallback name: an unchanged file keeps its row object.
const rowCaches = new WeakMap<Map<string, TopicInfo>, { unknownName: string; rows: WeakMap<LibraryFile, FileItemRow> }>();

/**
 * One row per file. An unchanged file (the same object, under the same topic
 * index) keeps its row object, so a memoised row skips re-rendering when the
 * list is filtered, sorted or reloaded.
 */
export function buildRows(files: LibraryFile[], index: Map<string, TopicInfo>, unknownName: string): FileItemRow[] {
    let cache = rowCaches.get(index);
    if (!cache || cache.unknownName !== unknownName) {
        cache = { unknownName, rows: new WeakMap() };
        rowCaches.set(index, cache);
    }
    const rows = cache.rows;
    return files.map((file) => {
        const hit = rows.get(file);
        if (hit) return hit;
        const row: FileItemRow = {
            id: file.id,
            kind: 'file',
            file,
            children: file.kbs.map((link) => ({
                id: `${file.id}:${link.kbId}`,
                kind: 'link',
                topic: topicOf(index, link.kbId, unknownName),
                kbFileId: link.fileId,
            })),
        };
        rows.set(file, row);
        return row;
    });
}

/**
 * Folders and files as one tree: each level lists its folders (by name),
 * then its files and sources (in the given order). A file whose folder is unknown (a
 * folder deleted meanwhile) sits at the top level. Sources sit where the
 * user put them, like files. `fileCount` counts the files and sources of a
 * folder and all its subfolders.
 */
export function buildTree(folders: LibraryFolder[], fileRows: FileItemRow[], sourceRows: SourceRow[] = []): FileRow[] {
    const known = new Set(folders.map(f => f.id));
    const kids = new Map<string | undefined, LibraryFolder[]>();
    for (const f of folders) {
        const parent = f.parentId && known.has(f.parentId) ? f.parentId : undefined;
        kids.set(parent, [...(kids.get(parent) ?? []), f]);
    }
    const filesIn = new Map<string | undefined, (FileItemRow | SourceRow)[]>();
    for (const r of [...fileRows, ...sourceRows]) {
        const folderId = r.kind === 'file' ? r.file.folderId : r.source.folderId;
        const key = folderId && known.has(folderId) ? folderId : undefined;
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
            const fileCount = children.reduce((n, c) => n + (c.kind === 'file' || c.kind === 'source' ? 1 : c.kind === 'folder' ? c.fileCount : 0), 0);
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

/** A sortable column of the Dateien list. */
export type SortKey = 'name' | 'topics' | 'updated' | 'size';
export interface FileSort { key: SortKey; dir: 'ascending' | 'descending' }

/** The default order: newest first, as the mockup's „Aktualisiert ↓". */
export const DEFAULT_SORT: FileSort = { key: 'updated', dir: 'descending' };

/** The direction a column starts in when first pressed: names A–Z, the rest largest/newest first. */
export function naturalDir(key: SortKey): FileSort['dir'] {
    return key === 'name' ? 'ascending' : 'descending';
}

/**
 * The tree in `sort` order, each level on its own. Folders stay above files
 * and sources and sort among themselves by the same column, so the order
 * never mixes them. Topic rows under a file keep their order. Ties fall back
 * to the name, so the order is stable whatever the API returned.
 */
export function sortTree(rows: FileRow[], sort: FileSort): FileRow[] {
    const sign = sort.dir === 'ascending' ? 1 : -1;
    const byName = (a: string, b: string) => a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' });
    const date = (iso: string) => Date.parse(iso) || 0;
    type Item = FileItemRow | SourceRow;
    const nameOf = (r: Item) => (r.kind === 'file' ? r.file.name : r.name);
    const value = (r: Item): number | string => {
        switch (sort.key) {
            case 'updated': return date(r.kind === 'file' ? r.file.createdAt : r.source.updatedAt);
            case 'size': return r.kind === 'file' ? r.file.size : r.source.size;
            case 'topics': return r.kind === 'file' ? r.children.length : r.topics.length;
            default: return nameOf(r);
        }
    };
    // A folder sorts by what its row shows: its date, its file count. It has
    // no topics, so the Themen column leaves folders in name order.
    const folderCmp = (a: FolderRow, b: FolderRow): number => {
        switch (sort.key) {
            case 'updated': return date(a.folder.createdAt) - date(b.folder.createdAt);
            case 'size': return a.fileCount - b.fileCount;
            case 'topics': return 0;
            default: return byName(a.folder.name, b.folder.name);
        }
    };
    const items = (list: Item[]) => [...list].sort((a, b) => {
        const va = value(a);
        const vb = value(b);
        const cmp = typeof va === 'string' ? byName(va, vb as string) : va - (vb as number);
        return sign * cmp || byName(nameOf(a), nameOf(b));
    });
    const level = (list: FileRow[]): FileRow[] => {
        const folders = list.filter((r): r is FolderRow => r.kind === 'folder')
            .sort((a, b) => sign * folderCmp(a, b) || byName(a.folder.name, b.folder.name))
            .map(f => ({ ...f, children: level(f.children) }));
        return [...folders, ...items(list.filter((r): r is Item => r.kind === 'file' || r.kind === 'source'))];
    };
    return level(rows);
}

/** Every selectable row in the tree — files and sources — folders' contents included (what „Alle auswählen" selects). */
export function fileIds(rows: FileRow[]): string[] {
    return rows.flatMap(r => (r.kind === 'file' || r.kind === 'source' ? [r.id] : r.kind === 'folder' ? fileIds(r.children) : []));
}

/** The selectable ids anywhere inside the given folders (at any depth). */
export function folderFileIds(rows: FileRow[], folders: ReadonlySet<string>): string[] {
    return rows.flatMap(r => (r.kind !== 'folder' ? []
        : folders.has(r.id) ? fileIds(r.children) : folderFileIds(r.children, folders)));
}
