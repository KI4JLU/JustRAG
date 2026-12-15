import { useRef, useState } from 'react';
import { Button, Notice, Skeleton } from '@ki4jlu/design-system';
import { useChatTurns } from '../../chatTurns/context';
import { approvalTool, type AgentCheckpoint, type AgentResume, type QuestionApproval, type ToolDecision } from '../../chatTurns/agent';
import type { TrajectoryEvent } from '../../types';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { AgentApproval } from './AgentApproval';
import { RequestCard } from '../agentSteps/RequestCard';
import { WORK_STATE_KEY } from '../agentSteps/workState';
import { SearchX } from 'lucide-react';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';

/** The decision a paused agent turn waits for; `steps` are the paused answer's, which the resumed answer continues. */
// `chatDisabled` is the caller's: the card moves into the step list and out
// again while a decision is sent, and a refused chat approval must stay refused.
export function AgentInterruptCard({ chatId, turnId, agentId, kbId, interrupts, steps, chatDisabled, onChatDisabled, selectQuestion }: {
  chatId: string; turnId: string; agentId: string; kbId?: string; interrupts: AgentCheckpoint['interrupts'] | null | undefined;
  steps?: TrajectoryEvent[]; chatDisabled: boolean; onChatDisabled: () => void; selectQuestion: (id: string) => void }) {
  const turns = useChatTurns();
  const { t, language } = useTheme();
  const toast = useToast();
  const pause = interrupts?.[0];
  const [decisions, setDecisions] = useState<Record<string, ToolDecision>>({});
  const [busy, setBusy] = useState(false);
  const attempt = useRef<{ choice: string; key: string } | null>(null);
  const resume = async (choices: AgentResume[], resumeSteps = steps) => {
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
      await turns.resume(chatId, agentId, attempt.current.key, choices, language, kbId, optimistic, resumeSteps, () => {
        if (questionId) selectQuestion(questionId);
      });
    } catch (error) {
      const { code, status } = errorInfo(error);
      if (code === 'chat_approval_disabled') {
        onChatDisabled();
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
    const open = interrupts.filter(i => !decisions[i.id]).length;
    return <>{interrupts.map(item => <AgentApproval key={item.id} pause={item} busy={busy} decision={decisions[item.id]}
      allowChat={item.metadata?.allowChat === true && !chatDisabled}
      waitingOthers={open > 0} onUndo={open > 0 ? () => setDecisions(prev => Object.fromEntries(Object.entries(prev).filter(([id]) => id !== item.id))) : undefined}
      onChoose={decision => {
        const next = { ...decisions, [item.id]: decision };
        // "In diesem Chat erlauben" allows the tool in this chat: its other open calls are allowed with it.
        if (decision.approved && decision.scope === 'chat') {
          for (const other of interrupts) {
            if (!next[other.id] && other.metadata?.allowChat === true && approvalTool(other) === approvalTool(item)) next[other.id] = decision;
          }
        }
        setDecisions(next);
        if (interrupts.every(i => next[i.id])) void resume(interrupts.map(i =>
          ({ interruptId: i.id, status: 'resolved', payload: next[i.id] })));
      }} />)}</>;
  }
  if (pause.reason !== 'no_evidence' && pause.reason !== 'no_files') return <Notice>{t('agentPaused')}</Notice>;
  const web = pause.metadata?.actions?.find(action => action.id === 'web');
  // The answer becomes a row of the log at once, as the stored answer has it (answerSteps: agent_input).
  const answered = (action?: string): TrajectoryEvent[] =>
    [...(steps ?? []), { stage: 'decision', decision: 'agent_input', reason: pause.reason, ...(action && { query: action }) }];
  // The same request card as an approval: what the agent found, then the choice.
  return <RequestCard testId="agent-no-evidence" icon={<SearchX aria-hidden="true" />} title={pause.message}
    badge={t(WORK_STATE_KEY.waiting)}
    actions={<>
      {web && <Button disabled={busy} onClick={() => void resume([{ interruptId: pause.id, status: 'resolved', payload: { actionId: 'web' } }], answered('web'))}>{web.label}</Button>}
      <Button variant="outline" disabled={busy} onClick={() => void resume([{ interruptId: pause.id, status: 'cancelled' }], answered())}>{t('cancel')}</Button>
    </>} />;
}
