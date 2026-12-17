import { afterEach, describe, expect, it, vi } from 'vitest';
import axios, { AxiosError, type InternalAxiosRequestConfig } from 'axios';
import { addWebsitesToKb, parseWebsiteLinks } from './websiteLinks';
import { translations } from '../i18n/translations';

// Oracle: Atlas#370 — comma-separated links; spaces and empty entries are
// ignored, duplicates count once, a comma inside an address survives, a
// missing scheme becomes https.
describe('parseWebsiteLinks', () => {
    it.each<[string, (string | null)[]]>([
        ['https://a.de/x', ['https://a.de/x']],
        ['https://a.de/x, https://b.de/y', ['https://a.de/x', 'https://b.de/y']],
        ['https://a.de/x,https://b.de/y', ['https://a.de/x', 'https://b.de/y']],
        ['https://a.de/x,www.b.de', ['https://a.de/x', 'https://www.b.de/']],
        ['a.de,b.de', ['https://a.de/', 'https://b.de/']],
        ['https://a.de/x\nhttps://b.de/y', ['https://a.de/x', 'https://b.de/y']],
        [' , a.de ,, b.de , ', ['https://a.de/', 'https://b.de/']],
        ['a.de, https://a.de/, https://a.de/#top', ['https://a.de/']],
        ['https://s.de/artikel-1,1518,druck.html', ['https://s.de/artikel-1,1518,druck.html']],
        ['https://s.de/a-1,2.html, b.de', ['https://s.de/a-1,2.html', 'https://b.de/']],
        ['https://s.de/a-1,2.html,https://b.de/', ['https://s.de/a-1,2.html', 'https://b.de/']],
        ['a.de/path,b.de/other', ['https://a.de/path', 'https://b.de/other']],
        ['https://a.de/x,sub.b-c.de:8443/y,druck.html', ['https://a.de/x', 'https://sub.b-c.de:8443/y,druck.html']],
        ['a.de/path,bücher.de/other', ['https://a.de/path', 'https://xn--bcher-kva.de/other']],
        ['a.de/path,reader:secret@b.de/other', ['https://a.de/path', null]],
        ['a.de/path,reader:secret,@b.de/news', [null]],
        ['a.de/path,उदाहरण.भारत/news', ['https://a.de/path', 'https://xn--p1b6ci4b4b3a.xn--h2brj9c/news']],
        ['a.de/path,xn--e1afmkfd.xn--p1ai/news', ['https://a.de/path', 'https://xn--e1afmkfd.xn--p1ai/news']],
        ['https://maps.de/@50.58,8.67,15z/data', ['https://maps.de/@50.58,8.67,15z/data']],
        ['a.de:8080/x', ['https://a.de:8080/x']],
        ['http://a.de/', ['http://a.de/']],
        ['', []],
    ])('%j', (input, urls) => {
        expect(parseWebsiteLinks(input).map(l => l.url)).toEqual(urls);
    });

    it.each(['plone', 'ftp://a.de/x', 'mailto:x@a.de', 'https://', 'joe@a.de', 'https://reader:secret@a.de/news'])('refuses %s', (entry) => {
        expect(parseWebsiteLinks(`a.de, ${entry}`).map(l => [l.entry, l.url])).toEqual([['a.de', 'https://a.de/'], [entry, null]]);
    });
});

function refusal(status: number, code?: string): AxiosError {
    const err = new AxiosError('Request failed');
    err.response = { data: { error: 'raw', code }, status, statusText: '', headers: {}, config: { headers: {} } as unknown as InternalAxiosRequestConfig };
    return err;
}

describe('addWebsitesToKb', () => {
    afterEach(() => vi.restoreAllMocks());
    const t = (key: string) => `${key}:{name}`;

    it('sends one request per link and names each failure, the others still added', async () => {
        const post = vi.spyOn(axios, 'post').mockImplementation(async (_url, body) => {
            const { url } = body as { url: string };
            if (url.includes('404')) throw refusal(502, 'page_unreachable');
            if (url.includes('leer')) throw refusal(422, 'no_text');
            if (url.includes('dup')) throw refusal(409, 'already_in_kb');
            return { data: {} };
        });
        const urls = ['https://a.de/1', 'https://a.de/404', 'https://a.de/dup', 'https://a.de/leer', 'https://a.de/2'];
        const res = await addWebsitesToKb('kb1', urls, [], t);
        expect(post.mock.calls.map(([u, b]) => [String(u).replace(/^.*\/api/, '/api'), b])).toEqual(
            urls.map(url => ['/api/kb/kb1/fetch-url', { url }]));
        expect(res).toEqual({
            added: ['https://a.de/1', 'https://a.de/2'],
            already: ['https://a.de/dup'],
            failed: [
                { url: 'https://a.de/404', message: 'errorPageUnreachable:https://a.de/404' },
                { url: 'https://a.de/leer', message: 'errorNoText:https://a.de/leer' },
            ],
        });
    });

    // Oracle: the real texts for no connection, 403, 429 and 5xx name no page.
    it('names the page in every failure', async () => {
        const real = (key: string) => translations[key as keyof typeof translations]?.de ?? key;
        for (const err of [new AxiosError('Network Error', 'ERR_NETWORK'), refusal(403), refusal(429), refusal(500), refusal(502, 'page_unreachable')]) {
            vi.spyOn(axios, 'post').mockRejectedValue(err);
            const { failed } = await addWebsitesToKb('kb1', ['https://a.de/1', 'https://a.de/2'], [], real);
            expect(failed.map(f => f.message.split(f.url).length)).toEqual([2, 2]);
        }
    });

    // Oracle: a page that changed since is no dedup hit on the server, so the
    // topic would get a second copy of one address.
    it('does not fetch a page the topic already has', async () => {
        const post = vi.spyOn(axios, 'post').mockResolvedValue({ data: {} });
        const res = await addWebsitesToKb('kb1', ['https://a.de/', 'https://b.de/'], ['https://a.de'], t);
        expect(post).toHaveBeenCalledTimes(1);
        expect(res).toEqual({ added: ['https://b.de/'], already: ['https://a.de/'], failed: [] });
    });
});
