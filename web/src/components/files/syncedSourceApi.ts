import axios from 'axios';
import { API_BASE_URL } from '../../api';
import type { ConfluenceSource, FileEntry, GitRepoSource, KnowledgeBase, RssFeed, WebSource } from '../../types';
import type { SourceDetailsTarget } from '../sources/sourceDetails';

type Kind = SourceDetailsTarget['kind'];

/** Where a topic lists each kind of synced source, the files column that points at it, and its sync route. */
const ROUTES: Record<Kind, { list: string; ofFile: (f: FileEntry) => string | null | undefined; sync: (id: string) => string }> = {
    rss: { list: 'rss', ofFile: f => f.rssFeedId, sync: id => `rss/${id}/poll` },
    confluence: { list: 'confluence-sources', ofFile: f => f.confluenceSourceId, sync: id => `confluence-sources/${id}/sync` },
    git: { list: 'git-repos', ofFile: f => f.gitRepoSourceId, sync: id => `git-repos/${id}/sync` },
    web: { list: 'web-sources', ofFile: f => f.webSourceId, sync: id => `web-sources/${id}/sync` },
};

function asTarget(kind: Kind, source: unknown): SourceDetailsTarget {
    return kind === 'rss' ? { kind, source: source as RssFeed }
        : kind === 'confluence' ? { kind, source: source as ConfluenceSource }
            : kind === 'web' ? { kind, source: source as WebSource }
                : { kind, source: source as GitRepoSource };
}

/**
 * A synced source as its topic lists it — read through the topic's own route.
 * `null`: the topic no longer lists it.
 */
export async function loadSource(kbId: string, kind: Kind, sourceId: string): Promise<SourceDetailsTarget | null> {
    const res = await axios.get<unknown>(`${API_BASE_URL}/api/kb/${kbId}/${ROUTES[kind].list}`);
    const found = (Array.isArray(res.data) ? res.data as { id: string }[] : []).find(s => s.id === sourceId);
    return found ? asTarget(kind, found) : null;
}

/**
 * A synced source with its entries. The entries are the topic's whole file
 * list filtered, so this is read on opening and once a sync landed, never on
 * every poll (loadSource is). `null`: the topic no longer lists the source.
 */
export async function loadSyncedSource(kbId: string, kind: Kind, sourceId: string): Promise<{ target: SourceDetailsTarget; files: FileEntry[] } | null> {
    const [target, filesRes] = await Promise.all([
        loadSource(kbId, kind, sourceId),
        axios.get<unknown>(`${API_BASE_URL}/api/kb/${kbId}/files?limit=10000`),
    ]);
    if (!target) return null;
    const ofFile = ROUTES[kind].ofFile;
    const files = (Array.isArray(filesRes.data) ? filesRes.data as FileEntry[] : []).filter(f => ofFile(f) === sourceId);
    return { target, files };
}

/**
 * Whether the caller may sync the topic's sources (capabilities.manageSources,
 * the right the topic's own sources panel checks). A failed read is a no.
 */
export async function canManageSources(kbId: string): Promise<boolean> {
    try {
        const res = await axios.get<KnowledgeBase>(`${API_BASE_URL}/api/kb/${kbId}`);
        return res.data?.capabilities?.manageSources === true;
    } catch {
        return false;
    }
}

/** Asks the topic to sync (a feed: poll) the source now. */
export function startSync(kbId: string, kind: Kind, sourceId: string): Promise<unknown> {
    return axios.post(`${API_BASE_URL}/api/kb/${kbId}/${ROUTES[kind].sync(sourceId)}`);
}
