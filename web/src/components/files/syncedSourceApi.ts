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
 * A synced source as its topic lists it, with its entries — read through the
 * topic's own routes. `null`: the topic no longer lists it.
 */
export async function loadSyncedSource(kbId: string, kind: Kind, sourceId: string): Promise<{ target: SourceDetailsTarget; files: FileEntry[] } | null> {
    const r = ROUTES[kind];
    const [srcRes, filesRes] = await Promise.all([
        axios.get<unknown>(`${API_BASE_URL}/api/kb/${kbId}/${r.list}`),
        axios.get<unknown>(`${API_BASE_URL}/api/kb/${kbId}/files?limit=10000`),
    ]);
    const all = Array.isArray(srcRes.data) ? srcRes.data as { id: string }[] : [];
    const found = all.find(s => s.id === sourceId);
    if (!found) return null;
    const files = (Array.isArray(filesRes.data) ? filesRes.data as FileEntry[] : []).filter(f => r.ofFile(f) === sourceId);
    return { target: asTarget(kind, found), files };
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
