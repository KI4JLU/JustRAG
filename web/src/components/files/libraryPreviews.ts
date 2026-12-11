import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import axios from 'axios';
import { preloadPdfjs, renderPdfFirstPage } from '@ki4jlu/design-system';
import { API_BASE_URL } from '../../api';
import { previewKindOf } from '../../utils/previewKind';
import type { LibraryFile } from '../../hooks/useLibraryFiles';

/**
 * Thumbnails of library files for the Dateien „Raster": the same pictures as
 * the sources list's hover preview (hooks/sourcePreviews.ts) — a PDF's first
 * page, the image itself, the first lines of a text or Markdown file — but
 * read from the owner-only library route, built only once a tile scrolls
 * into view, two at a time, and kept per file — at most `CACHE_MAX`
 * thumbnails, the oldest dropped (and its object URL revoked) first. An
 * image is scaled down to the tile's size; the download itself is not kept.
 * A library file is immutable (one set of bytes), so the id is the cache key.
 *
 * Word, slides and other documents have no library text route, so they keep
 * the large type badge.
 */
export interface LibraryThumb {
    url?: string;
    text?: string;
}

const PREVIEW_W = 160;
const PREVIEW_H = 192;
const SNIPPET_CHARS = 1200;
const CONCURRENCY = 2;
const CACHE_MAX = 300;
/** Larger files are not downloaded for a thumbnail. */
const MAX_BYTES = 20 * 1024 * 1024;

type Kind = 'pdf' | 'image' | 'text' | 'markdown';

export function thumbKindOf(file: Pick<LibraryFile, 'name' | 'mime' | 'size'>): Kind | null {
    if (file.size > MAX_BYTES) return null;
    const kind = previewKindOf({ name: file.name, type: file.mime });
    return kind === 'pdf' || kind === 'image' || kind === 'text' || kind === 'markdown' ? kind : null;
}

// Insertion order is age: the first key is the oldest.
const resolved = new Map<string, LibraryThumb | null>();

function remember(id: string, thumb: LibraryThumb | null) {
    resolved.set(id, thumb);
    while (resolved.size > CACHE_MAX) {
        const [oldest, old] = resolved.entries().next().value as [string, LibraryThumb | null];
        resolved.delete(oldest);
        if (old?.url?.startsWith('blob:')) URL.revokeObjectURL(old.url);
        notify(oldest);
    }
}

/** An image scaled to cover the 2× tile box, as a small object URL; the original is not kept. */
async function scaledImage(blob: Blob): Promise<string> {
    if (typeof createImageBitmap !== 'function') return URL.createObjectURL(blob);
    const bitmap = await createImageBitmap(blob);
    const w = PREVIEW_W * 2;
    const h = PREVIEW_H * 2;
    const scale = Math.max(w / bitmap.width, h / bitmap.height, 0);
    const canvas = document.createElement('canvas');
    canvas.width = w;
    canvas.height = h;
    const ctx = canvas.getContext('2d');
    if (!ctx) { bitmap.close(); return URL.createObjectURL(blob); }
    const dw = bitmap.width * scale;
    const dh = bitmap.height * scale;
    ctx.drawImage(bitmap, (w - dw) / 2, 0, dw, dh);
    bitmap.close();
    const out = await new Promise<Blob | null>(res => canvas.toBlob(res, 'image/webp', 0.8));
    return URL.createObjectURL(out ?? blob);
}
const queued = new Set<string>();
const listeners = new Map<string, Set<() => void>>();
const queue: (() => Promise<void>)[] = [];
let running = 0;

const notify = (id: string) => listeners.get(id)?.forEach(fn => fn());

function pump() {
    while (running < CONCURRENCY && queue.length) {
        const job = queue.shift()!;
        running++;
        void job().finally(() => { running--; pump(); });
    }
}

async function build(file: LibraryFile, kind: Kind): Promise<LibraryThumb | null> {
    const url = `${API_BASE_URL}/api/library/files/${file.id}/download`;
    if (kind === 'text' || kind === 'markdown') {
        const res = await axios.get<string>(url, { responseType: 'text' });
        const head = String(res.data).slice(0, SNIPPET_CHARS * 2);
        const plain = kind === 'markdown' ? head.replace(/^#{1,6}\s+/gm, '').replace(/\*\*|__/g, '') : head;
        return { text: plain.replace(/\n{3,}/g, '\n\n').trim().slice(0, SNIPPET_CHARS) };
    }
    const blob = (await axios.get(url, { responseType: 'blob' })).data as Blob;
    if (kind === 'pdf') {
        preloadPdfjs();
        const blobUrl = URL.createObjectURL(blob);
        try {
            return { url: await renderPdfFirstPage(blobUrl, PREVIEW_W, PREVIEW_H) };
        } finally {
            URL.revokeObjectURL(blobUrl);
        }
    }
    return { url: await scaledImage(blob) };
}

/** Queues the thumbnail of one file; idempotent. */
export function requestLibraryThumb(file: LibraryFile): void {
    const kind = thumbKindOf(file);
    if (!kind || resolved.has(file.id) || queued.has(file.id)) return;
    queued.add(file.id);
    queue.push(async () => {
        const thumb = await build(file, kind).catch(() => null);
        remember(file.id, thumb);
        queued.delete(file.id);
        notify(file.id);
    });
    pump();
}

/**
 * The thumbnail of one tile, requested once `ref`'s element is near the
 * viewport. `loading` is true while a thumbnail is expected but not built.
 */
export function useLibraryThumb(file: LibraryFile) {
    const ref = useRef<HTMLDivElement>(null);
    const [visible, setVisible] = useState(false);
    const expected = thumbKindOf(file) !== null;

    useEffect(() => {
        if (!expected || visible) return;
        const el = ref.current;
        if (!el || typeof IntersectionObserver === 'undefined') { setVisible(true); return; }
        const io = new IntersectionObserver((entries) => {
            if (entries.some(e => e.isIntersecting)) { setVisible(true); io.disconnect(); }
        }, { rootMargin: '200px' });
        io.observe(el);
        return () => io.disconnect();
    }, [expected, visible]);

    useEffect(() => { if (visible) requestLibraryThumb(file); }, [visible, file]);

    const thumb = useSyncExternalStore(
        (fn) => {
            const set = listeners.get(file.id) ?? new Set<() => void>();
            set.add(fn);
            listeners.set(file.id, set);
            return () => { set.delete(fn); if (!set.size) listeners.delete(file.id); };
        },
        () => resolved.get(file.id),
        () => undefined,
    );
    return { ref, thumb: thumb ?? null, loading: expected && thumb === undefined };
}
