/**
 * The `crawl` field of `POST /api/kb/{id}/add-sources`: the topic records the
 * call's pages as one crawl, which the library lists as one entry. Only an
 * http(s) start URL is sent (the server rejects anything else with 400); a
 * crawl without one stays unrecorded.
 */
export function crawlRecord(startUrl: string): { crawl?: { startUrl: string } } {
    const url = startUrl.trim();
    try {
        const u = new URL(url);
        if ((u.protocol === 'http:' || u.protocol === 'https:') && u.host && url.length <= 2048) return { crawl: { startUrl: url } };
    } catch {
        // Not a URL: no crawl.
    }
    return {};
}
