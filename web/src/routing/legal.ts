import type { MouseEvent } from 'react';

/**
 * The legal pages: public, readable by anyone, signed in or not. AppRoot
 * renders them before it decides between the login and the signed-in app, so
 * neither redirects away from them and the AI-use notice never covers them.
 * Every list of legal paths reads this one.
 */
export const LEGAL_PATHS = {
  terms: '/terms',
  privacy: '/privacy',
  accessibility: '/accessibility',
} as const;

export type LegalPageType = keyof typeof LEGAL_PATHS;

/**
 * Whether a view (`useAppRoute().view`) is a legal page. Read off the route
 * the router matched, not the raw path: the router matches `/Privacy` too.
 */
export function isLegalPage(view: string): view is LegalPageType {
  return Object.hasOwn(LEGAL_PATHS, view);
}

/** A plain left click, which a link's `onClick` may hand to the router; any other one stays the browser's (new tab, window, download). */
export function isPlainClick(e: MouseEvent): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey;
}
