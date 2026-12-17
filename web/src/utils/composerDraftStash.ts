/* Unsent composer text across the end of a session.
 *
 * An expired session ends in a page reload (single sign-on) or in the login
 * page replacing the app (password): either way the composer's text is gone.
 * The moment the app learns the session ended it parks every unsent text here,
 * and the composer of the next session of the SAME user takes it back.
 *
 * sessionStorage, as for the invite-link token and the page to return to
 * (routing/postLoginPath.ts): it survives the round trip within the tab and
 * nothing longer. Nothing is written while typing — only at the end of a
 * session. A deliberate logout and a different user both leave nothing.
 */

import { sessionStore } from './sessionStore';

export const COMPOSER_DRAFTS_KEY = 'composerDrafts';

interface Stash {
  userId: string;
  drafts: Record<string, string>;
}

let live: { userId: string; entries: () => Record<string, string> } | null = null;

/** The open session's composer, so the end of the session can find its texts
 * from outside the app tree. Returns the unregister function. */
export function registerLiveDrafts(userId: string, entries: () => Record<string, string>): () => void {
  const mine = { userId, entries };
  live = mine;
  return () => { if (live === mine) live = null; };
}

/** Parks the live composer's texts for the next session. An empty composer
 * clears an earlier stash, so no old text comes back later. A full or
 * refusing storage loses the text, as it would without this. */
export function stashLiveDrafts(): void {
  const s = sessionStore();
  if (!s) return;
  try {
    // No composer yet (the app is still loading): an earlier stash stays
    // for the login that follows.
    if (!live) return;
    const drafts = live.entries();
    if (Object.keys(drafts).length === 0) {
      s.removeItem(COMPOSER_DRAFTS_KEY);
      return;
    }
    s.setItem(COMPOSER_DRAFTS_KEY, JSON.stringify({ userId: live.userId, drafts } satisfies Stash));
  } catch {
    // Nothing to do: the text is lost, not the session.
  }
}

/** The parked texts of `userId`, once. Another user's are removed unread. */
export function takeStashedDrafts(userId: string): Record<string, string> | null {
  const s = sessionStore();
  if (!s) return null;
  try {
    const raw = s.getItem(COMPOSER_DRAFTS_KEY);
    if (raw === null) return null;
    s.removeItem(COMPOSER_DRAFTS_KEY);
    const stash = JSON.parse(raw) as Partial<Stash> | null;
    if (!stash || stash.userId !== userId || !stash.drafts || typeof stash.drafts !== 'object') return null;
    const drafts: Record<string, string> = {};
    for (const [slot, value] of Object.entries(stash.drafts)) {
      if (typeof value !== 'string') continue;
      // Before topic and agent drafts shared a store, new:<topic id> was a topic slot.
      const key = /^new:[^:]*$/.test(slot) ? `new:kb:${slot.slice(4)}` : slot;
      drafts[key] = value;
    }
    return Object.keys(drafts).length > 0 ? drafts : null;
  } catch {
    return null;
  }
}

/** A deliberate logout takes nothing along. */
export function discardStashedDrafts(): void {
  try {
    sessionStore()?.removeItem(COMPOSER_DRAFTS_KEY);
  } catch {
    // Storage refuses access: there is nothing stored to discard.
  }
}
