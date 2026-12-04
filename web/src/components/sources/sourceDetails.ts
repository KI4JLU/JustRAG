import type { ConfluenceSource, GitRepoSource, RssFeed, WebSource } from '../../types';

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

export function sourceDetailsTitle(target: SourceDetailsTarget): string {
    switch (target.kind) {
        case 'rss': return target.source.title || target.source.url;
        case 'web': return webSourceTitle(target.source.url);
        case 'confluence': return `${target.source.spaceKey}${target.source.rootPageTitle ? ` / ${target.source.rootPageTitle}` : ''}`;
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

/** A web source's name: its address without the scheme and a trailing slash, as the library lists it. */
export function webSourceTitle(url: string): string {
    return url.replace(/^https?:\/\//, '').replace(/\/$/, '');
}
