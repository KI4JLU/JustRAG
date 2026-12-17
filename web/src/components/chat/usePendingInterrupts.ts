import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { useChatTurns } from '../../chatTurns/context';

/**
 * The interrupts of a paused agent turn: undefined while they load, null once
 * another tab resolved them. Without a chat or turn there is nothing to wait for.
 */
export function usePendingInterrupts(chatId: string | undefined, turnId: string | undefined) {
  const turns = useChatTurns();
  const subscribe = useCallback((fn: () => void) => (chatId && turns?.subscribeAnswers(chatId, fn)) || (() => {}), [turns, chatId]);
  const read = useCallback(() => {
    if (!chatId || !turnId) return null;
    const turn = turns?.chatAnswers(chatId)?.get(turnId);
    const interrupts = turn?.interrupts;
    const activity = turns?.agentActivity(chatId);
    // A replayed pause can still be on screen after another tab has resolved it.
    if (activity && interrupts?.length && turn?.runId) {
      const resolved = new Set([...activity.approvals, ...activity.pending]
        .filter(a => a.runId === turn.runId && a.interruptId).map(a => a.interruptId));
      if (interrupts.every(item => resolved.has(item.id))) return null;
    }
    return interrupts;
  }, [turns, chatId, turnId]);
  const interrupts = useSyncExternalStore(subscribe, read);
  useEffect(() => { if (chatId && turnId && interrupts === undefined) turns?.open(chatId, turnId); }, [turns, chatId, turnId, interrupts]);
  return interrupts;
}
