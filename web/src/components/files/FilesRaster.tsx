import { memo, useCallback, useLayoutEffect, useMemo, useRef } from 'react';
import { FileTile, Grid } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { formatRelative } from '../../utils/dates';
import { fileBadge, fileTitle } from './fileKinds';
import { SOURCE_BADGE, type FileItemRow, type FileRow, type SourceRow, type TopicInfo } from './filesModel';
import type { LibraryFile } from '../../hooks/useLibraryFiles';
import { fillTemplate } from '../../utils/sourceDisplay';
import { TopicDots } from './TopicDots';
import { useLibraryThumb } from './libraryPreviews';
import { useDragSource, useDropTarget, type FolderMoveDrag } from './useFolderMoveDrag';

/**
 * The Dateien „Raster": portrait tiles with the file's preview (the hover
 * preview's thumbnails, built as tiles scroll into view) — or the large type
 * badge where there is none. Topic dots bottom right, „Thema · date" below.
 * Folders of the current level come first as tiles that open them.
 * The checkbox (on hover, focus or while anything is selected) selects; the actions are in the selection bar.
 * Opening a file tile shows its preview.
 */
export interface FilesRasterProps {
    rows: FileRow[];
    selected: string[];
    onSelectedChange: (ids: string[]) => void;
    onOpenFolder: (id: string) => void;
    onPreview: (file: LibraryFile) => void;
    /** Opens a synced source's preview. */
    onPreviewSource: (row: SourceRow, trigger?: HTMLElement | null) => void;
    /** File tiles drag onto folder tiles to move there. */
    drag: FolderMoveDrag;
}

export function FilesRaster({ rows, selected, onSelectedChange, onOpenFolder, onPreview, onPreviewSource, drag }: FilesRasterProps) {
    const { t } = useTheme();
    const set = new Set(selected);
    const selectionMode = selected.length > 0;
    // Tiles are memoised: their callbacks are stable and read the latest props.
    const latest = useRef({ selected, onSelectedChange, onOpenFolder, onPreview, onPreviewSource });
    useLayoutEffect(() => { latest.current = { selected, onSelectedChange, onOpenFolder, onPreview, onPreviewSource }; });
    const toggle = useCallback((id: string, on: boolean) => {
        const { selected: now, onSelectedChange: change } = latest.current;
        change(on ? [...now, id] : now.filter(x => x !== id));
    }, []);
    const openFolder = useCallback((id: string) => latest.current.onOpenFolder(id), []);
    const preview = useCallback((file: LibraryFile) => latest.current.onPreview(file), []);
    const previewSource = useCallback((row: SourceRow) => latest.current.onPreviewSource(row), []);
    return (
        <Grid cols="tiles" gap="md" role="list" aria-label={t('filesNav')}>
            {rows.map(row => {
                switch (row.kind) {
                    case 'folder': return <FolderTile key={row.id} row={row} drag={drag} onOpen={openFolder} />;
                    case 'source': return <SourceTile key={row.id} row={row} drag={drag} selected={set.has(row.id)} selectionMode={selectionMode} onToggle={toggle} onOpen={previewSource} />;
                    case 'file': return <FileTileItem key={row.id} row={row} drag={drag} selected={set.has(row.id)} selectionMode={selectionMode} onToggle={toggle} onOpen={preview} />;
                    default: return null;
                }
            })}
        </Grid>
    );
}

const FolderTile = memo(function FolderTile({ row, drag, onOpen }: {
    row: Extract<FileRow, { kind: 'folder' }>;
    drag: FolderMoveDrag;
    onOpen: (id: string) => void;
}) {
    const { t, language } = useTheme();
    const target = useDropTarget(drag, { folderId: row.id });
    return (
        <div role="listitem" {...target} className="rounded-2xl data-[drop-ready]:outline-dashed data-[drop-ready]:outline-1 data-[drop-ready]:outline-offset-2 data-[drop-ready]:outline-primary/50 data-[drop-over]:outline-2 data-[drop-over]:outline-solid data-[drop-over]:outline-primary">
            <FileTile
                title={row.folder.name}
                badge={t('filesFolderBadge')}
                meta={`${(row.fileCount === 1 ? t('filesOneFile') : t('filesCount')).replace('{n}', String(row.fileCount))} · ${formatRelative(row.folder.createdAt, language)}`}
                onOpen={() => onOpen(row.id)}
            />
        </div>
    );
});

/** A synced source: selected and dragged like a file; opening it shows its preview. */
const SourceTile = memo(function SourceTile({ row, drag, selected, selectionMode, onToggle, onOpen }: {
    row: SourceRow;
    drag: FolderMoveDrag;
    selected: boolean;
    selectionMode: boolean;
    onToggle: (id: string, on: boolean) => void;
    onOpen: (row: SourceRow) => void;
}) {
    const { t, language } = useTheme();
    const item = useMemo(() => ({ id: row.id, name: row.name }), [row.id, row.name]);
    const source = useDragSource(drag, item);
    const n = row.source.entryCount;
    return (
        <div role="listitem" {...source.props} className={source.dragged ? 'opacity-50' : undefined}>
            <FileTile
                title={row.name}
                badge={SOURCE_BADGE[row.source.kind]}
                meta={`${fillTemplate(n === 1 ? t('filesSourceOneEntry') : t('filesSourceEntries'), { n })} · ${formatRelative(row.source.updatedAt, language)}`}
                marks={<TopicDots topics={row.topics} ringClass="ring-surface-container-lowest" />}
                selectable
                selected={selected}
                selectionMode={selectionMode}
                selectLabel={t('filesSelect')}
                onSelectedChange={(on) => onToggle(row.id, on)}
                onOpen={() => onOpen(row)}
            />
        </div>
    );
});

const FileTileItem = memo(function FileTileItem({ row, drag, selected, selectionMode, onToggle, onOpen }: {
    row: FileItemRow;
    drag: FolderMoveDrag;
    selected: boolean;
    selectionMode: boolean;
    onToggle: (id: string, on: boolean) => void;
    onOpen: (file: LibraryFile) => void;
}) {
    const item = useMemo(() => ({ id: row.id, name: fileTitle(row.file), file: row.file }), [row.id, row.file]);
    const source = useDragSource(drag, item);
    return (
        <div role="listitem" {...source.props} className={source.dragged ? 'opacity-50' : undefined}>
            <Tile row={row} selected={selected} selectionMode={selectionMode} onToggle={(on) => onToggle(row.id, on)} onOpen={() => onOpen(row.file)} />
        </div>
    );
});

function Tile({ row, selected, selectionMode, onToggle, onOpen }: {
    row: FileItemRow;
    selected: boolean;
    selectionMode: boolean;
    onToggle: (on: boolean) => void;
    onOpen: () => void;
}) {
    const { t, language } = useTheme();
    const { ref, thumb, loading } = useLibraryThumb(row.file);
    const topics = row.children.flatMap(c => (c.kind === 'link' ? [c.topic] : [])) as TopicInfo[];
    const where = topics.length === 0 ? t('filesNoTopic') : topics.length === 1 ? topics[0].name : t('filesTopicsCount').replace('{n}', String(topics.length));
    return (
        <FileTile
            ref={ref}
            title={fileTitle(row.file)}
            meta={`${where} · ${formatRelative(row.file.createdAt, language)}`}
            badge={fileBadge(row.file)}
            imageUrl={thumb?.url}
            text={thumb?.text}
            loading={loading}
            marks={<TopicDots topics={topics} ringClass="ring-surface-container-lowest" />}
            selectable
            selected={selected}
            selectionMode={selectionMode}
            selectLabel={t('filesSelect')}
            onSelectedChange={onToggle}
            onOpen={onOpen}
        />
    );
}
