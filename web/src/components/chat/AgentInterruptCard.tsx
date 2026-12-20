import { useRef, useState } from 'react';
import { Alert, AlertDescription, Button, Skeleton, Stack } from '@ki4jlu/design-system';
import { useChatTurns } from '../../chatTurns/context';
import { approvalGrant, approvalTool, type AgentCheckpoint, type AgentInterrupt, type AgentResume, type QuestionApproval, type ToolDecision } from '../../chatTurns/agent';
import type { TrajectoryEvent } from '../../types';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { AgentApproval } from './AgentApproval';
import { AgentQuestion, type QuestionReply } from './AgentQuestion';
import { ASK_TOOL, sentAnswers } from '../agentSteps/questions';
import { RequestCard } from '../agentSteps/RequestCard';
import { WORK_STATE_KEY } from '../agentSteps/workState';
import { SearchX } from 'lucide-react';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';

type Decision = ToolDecision | { reply: QuestionReply };

/** What the turn resumes with for one decided request. */
function resumeEntry(interruptId: string, decision: Decision): AgentResume {
  if (!('reply' in decision)) return { interruptId, status: 'resolved', payload: decision };
  if (decision.reply === 'skipped') return { interruptId, status: 'cancelled' };
  return { interruptId, status: 'resolved', payload: decision.reply };
}

/** The paused steps with the replies as the calls' results, as the stored answer will have them (answerSteps). */
function withReplies(steps: TrajectoryEvent[] | undefined, interrupts: AgentInterrupt[], decisions: Record<string, Decision>) {
  const results = interrupts.flatMap((item): TrajectoryEvent[] => {
    const decision = decisions[item.id];
    if (!item.toolCallId || !('reply' in decision)) return [];
    const questions = steps?.find(e => e.tool_call_id === item.toolCallId && e.questions)?.questions;
    if (!questions) return []; // the answer's own steps will have the row
    const answers = decision.reply === 'skipped' ? undefined : sentAnswers(questions, decision.reply);
    return [{ stage: 'decision', decision: 'agent_tool_call_result', reason: ASK_TOOL, tool_call_id: item.toolCallId, ...(answers && { answers }) }];
  });
  return results.length ? [...(steps ?? []), ...results] : steps;
}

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
  const [decisions, setDecisions] = useState<Record<string, Decision>>({});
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
      // The same answer sent again is the same request: only the surface's timestamp differs.
      const identity = JSON.stringify(choices, (key, value: unknown) => (key === 'timestamp' ? undefined : value));
      if (attempt.current?.choice !== identity) attempt.current = { choice: identity, key: crypto.randomUUID() };
      await turns.resume(chatId, agentId, attempt.current.key, choices, language, kbId, optimistic, resumeSteps, () => {
        if (questionId) selectQuestion(questionId);
      });
    } catch (error) {
      const { code, status } = errorInfo(error);
      if (code === 'chat_approval_disabled') {
        onChatDisabled();
        setDecisions({});
      } else if (interrupts?.some(item => item.reason === 'user_question')) {
        setDecisions({}); // the drafts are still in their cards: the user can send again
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
  if (interrupts?.every(item => item.reason === 'tool_approval' || item.reason === 'user_question')) {
    const open = interrupts.filter(i => !decisions[i.id]).length;
    const undo = (id: string) => (open > 0 ? () => setDecisions(prev => Object.fromEntries(Object.entries(prev).filter(([key]) => key !== id))) : undefined);
    const settle = (next: Record<string, Decision>) => {
      setDecisions(next);
      if (interrupts.every(i => next[i.id])) void resume(interrupts.map(i => resumeEntry(i.id, next[i.id])), withReplies(steps, interrupts, next));
    };
    return <Stack gap="sm">{interrupts.map(item => {
      const decision = decisions[item.id];
      if (item.reason === 'user_question') {
        return <AgentQuestion key={item.id} pause={item} busy={busy} reply={decision && 'reply' in decision ? decision.reply : undefined}
          waitingOthers={open > 0} onUndo={undo(item.id)} onReply={reply => settle({ ...decisions, [item.id]: { reply } })} />;
      }
      return <AgentApproval key={item.id} pause={item} busy={busy} decision={decision && 'approved' in decision ? decision : undefined}
        allowChat={item.metadata?.allowChat === true && !chatDisabled} waitingOthers={open > 0} onUndo={undo(item.id)}
        onChoose={decision => {
          const next = { ...decisions, [item.id]: decision };
          // "In diesem Chat erlauben" allows the tool in this chat: its other open calls are allowed with it.
          if (decision.approved && decision.scope === 'chat') {
            for (const other of interrupts) {
              if (!next[other.id] && other.metadata?.allowChat === true && approvalTool(other) === approvalTool(item)
                && approvalGrant(other) === approvalGrant(item)) next[other.id] = decision;
            }
          }
          settle(next);
        }} />;
    })}</Stack>;
  }
  if (pause.reason !== 'no_evidence' && pause.reason !== 'no_files') return <Alert tone="neutral" icon={null}><AlertDescription>{t('agentPaused')}</AlertDescription></Alert>;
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
