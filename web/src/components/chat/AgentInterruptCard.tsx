import { Alert, AlertDescription, Button, Skeleton, Stack } from '@ki4jlu/design-system';
import { approvalGrant, approvalTool } from '../../chatTurns/agent';
import type { TrajectoryEvent } from '../../types';
import { useTheme } from '../../contexts/ThemeContext';
import { AgentApproval } from './AgentApproval';
import { RequestCard } from '../agentSteps/RequestCard';
import { WORK_STATE_KEY } from '../agentSteps/workState';
import { SearchX } from 'lucide-react';
import type { PauseDecisions } from './usePauseDecisions';

/**
 * The decisions a paused agent turn waits for, as cards: approvals and dead
 * ends. The agent's questions are answered in the composer's drawer
 * (AgentQuestionDrawer); `steps` are the paused answer's.
 */
export function AgentInterruptCard({ pause, steps, chatDisabled }: { pause: PauseDecisions; steps?: TrajectoryEvent[]; chatDisabled: boolean }) {
  const { t } = useTheme();
  const { interrupts, decisions, busy, decide, undo, resume } = pause;
  const first = interrupts?.[0];
  if (interrupts === null) return null;
  if (!first) return <Skeleton aria-label={t('agentPaused')} className="h-10" />;
  if (interrupts.every(item => item.reason === 'tool_approval' || item.reason === 'user_question')) {
    const open = interrupts.filter(i => !decisions[i.id]).length;
    const approvals = interrupts.filter(i => i.reason === 'tool_approval');
    if (!approvals.length) return null;
    return <Stack gap="sm">{approvals.map(item => {
      const decision = decisions[item.id];
      return <AgentApproval key={item.id} pause={item} busy={busy} decision={decision && 'approved' in decision ? decision : undefined}
        allowChat={item.metadata?.allowChat === true && !chatDisabled} waitingOthers={open > 0}
        onUndo={open > 0 ? () => undo(item.id) : undefined}
        onChoose={choice => {
          const next = { ...decisions, [item.id]: choice };
          // "In diesem Chat erlauben" allows the tool in this chat: its other open calls are allowed with it.
          if (choice.approved && choice.scope === 'chat') {
            for (const other of interrupts) {
              if (!next[other.id] && other.metadata?.allowChat === true && approvalTool(other) === approvalTool(item)
                && approvalGrant(other) === approvalGrant(item)) next[other.id] = choice;
            }
          }
          decide(next);
        }} />;
    })}</Stack>;
  }
  if (first.reason !== 'no_evidence' && first.reason !== 'no_files') return <Alert tone="neutral" icon={null}><AlertDescription>{t('agentPaused')}</AlertDescription></Alert>;
  const web = first.metadata?.actions?.find(action => action.id === 'web');
  // The answer becomes a row of the log at once, as the stored answer has it (answerSteps: agent_input).
  const answered = (action?: string): TrajectoryEvent[] =>
    [...(steps ?? []), { stage: 'decision', decision: 'agent_input', reason: first.reason, ...(action && { query: action }) }];
  // The same request card as an approval: what the agent found, then the choice.
  return <RequestCard testId="agent-no-evidence" icon={<SearchX aria-hidden="true" />} title={first.message}
    badge={t(WORK_STATE_KEY.waiting)}
    actions={<>
      {web && <Button disabled={busy} onClick={() => void resume([{ interruptId: first.id, status: 'resolved', payload: { actionId: 'web' } }], answered('web'))}>{web.label}</Button>}
      <Button variant="outline" disabled={busy} onClick={() => void resume([{ interruptId: first.id, status: 'cancelled' }], answered())}>{t('cancel')}</Button>
    </>} />;
}
