import { useCallback, useEffect, useRef, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';
import type { InjectionDetail } from '../types';

/**
 * The caller's file library (`docs/api-contracts/user-file-library.md`):
 * every file they own, with the topics (KBs) that use it as a source.
 * Read whole — the list pages at 500 — because the Dateien view filters,
 * sorts and groups on the client.
 */
export interface LibraryKbLink {
    kbId: string;
    /** The KB's own copy (files row): what „Entfernen" deletes. */
    fileId: string;
    status: string;
}

export interface LibraryFile {
    id: string;
    name: string;
    mime: string;
    size: number;
    createdAt: string;
    kbs: LibraryKbLink[];
    /** The folder the file sits in; absent at the top level. */
    folderId?: string;
    /** The older library file this one replaces. */
    replacesId?: string;
    /** The prompt-injection screen flagged the file (screened once, Atlas#246). */
    injectionFlag?: boolean;
    injectionDetail?: InjectionDetail;
}

/** A library file whose name looks like an earlier version of a new upload. */
export interface VersionCandidate {
    id: string;
    name: string;
    createdAt: string;
}

export interface ReplaceResult {
    /** Topics that get the new file; `done` = the old copy is gone already (else once the new one is indexed). */
    relinked: { kbId: string; done: boolean }[];
    skipped: { kbId: string; reason: 'forbidden' | 'kb_full' | 'not_found' | 'error' | string }[];
    deleteOldScheduled: boolean;
}

/** Moves every topic from library file `oldId` to `newId` (POST …/replace). */
export const replaceLibraryFile = async (oldId: string, newId: string, deleteOld: boolean): Promise<ReplaceResult> =>
    (await axios.post<ReplaceResult>(`${API_BASE_URL}/api/library/files/${oldId}/replace`, { withId: newId, deleteOld })).data;

export interface LibraryFolder {
    id: string;
    name: string;
    parentId?: string;
    createdAt: string;
}

export interface LibraryUsageKb {
    id: string;
    name: string;
    visibility: 'private' | 'public';
    memberCount: number;
    /** No copy there: answers in it cite an older copy and open this file as that version. */
    citedOnly?: boolean;
}

export interface AddToKbResult {
    added: { fileId: string; userFileId: string }[];
    skipped: { userFileId: string; reason: 'not_found' | 'already_in_kb' | 'kb_full' }[];
}

const PAGE = 500;
const base = `${API_BASE_URL}/api/library`;

export async function fetchAllLibraryFiles(): Promise<LibraryFile[]> {
    const out: LibraryFile[] = [];
    for (let offset = 0; ; offset += PAGE) {
        const res = await axios.get<{ items: LibraryFile[]; total: number }>(`${base}/files`, { params: { limit: PAGE, offset } });
        out.push(...res.data.items);
        if (res.data.items.length < PAGE || out.length >= res.data.total) return out;
    }
}

export const fetchLibraryFolders = async (): Promise<LibraryFolder[]> =>
    (await axios.get<{ items: LibraryFolder[] }>(`${base}/folders`)).data.items;

export const createLibraryFolder = async (name: string, parentId?: string): Promise<LibraryFolder> =>
    (await axios.post<LibraryFolder>(`${base}/folders`, { name, ...(parentId ? { parentId } : {}) })).data;

export const renameLibraryFolder = async (id: string, name: string): Promise<LibraryFolder> =>
    (await axios.patch<LibraryFolder>(`${base}/folders/${id}`, { name })).data;

export const deleteLibraryFolder = (id: string) => axios.delete(`${base}/folders/${id}`);

/** Moves files into a folder; `null` = the top level. */
export const moveLibraryFiles = async (ids: string[], folderId: string | null): Promise<number> =>
    (await axios.post<{ moved: number }>(`${base}/files/move`, { ids, folderId })).data.moved;

export const fetchLibraryUsage = async (id: string): Promise<LibraryUsageKb[]> =>
    (await axios.get<{ kbs: LibraryUsageKb[] }>(`${base}/files/${id}/usage`)).data.kbs;

export const deleteLibraryFile = (id: string) => axios.delete(`${base}/files/${id}`);

/** Removes one KB copy; the library file stays (the contract's „Deleting a KB copy"). */
export const unlinkKbCopy = (fileId: string) => axios.delete(`${API_BASE_URL}/api/files/${fileId}`);

export const addLibraryFilesToKb = async (kbId: string, userFileIds: string[]): Promise<AddToKbResult> =>
    (await axios.post<AddToKbResult>(`${API_BASE_URL}/api/kb/${kbId}/files/from-library`, { userFileIds })).data;

export async function uploadLibraryFile(file: File): Promise<LibraryFile & { versionCandidates?: VersionCandidate[] }> {
    const form = new FormData();
    form.append('file', file);
    return (await axios.post<LibraryFile & { versionCandidates?: VersionCandidate[] }>(`${base}/files`, form)).data;
}

export type LibraryStatus = 'loading' | 'ready' | 'failed';

/** Fired after something outside a list changed the library (a drop into Quellen): open lists re-read. */
const LIBRARY_CHANGED = 'jlu:library-changed';
export function notifyLibraryChanged() {
    window.dispatchEvent(new Event(LIBRARY_CHANGED));
}

export function useLibraryFiles() {
    const [files, setFiles] = useState<LibraryFile[]>([]);
    const [folders, setFolders] = useState<LibraryFolder[]>([]);
    const [status, setStatus] = useState<LibraryStatus>('loading');
    const seq = useRef(0);

    // The newest response that was applied, and whether any was: an older
    // response still applies when nothing newer has (a newer refresh may fail).
    const applied = useRef(0);
    const loaded = useRef(false);

    /** Reads the list; `silent` keeps the current list on screen meanwhile and on failure. */
    const load = useCallback(async (silent: boolean) => {
        const mine = ++seq.current;
        try {
            const [next, dirs] = await Promise.all([fetchAllLibraryFiles(), fetchLibraryFolders()]);
            if (mine < applied.current) return;
            applied.current = mine;
            loaded.current = true;
            setFiles(next);
            setFolders(dirs);
            setStatus('ready');
        } catch {
            // Without any list yet, a failed refresh shows the retry state too.
            if (mine === seq.current && (!silent || !loaded.current)) setStatus('failed');
        }
    }, []);

    const reload = useCallback((opts?: { silent?: boolean }) => {
        if (!opts?.silent) setStatus('loading');
        return load(!!opts?.silent);
    }, [load]);

    // The first read: status starts as 'loading'.
    useEffect(() => { void load(false); }, [load]);
    useEffect(() => {
        const onChange = () => { void load(true); };
        window.addEventListener(LIBRARY_CHANGED, onChange);
        return () => window.removeEventListener(LIBRARY_CHANGED, onChange);
    }, [load]);

    return { files, folders, status, reload };
}
