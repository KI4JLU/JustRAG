import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { Alert, AlertDescription, Button, Skeleton } from '@ki4jlu/design-system';
import { useChatTurns } from '../../chatTurns/context';
import { approvalTool, type AgentResume, type QuestionApproval, type ToolDecision } from '../../chatTurns/agent';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { AgentApproval } from './AgentApproval';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';

export function AgentInterruptCard({ chatId, turnId, agentId, kbId, selectQuestion }: { chatId: string; turnId: string; agentId: string; kbId?: string; selectQuestion: (id: string) => void }) {
  const turns = useChatTurns();
  const { t, language } = useTheme();
  const toast = useToast();
  const subscribe = useCallback((fn: () => void) => turns?.subscribeAnswers(chatId, fn) ?? (() => {}), [turns, chatId]);
  const read = useCallback(() => {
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
  const pause = interrupts?.[0];
  const [decisions, setDecisions] = useState<Record<string, ToolDecision>>({});
  const [chatDisabled, setChatDisabled] = useState(false);
  const [busy, setBusy] = useState(false);
  const attempt = useRef<{ choice: string; key: string } | null>(null);
  useEffect(() => { if (interrupts === undefined) turns?.open(chatId, turnId); }, [turns, chatId, turnId, interrupts]);
  const resume = async (choices: AgentResume[]) => {
    if (!turns || busy) return;
    setBusy(true);
    const answer = turns.chatAnswers(chatId)?.get(turnId);
    const questionId = answer?.questionId;
    const optimistic = choices.flatMap((choice): QuestionApproval[] => {
      const item = interrupts?.find(i => i.id === choice.interruptId);
      const decision = choice.payload;
      if (!questionId || !answer?.runId || !item?.toolCallId || !decision || !('approved' in decision)) return [];
      return [{ runId: answer.runId, toolCallId: item.toolCallId, tool: approvalTool(item), questionId,
        interruptId: item.id, approved: decision.approved, scope: decision.approved ? decision.scope : 'once', automatic: false }];
    });
    try {
      const identity = JSON.stringify(choices);
      if (attempt.current?.choice !== identity) attempt.current = { choice: identity, key: crypto.randomUUID() };
      await turns.resume(chatId, agentId, attempt.current.key, choices, language, kbId, optimistic, () => {
        if (questionId) selectQuestion(questionId);
      });
    } catch (error) {
      const { code, status } = errorInfo(error);
      if (code === 'chat_approval_disabled') {
        setChatDisabled(true);
        setDecisions({});
      }
      if (status === 409 && code === 'step_limit_reached') turns.updateAgentActivity(chatId, [], null);
      else toast.error(userErrorMessage(error, t, { fallbackKey: 'chatSendError' }));
      turns.open(chatId);
    } finally {
      setBusy(false);
    }
  };
  if (interrupts === null) return null;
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
  if (pause.reason !== 'no_evidence' && pause.reason !== 'no_files') return <Alert tone="neutral" icon={null}><AlertDescription>{t('agentPaused')}</AlertDescription></Alert>;
  const web = pause.metadata?.actions?.find(action => action.id === 'web');
  return <Alert tone="neutral" icon={null}><AlertDescription>{pause.message}
    {web && <Button disabled={busy} onClick={() => void resume([{ interruptId: pause.id, status: 'resolved', payload: { actionId: 'web' } }])}>{web.label}</Button>}
    <Button variant="outline" disabled={busy} onClick={() => void resume([{ interruptId: pause.id, status: 'cancelled' }])}>{t('cancel')}</Button>
  </AlertDescription></Alert>;
}
