import { useEffect, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';

/**
 * What a cited source's file id is now (`GET /api/files/{id}/version`):
 * the topic's current copy, a copy a replace removed — still readable as
 * the old version, or only through the copy that took its place — or gone
 * (removed, or replaced before replaces were recorded).
 */
export type SourceVersion =
    | { state: 'current' }
    | { state: 'replaced'; oldVersion: boolean; replacedBy?: string; replacedByName?: string; replacedByMime?: string }
    | { state: 'gone' };

/** Answers stay valid this long: a replace finishes in the background. */
const TTL_MS = 60_000;
const MAX_ENTRIES = 200;
const cache = new Map<string, { at: number; value: Promise<SourceVersion | null> }>();

function load(fileId: string, fresh = false): Promise<SourceVersion | null> {
    const hit = cache.get(fileId);
    if (!fresh && hit && Date.now() - hit.at < TTL_MS) return hit.value;
    const value = axios.get<SourceVersion>(`${API_BASE_URL}/api/files/${fileId}/version`)
        .then(res => res.data)
        .catch((err: unknown) => {
            if (axios.isAxiosError(err) && err.response?.status === 404) return { state: 'gone' } as const;
            // Anything else (offline, 403) says nothing: the panel acts as before, and asks again next time.
            cache.delete(fileId);
            return null;
        });
    cache.delete(fileId);
    cache.set(fileId, { at: Date.now(), value });
    // Bounded: the oldest entry goes first.
    if (cache.size > MAX_ENTRIES) cache.delete(cache.keys().next().value as string);
    return value;
}

/**
 * Asks again, past the cache: what an action (open, download) acts on, as a
 * replace may have finished while the panel was open.
 */
export function refreshSourceVersion(fileId: string): Promise<SourceVersion | null> {
    return load(fileId, true);
}

/**
 * The cited file's version: `loading` until the first answer for this id,
 * then `version` — null when unknown (a failed lookup) or without a file id.
 */
export function useSourceVersion(fileId: string | undefined): { version: SourceVersion | null; loading: boolean } {
    const [result, setResult] = useState<{ fileId: string; version: SourceVersion | null } | null>(null);
    useEffect(() => {
        if (!fileId) return;
        let cancelled = false;
        void load(fileId).then(version => { if (!cancelled) setResult({ fileId, version }); });
        return () => { cancelled = true; };
    }, [fileId]);
    if (!fileId) return { version: null, loading: false };
    return result?.fileId === fileId ? { version: result.version, loading: false } : { version: null, loading: true };
}

/** Test seam: forget every cached answer. */
export function clearSourceVersionCache() {
    cache.clear();
}
