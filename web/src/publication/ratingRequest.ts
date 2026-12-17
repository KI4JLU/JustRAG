import { useSyncExternalStore } from 'react';

/** A topic the user was asked to rate (the `rating_requested` notification's action). */
export interface RatingRequest {
    kbId: string;
    kbName: string;
}

let current: RatingRequest | null = null;
/** Topics rated in this session, so a rating card still open elsewhere steps aside. */
const rated = new Set<string>();
const listeners = new Set<() => void>();

function emit() {
    for (const l of listeners) l();
}

/** Opens the rating dialog for a topic (RatingRequestHost shows it). */
export function requestRating(req: RatingRequest) {
    current = req;
    emit();
}

export function clearRatingRequest() {
    current = null;
    emit();
}

/** Records that the user just rated kbId: every rating prompt for it closes. */
export function markRated(kbId: string) {
    rated.add(kbId);
    emit();
}

/** Forgets the pending request and the ratings of the session (the user signed out). */
export function resetRatingState() {
    current = null;
    rated.clear();
    emit();
}

function subscribe(l: () => void) {
    listeners.add(l);
    return () => { listeners.delete(l); };
}

export function useRatingRequest(): RatingRequest | null {
    return useSyncExternalStore(subscribe, () => current, () => null);
}

/** True once the user rated kbId in this session. */
export function useRatedInSession(kbId: string): boolean {
    return useSyncExternalStore(subscribe, () => rated.has(kbId), () => false);
}
