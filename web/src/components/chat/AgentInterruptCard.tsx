import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { Button, Notice, Skeleton } from '@ki4jlu/design-system';
import { useChatTurns } from '../../chatTurns/context';
import { approvalTool, postAgentTurn, type AgentResume, type ApprovalReceipt, type ToolDecision } from '../../chatTurns/agent';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { AgentApproval } from './AgentApproval';
import { errorInfo, httpErrorFrom, userErrorMessage } from '../../utils/userErrors';

export function AgentInterruptCard({ chatId, turnId, agentId, kbId, selectQuestion, onDecided }: { chatId: string; turnId: string; agentId: string; kbId?: string; selectQuestion: (id: string) => void; onDecided: (receipts: ApprovalReceipt[]) => void }) {
  const turns = useChatTurns();
  const { t, language } = useTheme();
  const toast = useToast();
  const subscribe = useCallback((fn: () => void) => turns?.subscribeAnswers(chatId, fn) ?? (() => {}), [turns, chatId]);
  const read = useCallback(() => turns?.chatAnswers(chatId)?.get(turnId)?.interrupts, [turns, chatId, turnId]);
  const interrupts = useSyncExternalStore(subscribe, read);
  const pause = interrupts?.[0];
  const pending = useRef<AbortController | null>(null);
  const [decisions, setDecisions] = useState<Record<string, ToolDecision>>({});
  const [chatDisabled, setChatDisabled] = useState(false);
  const [busy, setBusy] = useState(false);
  const attempt = useRef<{ choice: string; key: string } | null>(null);
  useEffect(() => { if (!interrupts) turns?.open(chatId, turnId); }, [turns, chatId, turnId, interrupts]);
  useEffect(() => () => pending.current?.abort(), []);
  const resume = async (choices: AgentResume[]) => {
    if (!turns || pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setBusy(true);
    try {
      const identity = JSON.stringify(choices);
      if (attempt.current?.choice !== identity) attempt.current = { choice: identity, key: crypto.randomUUID() };
      const response = await postAgentTurn(agentId, attempt.current.key, controller.signal,
        { threadId: chatId, messages: [], resume: choices, forwardedProps: { language } }, kbId);
      if (!response.ok) throw await httpErrorFrom(response);
      const id = response.headers.get('X-Chat-Turn-Id');
      if (!id || response.headers.get('X-Chat-Id') !== chatId) throw new Error('missing admission');
      // The session owns this reader from here; removing the card only ends a pending POST.
      pending.current = null;
      const questionId = turns.chatAnswers(chatId)?.get(turnId)?.questionId;
      if (questionId) {
        const receipts = choices.flatMap(choice => {
          const interrupt = interrupts?.find(item => item.id === choice.interruptId);
          if (!interrupt || !choice.payload || !('approved' in choice.payload)) return [];
          return [{ id: `${turnId}/${interrupt.toolCallId ?? interrupt.id}`, questionId, tool: approvalTool(interrupt), decision: choice.payload }];
        });
        if (receipts.length) onDecided(receipts);
        selectQuestion(questionId);
      }
      turns.accept(chatId, id, response, controller, { answer: { role: 'ai', content: '' } }, true);
    } catch (error) {
      if (!controller.signal.aborted) {
        const { code, status } = errorInfo(error);
        if (code === 'chat_approval_disabled') {
          setChatDisabled(true);
          setDecisions({});
        }
        if (status === 409 && code === 'step_limit_reached') turns.updateAgentActivity(chatId, [], null);
        else toast.error(userErrorMessage(error, t, { fallbackKey: 'chatSendError' }));
        turns.open(chatId);
      }
    } finally {
      pending.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  };
  if (!pause) return <Skeleton aria-label={t('agentPaused')} className="h-10" />;
  if (interrupts?.every(item => item.reason === 'tool_approval')) {
    return <>{interrupts.map(item => <AgentApproval key={item.id} pause={item} busy={busy} decision={decisions[item.id]}
      allowChat={item.metadata?.allowChat === true && !chatDisabled} onChoose={decision => {
        const next = { ...decisions, [item.id]: decision };
        setDecisions(next);
        if (interrupts.every(i => next[i.id])) void resume(interrupts.map(i =>
          ({ interruptId: i.id, status: 'resolved', payload: next[i.id] })));
      }} />)}</>;
  }
  if (pause.reason !== 'no_evidence' && pause.reason !== 'no_files') return <Notice>{t('agentPaused')}</Notice>;
  const web = pause.metadata?.actions?.find(action => action.id === 'web');
  return <Notice>{pause.message}
    {web && <Button disabled={busy} onClick={() => void resume([{ interruptId: pause.id, status: 'resolved', payload: { actionId: 'web' } }])}>{web.label}</Button>}
    <Button variant="outline" disabled={busy} onClick={() => void resume([{ interruptId: pause.id, status: 'cancelled' }])}>{t('cancel')}</Button>
  </Notice>;
}
