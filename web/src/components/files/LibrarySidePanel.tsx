import { createElement, useMemo, useState } from 'react';
import { Check, ChevronRight, Eye, Folder, Paperclip, Plus } from 'lucide-react';
import { Button, Input, SidebarCard, SidebarCardList, cn } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { addLibraryFilesToKb, useLibraryFiles, type LibraryFile } from '../../hooks/useLibraryFiles';
import { sourceIconFor } from '../sidebar/sourceIconFor';
import { fillTemplate } from '../../utils/sourceDisplay';
import { userErrorMessage } from '../../utils/userErrors';
import { fileBadge } from './fileKinds';
import { startLibraryDrag } from './libraryDrag';
import { buildRows, buildTree, type FileRow } from './filesModel';
import { useLibraryPreview } from './useLibraryPreview';
import { InjectionBadge } from './InjectionBadge';

/**
 * „Dateien" in the chat's side panel (KI4JLU/Atlas#219): the user's library
 * beside a topic, to drag a file into the sources card („Quellen hinzufügen")
 * or into the prompt input. A file already a source of this topic shows a
 * check mark. Dragging is pointer-only, so every row also has buttons: „+"
 * adds it as a source (with `addSources`), the paperclip attaches it to the
 * next message, the eye opens its preview. Both announce the result (a toast, a live region).
 */
export interface LibrarySidePanelProps {
    kbId: string;
    /** The caller may add sources to this topic. */
    canAdd: boolean;
    /** Re-read the topic's source list after an add. */
    onSourcesChanged: () => void;
    /** Attaches the file to the composer; its chip then shows the upload and any refusal. */
    onAttach: (file: LibraryFile) => void;
    /** The composer can take a file now (not while a role or task must be chosen first). */
    canAttach?: boolean;
    /** Whether the caller may preview sources in a topic (`previewSources`); unknown topics are tried. */
    canPreviewIn?: (kbId: string) => boolean;
}

export function LibrarySidePanel({ kbId, canAdd, onSourcesChanged, onAttach, canAttach = true, canPreviewIn: canPreviewHere }: LibrarySidePanelProps) {
    const { t } = useTheme();
    const toast = useToast();
    const { files, folders, status, reload } = useLibraryFiles();
    const [query, setQuery] = useState('');
    const [open, setOpen] = useState<Set<string>>(new Set());
    const [busy, setBusy] = useState<string | null>(null);
    // Spreadsheet tables: this topic's first, where the caller may preview them.
    const { openPreview, previewHost } = useLibraryPreview({ preferKb: kbId, canPreviewIn: canPreviewHere });

    const q = query.trim().toLocaleLowerCase();
    const rows = useMemo(() => {
        const fileRows = buildRows(files.filter(f => !q || f.name.toLocaleLowerCase().includes(q)), new Map(), '');
        // A search lists the matches flat; otherwise folders group them.
        return q ? fileRows : buildTree(folders, fileRows);
    }, [files, folders, q]);

    const add = async (file: LibraryFile) => {
        setBusy(file.id);
        try {
            const res = await addLibraryFilesToKb(kbId, [file.id]);
            if (res.added.length) toast.success(fillTemplate(t('filesAddedAsSource'), { name: file.name }));
            else if (res.skipped.some(s => s.reason === 'already_in_kb')) toast.info(fillTemplate(t('filesAlreadySource'), { name: file.name }));
            else toast.error(t('filesTopicFull'));
            onSourcesChanged();
            void reload({ silent: true });
        } catch (err) {
            toast.error(userErrorMessage(err, t));
        }
        setBusy(null);
    };

    const fileRow = (row: Extract<FileRow, { kind: 'file' }>) => {
        const linked = row.file.kbs.some(k => k.kbId === kbId);
        return (
            <SidebarCard
                key={row.id}
                draggable
                onDragStart={(e) => startLibraryDrag(e, row.file)}
                icon={createElement(sourceIconFor({ name: row.file.name, type: row.file.mime, origin: 'upload' }), { 'aria-hidden': true })}
                iconText={fileBadge(row.file)}
                title={row.file.name}
                meta={row.file.injectionFlag ? <InjectionBadge detail={row.file.injectionDetail} /> : undefined}
                extra={(
                    <span className="flex items-center">
                        {/* SidebarCard shows no indicator beside extras, so the mark sits here. */}
                        {linked && <Check role="img" aria-label={t('filesIsSource')} className="mx-1.5 size-4 text-primary" />}
                        <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            className="size-7"
                            aria-label={`${t('filesPreview')}: ${row.file.name}`}
                            title={t('filesPreview')}
                            onClick={() => openPreview(row.file)}
                        >
                            <Eye className="size-4" aria-hidden="true" />
                        </Button>
                        {canAttach && <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            className="size-7"
                            aria-label={fillTemplate(t('filesAttachToMessage'), { name: row.file.name })}
                            title={t('filesAttach')}
                            onClick={() => onAttach(row.file)}
                        >
                            <Paperclip className="size-4" aria-hidden="true" />
                        </Button>}
                        {canAdd && !linked && (
                            <Button
                                type="button"
                                variant="ghost"
                                size="icon"
                                className="size-7"
                                aria-label={fillTemplate(t('filesAddAsSourceAria'), { name: row.file.name })}
                                title={t('filesAddAsSource')}
                                disabled={busy === row.id}
                                onClick={() => { void add(row.file); }}
                            >
                                <Plus className="size-4" aria-hidden="true" />
                            </Button>
                        )}
                    </span>
                )}
            />
        );
    };

    const level = (list: FileRow[], depth: number): React.ReactNode[] => list.flatMap(row => {
        if (row.kind === 'file') return [fileRow(row)];
        if (row.kind !== 'folder') return [];
        const isOpen = open.has(row.id);
        return [
            <li key={row.id} className="list-none">
                <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    aria-expanded={isOpen}
                    onClick={() => setOpen(s => { const n = new Set(s); if (isOpen) n.delete(row.id); else n.add(row.id); return n; })}
                    className="w-full justify-start gap-1.5"
                    style={{ paddingInlineStart: `${0.5 + depth}rem` }}
                >
                    <ChevronRight aria-hidden="true" className={cn('size-4 shrink-0 text-on-surface-variant transition-transform motion-reduce:transition-none', isOpen && 'rotate-90')} />
                    <Folder aria-hidden="true" className="size-4 shrink-0 text-on-surface-variant" />
                    <span className="truncate">{row.folder.name}</span>
                    <span className="ms-auto text-xs text-on-surface-variant">{row.fileCount}</span>
                </Button>
                {isOpen && <SidebarCardList iconSlot="badge" className="ps-3">{level(row.children, depth + 1)}</SidebarCardList>}
            </li>,
        ];
    });

    return (
        <div className="flex h-full min-h-0 flex-col gap-2 p-2">
            <Input
                type="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t('filesSearch')}
                aria-label={t('filesSearch')}
            />
            <p className="m-0 px-1 text-xs text-on-surface-variant">{canAdd ? t('filesDragHint') : t('filesDragHintAttach')}</p>
            <div className="min-h-0 flex-1 overflow-y-auto">
                {status === 'loading' ? (
                    <p className="px-2 text-sm text-on-surface-variant">{t('loading')}</p>
                ) : status === 'failed' ? (
                    <div className="flex flex-col items-start gap-2 px-2 text-sm text-on-surface-variant">
                        <p className="m-0">{t('filesLoadFailed')}</p>
                        <Button type="button" variant="outline" size="sm" onClick={() => { void reload(); }}>{t('topicsLoadRetry')}</Button>
                    </div>
                ) : rows.length === 0 ? (
                    <p className="px-2 text-sm text-on-surface-variant">{q ? t('filesNoMatch') : t('filesEmptyTitle')}</p>
                ) : (
                    <SidebarCardList iconSlot="badge">{level(rows, 0)}</SidebarCardList>
                )}
            </div>
            {previewHost}
        </div>
    );
}
