import { describe, expect, it } from 'vitest';
import type { ConfluenceSource, GitRepoSource } from '../../types';
import { crawledPageTitle, syncedSourceErrorKey } from './sourceDetails';

describe('crawledPageTitle', () => {
    it('drops the address hash and the extension a crawl gives a page', () => {
        expect(crawledPageTitle('Plone - Wikipedia_9e33e985.md')).toBe('Plone - Wikipedia');
        expect(crawledPageTitle('Notizen.txt')).toBe('Notizen');
        expect(crawledPageTitle('Bericht_2024.md')).toBe('Bericht_2024');
        expect(crawledPageTitle('_9e33e985.md')).toBe('_9e33e985.md');
    });
});

describe('syncedSourceErrorKey', () => {
    const confluence = (over: Partial<ConfluenceSource>) => ({
        kind: 'confluence' as const,
        source: { status: 'active', errorMessage: null, issue: null, ...over } as ConfluenceSource,
    });

    it('is quiet for a healthy source', () => {
        expect(syncedSourceErrorKey(confluence({}))).toBeUndefined();
    });

    it('reports a missing or rejected connection even on an idle source', () => {
        expect(syncedSourceErrorKey(confluence({ issue: 'connection_missing', connectionId: null }))).toBe('confluenceSourceConnectionMissing');
        expect(syncedSourceErrorKey(confluence({ issue: 'connection_error' }))).toBe('confluenceSourceConnectionError');
    });

    it('prefers the credential issue over the generic sync error', () => {
        expect(syncedSourceErrorKey(confluence({ status: 'error', errorMessage: 'confluence connection missing', issue: 'connection_missing' })))
            .toBe('confluenceSourceConnectionMissing');
    });

    it('explains lost access by its code and never shows other stored text', () => {
        expect(syncedSourceErrorKey(confluence({ status: 'error', errorMessage: 'scope_inaccessible' }))).toBe('confluenceSourceScopeInaccessible');
        expect(syncedSourceErrorKey(confluence({ status: 'error', errorMessage: 'get root page: boom' }))).toBe('confluenceSourceSyncError');
    });

    it('keeps the per-kind message for the other kinds', () => {
        const git = { kind: 'git' as const, source: { status: 'error' } as GitRepoSource };
        expect(syncedSourceErrorKey(git)).toBe('gitRepoSyncError');
    });
});
