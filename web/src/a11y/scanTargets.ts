/* What the page scan visits, and the routes it deliberately does not.
 *
 * `scanTargets.test.ts` compares this list with the router's own route table:
 * a route that is neither a target nor an entry of `EXCLUDED_ROUTES` fails the
 * unit suite. A new view therefore cannot ship without a decision about its
 * accessibility check — scan it, or say why not, in a reviewed line.
 */
import { toShortId } from '../routing/shortId';
import { ADMIN, CHAT_ID, GLOBAL_KB_ID, OWN_KB_ID } from './fixtures';
import type { User } from '../types';

export interface PageTarget {
  /** Stable name in the report and the baseline: `page:<name> [light|dark]`. Renaming one re-keys its baseline entries. */
  name: string;
  /** The URL the browser opens. */
  path: string;
  /** The route pattern of `routes.ts` this target exercises. */
  route: string;
  /** Signed in as this user; `null` = signed out. Default: the ordinary user. */
  user?: User | null;
  /** The scan starts once this selector is visible — the view's own landmark, so a skeleton is never scanned. */
  ready: string;
}

export const PAGE_TARGETS: PageTarget[] = [
  { name: 'login', path: '/', route: '/', user: null, ready: 'main, h1, form' },
  { name: '/', path: '/', route: '/', ready: 'h1' },
  { name: '/shared', path: '/shared', route: '/shared', ready: 'h1' },
  { name: '/discover', path: '/discover', route: '/discover', ready: 'h1' },
  { name: '/files', path: '/files', route: '/files', ready: 'h1' },
  { name: '/notifications', path: '/notifications', route: '/notifications', ready: 'h1' },
  { name: '/terms', path: '/terms', route: '/terms', ready: 'h1' },
  { name: '/privacy', path: '/privacy', route: '/privacy', ready: 'h1' },
  { name: '/accessibility', path: '/accessibility', route: '/accessibility', ready: 'h1' },
  { name: '/kb/$kbId', path: `/kb/${toShortId(OWN_KB_ID)}`, route: '/kb/$kbId', ready: 'main' },
  { name: '/c/$chatId', path: `/c/${toShortId(CHAT_ID)}`, route: '/c/$chatId', ready: 'main' },
  { name: '/kb/$kbId/admin', path: `/kb/${toShortId(GLOBAL_KB_ID)}/admin`, route: '/kb/$kbId/admin', user: ADMIN, ready: 'h1' },
];

/** Routes the scan does not visit, each with the reason. */
export const EXCLUDED_ROUTES: Record<string, string> = {
  '/translator': 'Only exists while the translation extension is switched on; scanned once the extension is part of the shipped surface.',
  '/join-glossary/$token': 'The path is consumed before the router starts (hooks/useJoinLink.ts) and lands on /translator; it has no screen of its own.',
};
