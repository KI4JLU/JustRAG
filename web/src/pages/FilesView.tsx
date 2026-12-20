import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import { FolderInput, FolderPlus, LayoutGrid, List, Plus, Search, Trash2, Upload } from 'lucide-react';
import {
    Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator,
    Button, Command, CommandEmpty, CommandInput, CommandItem, CommandList, Container,
    Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle,
    FileDropzone, FilterChips, IconAction, InputGroup, cn, InputGroupAddon, InputGroupInput, PageHeader, PageToolbar, SegmentedControl, SelectionActionBar, Skeleton,
} from '@ki4jlu/design-system';
import { useTheme } from '../contexts/ThemeContext';
import { useAuth } from '../contexts/AuthContext';
import { useModalContext } from '../contexts/ModalContext';
import { useToast } from '../contexts/ToastContext';
import { AppChrome } from '../components/shell/AppChrome';
import { FilesTreeGrid } from '../components/files/FilesTreeGrid';
import { FilesRaster } from '../components/files/FilesRaster';
import { DEFAULT_SORT, buildRows, buildSourceRows, buildTree, folderPaths, isSourceRowId, sortTree, sourceRowId, topicIndex, type FileRow, type FileSort, type FolderRow, type SourceRow, type TopicInfo } from '../components/files/filesModel';
import { fileKindOf, fileTitle, type FileKindFilter } from '../components/files/fileKinds';
import { useStoredFlag } from '../hooks/useStoredFlag';
import { announceResearchRun, waitForRunEnd, type ResearchRun } from '../hooks/useWebResearch';
import {
    addLibraryFilesToKb, createLibraryFolder, deleteLibraryFile, deleteLibraryFolder, deleteLibrarySource, fetchLibraryUsage, moveLibraryFiles,
    moveLibrarySources, renameLibraryFolder, unlinkKbCopy, uploadLibraryFile, useLibraryFiles,
    type LibraryFile, type LibrarySource,
} from '../hooks/useLibraryFiles';
import { API_BASE_URL } from '../api';
import axios from 'axios';
import { userErrorMessage } from '../utils/userErrors';
import { fillTemplate } from '../utils/sourceDisplay';
import { offerVersion, openReplace } from '../components/files/versionStore';
import { useLibraryPreview } from '../components/files/useLibraryPreview';
import { useSourcePreview } from '../components/files/useSourcePreview';
import { useDragging, useDropTarget, useFolderMoveDrag, type FolderMoveDrag } from '../components/files/useFolderMoveDrag';
import type { KnowledgeBase } from '../types';

/* ---------------------------------------------------------------------------
 * „Dateien" — the user's own file store (KI4JLU/Atlas#219, decisions in #228).
 * A file belongs to the user; a topic that uses it as a source holds its own
 * copy (`kbs[]` of the library row), indexed with that topic's settings.
 * Removing a topic link deletes only that copy; deleting a file removes it
 * from every topic, after a confirm that lists them.
 *
 * Two views over one list: the treegrid (files → their linked topics, fanned
 * out from the Themen chip) and the „Raster" of preview tiles. Embedding
 * status is out of scope for now: no status column, no status marks.
 *
 * Folders only organise the library. The list shows the whole tree (folders
 * expand with their chevron); the Raster shows one level at a time, with a
 * breadcrumb. With a type filter on, both show the matching files flat.
 * ------------------------------------------------------------------------- */

const CONTENT_ID = 'files-content';
const NO_TOPIC = 'no-topic';
type Filter = FileKindFilter | typeof NO_TOPIC;

/** The API's batch limits (from-library: 100 ids, move: 500). */
const ADD_BATCH = 100;
const MOVE_BATCH = 500;

function chunks<T>(list: T[], size: number): T[][] {
    const out: T[][] = [];
    for (let i = 0; i < list.length; i += size) out.push(list.slice(i, i + size));
    return out;
}

/** Folders the drag bar offers at most; deeper ones are reached on their rows and tiles. */
const DROP_BAR_TARGETS = 6;

/** Moves in batches the API accepts; the count of moved files. */
async function moveAll(ids: string[], folderId: string | null): Promise<number> {
    let n = 0;
    for (const part of chunks(ids, MOVE_BATCH)) n += await moveLibraryFiles(part, folderId);
    return n;
}

/** Synced sources the „Web" chip lists (feeds, crawls, Confluence pages); a repository only under „Alle". */
const WEB_SOURCES = new Set<LibrarySource['kind']>(['rss', 'crawl', 'confluence']);

export interface FilesViewProps {
    /** Every topic the caller knows (owned, shared, joined): names, colours, rights. */
    kbs: KnowledgeBase[];
    onOpenKbById: (id: string) => void;
}

export function FilesView({ kbs, onOpenKbById }: FilesViewProps) {
    const { t, language } = useTheme();
    const { user, siteConfigs } = useAuth();
    const toast = useToast();
    const { showConfirm, showPrompt } = useModalContext();
    const { files, folders, sources, status, reload } = useLibraryFiles({ withSources: true });
    // Runs started here with "run again": once one ends, the list is read
    // again (silently), so the new report shows without leaving the view.
    const rerunWatches = useRef(new Set<AbortController>());
    useEffect(() => {
        const watches = rerunWatches.current;
        return () => {
            for (const c of watches) c.abort();
            watches.clear();
        };
    }, []);
    const [filter, setFilter] = useState<Filter>('all');
    const [query, setQuery] = useState('');
    const [raster, setRaster] = useStoredFlag('files.viewRaster', false);
    const [selected, setSelected] = useState<string[]>([]);
    const [sort, setSort] = useState<FileSort>(DEFAULT_SORT);
    const [picking, setPicking] = useState(false);
    const [moving, setMoving] = useState(false);
    const [rasterFolder, setRasterFolder] = useState<string | undefined>(undefined);
    const [busy, setBusy] = useState(false);
    const uploadRef = useRef<HTMLInputElement>(null);
    // Where focus goes when the selection bar disappears while it holds focus.
    const focusBackRef = useRef<HTMLButtonElement>(null);

    const index = useMemo(() => topicIndex(kbs, user?.role, user?.id), [kbs, user?.role, user?.id]);
    const canPreviewIn = useCallback((kbId: string) => index.get(kbId)?.canPreview === true, [index]);
    const library = useLibraryPreview({ canPreviewIn });
    const synced = useSourcePreview({ files, openPreview: library.openPreview, openKbFile: library.openKbFile, websitePreview: library.website });
    // One preview at a time: opening one drops the other and its load in flight.
    const { cancel: cancelLibrary, openPreview: openLibrary } = library;
    const { cancel: cancelSource, openSource: openSynced } = synced;
    const openPreview = useCallback((file: LibraryFile, returnFocus?: HTMLElement | null) => {
        cancelSource();
        openLibrary(file, returnFocus);
    }, [cancelSource, openLibrary]);
    const openSource = useCallback((row: SourceRow, returnFocus?: HTMLElement | null) => {
        cancelLibrary();
        openSynced(row.source, row.name, returnFocus);
    }, [cancelLibrary, openSynced]);
    // A crawl's pages show only through their crawl.
    const crawled = useMemo(() => new Set(sources.flatMap(x => x.fileIds ?? [])), [sources]);
    const sourceById = useMemo(() => new Map(sources.map(x => [sourceRowId(x), x])), [sources]);
    const noTopicCount = files.filter(f => f.kbs.length === 0 && !crawled.has(f.id)).length;
    const empty = files.length === 0 && folders.length === 0 && sources.length === 0;
    // The field updates at once; the list filters on the deferred value, so typing never waits for it.
    const q = useDeferredValue(query).trim().toLocaleLowerCase();
    // A type filter or a name search lists the matches flat, without folders.
    const flat = filter !== 'all' || q !== '';
    const visible = useMemo(() => files.filter(f => (
        !crawled.has(f.id)
        && (filter === 'all' ? true : filter === NO_TOPIC ? f.kbs.length === 0 : fileKindOf(f) === filter)
        && (!q || f.name.toLocaleLowerCase().includes(q))
    )), [files, filter, q, crawled]);
    const fileRows = useMemo(() => buildRows(visible, index, t('filesUnknownTopic')), [visible, index, t]);
    // Synced sources: under „Alle", the web ones also under „Web"; a search matches their name.
    const sourceRows = useMemo(() => {
        if (filter !== 'all' && filter !== 'web') return [];
        const rows = buildSourceRows(sources, index, t('filesUnknownTopic'), t('filesOlderCrawl'));
        return rows.filter(r => (filter === 'all' || WEB_SOURCES.has(r.source.kind)) && (!q || r.name.toLocaleLowerCase().includes(q)));
    }, [sources, filter, q, index, t]);
    const tree = useMemo(
        () => sortTree(flat ? [...fileRows, ...sourceRows] : buildTree(folders, fileRows, sourceRows), sort),
        [flat, folders, fileRows, sourceRows, sort],
    );
    const folderById = useMemo(() => new Map(folders.map(f => [f.id, f])), [folders]);
    // The Raster's level: the open folder's children (the top level when it is gone).
    const rasterRows = useMemo(() => {
        if (flat || !rasterFolder) return tree;
        const find = (list: FileRow[]): FileRow[] | null => {
            for (const r of list) {
                if (r.kind !== 'folder') continue;
                if (r.id === rasterFolder) return r.children;
                const hit = find(r.children);
                if (hit) return hit;
            }
            return null;
        };
        return find(tree) ?? tree;
    }, [flat, rasterFolder, tree]);
    const rasterTrail = useMemo(() => {
        const trail = [];
        let id = flat ? undefined : rasterFolder;
        for (let guard = 0; id && guard < 50; guard++) {
            const f = folderById.get(id);
            if (!f) break;
            trail.unshift(f);
            id = f.parentId;
        }
        return trail;
    }, [flat, rasterFolder, folderById]);
    const currentFolder = raster && rasterTrail.length ? rasterTrail[rasterTrail.length - 1].id : undefined;
    const rows = raster ? rasterRows : tree;
    const byId = useMemo(() => new Map(files.map(f => [f.id, f])), [files]);
    // The selection that counts: files that still exist (a reload may have
    // removed some). Every count, confirm and request uses this set.
    // Sources (by row id) are selected to move them; delete and „Zu Thema" are for files.
    const selectedFiles = selected.map(id => byId.get(id)).filter((f): f is LibraryFile => !!f && !crawled.has(f.id));
    const selectedSources = selected.filter(id => sourceById.has(id));
    const selectedIds = [...selectedFiles.map(f => f.id), ...selectedSources];
    const selectedCount = selectedIds.length;
    // Files a newer version replaces (some file's replacesId points at them).
    const replacedIds = useMemo(() => new Set(files.flatMap(f => (f.replacesId ? [f.replacesId] : []))), [files]);
    const addTargets = useMemo(() => [...index.values()].filter(x => x.canAdd), [index]);
    const addKbIds = useMemo(() => new Set(addTargets.map(x => x.id)), [addTargets]);

    const fail = (err: unknown) => { toast.error(userErrorMessage(err, t)); };

    // A source row's name as the list shows it, for the confirm.
    const sourceNames = useMemo(() => {
        const names = new Map<string, string>();
        const walk = (list: FileRow[]) => list.forEach(r => {
            if (r.kind === 'source') names.set(r.id, r.name);
            if (r.kind === 'folder') walk(r.children);
        });
        walk(tree);
        return names;
    }, [tree]);

    /**
     * Deletes library entries everywhere, files and synced sources of every
     * kind alike, after one confirm naming every topic that loses them. The
     * library lists a source only through topics the caller owns, so every
     * listed entry can be deleted completely.
     */
    const remove = async (targets: LibraryFile[], sourceIds: string[] = []) => {
        const sources = sourceIds.flatMap(id => {
            const source = sourceById.get(id);
            return source ? [{ id, source }] : [];
        });
        if (!targets.length && !sources.length) return;
        const topicName = (kbId: string) => index.get(kbId)?.name;
        const sourceKbs = [...new Set(sources.flatMap(({ source }) => source.kbs.map(k => k.kbId)))];
        // A crawl's pages go with it, once each, unless another listed source
        // (one not deleted now) holds the page too: that one keeps it.
        const deleting = new Set(sources.map(x => x.id));
        const keptByOthers = new Set([...sourceById].flatMap(([id, x]) => (deleting.has(id) ? [] : x.fileIds ?? [])));
        const targetIds = new Set(targets.map(f => f.id));
        const pageIds = [...new Set(sources.flatMap(({ source }) => source.fileIds ?? []))]
            .filter(id => !keptByOthers.has(id) && !targetIds.has(id));
        let usage: string[];
        let cited: string[];
        try {
            const lists = (await Promise.all([...targetIds, ...pageIds].map(fetchLibraryUsage))).flat();
            // One entry per topic (by id); two topics of the same name both show.
            const byKb = new Map(lists.filter(k => !k.citedOnly).map(k => [k.id, k.name]));
            for (const id of sourceKbs) {
                const name = topicName(id);
                if (name) byKb.set(id, name);
            }
            usage = [...byKb.values()];
            // Topics whose earlier answers open one of these files as the version they cite.
            // Kept even where the topic also holds another selected file: deleting both can leave the citation nothing to open.
            cited = [...new Map(lists.filter(k => k.citedOnly).map(k => [k.id, k.name])).values()];
        } catch (err) { fail(err); return; }
        const total = targets.length + sources.length;
        const many = total > 1;
        const count = (n: number, one: string, more: string) => (n === 1 ? t(one) : fillTemplate(t(more), { n }));
        const what = total === 1
            ? `„${(targets[0] && fileTitle(targets[0])) ?? sourceNames.get(sources[0].id) ?? ''}"`
            : targets.length && sources.length
                ? fillTemplate(t('filesAndSources'), {
                    files: count(targets.length, 'filesCountOne', 'filesCount'),
                    sources: count(sources.length, 'filesSourceCountOne', 'filesSourceCount'),
                })
                : targets.length ? fillTemplate(t('filesCount'), { n: targets.length }) : fillTemplate(t('filesSourceCount'), { n: sources.length });
        const message = [
            usage.length
                ? fillTemplate(t(many ? 'filesDeleteConfirmUsedMany' : 'filesDeleteConfirmUsed'), { what, topics: usage.join(', ') })
                : fillTemplate(t(many ? 'filesDeleteConfirmMany' : 'filesDeleteConfirm'), { what }),
            ...(cited.length ? [fillTemplate(t('filesDeleteConfirmCited'), { topics: cited.join(', ') })] : []),
        ].join(' ');
        if (!await showConfirm(message, t('filesDeleteTitle'), { tone: 'destructive', confirmLabel: t('delete') })) return;
        setBusy(true);
        // Sources first: a page goes only once every selected source holding it left its topics.
        const removed = await Promise.allSettled(sources.map(({ source }) => deleteLibrarySource(source)));
        const failedSources = new Set(sources.filter((_, i) => removed[i].status === 'rejected').map(x => x.id));
        const blocked = new Set(sources.flatMap(({ id, source }) => (failedSources.has(id) ? source.fileIds ?? [] : [])));
        const files = [...targetIds, ...pageIds.filter(id => !blocked.has(id))];
        const deleted = await Promise.allSettled(files.map(deleteLibraryFile));
        setBusy(false);
        const failed = [...removed, ...deleted].find(r => r.status === 'rejected');
        if (failed) fail((failed as PromiseRejectedResult).reason);
        // Only what is gone leaves the selection, so a failed entry can be
        // retried: a page whose crawl left but whose delete failed is listed
        // as a file after the reload, and stays selected as one.
        const failedFiles = files.filter((_, i) => deleted[i].status === 'rejected');
        const gone = new Set([
            ...targets.map(f => f.id).filter(id => !failedFiles.includes(id)),
            ...sources.filter(({ id }) => !failedSources.has(id)).map(x => x.id),
        ]);
        setSelected(s => [...new Set([...s.filter(id => !gone.has(id)), ...failedFiles])]);
        void reload({ silent: true });
    };

    const unlink = async (file: LibraryFile, topic: TopicInfo, kbFileId: string) => {
        const ok = await showConfirm(
            fillTemplate(t('filesUnlinkConfirm'), { file: fileTitle(file), topic: topic.name }),
            t('filesUnlinkTitle'),
            { tone: 'destructive', confirmLabel: t('filesUnlink') },
        );
        if (!ok) return;
        try {
            await unlinkKbCopy(kbFileId);
            toast.success(fillTemplate(t('filesUnlinked'), { topic: topic.name }));
        } catch (err) { fail(err); }
        void reload({ silent: true });
    };

    const addTo = async (topic: TopicInfo) => {
        setPicking(false);
        setBusy(true);
        try {
            let added = 0, already = 0, full = false;
            // Files only: a synced source is in its topics already.
            const ids = selectedFiles.map(f => f.id);
            for (const part of chunks(ids, ADD_BATCH)) {
                const res = await addLibraryFilesToKb(topic.id, part);
                added += res.added.length;
                already += res.skipped.filter(s => s.reason === 'already_in_kb').length;
                full ||= res.skipped.some(s => s.reason === 'kb_full');
            }
            if (added) toast.success(fillTemplate(t('filesAddedToTopic'), { n: added, topic: topic.name }));
            if (already) toast.info(fillTemplate(t('filesAlreadyInTopic'), { n: already }));
            if (full) toast.error(t('filesTopicFull'));
            setSelected(s => s.filter(id => !ids.includes(id)));
        } catch (err) { fail(err); }
        setBusy(false);
        void reload({ silent: true });
    };

    const download = async (file: LibraryFile) => {
        try {
            const res = await axios.get(`${API_BASE_URL}/api/library/files/${file.id}/download`, { responseType: 'blob' });
            const url = URL.createObjectURL(res.data as Blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = file.name;
            a.click();
            setTimeout(() => URL.revokeObjectURL(url), 0);
        } catch (err) { fail(err); }
    };

    // A research report as Word (the server renders the stored Markdown).
    const exportDocx = async (file: LibraryFile) => {
        try {
            const res = await axios.get(`${API_BASE_URL}/api/library/files/${file.id}/docx`, { responseType: 'blob' });
            const url = URL.createObjectURL(res.data as Blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = `${fileTitle(file)}.docx`;
            a.click();
            setTimeout(() => URL.revokeObjectURL(url), 0);
        } catch (err) { fail(err); }
    };

    // Runs a report's web research again in the topic it ran in: the new
    // report becomes this one's newer version and takes its place there.
    // Re-runs whose start request is out: a second click must not start a second run.
    const rerunning = useRef(new Set<string>());
    const rerunResearch = async (file: LibraryFile) => {
        const meta = file.research;
        if (!meta?.kbId || rerunning.current.has(file.id)) return;
        rerunning.current.add(file.id);
        try {
            // In the report's own language, so the new version replaces it in kind.
            const { data: run } = await axios.post<ResearchRun>(`${API_BASE_URL}/api/kb/${meta.kbId}/web-research`, {
                topic: meta.goal, language: meta.language || language, maxSteps: 10, replacesFileId: file.id,
            });
            // The topic's Sources panel follows it at once, also while it is the open topic.
            announceResearchRun({ ...run, kbId: run.kbId ?? meta.kbId });
            const watch = new AbortController();
            rerunWatches.current.add(watch);
            void waitForRunEnd(run.id, watch.signal).then(ended => {
                rerunWatches.current.delete(watch);
                if (ended) reload({ silent: true });
            });
            const kb = kbs.find(k => k.id === meta.kbId);
            toast.success(kb ? fillTemplate(t('researchRunAgainStarted'), { kb: kb.name }) : t('researchRunAgainStartedNoKb'));
        } catch (err) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'webResearchFailed' }));
        } finally {
            rerunning.current.delete(file.id);
        }
    };

    const upload = async (list: FileList | null) => {
        if (!list?.length) return;
        setBusy(true);
        const added: string[] = [];
        for (const f of Array.from(list)) {
            try {
                const created = await uploadLibraryFile(f);
                added.push(created.id);
                if (created.versionCandidates?.length && user) offerVersion({ ownerId: user.id, newFile: { id: created.id, name: created.name }, candidates: created.versionCandidates });
            } catch (err) { fail(err); }
        }
        // Into the folder open in the Raster. A deduplicated upload is an
        // existing file and moves there too.
        if (currentFolder && added.length) {
            try { await moveAll(added, currentFolder); } catch (err) { fail(err); }
        }
        setBusy(false);
        void reload({ silent: true });
    };

    /**
     * The folder-name prompt's check: a name another folder at that level
     * already has (case-insensitively, as the server's unique index compares)
     * is refused as typed. `except`: the folder being renamed.
     */
    const nameCheck = (parentId: string | undefined, except?: string) => {
        const taken = new Set(folders
            .filter(f => (f.parentId ?? undefined) === parentId && f.id !== except)
            .map(f => f.name.trim().toLowerCase()));
        return { validate: (value: string) => (taken.has(value.trim().toLowerCase()) ? t('filesFolderNameTaken') : null) };
    };

    const newFolder = async () => {
        const name = await showPrompt(t('filesFolderNamePrompt'), '', t('filesNewFolder'), nameCheck(currentFolder));
        if (!name?.trim()) return;
        try { await createLibraryFolder(name, currentFolder); } catch (err) { fail(err); }
        void reload({ silent: true });
    };

    /**
     * „Neuer Ordner" as a drop target: name it, create it, move the dropped
     * files in. It goes where the files are: the open Raster folder, else the
     * folder they share, else the top level.
     */
    const newFolderWith = async (ids: string[]) => {
        const homes = new Set(ids.map(id => folderOf(id)));
        const shared = homes.size === 1 ? [...homes][0] : null;
        const parent = currentFolder ?? (shared && folders.some(f => f.id === shared) ? shared : undefined);
        const name = (await showPrompt(t('filesFolderNamePrompt'), '', t('filesNewFolder'), nameCheck(parent)))?.trim();
        if (!name) return;
        let folder;
        try { folder = await createLibraryFolder(name, parent); } catch (err) { fail(err); return; }
        await moveFiles(ids, folder.id, name);
    };

    const renameFolder = async (row: FolderRow) => {
        const name = await showPrompt(t('filesFolderNamePrompt'), row.folder.name, t('filesRenameFolder'), nameCheck(row.folder.parentId ?? undefined, row.id));
        if (!name?.trim() || name.trim() === row.folder.name) return;
        try { await renameLibraryFolder(row.id, name); } catch (err) { fail(err); }
        void reload({ silent: true });
    };

    const removeFolder = async (row: FolderRow) => {
        const ok = await showConfirm(
            fillTemplate(t('filesDeleteFolderConfirm'), { name: row.folder.name }),
            t('filesDeleteFolder'),
            { tone: 'destructive', confirmLabel: t('delete') },
        );
        if (!ok) return;
        try { await deleteLibraryFolder(row.id); } catch (err) { fail(err); }
        if (rasterFolder === row.id) setRasterFolder(row.folder.parentId);
        void reload({ silent: true });
    };

    // Files, then sources, batch by batch: a batch that moved leaves the
    // selection, so after a failure only what is left stays selected to retry.
    const moveFiles = async (ids: string[], folderId: string | null, label: string) => {
        setBusy(true);
        let n = 0;
        const moved = (part: string[]) => setSelected(s => s.filter(id => !part.includes(id)));
        try {
            for (const part of chunks(ids.filter(id => !isSourceRowId(id)), MOVE_BATCH)) {
                n += await moveLibraryFiles(part, folderId);
                moved(part);
            }
            for (const part of chunks(ids.filter(id => sourceById.has(id)), MOVE_BATCH)) {
                n += await moveLibrarySources(part.map(id => sourceById.get(id)!), folderId);
                moved(part);
            }
            toast.success(fillTemplate(t('filesMoved'), { n, folder: label }));
        } catch (err) {
            if (n) toast.success(fillTemplate(t('filesMoved'), { n, folder: label }));
            fail(err);
        }
        setBusy(false);
        void reload({ silent: true });
    };
    const moveTo = (folderId: string | null, label: string) => {
        setMoving(false);
        return moveFiles(selectedIds, folderId, label);
    };

    const paths = useMemo(() => folderPaths(folders), [folders]);
    const pathOf = useMemo(() => new Map(paths.map(f => [f.id, f.path])), [paths]);
    const folderOf = useCallback((id: string) => {
        const f = isSourceRowId(id) ? sourceById.get(id)?.folderId : byId.get(id)?.folderId;
        return f && pathOf.has(f) ? f : null;
    }, [byId, sourceById, pathOf]);
    const drag = useFolderMoveDrag({
        selected: selectedIds,
        folderOf,
        onMove: (ids, folderId) => { void moveFiles(ids, folderId, folderId ? pathOf.get(folderId) ?? '' : t('filesTopLevel')); },
        onNewFolder: (ids) => { void newFolderWith(ids); },
        countLabel: (n) => t('filesCount').replace('{n}', String(n)),
    });
    const dragging = useDragging(drag).length;
    // The bar's drop targets while a drag runs: the top level, then the folders by path.
    const dropTargets = [{ id: null as string | null, path: t('filesTopLevel') }, ...paths]
        .filter(f => drag.canDropOn(f.id))
        .slice(0, DROP_BAR_TARGETS);

    const kindLabel: Record<FileKindFilter, string> = {
        all: t('filterAll'), documents: t('filesKindDocuments'), web: t('filesKindWeb'),
        slides: t('filesKindSlides'), sheets: t('filesKindSheets'), images: t('filesKindImages'),
    };

    return (
        <AppChrome active="files" contentId={CONTENT_ID}>
            <section id={CONTENT_ID} aria-label={t('filesNav')} className="flex flex-col">
                <Container className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
                    <PageHeader title={t('filesNav')} description={t('filesDescription')} />
                    {/* eslint-disable-next-line design-system/no-raw-ui-elements -- hidden picker behind the Hochladen button, as in SourcesPanel */}
                    <input
                        ref={uploadRef}
                        type="file"
                        multiple
                        hidden
                        onChange={(e) => { void upload(e.target.files); e.target.value = ''; }}
                    />
                    {/* While a drag runs, the „Neuer Ordner" drop field takes the toolbar's place,
                        in the same cell and at its height (no min height of its own), so the list below never moves under the cursor. */}
                    <div className="grid">
                        <PageToolbar
                            className={cn('col-start-1 row-start-1', dragging > 0 && 'invisible')}
                            aria-hidden={dragging > 0 || undefined}
                            filters={(
                                <FilterChips
                                    aria-label={t('filesFilter')}
                                    value={filter}
                                    onValueChange={(next) => { setFilter((next === filter ? 'all' : next) as Filter); setSelected([]); }}
                                    options={[
                                        ...(Object.keys(kindLabel) as FileKindFilter[]).map(k => ({ value: k, label: kindLabel[k] })),
                                        { value: NO_TOPIC, label: `${t('filesNoTopicChip')} · ${noTopicCount}` },
                                    ]}
                                />
                            )}
                            search={(
                                <InputGroup>
                                    <InputGroupAddon>
                                        <Search aria-hidden="true" />
                                    </InputGroupAddon>
                                    <InputGroupInput
                                        type="search"
                                        value={query}
                                        onChange={(e) => { setQuery(e.target.value); setSelected([]); }}
                                        placeholder={t('filesFilterName')}
                                        aria-label={t('filesFilterName')}
                                    />
                                </InputGroup>
                            )}
                            actions={(
                                <>
                                    <SegmentedControl
                                        aria-label={t('viewMode')}
                                        value={raster ? 'grid' : 'list'}
                                        onValueChange={(v) => { setRaster(v === 'grid'); setSelected([]); }}
                                        options={[
                                            { value: 'list', label: t('viewModeList'), icon: <List className="h-4 w-4" aria-hidden="true" />, showLabel: true },
                                            { value: 'grid', label: t('filesViewGrid'), icon: <LayoutGrid className="h-4 w-4" aria-hidden="true" />, showLabel: true },
                                        ]}
                                    />
                                    <IconAction variant="outline" label={t('filesNewFolder')} onClick={() => { void newFolder(); }} disabled={busy}>
                                        <FolderPlus />
                                    </IconAction>
                                    <Button ref={focusBackRef} type="button" onClick={() => uploadRef.current?.click()} disabled={busy}>
                                        <Upload aria-hidden="true" className="size-4" />
                                        {t('upload')}
                                    </Button>
                                </>
                            )}
                        />
                        {dragging > 0 && <NewFolderDropField drag={drag} label={t('filesDropNewFolder')} />}
                    </div>

                    {status === 'loading' ? (
                        <div className="flex flex-col gap-2" aria-busy="true" aria-label={t('loading')}>
                            {Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-11 w-full" />)}
                        </div>
                    ) : status === 'failed' ? (
                        <div className="flex flex-col items-start gap-2 text-on-surface-variant">
                            <p>{t('filesLoadFailed')}</p>
                            <Button type="button" variant="outline" onClick={() => { void reload(); }}>{t('topicsLoadRetry')}</Button>
                        </div>
                    ) : empty ? (
                        <div className="flex flex-col items-start gap-2 text-on-surface-variant">
                            <p className="font-medium text-on-surface">{t('filesEmptyTitle')}</p>
                            <p>{t('filesEmptyBody')}</p>
                        </div>
                    ) : rows.length === 0 && !(raster && rasterTrail.length) ? (
                        <p className="text-on-surface-variant">{t('filesNoMatch')}</p>
                    ) : raster ? (
                        <>
                            {rasterTrail.length > 0 && (
                                <Breadcrumb aria-label={t('filesFolderPath')}>
                                    <BreadcrumbList>
                                        <BreadcrumbItem>
                                            <BreadcrumbLink href="/files" onClick={(e) => { e.preventDefault(); setRasterFolder(undefined); setSelected([]); }}>
                                                {t('filesNav')}
                                            </BreadcrumbLink>
                                        </BreadcrumbItem>
                                        {rasterTrail.map((f, i) => (
                                            <BreadcrumbItem key={f.id}>
                                                <BreadcrumbSeparator>/</BreadcrumbSeparator>
                                                {i === rasterTrail.length - 1 ? (
                                                    <BreadcrumbPage>{f.name}</BreadcrumbPage>
                                                ) : (
                                                    <BreadcrumbLink href="/files" onClick={(e) => { e.preventDefault(); setRasterFolder(f.id); setSelected([]); }}>
                                                        {f.name}
                                                    </BreadcrumbLink>
                                                )}
                                            </BreadcrumbItem>
                                        ))}
                                    </BreadcrumbList>
                                </Breadcrumb>
                            )}
                            {rows.length === 0 && <p className="text-on-surface-variant">{t('filesFolderEmpty')}</p>}
                            <FilesRaster rows={rows} selected={selectedIds} onSelectedChange={setSelected} onOpenFolder={(id) => { setRasterFolder(id); setSelected([]); }} onPreview={openPreview} onPreviewSource={openSource} drag={drag} />
                        </>
                    ) : (
                        <FilesTreeGrid
                            rows={rows}
                            selected={selectedIds}
                            onSelectedChange={setSelected}
                            drag={drag}
                            sort={sort}
                            onSortChange={setSort}
                            onOpenTopic={onOpenKbById}
                            onUnlink={(f, topic, kbFileId) => { void unlink(f, topic, kbFileId); }}
                            onDownload={(f) => { void download(f); }}
                            onPreview={openPreview}
                            onDelete={(f) => { void remove([f]); }}
                            onReplace={(f) => openReplace({ oldFile: { id: f.id, name: f.name } })}
                            onExportDocx={(f) => { void exportDocx(f); }}
                            onRerunResearch={siteConfigs?.web_search_enabled === 'true' ? (f) => { void rerunResearch(f); } : undefined}
                            rerunKbIds={addKbIds}
                            replacedIds={replacedIds}
                            onRenameFolder={(f) => { void renameFolder(f); }}
                            onDeleteFolder={(f) => { void removeFolder(f); }}
                            onDeleteSource={(row) => { void remove([], [row.id]); }}
                            onPreviewSource={openSource}
                        />
                    )}

                    <SelectionActionBar
                        count={dragging || selectedCount}
                        countLabel={dragging
                            ? fillTemplate(t('filesDropInto'), { n: dragging })
                            : fillTemplate(t('filesSelectedCount'), { n: selectedCount })}
                        aria-label={t('filesSelectionActions')}
                        onClear={dragging ? undefined : () => setSelected([])}
                        clearLabel={t('filesClearSelection')}
                        emptyLabel={t('filesSelectionNone')}
                        returnFocusRef={focusBackRef}
                    >
                        {/* While a drag runs the bar offers the folders to drop on (also the folder rows and tiles are targets). */}
                        {dragging > 0 && dropTargets.map(f => (
                            <DropBarButton key={f.id ?? 'top'} drag={drag} target={{ folderId: f.id }} icon={FolderInput} label={f.path} />
                        ))}
                        {dragging > 0 && <DropBarButton drag={drag} target="new" icon={FolderPlus} label={t('filesNewFolder')} />}
                        {!dragging && addTargets.length > 0 && selectedFiles.length > 0 && (
                            <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => setPicking(true)}>
                                <Plus aria-hidden="true" className="size-4" />
                                {t('filesAddToTopic')}
                            </Button>
                        )}
                        {!dragging && (
                            <>
                                <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => setMoving(true)}>
                                    <FolderInput aria-hidden="true" className="size-4" />
                                    {t('filesMove')}
                                </Button>
                                {selectedCount > 0 && (
                                    <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => { void remove(selectedFiles, selectedSources); }}>
                                        <Trash2 aria-hidden="true" className="size-4" />
                                        {t('delete')}
                                    </Button>
                                )}
                            </>
                        )}
                    </SelectionActionBar>
                </Container>
            </section>

            <Dialog open={picking} onOpenChange={setPicking}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('filesAddToTopic')}</DialogTitle>
                        <DialogDescription>
                            {fillTemplate(t('filesPickTopicFor'), { n: selectedFiles.length })}
                        </DialogDescription>
                    </DialogHeader>
                    <Command className="border border-outline-variant">
                        <CommandInput placeholder={t('filesPickTopic')} />
                        <CommandList>
                            <CommandEmpty>{t('filesNoTopicMatch')}</CommandEmpty>
                            {addTargets.map(topic => (
                                <CommandItem key={topic.id} value={`${topic.name} ${topic.id}`} onSelect={() => { void addTo(topic); }}>
                                    <span aria-hidden="true" className="size-2.5 shrink-0 rounded-full" style={{ background: topic.color }} />
                                    {topic.name}
                                </CommandItem>
                            ))}
                        </CommandList>
                    </Command>
                </DialogContent>
            </Dialog>
            <Dialog open={moving} onOpenChange={setMoving}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('filesMove')}</DialogTitle>
                        <DialogDescription>{fillTemplate(t('filesMoveTo'), { n: selectedCount })}</DialogDescription>
                    </DialogHeader>
                    <Command className="border border-outline-variant">
                        <CommandInput placeholder={t('filesPickFolder')} />
                        <CommandList>
                            <CommandEmpty>{t('filesNoFolderMatch')}</CommandEmpty>
                            <CommandItem value={`__top ${t('filesTopLevel')}`} onSelect={() => { void moveTo(null, t('filesTopLevel')); }}>
                                {t('filesTopLevel')}
                            </CommandItem>
                            {paths.map(f => (
                                <CommandItem key={f.id} value={`${f.path} ${f.id}`} onSelect={() => { void moveTo(f.id, f.path); }}>
                                    {f.path}
                                </CommandItem>
                            ))}
                        </CommandList>
                    </Command>
                </DialogContent>
            </Dialog>
            {library.previewHost}
            {synced.sourceHost}
        </AppChrome>
    );
}


/** A drop target in the drag bar: a folder, or „Neuer Ordner". */
function DropBarButton({ drag, target, icon: Icon, label }: {
    drag: FolderMoveDrag;
    target: { folderId: string | null } | 'new';
    icon: typeof FolderInput;
    label: string;
}) {
    const props = useDropTarget(drag, target);
    return (
        <Button
            type="button"
            size="sm"
            variant="ghost"
            tabIndex={-1}
            {...props}
            className={cn(target !== 'new' && 'max-w-48', 'data-[drop-over]:bg-inverse-primary/20 data-[drop-over]:text-inverse-primary')}
        >
            <Icon aria-hidden="true" className="size-4" />
            <span className="truncate">{label}</span>
        </Button>
    );
}

/** The „Neuer Ordner" drop field that takes the filter row's place while a drag runs. */
function NewFolderDropField({ drag, label }: { drag: FolderMoveDrag; label: string }) {
    const { 'data-drop-over': over, ...handlers } = useDropTarget(drag, 'new');
    return (
        <FileDropzone
            {...handlers}
            layout="inline"
            over={over !== undefined}
            title={label}
            icon={<FolderPlus />}
            className="col-start-1 row-start-1"
        />
    );
}
