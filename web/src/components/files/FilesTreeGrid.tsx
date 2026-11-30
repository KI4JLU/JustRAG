import { useMemo, useRef } from 'react';
import { ChevronDown, Download, Ellipsis, Eye, Folder, Pencil, Replace, Trash2 } from 'lucide-react';
import {
    TreeGrid, TreeGridCell, TreeGridCellButton, TreeGridCollection, TreeGridHeaderCell, TreeGridHeaderRow,
    TreeGridIndent, TreeGridRow, TreeGridRowCheckbox, TreeGridRowCheckboxSpacer, TreeGridRowExpansionSpacer, TreeGridRowExpansionTrigger,
    TreeGridStatus, TreeGridTable, createTreeGridItems, cn, type TreeGridStatusState,
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { formatRelative } from '../../utils/dates';
import { fillTemplate } from '../../utils/sourceDisplay';
import { fileBadge } from './fileKinds';
import { formatSize, type FileRow, type FolderRow, type TopicInfo } from './filesModel';
import { TopicDots } from './TopicDots';
import { InjectionBadge } from './InjectionBadge';
import type { LibraryFile } from '../../hooks/useLibraryFiles';

/**
 * The Dateien list: a W3C treegrid (DS `TreeGrid`). Files are rows; a file's
 * linked topics fan out as rows under it from its Themen chip, which is the
 * row's expansion trigger (`bare`). A chevron would read as „contains files",
 * so files have none — it is reserved for folders, which expand to their
 * subfolders and files. Folders are not selectable; the batch actions are
 * for files. Topic rows hang off the
 * chip: their content starts in the Themen column, in a tinted band, the
 * name cell stays empty, and they cannot be selected — so they never read as
 * more files. They keep one cell per column header, so a screen reader
 * announces the right header.
 */
export interface FilesTreeGridProps {
    rows: FileRow[];
    selected: string[];
    onSelectedChange: (ids: string[]) => void;
    onOpenTopic: (kbId: string) => void;
    onUnlink: (file: LibraryFile, topic: TopicInfo, kbFileId: string) => void;
    onDownload: (file: LibraryFile) => void;
    /** Opens the file's preview (the sources list's dialogs, read from the library). */
    /** `trigger` is the row's actions button, for focus to return to. */
    onPreview: (file: LibraryFile, trigger?: HTMLElement | null) => void;
    onDelete: (file: LibraryFile) => void;
    /** Opens „Durch neuere Version ersetzen" for a file. */
    onReplace: (file: LibraryFile) => void;
    /** Files a newer version replaces: they carry a „Neuere Version" mark. */
    replacedIds: Set<string>;
    onRenameFolder: (folder: FolderRow) => void;
    onDeleteFolder: (folder: FolderRow) => void;
}

export function FilesTreeGrid({ rows, selected, onSelectedChange, onOpenTopic, onUnlink, onDownload, onDelete, onReplace, onPreview, replacedIds, onRenameFolder, onDeleteFolder }: FilesTreeGridProps) {
    const { t, language } = useTheme();
    const items = useMemo(() => createTreeGridItems(rows, {
        getId: (r: FileRow) => r.id,
        getLabel: (r: FileRow) => (r.kind === 'file' ? r.file.name : r.kind === 'folder' ? r.folder.name : r.topic.name),
        getChildren: (r: FileRow) => (r.kind !== 'link' && r.children.length ? r.children : undefined),
        isSelectionDisabled: (r: FileRow) => r.kind !== 'file',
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
            selectedItems={selected}
            onSelectedItemsChange={(ids) => onSelectedChange([...(ids ?? [])].filter(id => fileById.has(String(id))).map(String))}
        >
            <TreeGridTable
                aria-label={t('filesNav')}
                aria-description={t('filesGridDescription')}
                // The name keeps at least 12rem; a narrow screen scrolls the table sideways.
                columns="minmax(12rem,1fr) 12rem 8.5rem 5.5rem 9.5rem"
            >
                <TreeGridHeaderRow>
                    <TreeGridHeaderCell className="ps-[96px]">{t('filesColName')}</TreeGridHeaderCell>
                    <TreeGridHeaderCell>{t('filesColTopics')}</TreeGridHeaderCell>
                    <TreeGridHeaderCell>{t('filesColUpdated')}</TreeGridHeaderCell>
                    <TreeGridHeaderCell align="end">{t('filesColSize')}</TreeGridHeaderCell>
                    <TreeGridHeaderCell><span className="sr-only">{t('filesColActions')}</span></TreeGridHeaderCell>
                </TreeGridHeaderRow>
                <TreeGridCollection>
                    {(row: FileRow) => row.kind === 'folder' ? (
                        <TreeGridRow itemId={row.id}>
                            <TreeGridCell>
                                <TreeGridRowCheckboxSpacer />
                                <TreeGridIndent>
                                    <TreeGridRowExpansionTrigger
                                        labels={{
                                            expand: t('filesFolderExpand').replace('{name}', row.folder.name),
                                            collapse: t('filesFolderCollapse').replace('{name}', row.folder.name),
                                        }}
                                    />
                                    <span
                                        aria-hidden="true"
                                        className="inline-flex h-5 min-w-[30px] shrink-0 items-center justify-center rounded-[5px] bg-surface-container text-on-surface-variant"
                                    >
                                        <Folder className="size-3.5" />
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
                                <TreeGridCellButton variant="icon" aria-label={`${t('filesRenameFolder')}: ${row.folder.name}`} onClick={() => onRenameFolder(row)}>
                                    <Pencil />
                                </TreeGridCellButton>
                                <TreeGridCellButton variant="icon" aria-label={`${t('filesDeleteFolder')}: ${row.folder.name}`} onClick={() => onDeleteFolder(row)}>
                                    <Trash2 />
                                </TreeGridCellButton>
                            </TreeGridCell>
                        </TreeGridRow>
                    ) : row.kind === 'link' ? (
                        <TreeGridRow itemId={row.id} className="min-h-10 hover:bg-transparent">
                            <TreeGridCell />
                            <TreeGridCell className="self-stretch rounded-none border-s-2 border-primary/30 bg-primary/5 ps-3">
                                <span className="inline-flex h-6 min-w-0 items-center gap-1.5 rounded-full border border-outline-variant bg-surface-container-lowest px-2 text-xs font-medium">
                                    <span aria-hidden="true" className="size-2 shrink-0 rounded-full" style={{ background: row.topic.color }} />
                                    <span className="truncate">{row.topic.name}</span>
                                </span>
                            </TreeGridCell>
                            <TreeGridCell className="self-stretch rounded-none bg-primary/5" />
                            <TreeGridCell className="self-stretch rounded-none bg-primary/5" />
                            <TreeGridCell align="end" className="gap-1 self-stretch rounded-none bg-primary/5 pe-1">
                                <TreeGridCellButton
                                    variant="primary"
                                    aria-label={fillTemplate(t('filesOpenTopicAria'), { name: row.topic.name })}
                                    onClick={() => onOpenTopic(row.topic.id)}
                                >
                                    {t('filesOpenTopic')}
                                </TreeGridCellButton>
                                {row.topic.canRemove && (
                                    <TreeGridCellButton
                                        aria-label={fillTemplate(t('filesUnlinkAria'), { name: row.topic.name })}
                                        onClick={() => {
                                            const file = fileById.get(row.id.split(':')[0]);
                                            if (file) onUnlink(file, row.topic, row.kbFileId);
                                        }}
                                    >
                                        {t('filesUnlink')}
                                    </TreeGridCellButton>
                                )}
                            </TreeGridCell>
                        </TreeGridRow>
                    ) : (
                        <TreeGridRow itemId={row.id}>
                            <TreeGridCell>
                                <TreeGridRowCheckbox aria-label={`${t('filesSelect')} ${row.file.name}`} />
                                <TreeGridIndent>
                                    <TreeGridRowExpansionSpacer />
                                    <span
                                        aria-hidden="true"
                                        className="inline-flex h-5 min-w-[30px] shrink-0 items-center justify-center rounded-[5px] bg-surface-container px-1 text-[9px] font-semibold tracking-wide text-on-surface-variant"
                                    >
                                        {fileBadge(row.file)}
                                    </span>
                                    <span className="truncate font-medium">{row.file.name}</span>
                                    {replacedIds.has(row.file.id) && (
                                        <span className="shrink-0 rounded-full bg-primary/10 px-2 py-0.5 text-[11px] font-medium text-primary">
                                            {t('versionNewer')}
                                        </span>
                                    )}
                                    {row.file.injectionFlag && <InjectionBadge detail={row.file.injectionDetail} />}
                                </TreeGridIndent>
                            </TreeGridCell>
                            <TreeGridCell>
                                <TopicsChip row={row} />
                            </TreeGridCell>
                            <TreeGridCell muted>{formatRelative(row.file.createdAt, language)}</TreeGridCell>
                            <TreeGridCell muted align="end">{formatSize(row.file.size, language)}</TreeGridCell>
                            <TreeGridCell align="end" className="gap-1">
                                <RowActions file={row.file} onPreview={onPreview} onReplace={onReplace} onDownload={onDownload} onDelete={onDelete} />
                            </TreeGridCell>
                        </TreeGridRow>
                    )}
                </TreeGridCollection>
            </TreeGridTable>
            <TreeGridStatus>{status}</TreeGridStatus>
        </TreeGrid>
        </div>
    );
}

/** The Themen cell: the linked topics' chip (the expansion trigger), or „Kein Thema". */
function TopicsChip({ row }: { row: Extract<FileRow, { kind: 'file' }> }) {
    const { t } = useTheme();
    const topics = row.children.map(c => (c.kind === 'link' ? c.topic : null)).filter((x): x is TopicInfo => x !== null);
    if (!topics.length) return <span className="text-[13px] text-on-surface-variant">{t('filesNoTopic')}</span>;
    const label = topics.length === 1 ? topics[0].name : t('filesTopicsCount').replace('{n}', String(topics.length));
    const names = topics.map(x => x.name).join(', ');
    return (
        <TreeGridRowExpansionTrigger
            bare
            labels={{
                expand: t('filesTopicsExpand').replace('{names}', names),
                collapse: t('filesTopicsCollapse').replace('{names}', names),
            }}
            title={names}
            className={cn(
                'inline-flex h-7 max-w-full items-center gap-2 rounded-full bg-surface-container-low px-2.5 text-[13px] font-medium text-on-surface',
                'outline-none hover:bg-surface-container focus-visible:ring-2 focus-visible:ring-focus-ring',
                'data-expanded:bg-primary/10 data-expanded:text-primary',
                '[&_[data-chev]]:transition-transform data-expanded:[&_[data-chev]]:rotate-180 motion-reduce:[&_[data-chev]]:transition-none',
            )}
        >
            <TopicDots topics={topics} />
            <span className="truncate">{label}</span>
            <ChevronDown data-chev="" aria-hidden="true" className="size-3.5 shrink-0 text-on-surface-variant" />
        </TreeGridRowExpansionTrigger>
    );
}

/** A file row's actions behind one „…" button. */
function RowActions({ file, onPreview, onReplace, onDownload, onDelete }: {
    file: LibraryFile;
    onPreview: FilesTreeGridProps['onPreview'];
    onReplace: (file: LibraryFile) => void;
    onDownload: (file: LibraryFile) => void;
    onDelete: (file: LibraryFile) => void;
}) {
    const { t } = useTheme();
    const trigger = useRef<HTMLButtonElement>(null);
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <TreeGridCellButton ref={trigger} variant="icon" aria-label={fillTemplate(t('filesRowActions'), { name: file.name })}>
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
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onSelect={() => onDelete(file)}>
                    <Trash2 aria-hidden="true" />
                    {t('delete')}
                </DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    );
}
