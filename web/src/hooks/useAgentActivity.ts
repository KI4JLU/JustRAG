import { useCallback, useMemo, useSyncExternalStore } from 'react';
import type { QuestionApproval } from '../chatTurns/agent';
import { useChatTurns } from '../chatTurns/context';

export function useAgentActivity(chatId?: string) {
  const turns = useChatTurns();
  const subscribe = useCallback((listener: () => void) => chatId && turns
    ? turns.subscribeAnswers(chatId, listener) : () => {}, [chatId, turns]);
  const read = useCallback(() => chatId ? turns?.agentActivity(chatId) : undefined, [turns, chatId]);
  const activity = useSyncExternalStore(subscribe, read);
  const byQuestion = useMemo(() => {
    const groups = new Map<string, QuestionApproval[]>();
    for (const approval of [...(activity?.approvals ?? []), ...(activity?.pending ?? [])]) {
      const group = groups.get(approval.questionId);
      if (group) group.push(approval);
      else groups.set(approval.questionId, [approval]);
    }
    return groups;
  }, [activity?.approvals, activity?.pending]);
  return { byQuestion, stepLimit: activity?.stepLimit };
}
