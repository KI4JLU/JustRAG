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

/** The web research run that wrote a research report (`research_runs`). */
export interface LibraryResearchMeta {
    runId: string;
    goal: string;
    mode: 'web' | 'kb';
    language: string;
    /** The topic it ran in; absent once that topic is gone. */
    kbId?: string;
    createdAt: string;
    urls: string[];
}

export interface LibraryFile {
    id: string;
    name: string;
    mime: string;
    size: number;
    createdAt: string;
    /**
     * Where the file came from: an upload, a pasted text, a fetched (`url`) or
     * crawled (`crawl`) web page, a web research report (`research`). A web
     * page is stored as Markdown, so only this marks it. Optional: an older
     * server does not send it.
     */
    origin?: 'upload' | 'text' | 'url' | 'crawl' | 'research';
    /** A research report's run: goal, topic, date, cited pages (migration 0133). */
    research?: LibraryResearchMeta;
    kbs: LibraryKbLink[];
    /** The folder the file sits in; absent at the top level. */
    folderId?: string;
    /** The older library file this one replaces. */
    replacesId?: string;
    /** The prompt-injection screen flagged the file (screened once, Atlas#246). */
    injectionFlag?: boolean;
    injectionDetail?: InjectionDetail;
}

/**
 * A synced source in the library (`GET /api/library/sources`): an RSS feed,
 * a Confluence space or a git repository of a topic the caller owns, or a
 * crawl of the caller's pages. One entry, as the sources list shows it; its
 * items are not listed. Topics that subscribe to the same feed, space or
 * repository share one entry.
 */
export type LibrarySourceKind = 'rss' | 'confluence' | 'git' | 'crawl';

export interface LibrarySource {
    kind: LibrarySourceKind;
    /** Names the source within its kind (feed URL, `<repo>@<branch>`, a crawl's id, `topic:<kbId>` for older crawled pages). */
    key: string;
    /** Feed title or `<space> / <root page>`; empty for git and crawl. */
    title: string;
    url?: string;
    createdAt: string;
    /** The newest item's time. */
    updatedAt: string;
    entryCount: number;
    size: number;
    /** The folder the caller put it in; absent at the top level. */
    folderId?: string;
    kbs: { kbId: string; sourceId?: string; status?: string }[];
    /** A crawl's pages: the caller's library files, shown only through the crawl. */
    fileIds?: string[];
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

/** The synced sources; an older server without the route lists none. */
export async function fetchLibrarySources(): Promise<LibrarySource[]> {
    try {
        return (await axios.get<{ items: LibrarySource[] }>(`${base}/sources`)).data.items ?? [];
    } catch (err) {
        if (axios.isAxiosError(err) && err.response?.status === 404) return [];
        throw err;
    }
}

/** Puts synced sources in a folder; `null` = the top level. */
export const moveLibrarySources = async (sources: Pick<LibrarySource, 'kind' | 'key'>[], folderId: string | null): Promise<number> =>
    (await axios.post<{ moved: number }>(`${base}/sources/move`, { sources: sources.map(({ kind, key }) => ({ kind, key })), folderId })).data.moved;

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

/** Each source kind's routes in a topic (`/api/kb/{id}/<path>/{sourceId}`). */
const SOURCE_ROUTE: Record<LibrarySourceKind, string> = {
    rss: 'rss', confluence: 'confluence-sources', git: 'git-repos', crawl: 'web-sources',
};

/**
 * Removes a synced source from each of its topics, with the entries it added
 * there (the library lists a source only through topics the caller owns).
 * A crawl's pages are library files of the caller: the caller deletes them
 * once this resolved (see `FilesView`'s `remove`), so a failed removal never
 * costs pages. Crawls from before crawls were recorded have no source id;
 * deleting their pages removes them. Rejects with the first failure after
 * trying every topic.
 */
export async function deleteLibrarySource(source: Pick<LibrarySource, 'kind' | 'kbs'>) {
    const removed = await Promise.allSettled(source.kbs
        .filter(k => k.sourceId)
        .map(k => axios.delete(`${API_BASE_URL}/api/kb/${k.kbId}/${SOURCE_ROUTE[source.kind]}/${k.sourceId}`)));
    const failed = removed.find(r => r.status === 'rejected');
    if (failed) throw (failed as PromiseRejectedResult).reason;
}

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
export function notifyLibraryChanged(refreshedKbId?: string) {
    window.dispatchEvent(new CustomEvent(LIBRARY_CHANGED, { detail: refreshedKbId }));
}

/** `withSources`: also read the synced sources (the Dateien view). */
export function useLibraryFiles({ withSources = false }: { withSources?: boolean } = {}) {
    const [files, setFiles] = useState<LibraryFile[]>([]);
    const [folders, setFolders] = useState<LibraryFolder[]>([]);
    const [sources, setSources] = useState<LibrarySource[]>([]);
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
            const [next, dirs, subs] = await Promise.all([
                fetchAllLibraryFiles(),
                fetchLibraryFolders(),
                withSources ? fetchLibrarySources() : Promise.resolve([]),
            ]);
            if (mine < applied.current) return;
            applied.current = mine;
            loaded.current = true;
            setFiles(next);
            setFolders(dirs);
            setSources(subs);
            setStatus('ready');
        } catch {
            // Without any list yet, a failed refresh shows the retry state too.
            if (mine === seq.current && (!silent || !loaded.current)) setStatus('failed');
        }
    }, [withSources]);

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

    return { files, folders, sources, status, reload };
}
