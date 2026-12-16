import { createContext } from 'react';
import type { ChatTurnStatus, TrajectoryEvent } from '../../types';
import { NOTE_CHARS } from './buildSteps';
import { formatWork } from './workTime';

type T = (key: string) => string;

/**
 * Where one answer's turn is, as its work log shows it. Worded once
 * (WORK_STATE_KEY): the log header, the details sheet, the composer and the
 * chat history read the same keys.
 */
export type WorkState = 'working' | 'waiting' | 'done' | 'stopped' | 'failed' | 'queued';

/** The state's words, for every surface that names a turn's state. `compacting` follows the time while a turn summarises its history (WorkCompactingContext). */
export const WORK_STATE_KEY = {
    working: 'workStateWorking',
    waiting: 'workStateWaiting',
    stopped: 'workStateStopped',
    failed: 'workStateFailed',
    queued: 'workStateQueued',
    compacting: 'workStateCompacting',
} as const;

/** One answer's state: queued and waiting win, then the live stream, then the stored turn status. */
export function answerWorkState({ queued, waiting, streaming, turnStatus }: {
    queued?: boolean; waiting?: boolean; streaming?: boolean; turnStatus?: ChatTurnStatus | null;
}): WorkState {
    if (queued) return 'queued';
    if (waiting) return 'waiting';
    if (streaming || turnStatus === 'running') return 'working';
    if (turnStatus === 'stopped') return 'stopped';
    if (turnStatus === 'failed') return 'failed';
    return 'done';
}

/** A state the turn still works in (or waits in): the log is not settled. */
export function isUnsettled(state: WorkState): boolean {
    return state === 'working' || state === 'waiting' || state === 'queued';
}

/**
 * The log's header: the time first, then the state. `ms` is the elapsed time
 * while working, the stored time once settled (undefined for an answer
 * stored without one). Null: nothing to say (a settled answer without a time).
 */
export function workHeader(state: WorkState, ms: number | undefined, t: T): string | null {
    const d = ms === undefined ? undefined : formatWork(ms, t);
    switch (state) {
        case 'working': return t('agentWorking').replace('{d}', d ?? formatWork(0, t));
        case 'waiting': return t(WORK_STATE_KEY.waiting);
        case 'queued': return t('chatTurnQueued');
        case 'stopped': return d ? t('workStoppedAfter').replace('{d}', d) : t(WORK_STATE_KEY.stopped);
        case 'failed': return d ? t('workFailedAfter').replace('{d}', d) : t(WORK_STATE_KEY.failed);
        case 'done': return d ? t('agentWorked').replace('{d}', d) : null;
    }
}

/**
 * Folding rule for the whole log: open while the turn works and its answer
 * has not started, and while it waits for a decision; folded under the
 * header once the answer text streams and once the turn is settled. A
 * pending request, a stop or an error stays outside the fold either way.
 */
export function logOpenByDefault(state: WorkState, answerStarted: boolean): boolean {
    return (state === 'working' && !answerStarted) || state === 'waiting';
}

/**
 * Whether the text streaming after an agent's steps can still turn out to be a
 * progress message that moves into the log (agent_note). While it is short the
 * log stays open, so a message between two calls neither folds nor unfolds it.
 * In an agent chat that holds before the first call too.
 */
export function mayBeInterim(trajectory: TrajectoryEvent[] | undefined, content: string, agentChat = false): boolean {
    return content.length <= NOTE_CHARS && (agentChat || !!trajectory?.some(e => e.stage === 'agent_note' || e.stage === 'agent_skill_load' || e.decision === 'agent_tool_call'));
}

/**
 * Folding rule for one row's detail: the reader's own toggle wins; else it is
 * open when the row was live (running or waiting; a thinking row never — it
 * shows its live line instead) while this log was on screen and the turn is
 * not settled yet, folded otherwise — a reloaded or settled log shows every
 * row folded, as it is stored.
 */
export function rowOpen(choice: boolean | undefined, wasLive: boolean, state: WorkState): boolean {
    if (choice !== undefined) return choice;
    return wasLive && isUnsettled(state);
}

/**
 * Whether the chat summarises its history while this answer's turn works (the
 * agent chat's automatic compaction): the log's header says so after the time.
 * False everywhere else.
 */
export const WorkCompactingContext = createContext(false);
