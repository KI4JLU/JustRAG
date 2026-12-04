import { describe, expect, it } from 'vitest';
import { crawledPageTitle } from './sourceDetails';

describe('crawledPageTitle', () => {
    it('drops the address hash and the extension a crawl gives a page', () => {
        expect(crawledPageTitle('Plone - Wikipedia_9e33e985.md')).toBe('Plone - Wikipedia');
        expect(crawledPageTitle('Notizen.txt')).toBe('Notizen');
        expect(crawledPageTitle('Bericht_2024.md')).toBe('Bericht_2024');
        expect(crawledPageTitle('_9e33e985.md')).toBe('_9e33e985.md');
    });
});
