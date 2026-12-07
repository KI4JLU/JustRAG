import { useCallback, useEffect, useMemo, useSyncExternalStore } from 'react';
import type { ApprovalReceipt } from '../chatTurns/agent';
import { useChatTurns } from '../chatTurns/context';
import { STORAGE_NAMESPACE } from './useStoredFlag';

export function useAgentActivity(userId: string, chatId?: string) {
  const turns = useChatTurns();
  const key = `${STORAGE_NAMESPACE}agent.receipts.v1.${userId}.${chatId}`;
  const subscribe = useCallback((listener: () => void) => chatId && turns
    ? turns.subscribeAnswers(chatId, listener) : () => {}, [chatId, turns]);
  const read = useCallback(() => chatId ? turns?.agentActivity(chatId) : undefined, [turns, chatId]);
  const activity = useSyncExternalStore(subscribe, read);
  useEffect(() => {
    if (chatId) turns?.updateAgentActivity(chatId, readApprovalReceipts(key));
  }, [chatId, key, turns]);
  const onDecided = useCallback((receipts: ApprovalReceipt[]) => {
    if (!chatId) return;
    turns?.updateAgentActivity(chatId, receipts);
    try {
      const all = new Map(readApprovalReceipts(key).map(r => [r.id, r]));
      receipts.forEach(receipt => all.set(receipt.id, receipt));
      sessionStorage.setItem(key, JSON.stringify([...all.values()]));
    } catch { /* The current transcript still shows the decision. */ }
  }, [chatId, key, turns]);
  const byQuestion = useMemo(() => {
    const groups = new Map<string, ApprovalReceipt[]>();
    for (const receipt of activity?.receipts ?? []) {
      const group = groups.get(receipt.questionId);
      if (group) group.push(receipt);
      else groups.set(receipt.questionId, [receipt]);
    }
    return groups;
  }, [activity?.receipts]);
  return { byQuestion, onDecided, stepLimit: activity?.stepLimit };
}

// The public snapshot drops a claimed interrupt and does not expose its decision.
// Keep only accepted decisions, scoped to this tab, user and chat.
function readApprovalReceipts(key: string): ApprovalReceipt[] {
  try {
    const value: unknown = JSON.parse(sessionStorage.getItem(key) ?? '[]');
    if (!Array.isArray(value)) return [];
    return value.filter(r => typeof r?.id === 'string' && typeof r.tool === 'string' && typeof r.questionId === 'string'
      && (r.decision?.approved === false || (r.decision?.approved === true && ['once', 'chat'].includes(r.decision.scope))));
  } catch { return []; }
}
