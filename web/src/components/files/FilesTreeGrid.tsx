import { createContext, memo, useCallback, useContext, useLayoutEffect, useMemo, useRef } from 'react';
import { Download, Ellipsis, Eye, FileText, Folder, Pencil, Replace, RotateCw, SquareArrowOutUpRight, Trash2 } from 'lucide-react';
import {
    TreeGrid, TreeGridCell, TreeGridCellButton, TreeGridCollection, TreeGridHeaderCell, TreeGridHeaderCheckbox, TreeGridHeaderRow, TreeGridSortButton,
    TreeGridIndent, TreeGridRow, TreeGridRowCheckbox, TreeGridRowCheckboxSpacer, TreeGridRowExpansionSpacer, TreeGridRowExpansionTrigger,
    TreeGridStatus, TreeGridTable, createTreeGridItems, type TreeGridStatusState,
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { formatRelative } from '../../utils/dates';
import { fillTemplate } from '../../utils/sourceDisplay';
import { fileBadge, fileTitle } from './fileKinds';
import { SOURCE_BADGE, fileIds, folderFileIds, formatSize, naturalDir, type FileRow, type FileSort, type FolderRow, type SortKey, type SourceRow, type TopicInfo } from './filesModel';
import { TopicDots } from './TopicDots';
import { InjectionBadge } from './InjectionBadge';
import type { LibraryFile } from '../../hooks/useLibraryFiles';
import { useDragSource, useDropTarget, type FolderMoveDrag } from './useFolderMoveDrag';

/**
 * The Dateien list: a W3C treegrid (DS `TreeGrid`). Files are rows; a file's
 * linked topics fan out as rows under it from its Themen chip, which is the
 * row's expansion trigger (`bare`). A chevron would read as „contains files",
 * so files have none — it is reserved for folders, which expand to their
 * subfolders, files and synced sources (one row each, no items). Folders
 * are not selectable; files and sources are (a source only moves). Topic rows hang off the
 * chip: their content starts in the Themen column, in a tinted band, the
 * name cell stays empty, and they cannot be selected — so they never read as
 * more files. They keep one cell per column header, so a screen reader
 * announces the right header.
 */
export interface FilesTreeGridProps {
    rows: FileRow[];
    selected: string[];
    onSelectedChange: (ids: string[]) => void;
    /** The list's order; the rows come sorted (`sortTree`), the header only shows and changes it. */
    sort: FileSort;
    onSortChange: (sort: FileSort) => void;
    /** Files drag onto folder rows to move there (never to reorder). */
    drag: FolderMoveDrag;
    onOpenTopic: (kbId: string) => void;
    onUnlink: (file: LibraryFile, topic: TopicInfo, kbFileId: string) => void;
    onDownload: (file: LibraryFile) => void;
    /** Opens the file's preview (the sources list's dialogs, read from the library). */
    /** `trigger` is the row's actions button, for focus to return to. */
    onPreview: (file: LibraryFile, trigger?: HTMLElement | null) => void;
    onDelete: (file: LibraryFile) => void;
    /** Opens „Durch neuere Version ersetzen" for a file. */
    onReplace: (file: LibraryFile) => void;
    /** A research report as a Word document. */
    onExportDocx: (file: LibraryFile) => void;
    /** Runs a research report's web research again; absent while it cannot run (web search off). */
    onRerunResearch?: (file: LibraryFile) => void;
    /** Topics a report may run again in (the caller may add sources there). */
    rerunKbIds?: ReadonlySet<string>;
    /** Files a newer version replaces: they carry a „Neuere Version" mark. */
    replacedIds: Set<string>;
    onRenameFolder: (folder: FolderRow) => void;
    onDeleteFolder: (folder: FolderRow) => void;
    /** Deletes a synced source from the library, like a file. */
    onDeleteSource: (row: SourceRow) => void;
    /** Opens a synced source's preview (its details and entries). */
    onPreviewSource: (row: SourceRow, trigger?: HTMLElement | null) => void;
}

/** What every row needs; one stable object, so a row re-renders only when its own data changes. */
interface RowEnv {
    drag: FolderMoveDrag;
    replacedIds: Set<string>;
    rerunKbIds: ReadonlySet<string>;
    language: ReturnType<typeof useTheme>['language'];
    t: ReturnType<typeof useTheme>['t'];
    act: {
        openTopic: (kbId: string) => void;
        unlink: (file: LibraryFile, topic: TopicInfo, kbFileId: string) => void;
        download: (file: LibraryFile) => void;
        preview: (file: LibraryFile, trigger?: HTMLElement | null) => void;
        remove: (file: LibraryFile) => void;
        replace: (file: LibraryFile) => void;
        exportDocx: (file: LibraryFile) => void;
        /** Null while a report cannot run again. */
        rerun: ((file: LibraryFile) => void) | null;
        renameFolder: (folder: FolderRow) => void;
        deleteFolder: (folder: FolderRow) => void;
        previewSource: (row: SourceRow, trigger?: HTMLElement | null) => void;
        removeSource: (row: SourceRow) => void;
        fileOf: (id: string) => LibraryFile | undefined;
    };
}

const RowEnvContext = createContext<RowEnv | null>(null);
const NO_KBS: ReadonlySet<string> = new Set();

export function FilesTreeGrid(props: FilesTreeGridProps) {
    const { rows, selected, onSelectedChange, sort, onSortChange, drag, replacedIds } = props;
    const { t, language } = useTheme();
    const items = useMemo(() => createTreeGridItems(rows, {
        getId: (r: FileRow) => r.id,
        getLabel: (r: FileRow) => labelOf(r),
        getChildren: (r: FileRow) => ((r.kind === 'file' || r.kind === 'folder') && r.children.length ? r.children : undefined),
        isSelectionDisabled: (r: FileRow) => r.kind !== 'file' && r.kind !== 'source',
    }), [rows]);
    const fileById = useMemo(() => {
        const map = new Map<string, LibraryFile>();
        const walk = (list: FileRow[]) => list.forEach(r => {
            if (r.kind === 'file') map.set(r.id, r.file);
            if (r.kind === 'folder') walk(r.children);
        });
        walk(rows);
        return map;
    }, [rows]);

    // The rows call the latest handlers without taking them as props: the view
    // passes new closures on every render, which would re-render every row.
    const latest = useRef({ props, fileById });
    useLayoutEffect(() => { latest.current = { props, fileById }; });
    const act = useMemo<RowEnv['act']>(() => ({
        openTopic: (kbId) => latest.current.props.onOpenTopic(kbId),
        unlink: (file, topic, kbFileId) => latest.current.props.onUnlink(file, topic, kbFileId),
        download: (file) => latest.current.props.onDownload(file),
        preview: (file, trigger) => latest.current.props.onPreview(file, trigger),
        remove: (file) => latest.current.props.onDelete(file),
        replace: (file) => latest.current.props.onReplace(file),
        exportDocx: (file) => latest.current.props.onExportDocx(file),
        rerun: null,
        renameFolder: (folder) => latest.current.props.onRenameFolder(folder),
        deleteFolder: (folder) => latest.current.props.onDeleteFolder(folder),
        removeSource: (row) => latest.current.props.onDeleteSource(row),
        previewSource: (row, trigger) => latest.current.props.onPreviewSource(row, trigger),
        fileOf: (id) => latest.current.fileById.get(id),
    }), []);
    // Whether a report may run again is a fact of the view (web search on), not of each render's closure.
    const canRerun = !!props.onRerunResearch;
    const rowAct = useMemo<RowEnv['act']>(() => ({
        ...act,
        rerun: canRerun ? (file) => latest.current.props.onRerunResearch?.(file) : null,
    }), [act, canRerun]);
    const rerunKbIds = props.rerunKbIds ?? NO_KBS;
    const env = useMemo<RowEnv>(() => ({ drag, replacedIds, rerunKbIds, language, t, act: rowAct }), [drag, replacedIds, rerunKbIds, language, t, rowAct]);
    // Stable: the grid memoises each row on this function.
    const renderRow = useCallback((row: FileRow) => <GridRow row={row} />, []);

    const allIds = useMemo(() => fileIds(rows), [rows]);
    const expanded = useRef<string[]>([]);
    const selectable = useMemo(() => new Set(allIds), [allIds]);
    const selectedSet = new Set(selected);
    const chosen = allIds.reduce((n, id) => n + (selectedSet.has(id) ? 1 : 0), 0);
    const allState = chosen === 0 ? false : chosen === allIds.length ? true : 'indeterminate' as const;
    // The active column flips; another one starts in its natural direction.
    const sortBy = (key: SortKey) => onSortChange(
        sort.key === key
            ? { key, dir: sort.dir === 'ascending' ? 'descending' : 'ascending' }
            : { key, dir: naturalDir(key) },
    );
    const sortHeader = (key: SortKey, label: string, align?: 'end') => (
        <TreeGridHeaderCell align={align} sort={sort.key === key ? sort.dir : undefined}>
            <TreeGridSortButton direction={sort.key === key && sort.dir} onClick={() => sortBy(key)}>
                {label}
            </TreeGridSortButton>
        </TreeGridHeaderCell>
    );

    const status = ({ change }: TreeGridStatusState): string => {
        if (change?.type !== 'selection') return '';
        if (change.count == null) {
            return change.item ? `${change.item.label} ${change.item.selected ? t('filesSelectedOne') : t('filesDeselectedOne')}.` : '';
        }
        return change.count === 0 ? t('filesSelectionNone') : t('filesSelectedCount').replace('{n}', String(change.count));
    };

    return (
        <div className="overflow-x-auto">
        <TreeGrid
            items={items}
            multiple
            // A click opens or closes a folder (folders can't be selected, so the click only expands).
            expandOnClick
            selectedItems={selected}
            onSelectedItemsChange={(ids) => onSelectedChange([...(ids ?? [])].map(String).filter(id => selectable.has(id)))}
            // Closing a folder deselects the files it hides: folders have no
            // checkbox, so a selection picked inside one and then folded away
            // would show nowhere, yet count for delete and move.
            onExpandedItemsChange={(ids) => {
                const next = [...(ids ?? [])].map(String);
                const closed = expanded.current.filter(id => !next.includes(id));
                expanded.current = next;
                if (!closed.length) return;
                const hidden = new Set(folderFileIds(rows, new Set(closed)));
                const kept = selected.filter(id => !hidden.has(id));
                if (kept.length !== selected.length) onSelectedChange(kept);
            }}
        >
            <TreeGridTable
                aria-label={t('filesNav')}
                aria-description={t('filesGridDescription')}
                // The name keeps at least 16rem: the topics column gives way first, and a
                // narrower screen scrolls the table sideways.
                columns="minmax(16rem,1fr) minmax(7rem,12rem) 8.5rem 5.5rem 2.5rem"
            >
                <TreeGridHeaderRow>
                    <TreeGridHeaderCell sort={sort.key === 'name' ? sort.dir : undefined} className="flex items-center gap-2">
                        {/* Lines the checkbox up with the rows' checkboxes, after the chevron's slot. */}
                        <TreeGridRowExpansionSpacer />
                        <TreeGridHeaderCheckbox
                            aria-label={t('filesSelectAll')}
                            checked={allState}
                            disabled={allIds.length === 0}
                            onCheckedChange={(on) => onSelectedChange(on ? allIds : [])}
                        />
                        {/* 24 slot + 8 + 18 checkbox + 8 + 34 + the button's 4px padding = 96, where the names start. */}
                        <TreeGridSortButton className="ms-[34px]" direction={sort.key === 'name' && sort.dir} onClick={() => sortBy('name')}>
                            {t('filesColName')}
                        </TreeGridSortButton>
                    </TreeGridHeaderCell>
                    {sortHeader('topics', t('filesColTopics'))}
                    {sortHeader('updated', t('filesColUpdated'))}
                    {sortHeader('size', t('filesColSize'), 'end')}
                    <TreeGridHeaderCell><span className="sr-only">{t('filesColActions')}</span></TreeGridHeaderCell>
                </TreeGridHeaderRow>
                <RowEnvContext.Provider value={env}>
                    <TreeGridCollection>{renderRow}</TreeGridCollection>
                </RowEnvContext.Provider>
            </TreeGridTable>
            <TreeGridStatus>{status}</TreeGridStatus>
        </TreeGrid>
        </div>
    );
}

function labelOf(r: FileRow): string {
    switch (r.kind) {
        case 'file': return fileTitle(r.file);
        case 'folder': return r.folder.name;
        case 'link': return r.topic.name;
        case 'source': return r.name;
    }
}

function useRowEnv(): RowEnv {
    const env = useContext(RowEnvContext);
    if (!env) throw new Error('FilesTreeGrid rows render inside FilesTreeGrid');
    return env;
}

const GridRow = memo(function GridRow({ row }: { row: FileRow }) {
    switch (row.kind) {
        case 'folder': return <FolderGridRow row={row} />;
        case 'link': return <LinkGridRow row={row} />;
        case 'source': return <SourceGridRow row={row} />;
        default: return <FileGridRow row={row} />;
    }
});

/**
 * A synced source (feed, space, repository, crawl): one entry, as in the
 * sources list. It is selected and dragged into folders like a file; its
 * menu previews it (its details and entries) or opens one of its topics.
 */
function SourceGridRow({ row }: { row: SourceRow }) {
    const { drag, language, t, act } = useRowEnv();
    const item = useMemo(() => ({ id: row.id, name: row.name }), [row.id, row.name]);
    const source = useDragSource(drag, item);
    const trigger = useRef<HTMLButtonElement>(null);
    const n = row.source.entryCount;
    return (
        <TreeGridRow itemId={row.id} selectOnClick={false} {...source.props} className={source.dragged ? 'opacity-50' : undefined}>
            <TreeGridCell>
                <TreeGridIndent>
                    <TreeGridRowExpansionSpacer />
                    <TreeGridRowCheckbox aria-label={`${t('filesSelect')} ${row.name}`} />
                    <span
                        aria-hidden="true"
                        className="inline-flex h-5 min-w-[30px] shrink-0 items-center justify-center rounded-[5px] bg-surface-container px-1 text-[9px] font-semibold tracking-wide text-on-surface-variant"
                    >
                        {SOURCE_BADGE[row.source.kind]}
                    </span>
                    <span className="truncate font-medium">{row.name}</span>
                    <span className="shrink-0 text-[13px] text-on-surface-variant">
                        {fillTemplate(n === 1 ? t('filesSourceOneEntry') : t('filesSourceEntries'), { n })}
                    </span>
                </TreeGridIndent>
            </TreeGridCell>
            <TreeGridCell>
                <TopicsChip topics={row.topics} opens={{ kind: 'menu', owner: row.name, onOpen: act.openTopic }} />
            </TreeGridCell>
            <TreeGridCell muted>{formatRelative(row.source.updatedAt, language)}</TreeGridCell>
            <TreeGridCell muted align="end">{formatSize(row.source.size, language)}</TreeGridCell>
            <TreeGridCell align="end" className="gap-1">
                <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                        <TreeGridCellButton ref={trigger} variant="icon" reveal="hover" aria-label={fillTemplate(t('filesRowActions'), { name: row.name })}>
                            <Ellipsis />
                        </TreeGridCellButton>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem onSelect={() => act.previewSource(row, trigger.current)}>
                            <Eye aria-hidden="true" />
                            {t('filesPreview')}
                        </DropdownMenuItem>
                        <DropdownMenuItem variant="destructive" onSelect={() => act.removeSource(row)}>
                            <Trash2 aria-hidden="true" />
                            {t('delete')}
                        </DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            </TreeGridCell>
        </TreeGridRow>
    );
}

function FolderGridRow({ row }: { row: FolderRow }) {
    const { drag, language, t, act } = useRowEnv();
    const target = useDropTarget(drag, { folderId: row.id });
    return (
        <TreeGridRow itemId={row.id} {...target} className="data-[drop-ready]:outline-dashed data-[drop-ready]:outline-1 data-[drop-ready]:-outline-offset-1 data-[drop-ready]:outline-primary/50 data-[drop-over]:bg-primary/10 data-[drop-over]:outline-2 data-[drop-over]:outline-solid data-[drop-over]:outline-primary">
            <TreeGridCell>
                {/* Inside the indent: a nested row's checkbox moves in with its level. */}
                <TreeGridIndent>
                    <TreeGridRowCheckboxSpacer />
                    <TreeGridRowExpansionTrigger
                        labels={{
                            expand: t('filesFolderExpand').replace('{name}', row.folder.name),
                            collapse: t('filesFolderCollapse').replace('{name}', row.folder.name),
                        }}
                    />
                    {/* As wide as a file's type badge, so the names line up. */}
                    <span aria-hidden="true" className="inline-flex min-w-[30px] shrink-0 items-center justify-center text-on-surface-variant">
                        <Folder className="size-4" />
                    </span>
                    <span className="truncate font-medium">{row.folder.name}</span>
                </TreeGridIndent>
            </TreeGridCell>
            <TreeGridCell />
            <TreeGridCell muted>{formatRelative(row.folder.createdAt, language)}</TreeGridCell>
            <TreeGridCell muted align="end">
                {(row.fileCount === 1 ? t('filesOneFile') : t('filesCount')).replace('{n}', String(row.fileCount))}
            </TreeGridCell>
            <TreeGridCell align="end" className="gap-1">
                <FolderActions folder={row} onRename={act.renameFolder} onDelete={act.deleteFolder} />
            </TreeGridCell>
        </TreeGridRow>
    );
}

function LinkGridRow({ row }: { row: Extract<FileRow, { kind: 'link' }> }) {
    const { t, act } = useRowEnv();
    return (
        <TreeGridRow itemId={row.id} className="min-h-10">
            <TreeGridCell />
            <TreeGridCell className="self-stretch rounded-none border-s-2 border-primary/30 bg-primary/5 ps-3">
                <span className="inline-flex h-6 min-w-0 items-center gap-1.5 rounded-full border border-outline-variant bg-surface-container-lowest px-2 text-xs font-medium">
                    <span aria-hidden="true" className="size-2 shrink-0 rounded-full" style={{ background: row.topic.color }} />
                    <span className="truncate">{row.topic.name}</span>
                </span>
            </TreeGridCell>
            <TreeGridCell className="self-stretch rounded-none bg-primary/5" />
            <TreeGridCell className="self-stretch rounded-none bg-primary/5" />
            {/* The actions column fits only the „…" button: a topic row's two buttons reach
                into its own empty date and size cells (a flex end overflows at the start). */}
            <TreeGridCell align="end" className="gap-1 self-stretch rounded-none bg-primary/5 pe-1 [&>*]:shrink-0 [&>*]:whitespace-nowrap">
                <TreeGridCellButton
                    variant="primary"
                    aria-label={fillTemplate(t('filesOpenTopicAria'), { name: row.topic.name })}
                    onClick={() => act.openTopic(row.topic.id)}
                >
                    {t('filesOpenTopic')}
                </TreeGridCellButton>
                {row.topic.canRemove && (
                    <TreeGridCellButton
                        aria-label={fillTemplate(t('filesUnlinkAria'), { name: row.topic.name })}
                        onClick={() => {
                            const file = act.fileOf(row.id.split(':')[0]);
                            if (file) act.unlink(file, row.topic, row.kbFileId);
                        }}
                    >
                        {t('filesUnlink')}
                    </TreeGridCellButton>
                )}
            </TreeGridCell>
        </TreeGridRow>
    );
}

const ROWS = { kind: 'rows' } as const;

/** A file's linked topics: its topic rows. */
function fileTopics(row: Extract<FileRow, { kind: 'file' }>): TopicInfo[] {
    return row.children.map(c => (c.kind === 'link' ? c.topic : null)).filter((x): x is TopicInfo => x !== null);
}

function FileGridRow({ row }: { row: Extract<FileRow, { kind: 'file' }> }) {
    const { drag, replacedIds, rerunKbIds, language, t, act } = useRowEnv();
    const item = useMemo(() => ({ id: row.id, name: fileTitle(row.file), file: row.file }), [row.id, row.file]);
    const source = useDragSource(drag, item);
    return (
        <TreeGridRow
            itemId={row.id}
            // Selection is the checkbox's (and Space's): a click on a file must not tick it,
            // nor open its topics — those open from the Themen chip.
            selectOnClick={false}
            {...source.props}
            className={source.dragged ? 'opacity-50' : undefined}
        >
            <TreeGridCell>
                <TreeGridIndent>
                    {/* The chevron's slot first: a file has none, and the checkbox stays next to its badge. */}
                    <TreeGridRowExpansionSpacer />
                    <TreeGridRowCheckbox aria-label={`${t('filesSelect')} ${fileTitle(row.file)}`} />
                    <span
                        aria-hidden="true"
                        className="inline-flex h-5 min-w-[30px] shrink-0 items-center justify-center rounded-[5px] bg-surface-container px-1 text-[9px] font-semibold tracking-wide text-on-surface-variant"
                    >
                        {fileBadge(row.file)}
                    </span>
                    <span className="truncate font-medium">{fileTitle(row.file)}</span>
                    {replacedIds.has(row.file.id) && (
                        <span className="shrink-0 rounded-full bg-primary/10 px-2 py-0.5 text-[11px] font-medium text-primary">
                            {t('versionNewer')}
                        </span>
                    )}
                    {row.file.injectionFlag && <InjectionBadge detail={row.file.injectionDetail} />}
                </TreeGridIndent>
            </TreeGridCell>
            <TreeGridCell>
                <TopicsChip topics={fileTopics(row)} opens={ROWS} />
            </TreeGridCell>
            <TreeGridCell muted>{formatRelative(row.file.createdAt, language)}</TreeGridCell>
            <TreeGridCell muted align="end">{formatSize(row.file.size, language)}</TreeGridCell>
            <TreeGridCell align="end" className="gap-1">
                <RowActions file={row.file} onPreview={act.preview} onReplace={act.replace} onDownload={act.download} onDelete={act.remove}
                    onExportDocx={act.exportDocx} onRerun={act.rerun} rerunKbIds={rerunKbIds} />
            </TreeGridCell>
        </TreeGridRow>
    );
}

/**
 * The Themen cell of every row kind: „Kein Thema", or the topics' chip (DS
 * cell chip). On a file it fans out the topic rows under it; on a synced
 * source (no copies to fan out) it opens a menu with one „Thema öffnen" per
 * topic. One component, so the two can't look apart.
 */
function TopicsChip({ topics, opens }: {
    topics: TopicInfo[];
    opens: { kind: 'rows' } | { kind: 'menu'; owner: string; onOpen: (kbId: string) => void };
}) {
    const { t } = useTheme();
    if (!topics.length) return <span className="text-[13px] text-on-surface-variant">{t('filesNoTopic')}</span>;
    const label = topics.length === 1 ? topics[0].name : t('filesTopicsCount').replace('{n}', String(topics.length));
    const names = topics.map(x => x.name).join(', ');
    const content = (
        <>
            <TopicDots topics={topics} />
            <span className="truncate">{label}</span>
        </>
    );
    if (opens.kind === 'rows') {
        return (
            <TreeGridRowExpansionTrigger
                variant="chip"
                labels={{
                    expand: t('filesTopicsExpand').replace('{names}', names),
                    collapse: t('filesTopicsCollapse').replace('{names}', names),
                }}
            >
                {content}
            </TreeGridRowExpansionTrigger>
        );
    }
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <TreeGridCellButton variant="chip" aria-label={fillTemplate(t('filesSourceTopicsAria'), { name: opens.owner, topics: names })}>
                    {content}
                </TreeGridCellButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start">
                {topics.map(topic => (
                    <DropdownMenuItem key={topic.id} onSelect={() => opens.onOpen(topic.id)}>
                        <SquareArrowOutUpRight aria-hidden="true" />
                        {fillTemplate(t('filesOpenTopicAria'), { name: topic.name })}
                    </DropdownMenuItem>
                ))}
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

/** A file row's actions behind one „…" button. */
function RowActions({ file, onPreview, onReplace, onDownload, onDelete, onExportDocx, onRerun, rerunKbIds }: {
    file: LibraryFile;
    onPreview: FilesTreeGridProps['onPreview'];
    onReplace: (file: LibraryFile) => void;
    onDownload: (file: LibraryFile) => void;
    onDelete: (file: LibraryFile) => void;
    onExportDocx: (file: LibraryFile) => void;
    onRerun: ((file: LibraryFile) => void) | null;
    rerunKbIds: ReadonlySet<string>;
}) {
    const report = file.origin === 'research';
    // Running again is a web research in the topic it ran in (the new
    // version goes there), so it needs a web report and that topic's addSources.
    const kbId = file.research?.kbId;
    const rerun = report && onRerun && file.research?.mode === 'web' && kbId && rerunKbIds.has(kbId) ? onRerun : null;
    const { t } = useTheme();
    const trigger = useRef<HTMLButtonElement>(null);
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <TreeGridCellButton ref={trigger} variant="icon" reveal="hover" aria-label={fillTemplate(t('filesRowActions'), { name: fileTitle(file) })}>
                    <Ellipsis />
                </TreeGridCellButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                <DropdownMenuItem onSelect={() => onPreview(file, trigger.current)}>
                    <Eye aria-hidden="true" />
                    {t('filesPreview')}
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => onReplace(file)}>
                    <Replace aria-hidden="true" />
                    {t('versionReplaceMenu')}
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => onDownload(file)}>
                    <Download aria-hidden="true" />
                    {t('download')}
                </DropdownMenuItem>
                {report && (
                    <DropdownMenuItem onSelect={() => onExportDocx(file)}>
                        <FileText aria-hidden="true" />
                        {t('researchExportDocx')}
                    </DropdownMenuItem>
                )}
                {rerun && (
                    <DropdownMenuItem onSelect={() => rerun(file)}>
                        <RotateCw aria-hidden="true" />
                        {t('researchRunAgain')}
                    </DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onSelect={() => onDelete(file)}>
                    <Trash2 aria-hidden="true" />
                    {t('delete')}
                </DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

/** A folder row's actions behind one „…" button, like a file row's. */
function FolderActions({ folder, onRename, onDelete }: {
    folder: FolderRow;
    onRename: (folder: FolderRow) => void;
    onDelete: (folder: FolderRow) => void;
}) {
    const { t } = useTheme();
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <TreeGridCellButton variant="icon" reveal="hover" aria-label={fillTemplate(t('filesRowActions'), { name: folder.folder.name })}>
                    <Ellipsis />
                </TreeGridCellButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                <DropdownMenuItem onSelect={() => onRename(folder)}>
                    <Pencil aria-hidden="true" />
                    {t('rename')}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onSelect={() => onDelete(folder)}>
                    <Trash2 aria-hidden="true" />
                    {t('delete')}
                </DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    );
}
