import { useLayoutEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { LibraryFile } from '../../hooks/useLibraryFiles';
import { startLibraryDrag } from './libraryDrag';

/**
 * Moving files into a folder by drag and drop in the Dateien view. Dragging a
 * file never reorders the list (its order comes from the sort); it offers the
 * folders as drop targets: the folder rows and tiles themselves, and the
 * „Verschieben nach" bar that shows while a drag runs.
 *
 * A drag carries the whole selection when the dragged item is part of it,
 * otherwise only that item. Items are files and synced sources (by row id).
 * A file's drag is also an ordinary library-file drag (`startLibraryDrag`),
 * so it still drops into a topic's sources elsewhere.
 *
 * The drag lives in a small store, not in the view's state: a list of
 * hundreds of rows must not re-render whole whenever the pointer crosses a
 * folder. Each source and target subscribes to its own state
 * (`useDragSource`, `useDropTarget`) and re-renders only when that changes.
 *
 * The keyboard way to do the same is the selection bar's „Verschieben".
 */
export interface DragSourceProps {
    draggable: true;
    onDragStart: (e: React.DragEvent) => void;
    onDragEnd: () => void;
}

export interface DropTargetProps {
    onDragEnter: (e: React.DragEvent) => void;
    onDragOver: (e: React.DragEvent) => void;
    onDragLeave: (e: React.DragEvent) => void;
    onDrop: (e: React.DragEvent) => void;
    /** Set while the drag hovers this target. */
    'data-drop-over'?: '';
    /** Set on every target the running drag may drop on. */
    'data-drop-ready'?: '';
}

/** What a drag source carries: a row id and its name; a file also its library file. */
export interface DragItem {
    id: string;
    name: string;
    file?: LibraryFile;
}

/** A drop target: a folder (`null` is the top level), or „Neuer Ordner". */
export type DropTarget = { folderId: string | null } | 'new';

/** Stable for the view's lifetime; read its state through the hooks below. */
export interface FolderMoveDrag {
    subscribe: (listener: () => void) => () => void;
    /** The ids of the dragged files; empty while nothing is dragged. */
    getDragging: () => string[];
    getOver: () => string | null;
    /** Whether the running drag has a file that is not already in this folder. */
    canDropOn: (folderId: string | null) => boolean;
    sourceHandlers: (item: DragItem) => DragSourceProps;
    targetHandlers: (target: DropTarget) => Omit<DropTargetProps, 'data-drop-over' | 'data-drop-ready'>;
}

const TOP = '\u0000top';
const NEW = '\u0000new';
const keyOf = (target: DropTarget) => (target === 'new' ? NEW : target.folderId ?? TOP);
const NONE: string[] = [];

interface Options {
    selected: string[];
    /** The folder an item is in now (null: the top level). */
    folderOf: (id: string) => string | null;
    onMove: (ids: string[], folderId: string | null) => void;
    /** Files dropped on „Neuer Ordner": ask for a name, create it, move them in. */
    onNewFolder: (ids: string[]) => void;
    /** The drag image's text for several files, e.g. „3 Dateien". */
    countLabel: (n: number) => string;
}

export function useFolderMoveDrag(options: Options): FolderMoveDrag {
    // The store never changes; its handlers read the view's latest options.
    const [store] = useState(() => createDrag(options));
    useLayoutEffect(() => { store.setOptions(options); });
    return store.drag;
}

/** The store behind `useFolderMoveDrag`. */
function createDrag(initial: Options): { drag: FolderMoveDrag; setOptions: (next: Options) => void } {
    const opts = { current: initial };
    const listeners = new Set<() => void>();
    // `active` is what the handlers see, from `dragstart` on; `shown` is what
    // renders, published a tick later: changing the page inside `dragstart`
    // can cancel the drag in Chromium.
    let active: string[] = NONE;
    let shown: string[] = NONE;
    let over: string | null = null;
    let timer: number | undefined;
    const emit = () => listeners.forEach(l => l());

    const end = () => {
        window.clearTimeout(timer);
        active = NONE;
        shown = NONE;
        over = null;
        emit();
    };
    const setOver = (key: string | null) => {
        if (over === key) return;
        over = key;
        emit();
    };
    const canDropOn = (folderId: string | null) => active.some(id => opts.current.folderOf(id) !== folderId);
    const allowed = (target: DropTarget) => target === 'new' || canDropOn(target.folderId);

    const drag: FolderMoveDrag = {
        subscribe: (l) => { listeners.add(l); return () => { listeners.delete(l); }; },
        getDragging: () => shown,
        getOver: () => over,
        canDropOn,
        sourceHandlers: (item) => ({
            draggable: true,
            onDragStart: (e) => {
                const { selected, countLabel } = opts.current;
                const ids = selected.includes(item.id) ? selected : [item.id];
                if (item.file) startLibraryDrag(e, item.file);
                e.dataTransfer.effectAllowed = item.file ? 'copyMove' : 'move';
                setDragChip(e, ids.length > 1 ? countLabel(ids.length) : item.name);
                active = ids;
                timer = window.setTimeout(() => { shown = ids; emit(); }, 0);
            },
            onDragEnd: end,
        }),
        targetHandlers: (target) => {
            const key = keyOf(target);
            const accept = (e: React.DragEvent) => {
                if (!active.length || !allowed(target)) return false;
                e.preventDefault();
                e.dataTransfer.dropEffect = 'move';
                return true;
            };
            return {
                onDragEnter: (e) => { if (accept(e)) setOver(key); },
                onDragOver: (e) => { if (accept(e)) setOver(key); },
                onDragLeave: (e) => {
                    // Leaving into a child of the target is still over it.
                    if (e.currentTarget.contains(e.relatedTarget as Node | null)) return;
                    if (over === key) setOver(null);
                },
                onDrop: (e) => {
                    if (!accept(e)) return;
                    const ids = active;
                    end();
                    if (target === 'new') {
                        opts.current.onNewFolder(ids);
                        return;
                    }
                    const moving = ids.filter(id => opts.current.folderOf(id) !== target.folderId);
                    if (moving.length) opts.current.onMove(moving, target.folderId);
                },
            };
        },
    };
    return { drag, setOptions: (next) => { opts.current = next; } };
}

/** The dragged files' ids; re-renders only when a drag starts or ends. */
export function useDragging(drag: FolderMoveDrag): string[] {
    return useSyncExternalStore(drag.subscribe, drag.getDragging);
}

/** A drag source's props, and whether it is being dragged now. */
export function useDragSource(drag: FolderMoveDrag, item: DragItem): { props: DragSourceProps; dragged: boolean } {
    const { id, name, file } = item;
    const dragged = useSyncExternalStore(drag.subscribe, () => drag.getDragging().includes(id));
    const props = useMemo(() => drag.sourceHandlers({ id, name, file }), [drag, id, name, file]);
    return { props, dragged };
}

/** A drop target's props; it re-renders only when its own state changes. */
export function useDropTarget(drag: FolderMoveDrag, target: DropTarget): DropTargetProps {
    const folderId = target === 'new' ? undefined : target.folderId;
    const key = keyOf(target);
    // One string, so an unrelated change (the pointer over another folder) is no update here.
    const state = useSyncExternalStore(drag.subscribe, () => {
        if (!drag.getDragging().length) return '';
        if (drag.getOver() === key) return 'over';
        return folderId === undefined || drag.canDropOn(folderId) ? 'ready' : '';
    });
    const handlers = useMemo(
        () => drag.targetHandlers(folderId === undefined ? 'new' : { folderId }),
        [drag, folderId],
    );
    return {
        ...handlers,
        'data-drop-over': state === 'over' ? '' : undefined,
        'data-drop-ready': state !== '' ? '' : undefined,
    };
}

/**
 * The drag image: a small chip with the file's name, or the count for a
 * selection. Always set, never the row itself: Chromium snapshots a grid row
 * from its composited layer, and the ghost then carries the page above it.
 */
function setDragChip(e: React.DragEvent, text: string) {
    if (typeof e.dataTransfer.setDragImage !== 'function') return;
    const chip = document.createElement('div');
    chip.textContent = text;
    // Off screen, painted once for the drag image, removed right after.
    chip.style.cssText = 'position:fixed;top:-200px;left:-200px;max-width:280px;overflow:hidden;text-overflow:ellipsis;'
        + 'white-space:nowrap;padding:6px 12px;border-radius:9999px;border:1px solid var(--color-outline-variant);'
        + 'background:var(--color-surface-container-high);color:var(--color-on-surface);font:500 13px/1.3 Inter,sans-serif';
    document.body.appendChild(chip);
    e.dataTransfer.setDragImage(chip, 16, 16);
    window.setTimeout(() => chip.remove(), 0);
}
