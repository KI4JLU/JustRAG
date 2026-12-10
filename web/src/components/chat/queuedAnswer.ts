import type { Message } from '../../types';

/** An answer that waits in the user's queue: nothing works on it yet. */
export const isQueuedAnswer = (message: Message): boolean =>
    message.role === 'ai' && message.turnStatus === 'running' && message.turnQueued === true;
