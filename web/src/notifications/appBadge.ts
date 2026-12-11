import type { UnreadState } from './api';

/*
 * The unread state outside the app: a „(n) " prefix on the window title, a
 * dot on the favicon, and the installed app's badge (Badging API). All three
 * clear at 0. Announcements alone count as „something new" (favicon dot, an
 * app badge without a number) but never as a number.
 */

const TITLE_PREFIX = /^\(\d+\+?\)\s/;

export const badgeText = (count: number) => (count > 99 ? '99+' : String(count));

/** The title with the count prefix for `count`, whatever prefix it carried before. */
export function titleWithCount(title: string, count: number): string {
  const base = title.replace(TITLE_PREFIX, '');
  return count > 0 ? `(${badgeText(count)}) ${base}` : base;
}

interface BadgingNavigator {
  setAppBadge?: (contents?: number) => Promise<void>;
  clearAppBadge?: () => Promise<void>;
}

export function applyAppBadge(state: UnreadState, nav: BadgingNavigator = navigator as BadgingNavigator): void {
  try {
    if (state.count > 0) void nav.setAppBadge?.(state.count)?.catch(() => {});
    else if (state.announcements > 0) void nav.setAppBadge?.()?.catch(() => {});
    else void nav.clearAppBadge?.()?.catch(() => {});
  } catch {
    // Not supported or not allowed (not installed): nothing to do.
  }
}

let originalFavicon: string | null = null;
let faviconRun = 0;

function iconLink(doc: Document): HTMLLinkElement | null {
  return doc.querySelector<HTMLLinkElement>('link[rel~="icon"]');
}

/** Puts a dot on the favicon (`dot`) or restores the original one. */
export function applyFaviconDot(dot: boolean, doc: Document = document): void {
  const link = iconLink(doc);
  if (!link) return;
  if (originalFavicon === null) originalFavicon = link.getAttribute('href');
  const run = ++faviconRun;
  if (!dot || !originalFavicon) {
    if (originalFavicon) link.setAttribute('href', originalFavicon);
    return;
  }
  const img = new Image();
  img.onload = () => {
    if (run !== faviconRun) return;
    const size = 64;
    const canvas = doc.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.drawImage(img, 0, 0, size, size);
    const color = getComputedStyle(doc.documentElement).getPropertyValue('--color-error').trim() || '#ba1a1a';
    ctx.beginPath();
    ctx.arc(size - 14, 14, 14, 0, Math.PI * 2);
    ctx.fillStyle = '#ffffff';
    ctx.fill();
    ctx.beginPath();
    ctx.arc(size - 14, 14, 10, 0, Math.PI * 2);
    ctx.fillStyle = color;
    ctx.fill();
    try {
      link.setAttribute('href', canvas.toDataURL('image/png'));
    } catch {
      // A tainted canvas: keep the plain icon.
    }
  };
  img.src = originalFavicon;
}

/** Title, favicon and app badge for `state`; `null` (signed out, unmounted) clears all three. */
export function applyOutsideBadges(state: UnreadState | null, doc: Document = document): void {
  const s = state ?? { count: 0, announcements: 0 };
  doc.title = titleWithCount(doc.title, s.count);
  applyFaviconDot(s.count > 0 || s.announcements > 0, doc);
  applyAppBadge(s);
}
