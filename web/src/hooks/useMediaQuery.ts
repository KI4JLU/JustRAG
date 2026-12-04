import { useSyncExternalStore } from 'react';

/** Whether a media query matches, kept up to date while the window changes. */
export function useMediaQuery(query: string): boolean {
    return useSyncExternalStore(
        (callback) => {
            const list = window.matchMedia(query);
            list.addEventListener('change', callback);
            return () => list.removeEventListener('change', callback);
        },
        () => window.matchMedia(query).matches,
        () => false,
    );
}
