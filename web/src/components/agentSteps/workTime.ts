import { createContext, useEffect, useState } from 'react';

/**
 * When the turn of the answer that is being written began (epoch ms), for the
 * one answer it is still working on; null everywhere else. Every chat view
 * provides it (useWorkStart), so the work log header counts up from the same
 * point in the topic chat, the agent chat and the role preview.
 */
export const WorkStartContext = createContext<number | null>(null);

type T = (key: string) => string;

/** "29 Sek." or "2 Min. 19 Sek.", in the reader's language; under a second counts as one. */
export function formatWork(ms: number, t: T): string {
    const total = Math.max(1, Math.round(ms / 1000));
    const minutes = Math.floor(total / 60);
    const seconds = String(total % 60);
    return minutes === 0 ? t('workSeconds').replace('{s}', seconds)
        : t('workMinutes').replace('{m}', String(minutes)).replace('{s}', seconds);
}

/**
 * When the current turn began: set when `working` turns on, cleared when it
 * ends. The caller leaves a queued turn out of `working`: the stored time
 * counts from the start of the work, not from the question. `carriedMs` is
 * work already done before (a paused run the turn resumes): the clock starts
 * that much earlier, as the stored time counts it — also when that time
 * arrives after the turn started. `startedAt` is the server's start of the
 * work (the turn snapshot), for a turn that ran before this page loaded.
 */
export function useWorkStart(working: boolean, carriedMs = 0, startedAt?: number): number | null {
    const [start, setStart] = useState<number | null>(null);
    useEffect(() => {
        // The clock is read when the turn starts, which only an effect may do.
        // eslint-disable-next-line react-hooks/set-state-in-effect
        setStart(working ? Date.now() : null);
    }, [working]);
    // The carried time holds for the whole turn: the paused answer it comes from leaves the
    // screen once the resumed one takes over, and that must not reset the clock.
    const [carried, setCarried] = useState(carriedMs);
    if (!working && carried !== 0) setCarried(0);
    else if (working && carriedMs > 0 && carriedMs !== carried) setCarried(carriedMs);
    // The server's start wins once known (a turn running since before a reload), never one in the future.
    if (start === null) return null;
    return (startedAt !== undefined ? Math.min(startedAt, start) : start) - carried;
}

/** Milliseconds since `start`, once a second — the one timer of the work log; null without a start. */
export function useElapsed(start: number | null): number | null {
    const [now, setNow] = useState(() => Date.now());
    useEffect(() => {
        if (start === null) return;
        // A new start reads the clock at once, not a second later.
        // eslint-disable-next-line react-hooks/set-state-in-effect
        setNow(Date.now());
        const timer = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(timer);
    }, [start]);
    return start === null ? null : Math.max(now, start) - start;
}
