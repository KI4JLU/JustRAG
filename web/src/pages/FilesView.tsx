import { useMemo, useRef, useState } from 'react';
import { FolderInput, FolderPlus, LayoutGrid, List, Plus, Trash2, Upload } from 'lucide-react';
import {
    Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator,
    Button, Command, CommandEmpty, CommandInput, CommandItem, CommandList, Container,
    Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle,
    FilterChips, PageHeader, SegmentedControl, SelectionActionBar, Skeleton,
} from '@ki4jlu/design-system';
import { useTheme } from '../contexts/ThemeContext';
import { useAuth } from '../contexts/AuthContext';
import { useModalContext } from '../contexts/ModalContext';
import { useToast } from '../contexts/ToastContext';
import { AppChrome } from '../components/shell/AppChrome';
import { FilesTreeGrid } from '../components/files/FilesTreeGrid';
import { FilesRaster } from '../components/files/FilesRaster';
import { buildRows, buildTree, folderPaths, topicIndex, type FileRow, type FolderRow, type TopicInfo } from '../components/files/filesModel';
import { fileKindOf, type FileKindFilter } from '../components/files/fileKinds';
import { useStoredFlag } from '../hooks/useStoredFlag';
import {
    addLibraryFilesToKb, createLibraryFolder, deleteLibraryFile, deleteLibraryFolder, fetchLibraryUsage, moveLibraryFiles,
    renameLibraryFolder, unlinkKbCopy, uploadLibraryFile, useLibraryFiles,
    type LibraryFile,
} from '../hooks/useLibraryFiles';
import { loadUserFileUrl } from '../hooks/userFileUrls';
import { userErrorMessage } from '../utils/userErrors';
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

export interface FilesViewProps {
    /** Every topic the caller knows (own, shared, subscribed): names, colours, rights. */
    kbs: KnowledgeBase[];
    onOpenKbById: (id: string) => void;
}

export function FilesView({ kbs, onOpenKbById }: FilesViewProps) {
    const { t } = useTheme();
    const { user } = useAuth();
    const toast = useToast();
    const { showConfirm, showPrompt } = useModalContext();
    const { files, folders, status, reload } = useLibraryFiles();
    const [filter, setFilter] = useState<Filter>('all');
    const [raster, setRaster] = useStoredFlag('files.viewRaster', false);
    const [selected, setSelected] = useState<string[]>([]);
    const [picking, setPicking] = useState(false);
    const [moving, setMoving] = useState(false);
    const [rasterFolder, setRasterFolder] = useState<string | undefined>(undefined);
    const [busy, setBusy] = useState(false);
    const uploadRef = useRef<HTMLInputElement>(null);

    const index = useMemo(() => topicIndex(kbs, user?.role, user?.id), [kbs, user?.role, user?.id]);
    const noTopicCount = files.filter(f => f.kbs.length === 0).length;
    const empty = files.length === 0 && folders.length === 0;
    const visible = useMemo(() => files.filter(f => (
        filter === 'all' ? true : filter === NO_TOPIC ? f.kbs.length === 0 : fileKindOf(f) === filter
    )), [files, filter]);
    const fileRows = useMemo(() => buildRows(visible, index, t('filesUnknownTopic')), [visible, index, t]);
    const tree = useMemo(() => (filter === 'all' ? buildTree(folders, fileRows) : fileRows), [filter, folders, fileRows]);
    const folderById = useMemo(() => new Map(folders.map(f => [f.id, f])), [folders]);
    // The Raster's level: the open folder's children (the top level when it is gone).
    const rasterRows = useMemo(() => {
        if (filter !== 'all' || !rasterFolder) return tree;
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
    }, [filter, rasterFolder, tree]);
    const rasterTrail = useMemo(() => {
        const trail = [];
        let id = filter === 'all' ? rasterFolder : undefined;
        for (let guard = 0; id && guard < 50; guard++) {
            const f = folderById.get(id);
            if (!f) break;
            trail.unshift(f);
            id = f.parentId;
        }
        return trail;
    }, [filter, rasterFolder, folderById]);
    const currentFolder = raster && rasterTrail.length ? rasterTrail[rasterTrail.length - 1].id : undefined;
    const rows = raster ? rasterRows : tree;
    const byId = useMemo(() => new Map(files.map(f => [f.id, f])), [files]);
    const selectedFiles = selected.map(id => byId.get(id)).filter((f): f is LibraryFile => !!f);
    const addTargets = useMemo(() => [...index.values()].filter(x => x.canAdd), [index]);

    const fail = (err: unknown) => { toast.error(userErrorMessage(err, t)); };

    /** Deletes files everywhere, after a confirm naming every topic that loses them. */
    const remove = async (targets: LibraryFile[]) => {
        if (!targets.length) return;
        let usage: string[];
        try {
            const lists = await Promise.all(targets.map(f => fetchLibraryUsage(f.id)));
            usage = [...new Set(lists.flat().map(k => k.name))];
        } catch (err) { fail(err); return; }
        const what = targets.length === 1 ? `„${targets[0].name}"` : t('filesCount').replace('{n}', String(targets.length));
        const message = usage.length
            ? t('filesDeleteConfirmUsed').replace('{what}', what).replace('{topics}', usage.join(', '))
            : t('filesDeleteConfirm').replace('{what}', what);
        if (!await showConfirm(message, t('filesDeleteTitle'), { tone: 'destructive', confirmLabel: t('delete') })) return;
        setBusy(true);
        const results = await Promise.allSettled(targets.map(f => deleteLibraryFile(f.id)));
        setBusy(false);
        const failed = results.find(r => r.status === 'rejected');
        if (failed) fail((failed as PromiseRejectedResult).reason);
        setSelected(s => s.filter(id => !targets.some(f => f.id === id)));
        void reload({ silent: true });
    };

    const unlink = async (file: LibraryFile, topic: TopicInfo, kbFileId: string) => {
        const ok = await showConfirm(
            t('filesUnlinkConfirm').replace('{file}', file.name).replace('{topic}', topic.name),
            t('filesUnlinkTitle'),
            { tone: 'destructive', confirmLabel: t('filesUnlink') },
        );
        if (!ok) return;
        try {
            await unlinkKbCopy(kbFileId);
            toast.success(t('filesUnlinked').replace('{topic}', topic.name));
        } catch (err) { fail(err); }
        void reload({ silent: true });
    };

    const addTo = async (topic: TopicInfo) => {
        setPicking(false);
        setBusy(true);
        try {
            const res = await addLibraryFilesToKb(topic.id, selected);
            const already = res.skipped.filter(s => s.reason === 'already_in_kb').length;
            const full = res.skipped.some(s => s.reason === 'kb_full');
            if (res.added.length) toast.success(t('filesAddedToTopic').replace('{n}', String(res.added.length)).replace('{topic}', topic.name));
            if (already) toast.info(t('filesAlreadyInTopic').replace('{n}', String(already)));
            if (full) toast.error(t('filesTopicFull'));
            setSelected([]);
        } catch (err) { fail(err); }
        setBusy(false);
        void reload({ silent: true });
    };

    const download = async (file: LibraryFile) => {
        try {
            const url = await loadUserFileUrl(file.id);
            if (!url) throw new Error('download failed');
            const a = document.createElement('a');
            a.href = url;
            a.download = file.name;
            a.click();
        } catch (err) { fail(err); }
    };

    const upload = async (list: FileList | null) => {
        if (!list?.length) return;
        setBusy(true);
        const added: string[] = [];
        for (const f of Array.from(list)) {
            try { added.push((await uploadLibraryFile(f)).id); } catch (err) { fail(err); }
        }
        // Into the folder open in the Raster. A deduplicated upload is an
        // existing file and moves there too.
        if (currentFolder && added.length) {
            try { await moveLibraryFiles(added, currentFolder); } catch (err) { fail(err); }
        }
        setBusy(false);
        void reload({ silent: true });
    };

    const newFolder = async () => {
        const name = await showPrompt(t('filesFolderNamePrompt'), '', t('filesNewFolder'));
        if (!name?.trim()) return;
        try { await createLibraryFolder(name, currentFolder); } catch (err) { fail(err); }
        void reload({ silent: true });
    };

    const renameFolder = async (row: FolderRow) => {
        const name = await showPrompt(t('filesFolderNamePrompt'), row.folder.name, t('filesRenameFolder'));
        if (!name?.trim() || name.trim() === row.folder.name) return;
        try { await renameLibraryFolder(row.id, name); } catch (err) { fail(err); }
        void reload({ silent: true });
    };

    const removeFolder = async (row: FolderRow) => {
        const ok = await showConfirm(
            t('filesDeleteFolderConfirm').replace('{name}', row.folder.name),
            t('filesDeleteFolder'),
            { tone: 'destructive', confirmLabel: t('delete') },
        );
        if (!ok) return;
        try { await deleteLibraryFolder(row.id); } catch (err) { fail(err); }
        if (rasterFolder === row.id) setRasterFolder(row.folder.parentId);
        void reload({ silent: true });
    };

    const moveTo = async (folderId: string | null, label: string) => {
        setMoving(false);
        setBusy(true);
        try {
            const n = await moveLibraryFiles(selected, folderId);
            toast.success(t('filesMoved').replace('{n}', String(n)).replace('{folder}', label));
            setSelected([]);
        } catch (err) { fail(err); }
        setBusy(false);
        void reload({ silent: true });
    };

    const kindLabel: Record<FileKindFilter, string> = {
        all: t('filterAll'), documents: t('filesKindDocuments'), web: t('filesKindWeb'),
        slides: t('filesKindSlides'), sheets: t('filesKindSheets'), images: t('filesKindImages'),
    };

    return (
        <AppChrome active="files" contentId={CONTENT_ID}>
            <section id={CONTENT_ID} aria-label={t('filesNav')} className="flex flex-col">
                <Container className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
                    <PageHeader
                        title={t('filesNav')}
                        description={t('filesDescription')}
                        actions={(
                            <>
                                {/* eslint-disable-next-line design-system/no-raw-ui-elements -- hidden picker behind the Hochladen button, as in SourcesPanel */}
                                <input
                                    ref={uploadRef}
                                    type="file"
                                    multiple
                                    hidden
                                    onChange={(e) => { void upload(e.target.files); e.target.value = ''; }}
                                />
                                <Button type="button" variant="outline" onClick={() => { void newFolder(); }} disabled={busy}>
                                    <FolderPlus aria-hidden="true" className="size-4" />
                                    {t('filesNewFolder')}
                                </Button>
                                <Button type="button" onClick={() => uploadRef.current?.click()} disabled={busy}>
                                    <Upload aria-hidden="true" className="size-4" />
                                    {t('upload')}
                                </Button>
                            </>
                        )}
                    />
                    <div className="flex flex-wrap items-center gap-stack-md md:flex-nowrap">
                        <FilterChips
                            className="min-w-0 basis-full md:basis-0 md:flex-1"
                            aria-label={t('filesFilter')}
                            value={filter}
                            onValueChange={(next) => { setFilter((next === filter ? 'all' : next) as Filter); setSelected([]); }}
                            options={[
                                ...(Object.keys(kindLabel) as FileKindFilter[]).map(k => ({ value: k, label: kindLabel[k] })),
                                { value: NO_TOPIC, label: `${t('filesNoTopicChip')} · ${noTopicCount}` },
                            ]}
                        />
                        <SegmentedControl
                            className="ml-auto shrink-0"
                            aria-label={t('viewMode')}
                            value={raster ? 'grid' : 'list'}
                            onValueChange={(v) => setRaster(v === 'grid')}
                            options={[
                                { value: 'list', label: t('viewModeList'), icon: <List className="h-4 w-4" aria-hidden="true" />, showLabel: true },
                                { value: 'grid', label: t('filesViewGrid'), icon: <LayoutGrid className="h-4 w-4" aria-hidden="true" />, showLabel: true },
                            ]}
                        />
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
                    ) : rows.length === 0 ? (
                        <p className="text-on-surface-variant">{t('filesNoMatch')}</p>
                    ) : raster ? (
                        <>
                            {rasterTrail.length > 0 && (
                                <Breadcrumb aria-label={t('filesFolderPath')}>
                                    <BreadcrumbList>
                                        <BreadcrumbItem>
                                            <BreadcrumbLink href="/files" onClick={(e) => { e.preventDefault(); setRasterFolder(undefined); }}>
                                                {t('filesNav')}
                                            </BreadcrumbLink>
                                        </BreadcrumbItem>
                                        {rasterTrail.map((f, i) => (
                                            <BreadcrumbItem key={f.id}>
                                                <BreadcrumbSeparator>/</BreadcrumbSeparator>
                                                {i === rasterTrail.length - 1 ? (
                                                    <BreadcrumbPage>{f.name}</BreadcrumbPage>
                                                ) : (
                                                    <BreadcrumbLink href="/files" onClick={(e) => { e.preventDefault(); setRasterFolder(f.id); }}>
                                                        {f.name}
                                                    </BreadcrumbLink>
                                                )}
                                            </BreadcrumbItem>
                                        ))}
                                    </BreadcrumbList>
                                </Breadcrumb>
                            )}
                            <FilesRaster rows={rows} selected={selected} onSelectedChange={setSelected} onOpenFolder={setRasterFolder} />
                        </>
                    ) : (
                        <FilesTreeGrid
                            rows={rows}
                            selected={selected}
                            onSelectedChange={setSelected}
                            onOpenTopic={onOpenKbById}
                            onUnlink={(f, topic, kbFileId) => { void unlink(f, topic, kbFileId); }}
                            onDownload={(f) => { void download(f); }}
                            onDelete={(f) => { void remove([f]); }}
                            onRenameFolder={(f) => { void renameFolder(f); }}
                            onDeleteFolder={(f) => { void removeFolder(f); }}
                        />
                    )}

                    <SelectionActionBar
                        count={selectedFiles.length}
                        countLabel={t('filesSelectedCount').replace('{n}', String(selectedFiles.length))}
                        aria-label={t('filesSelectionActions')}
                        onClear={() => setSelected([])}
                        clearLabel={t('filesClearSelection')}
                    >
                        {addTargets.length > 0 && (
                            <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => setPicking(true)}>
                                <Plus aria-hidden="true" className="size-4" />
                                {t('filesAddToTopic')}
                            </Button>
                        )}
                        <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => setMoving(true)}>
                            <FolderInput aria-hidden="true" className="size-4" />
                            {t('filesMove')}
                        </Button>
                        <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => { void remove(selectedFiles); }}>
                            <Trash2 aria-hidden="true" className="size-4" />
                            {t('delete')}
                        </Button>
                    </SelectionActionBar>
                </Container>
            </section>

            <Dialog open={picking} onOpenChange={setPicking}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('filesAddToTopic')}</DialogTitle>
                        <DialogDescription>
                            {t('filesPickTopicFor').replace('{n}', String(selectedFiles.length))}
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
                        <DialogDescription>{t('filesMoveTo').replace('{n}', String(selectedFiles.length))}</DialogDescription>
                    </DialogHeader>
                    <Command className="border border-outline-variant">
                        <CommandInput placeholder={t('filesPickFolder')} />
                        <CommandList>
                            <CommandEmpty>{t('filesNoFolderMatch')}</CommandEmpty>
                            <CommandItem value={`__top ${t('filesTopLevel')}`} onSelect={() => { void moveTo(null, t('filesTopLevel')); }}>
                                {t('filesTopLevel')}
                            </CommandItem>
                            {folderPaths(folders).map(f => (
                                <CommandItem key={f.id} value={`${f.path} ${f.id}`} onSelect={() => { void moveTo(f.id, f.path); }}>
                                    {f.path}
                                </CommandItem>
                            ))}
                        </CommandList>
                    </Command>
                </DialogContent>
            </Dialog>
        </AppChrome>
    );
}

