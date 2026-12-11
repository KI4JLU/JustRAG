import { useSyncExternalStore } from 'react';

/** A topic the user was asked to rate (the `rating_requested` notification's action). */
export interface RatingRequest {
    kbId: string;
    kbName: string;
}

let current: RatingRequest | null = null;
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

function subscribe(l: () => void) {
    listeners.add(l);
    return () => { listeners.delete(l); };
}

export function useRatingRequest(): RatingRequest | null {
    return useSyncExternalStore(subscribe, () => current, () => null);
}
