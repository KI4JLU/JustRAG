import axios from 'axios';
import { API_BASE_URL } from '../api';
import { errorInfo, userErrorMessage } from './userErrors';

/** How many pages load at once: the server fetches each one, at most two per host. */
const PARALLEL = 3;

const SCHEME = /^https?:\/\//i;
/**
 * How an address starts. Without scheme and path it could be a file name
 * (`druck.html`), so `b.de/` needs its slash. `name@` starts one too: it is
 * refused on its own, not sent along as the end of the one before.
 */
const ADDRESS_START = /^(https?:\/\/|www\.|[^/?#@]+@|([\p{L}\p{M}\p{N}-]+\.)+(xn--[a-z\d-]+|\p{L}[\p{L}\p{M}]+)(:\d+)?\/)/iu;
/** A login behind a comma (its password can hold commas too): never sent along in the address before it. */
const TRAILING_LOGIN = /,[^/?#]*:[^/?#]*@/;


/**
 * The entries of a comma-separated list of links. A comma can belong to an
 * address (`…/artikel-1,1518,druck.html`), but only after its host. So one
 * separates when a space or a new address (`https://`, `www.`, `b.de/…`) follows, or
 * when the entry before it is a bare host. Spaces and line breaks always
 * separate: an address has none.
 */
function splitLinks(input: string): string[] {
    const out: string[] = [];
    for (const word of input.split(/\s+/)) {
        let entry = '';
        for (const part of word.split(',')) {
            const bareHost = !/[/?#]/.test(entry.replace(SCHEME, ''));
            if (entry && (bareHost || !part || ADDRESS_START.test(part))) {
                out.push(entry);
                entry = part;
            } else {
                entry = entry ? `${entry},${part}` : part;
            }
        }
        if (entry) out.push(entry);
    }
    return out;
}

/** `entry` as a full http(s) address (`https://` is added), or null. */
function toWebAddress(entry: string): string | null {
    // `mailto:x`, `ftp://x` name another scheme; `host:8080` does not.
    if (!SCHEME.test(entry) && /^[a-z][a-z\d+.-]*:(?!\d)/i.test(entry)) return null;
    if (TRAILING_LOGIN.test(entry)) return null;
    try {
        const url = new URL(SCHEME.test(entry) ? entry : `https://${entry}`);
        // An e-mail address, or a login everyone in the topic would see with the source.
        if (url.username || url.password) return null;
        // A word without a dot is a typo, not a website.
        return url.hostname.includes('.') ? url.href : null;
    } catch {
        return null;
    }
}

/** One spelling per page: normalized, without the fragment (a place on the page, not another page). */
function samePage(url: string): string {
    try {
        const u = new URL(url);
        u.hash = '';
        return u.href;
    } catch {
        return url;
    }
}

export interface EnteredLink {
    /** The page's address, or what was typed when that is no web address: one entry per key. */
    key: string;
    /** As entered. */
    entry: string;
    /** The full address; null when the entry is no web address. */
    url: string | null;
}

/** The links in `input`, in order, each page once. */
export function parseWebsiteLinks(input: string): EnteredLink[] {
    const links = new Map<string, EnteredLink>();
    for (const entry of splitLinks(input)) {
        const url = toWebAddress(entry);
        const key = url ? samePage(url) : entry;
        if (!links.has(key)) links.set(key, { key, entry, url });
    }
    return [...links.values()];
}

export interface WebsiteFailure {
    url: string;
    /** Always names the page: several are shown together. */
    message: string;
}

export interface AddWebsitesResult {
    added: string[];
    /** Pages the topic already has. */
    already: string[];
    failed: WebsiteFailure[];
}

/**
 * Adds each page to the topic as a source of its own. One link's failure
 * does not stop the others. `known` are the addresses the topic already has:
 * fetching one again would add a second copy whenever the page changed.
 */
export async function addWebsitesToKb(
    kbId: string, urls: string[], known: string[], t: (key: string) => string,
): Promise<AddWebsitesResult> {
    const have = new Set(known.map(samePage));
    type Outcome = 'added' | 'already' | WebsiteFailure;
    const outcomes = new Array<Outcome>(urls.length);
    let next = 0;
    const worker = async () => {
        while (next < urls.length) {
            const i = next++;
            const url = urls[i];
            if (have.has(samePage(url))) {
                outcomes[i] = 'already';
                continue;
            }
            try {
                await axios.post(`${API_BASE_URL}/api/kb/${kbId}/fetch-url`, { url });
                outcomes[i] = 'added';
            } catch (err: unknown) {
                if (errorInfo(err).code === 'already_in_kb') {
                    outcomes[i] = 'already';
                    continue;
                }
                // The shared messages (no connection, too many requests) name nothing.
                const message = userErrorMessage(err, t, { name: url, fallbackKey: 'websiteAddFailed' });
                outcomes[i] = { url, message: message.includes(url) ? message : `${url}: ${message}` };
            }
        }
    };
    await Promise.all(Array.from({ length: Math.min(PARALLEL, urls.length) }, worker));
    return {
        added: urls.filter((_, i) => outcomes[i] === 'added'),
        already: urls.filter((_, i) => outcomes[i] === 'already'),
        failed: outcomes.filter((o): o is WebsiteFailure => typeof o === 'object'),
    };
}
