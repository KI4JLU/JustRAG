import { describe, expect, it, vi } from 'vitest';
import { renderHook } from '@testing-library/react';
import { translations } from '../../i18n/translations';
import { formatWork, useWorkStart } from './workTime';

const de = (k: string) => translations[k as keyof typeof translations]?.de ?? k;
const en = (k: string) => translations[k as keyof typeof translations]?.en ?? k;

describe('formatWork', () => {
    // Oracle: seconds rounded, split at 60; anything under a second is one second.
    it.each([[29_000, '29s', '29 Sek.'], [139_000, '2m 19s', '2 Min. 19 Sek.'], [200, '1s', '1 Sek.'], [60_000, '1m 0s', '1 Min. 0 Sek.']])(
        '%d ms', (ms, english, german) => {
            expect(formatWork(ms, en)).toBe(english);
            expect(formatWork(ms, de)).toBe(german);
        });
});

describe('useWorkStart', () => {
    // Oracle: the stored time — the work since the start, plus the paused runs' time, whenever it arrives.
    it('starts when the work starts and carries the paused time, also when it arrives later', () => {
        vi.useFakeTimers();
        vi.setSystemTime(10_000);
        const { result, rerender } = renderHook(({ working, carried }) => useWorkStart(working, carried), {
            initialProps: { working: false, carried: 0 },
        });
        expect(result.current).toBeNull();
        vi.setSystemTime(25_000); // queued until now: not counted
        rerender({ working: true, carried: 0 });
        expect(result.current).toBe(25_000);
        rerender({ working: true, carried: 4_000 });
        expect(result.current).toBe(21_000);
        // The paused answer leaves the screen when the resumed one takes over: the time stays carried.
        rerender({ working: true, carried: 0 });
        expect(result.current).toBe(21_000);
        rerender({ working: false, carried: 4_000 });
        expect(result.current).toBeNull();
        vi.useRealTimers();
    });

    // Oracle: the turn snapshot's workStartedAt — a turn running since before a reload counts from its real start.
    it('counts from the server start of a turn that ran before the page loaded', () => {
        vi.useFakeTimers();
        vi.setSystemTime(100_000);
        const { result, rerender } = renderHook(({ startedAt }) => useWorkStart(true, 0, startedAt), {
            initialProps: { startedAt: undefined as number | undefined },
        });
        expect(result.current).toBe(100_000);
        rerender({ startedAt: 88_000 });
        expect(result.current).toBe(88_000);
        // A start after the local one (clock skew) never makes the time jump back.
        rerender({ startedAt: 105_000 });
        expect(result.current).toBe(100_000);
        vi.useRealTimers();
    });
});
