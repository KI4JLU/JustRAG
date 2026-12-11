import type { LibraryFile } from '../../hooks/useLibraryFiles';
import { fileBadge, fileTitle } from './fileKinds';

/**
 * Dragging a library file inside the app (from the Dateien side panel into
 * Quellen or the prompt input). The drag carries the file under its own
 * type, so OS file drops and text drags never read as one, and drop targets
 * see during the drag that it is a library file (`dataTransfer.types`).
 */
export const LIBRARY_DRAG_TYPE = 'application/x-jlu-library-file';

/** The drag types the window-wide drag hooks watch: OS files and library files. */
export const FILE_AND_LIBRARY_DRAG_TYPES = ['Files', LIBRARY_DRAG_TYPE] as const;

export interface LibraryDragPayload {
    id: string;
    name: string;
    mime: string;
    size: number;
}

export function startLibraryDrag(e: React.DragEvent, file: Pick<LibraryFile, 'id' | 'name' | 'mime' | 'size' | 'origin'>) {
    const payload: LibraryDragPayload = { id: file.id, name: file.name, mime: file.mime, size: file.size };
    e.dataTransfer.setData(LIBRARY_DRAG_TYPE, JSON.stringify(payload));
    // Plain text as a fallback for targets outside the app (the name only).
    e.dataTransfer.setData('text/plain', file.name);
    e.dataTransfer.effectAllowed = 'copy';
    setDragChip(e, fileTitle(file), fileBadge(file));
}

export const isLibraryDrag = (e: { dataTransfer: DataTransfer | null }) =>
    Array.from(e.dataTransfer?.types ?? []).includes(LIBRARY_DRAG_TYPE);

/** The payload of a dropped library file, or null for anything else. */
export function parseLibraryDrag(data: string): LibraryDragPayload | null {
    try {
        const p = JSON.parse(data) as Partial<LibraryDragPayload>;
        return typeof p.id === 'string' && typeof p.name === 'string'
            ? { id: p.id, name: p.name, mime: String(p.mime ?? ''), size: Number(p.size ?? 0) }
            : null;
    } catch {
        return null;
    }
}

/**
 * The drag image: a chip with the file's type badge and name, or the count
 * for a selection (no badge). Every library-file drag sets it
 * (startLibraryDrag), never the row itself: a row's snapshot is as wide as
 * the list, and Chromium takes a grid row from its composited layer, so the
 * ghost then carries the page above it. The badge mirrors the rows' text tile
 * (DS sidebarIconTileVariants, kind text).
 */
export function setDragChip(e: React.DragEvent, text: string, badge?: string) {
    if (typeof e.dataTransfer.setDragImage !== 'function') return;
    const chip = document.createElement('div');
    // Off screen, painted once for the drag image, removed right after.
    // The look of a dragged chat history row (HistoryPanel renderDragged):
    // row radius on surface-container, no border.
    chip.style.cssText = 'position:fixed;top:-200px;left:-200px;display:flex;align-items:center;gap:10px;max-width:300px;'
        + 'height:38px;box-sizing:border-box;padding:0 12px 0 ' + (badge ? '8px' : '12px') + ';border-radius:var(--ui-radius-row);'
        + 'background:var(--color-surface-container);color:var(--color-on-surface);font:400 14px/1.3 Inter,sans-serif';
    if (badge) {
        const tile = document.createElement('span');
        tile.textContent = badge;
        tile.style.cssText = 'flex:none;display:flex;align-items:center;justify-content:center;width:30px;height:20px;'
            + 'border-radius:var(--ui-radius-tile);background:var(--color-surface-container-highest);color:var(--color-on-surface-variant);'
            + 'font:600 9px/1 Inter,sans-serif;letter-spacing:0.02em';
        chip.appendChild(tile);
    }
    const name = document.createElement('span');
    name.textContent = text;
    name.style.cssText = 'min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap';
    chip.appendChild(name);
    document.body.appendChild(chip);
    e.dataTransfer.setDragImage(chip, 16, 16);
    window.setTimeout(() => chip.remove(), 0);
}
