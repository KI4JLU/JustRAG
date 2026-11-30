import { FileTile, Grid } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { formatRelative } from '../../utils/dates';
import { fileBadge } from './fileKinds';
import type { FileItemRow, FileRow, TopicInfo } from './filesModel';
import type { LibraryFile } from '../../hooks/useLibraryFiles';
import { TopicDots } from './TopicDots';
import { useLibraryThumb } from './libraryPreviews';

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
}

export function FilesRaster({ rows, selected, onSelectedChange, onOpenFolder, onPreview }: FilesRasterProps) {
    const { t, language } = useTheme();
    const set = new Set(selected);
    const toggle = (id: string, on: boolean) => onSelectedChange(on ? [...selected, id] : selected.filter(x => x !== id));
    return (
        <Grid cols="tiles" gap="md" role="list" aria-label={t('filesNav')}>
            {rows.map(row => row.kind === 'folder' ? (
                <div role="listitem" key={row.id}>
                    <FileTile
                        title={row.folder.name}
                        badge={t('filesFolderBadge')}
                        meta={`${(row.fileCount === 1 ? t('filesOneFile') : t('filesCount')).replace('{n}', String(row.fileCount))} · ${formatRelative(row.folder.createdAt, language)}`}
                        onOpen={() => onOpenFolder(row.id)}
                    />
                </div>
            ) : row.kind === 'file' && (
                <div role="listitem" key={row.id}>
                    <Tile row={row} selected={set.has(row.id)} selectionMode={selected.length > 0} onToggle={(on) => toggle(row.id, on)} onOpen={() => onPreview(row.file)} />
                </div>
            ))}
        </Grid>
    );
}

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
            title={row.file.name}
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
