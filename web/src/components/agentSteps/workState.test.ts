import { describe, expect, it } from 'vitest';
import { translations } from '../../i18n/translations';
import { WORK_STATE_KEY, answerWorkState, isUnsettled, logOpenByDefault, mayBeInterim, rowOpen, workHeader } from './workState';

const de = (k: string) => translations[k as keyof typeof translations]?.de ?? k;
const en = (k: string) => translations[k as keyof typeof translations]?.en ?? k;

// Oracle: the issue's rules (KI4JLU/Atlas#361 points 2, 6, 8): the time first,
// open while working, folded when done, requests and errors outside the fold.
describe('workState', () => {
    it('derives one state per answer: queued and waiting win, then the stream, then the stored status', () => {
        expect(answerWorkState({ queued: true, streaming: true })).toBe('queued');
        expect(answerWorkState({ waiting: true, streaming: true })).toBe('waiting');
        expect(answerWorkState({ streaming: true, turnStatus: 'stopped' })).toBe('working');
        expect(answerWorkState({ turnStatus: 'running' })).toBe('working');
        expect(answerWorkState({ turnStatus: 'stopped' })).toBe('stopped');
        expect(answerWorkState({ turnStatus: 'failed' })).toBe('failed');
        expect(answerWorkState({})).toBe('done');
    });

    it('heads the log with the time first, then the state', () => {
        expect(workHeader('working', 12_000, de)).toBe('Arbeitet seit 12 Sek.');
        expect(workHeader('working', undefined, en)).toBe('Working for 1s');
        expect(workHeader('done', 75_000, de)).toBe('1 Min. 15 Sek. gearbeitet');
        expect(workHeader('done', undefined, de)).toBeNull();
        expect(workHeader('stopped', 9_000, de)).toBe('Nach 9 Sek. gestoppt');
        expect(workHeader('stopped', undefined, de)).toBe('Gestoppt');
        expect(workHeader('failed', 3_000, en)).toBe('Cut short after 3s');
        expect(workHeader('waiting', 3_000, de)).toBe('Wartet auf deine Entscheidung');
        expect(workHeader('queued', undefined, de)).toBe(de('chatTurnQueued'));
    });

    it('opens the log while working until the answer starts and while waiting; folds it once settled', () => {
        expect(logOpenByDefault('working', false)).toBe(true);
        expect(logOpenByDefault('working', true)).toBe(false);
        expect(logOpenByDefault('waiting', true)).toBe(true);
        for (const state of ['done', 'stopped', 'failed', 'queued'] as const) expect(logOpenByDefault(state, false)).toBe(false);
    });

    it('opens a row that was live until the turn settles; the reader\'s toggle wins', () => {
        expect(rowOpen(undefined, true, 'working')).toBe(true);
        expect(rowOpen(undefined, true, 'waiting')).toBe(true);
        expect(rowOpen(undefined, true, 'done')).toBe(false);
        expect(rowOpen(undefined, false, 'working')).toBe(false);
        expect(rowOpen(false, true, 'working')).toBe(false);
        expect(rowOpen(true, false, 'done')).toBe(true);
        expect(isUnsettled('queued')).toBe(true);
        expect(isUnsettled('stopped')).toBe(false);
    });

    it('words every state in both languages', () => {
        for (const key of Object.values(WORK_STATE_KEY)) {
            expect(de(key), key).not.toBe(key);
            expect(en(key), key).not.toBe(key);
        }
    });

    it('holds the log open while an agent text is short enough to be a progress message', () => {
        const called = [{ stage: 'decision', decision: 'agent_tool_call' }];
        expect(mayBeInterim(called, 'Ich suche.')).toBe(true);
        expect(mayBeInterim(called, 'x'.repeat(401))).toBe(false);
        expect(mayBeInterim([{ stage: 'retrieval' }], 'Ich suche.')).toBe(false);
        expect(mayBeInterim(undefined, 'Ich suche.')).toBe(false);
        expect(mayBeInterim(undefined, 'Ich suche.', true)).toBe(true);
    });
});
