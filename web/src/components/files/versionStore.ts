import { useSyncExternalStore } from 'react';
import type { VersionCandidate } from '../../hooks/useLibraryFiles';

/**
 * The two library-version dialogs (KI4JLU/Atlas#242), opened from anywhere —
 * the Dateien view, the topic's upload, a source's ⋯ menu — and shown by the
 * one host in the app shell (VersionDialogs.tsx).
 *
 *  - an upload suggestion: a new upload's name looks like an existing file's
 *    (`versionCandidates` of the upload response). Queued: several uploads
 *    can each bring one.
 *  - a replace: pick the newer version for one library file.
 */
export interface VersionOffer {
    /** The signed-in user the upload belongs to; offers of another user are never shown. */
    ownerId: string;
    /** The new upload (a library file id). */
    newFile: { id: string; name: string };
    candidates: VersionCandidate[];
}

export interface ReplaceRequest {
    /** The library file to replace. */
    oldFile: { id: string; name: string };
}

interface State {
    offers: VersionOffer[];
    replace: ReplaceRequest | null;
}

let state: State = { offers: [], replace: null };
const listeners = new Set<() => void>();
const set = (next: State) => { state = next; listeners.forEach(fn => fn()); };

/** Queues an upload suggestion; nothing happens without candidates. */
export function offerVersion(offer: VersionOffer) {
    if (!offer.candidates.length) return;
    set({ ...state, offers: [...state.offers, offer] });
}

/** Removes that offer (not whichever is first: a late result must not drop the next one). */
export function dismissOffer(offer?: VersionOffer) {
    set({ ...state, offers: offer ? state.offers.filter(o => o !== offer) : state.offers.slice(1) });
}

export function openReplace(req: ReplaceRequest) {
    set({ ...state, replace: req });
}

export function closeReplace() {
    set({ ...state, replace: null });
}

/** Drops everything (sign-out, another user signed in). */
export function resetVersionDialogs() {
    set({ offers: [], replace: null });
}

export function useVersionDialogs(): State {
    return useSyncExternalStore(
        (fn) => { listeners.add(fn); return () => { listeners.delete(fn); }; },
        () => state,
        () => state,
    );
}
