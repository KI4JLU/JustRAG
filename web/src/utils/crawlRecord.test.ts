import { describe, expect, it } from 'vitest';
import { crawlRecord } from './crawlRecord';

// Oracle: the add-sources contract — `crawl.startUrl` must be an http(s) URL
// with a host of at most 2048 bytes, else the request is a 400.
describe('crawlRecord', () => {
    it('sends an http(s) start URL, trimmed', () => {
        expect(crawlRecord(' https://example.org/a ')).toEqual({ crawl: { startUrl: 'https://example.org/a' } });
        expect(crawlRecord('http://example.org')).toEqual({ crawl: { startUrl: 'http://example.org' } });
    });
    it('sends nothing for anything else', () => {
        expect(crawlRecord('')).toEqual({});
        expect(crawlRecord('example.org')).toEqual({});
        expect(crawlRecord('javascript:alert(1)')).toEqual({});
        expect(crawlRecord(`https://example.org/${'x'.repeat(2048)}`)).toEqual({});
    });
});
