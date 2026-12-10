import type { ChatTurnReason, ChatTurnStatus } from '../types';

const failureNotice = { interrupted: 'chatTurnInterrupted', timeout: 'chatTurnTimeout', error: 'chatTurnError' } as const;

export function turnNoticeKey(status?: ChatTurnStatus | null, reason?: ChatTurnReason | null) {
  if (status === 'stopped') return 'chatTurnStopped';
  if (status === 'failed') return failureNotice[reason ?? 'error'];
}
