import { describe, expect, it } from 'vitest';
import { fileKindOf, fileBadge } from './fileKinds';

// Oracle: a fetched or crawled page is stored as Markdown (API `origin`
// url/crawl); the „Web" chip lists it, an uploaded .md stays a document.
describe('fileKindOf', () => {
    it('files a fetched or crawled page under Web, whatever its type', () => {
        expect(fileKindOf({ name: 'Seite_ab12.md', mime: 'application/octet-stream', origin: 'url' })).toBe('web');
        expect(fileKindOf({ name: 'Seite.md', mime: 'text/markdown', origin: 'crawl' })).toBe('web');
    });

    it('keeps an uploaded or pasted Markdown file a document', () => {
        expect(fileKindOf({ name: 'notes.md', mime: 'text/markdown', origin: 'upload' })).toBe('documents');
        expect(fileKindOf({ name: 'Ablauf.txt', mime: 'text/plain', origin: 'text' })).toBe('documents');
        expect(fileKindOf({ name: 'notes.md', mime: 'text/markdown' })).toBe('documents');
    });

    it('still files an HTML upload under Web', () => {
        expect(fileKindOf({ name: 'page.html', mime: 'text/html', origin: 'upload' })).toBe('web');
    });
});

// Oracle: a fetched or crawled page is a web page, whatever its stored type.
describe('fileBadge', () => {
    it('marks a web page as WEB and anything else by its type', () => {
        expect(fileBadge({ name: 'Tetris _ Wikipedia_aeb7d175.md', mime: 'text/markdown', origin: 'url' })).toBe('WEB');
        expect(fileBadge({ name: 'Seite_1.md', mime: 'text/markdown', origin: 'crawl' })).toBe('WEB');
        expect(fileBadge({ name: 'Notizen.md', mime: 'text/markdown', origin: 'upload' })).not.toBe('WEB');
    });
});
