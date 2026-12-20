import type { ConfluenceSource, FileEntry, GitRepoSource, RssFeed, WebSource } from '../../types';

/** A synced source (feed, space, repository, web source): it has an id, a schedule and a sync state. */
export type SyncedSourceTarget =
    | { kind: 'rss'; source: RssFeed }
    | { kind: 'confluence'; source: ConfluenceSource }
    | { kind: 'git'; source: GitRepoSource }
    | { kind: 'web'; source: WebSource };

/** The source whose details are open. */
export type SourceDetailsTarget = SyncedSourceTarget;

/** The grey type chip of each kind — the same one the source list shows. */
export const SOURCE_TYPE_CHIP: Record<SourceDetailsTarget['kind'], string> = {
    rss: 'RSS',
    confluence: 'COL',
    git: 'GIT',
    web: 'WEB',
};

/**
 * The message of a synced source in status `error`. Its `errorMessage` is
 * the remote system's or the backend's own text and is never shown.
 */
export const SOURCE_SYNC_ERROR_KEY: Record<SyncedSourceTarget['kind'], string> = {
    rss: 'rssFeedSyncError',
    confluence: 'confluenceSourceSyncError',
    git: 'gitRepoSyncError',
    web: 'webSourceSyncError',
};

/**
 * The message key of a synced source that cannot sync, or undefined when it is
 * fine. A Confluence source can also fail without status `error`: its
 * connection was removed or rejected (`issue`), which the source reports even
 * while it is idle. `scope_inaccessible` is the one errorMessage the backend
 * sets as a code: the token works but the user lost access to the space or
 * page, so its pages were removed. Any other errorMessage stays unshown.
 */
export function syncedSourceErrorKey(target: SyncedSourceTarget): string | undefined {
    if (target.kind === 'confluence') {
        const { issue, status, errorMessage } = target.source;
        if (issue === 'connection_missing') return 'confluenceSourceConnectionMissing';
        if (issue === 'connection_error') return 'confluenceSourceConnectionError';
        if (status === 'error' && errorMessage === 'scope_inaccessible') return 'confluenceSourceScopeInaccessible';
    }
    return target.source.status === 'error' ? SOURCE_SYNC_ERROR_KEY[target.kind] : undefined;
}

/**
 * A Confluence source's name: the one the user gave it, else its root page's
 * title, else its space's name, else the space key. Mirrors `title` in the
 * API (and the library list), but is derived here so a rename shows at once.
 */
export function confluenceSourceTitle(source: Pick<ConfluenceSource, 'displayName' | 'rootPageTitle' | 'spaceName' | 'spaceKey'>): string {
    return source.displayName?.trim() || source.rootPageTitle?.trim() || source.spaceName?.trim() || source.spaceKey;
}

export function sourceDetailsTitle(target: SourceDetailsTarget): string {
    switch (target.kind) {
        case 'rss': return target.source.title || target.source.url;
        case 'web': return webSourceTitle(target.source.url);
        case 'confluence': return confluenceSourceTitle(target.source);
        case 'git': {
            const repo = target.source.repoUrl.replace(/\.git$/, '').split('/').slice(-2).join('/');
            return `${repo}${target.source.branch ? ` @ ${target.source.branch}` : ''}`;
        }
    }
}

/**
 * An RSS feed as the dialog and the hover card show it: a poll in flight reads
 * "syncing", as a running git or Confluence sync does. The backend never says
 * so for a feed, which is why the list row's menu keeps reading the raw feed.
 */
export function displayedRssFeed(feed: RssFeed, polling: boolean): RssFeed {
    return polling && feed.status === 'active' ? { ...feed, status: 'syncing' } : feed;
}

/** A web source as the dialog and the hover card show it: a sync the client started reads "syncing" until it lands. */
export function displayedWebSource(source: WebSource, syncing: boolean): WebSource {
    return syncing && source.status === 'active' ? { ...source, status: 'syncing' } : source;
}

/**
 * A crawled page's title: its file name without the address hash and the
 * extension the crawl gave it („Plone - Wikipedia_9e33e985.md").
 */
export function crawledPageTitle(name: string): string {
    return name.replace(/\.(md|txt)$/i, '').replace(/_[0-9a-f]{8}$/i, '') || name;
}

/** The sync side of a single-page website, shown in the page's own preview (it has no entry list to show it in). */
export interface WebsiteSync {
    /** When the page was last fetched. */
    lastSyncedAt: string;
    /** The last fetch failed: the preview shows the older copy. */
    failed: boolean;
    /** The page is being fetched. */
    syncing: boolean;
    /** Fetches the page again; absent when the caller may not, or while it is paused. */
    onSync?: () => void | Promise<void>;
}

/**
 * A website that is one page: it opens as that page. Only a crawl of several
 * pages has entries to list. While a changed page is indexed again, its new
 * copy is a second file beside the one in use (`pageCount` leaves it out); the
 * older of the two is the page.
 */
export function singlePageOf(target: SyncedSourceTarget, files: FileEntry[]): FileEntry | null {
    if (target.kind !== 'web' || target.source.pageCount !== 1 || files.length === 0) return null;
    return files.reduce((a, b) => (Date.parse(b.createdAt) < Date.parse(a.createdAt) ? b : a));
}

/** `started`: a sync the client asked for has not landed yet. */
export function websiteSync(source: WebSource, started: boolean, sync: (() => void | Promise<void>) | undefined): WebsiteSync {
    return {
        lastSyncedAt: source.lastSyncedAt ?? source.createdAt,
        failed: source.status === 'error',
        syncing: started || source.status === 'syncing',
        onSync: source.status === 'paused' ? undefined : sync,
    };
}

/** A web source's name: its address without the scheme and a trailing slash, as the library lists it. */
export function webSourceTitle(url: string): string {
    return url.replace(/^https?:\/\//, '').replace(/\/$/, '');
}
