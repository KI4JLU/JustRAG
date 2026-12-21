import { lazy, Suspense } from 'react';
import { MessageCircleQuestionMark } from 'lucide-react';
import { Button, Skeleton, Stack } from '@ki4jlu/design-system';
import { RequestCard } from '../agentSteps/RequestCard';
import type { AgentInterrupt, SurfaceAction } from '../../chatTurns/agent';
import { useTheme } from '../../contexts/ThemeContext';

// The A2UI runtime is large and few chats need it.
const A2uiView = lazy(() => import('@ki4jlu/design-system/a2ui').then(m => ({ default: m.A2uiView })));

/** What the user replied: the card's own action, or 'skipped' where it could not be shown. */
export type QuestionReply = SurfaceAction | 'skipped';

/**
 * The card of one AskUserQuestion call: the frame every request has, around
 * the A2UI surface the server wrote for the questions. The draft lives in the
 * surface only; the open question comes back with the paused turn after a
 * reload.
 */
export function AgentQuestion({ pause, reply, busy, waitingOthers, onReply, onUndo }: {
  pause: AgentInterrupt; reply?: QuestionReply; busy: boolean;
  /** Other requests of the same pause still wait: the run goes on once every one is decided. */
  waitingOthers: boolean;
  onReply: (reply: QuestionReply) => void;
  /** Takes the reply back while other requests of the pause are still open. */
  onUndo?: () => void;
}) {
  const { t } = useTheme();
  const messages = pause.metadata?.a2ui_operations;
  const answered = reply && reply !== 'skipped' && reply.action.name === 'answer';
  return <RequestCard testId="agent-question" icon={<MessageCircleQuestionMark aria-hidden="true" />} title={t('agentQuestionTitle')}
    badge={t(!reply ? 'agentQuestionWaiting' : answered ? 'agentQuestionAnswered' : 'agentQuestionSkipped')}
    badgeTone={answered ? 'success' : 'warning'}
    footnote={reply && waitingOthers ? t('agentApprovalWaitingOthers') : undefined}
    actions={reply && onUndo && <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onUndo}>{t('agentApprovalChange')}</Button>}>
    {/* Hidden, not gone: "Ändern" and a failed send show the draft again. */}
    <div hidden={!!reply}>
      <Suspense fallback={<Skeleton aria-label={t('agentQuestionTitle')} className="h-40" />}>
        <A2uiView messages={Array.isArray(messages) ? messages : []} disabled={busy || !!reply} onAction={onReply}
          fallback={<Stack gap="md" align="start">
            <p className="m-0 text-sm">{t('agentQuestionBroken')}</p>
            <Button type="button" variant="outline" onClick={() => onReply('skipped')}>{t('agentQuestionSkip')}</Button>
          </Stack>} />
      </Suspense>
    </div>
  </RequestCard>;
}
