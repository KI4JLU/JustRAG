import { useEffect, useState } from 'react';
import { fetchMyReview, type MyReview } from './api';

/**
 * The caller's open expert review of the topic, or null (most people have
 * none: the request answers 404). The second value forgets it (after the
 * recommendation was sent).
 */
export function useOpenReview(kbId: string | undefined): [MyReview | null, () => void] {
    // Keyed by topic, so another topic shows nothing until its own answer arrives.
    const [state, setState] = useState<{ kbId: string; review: MyReview | null } | null>(null);
    useEffect(() => {
        if (!kbId) return;
        let alive = true;
        fetchMyReview(kbId).then((r) => { if (alive) setState({ kbId, review: r }); }, () => { if (alive) setState({ kbId, review: null }); });
        return () => { alive = false; };
    }, [kbId]);
    const review = state && state.kbId === kbId ? state.review : null;
    return [review, () => setState((s) => (s ? { ...s, review: null } : s))];
}
