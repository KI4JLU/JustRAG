import type { LibraryFile } from '../../hooks/useLibraryFiles';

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

export function startLibraryDrag(e: React.DragEvent, file: Pick<LibraryFile, 'id' | 'name' | 'mime' | 'size'>) {
    const payload: LibraryDragPayload = { id: file.id, name: file.name, mime: file.mime, size: file.size };
    e.dataTransfer.setData(LIBRARY_DRAG_TYPE, JSON.stringify(payload));
    // Plain text as a fallback for targets outside the app (the name only).
    e.dataTransfer.setData('text/plain', file.name);
    e.dataTransfer.effectAllowed = 'copy';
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
