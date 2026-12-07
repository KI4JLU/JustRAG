import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { Button, Notice, Skeleton } from '@ki4jlu/design-system';
import { useChatTurns } from '../../chatTurns/context';
import { postAgentTurn, type AgentResume } from '../../chatTurns/agent';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { httpErrorFrom, userErrorMessage } from '../../utils/userErrors';

export function AgentInterruptCard({ chatId, turnId, agentId, selectQuestion }: { chatId: string; turnId: string; agentId: string; selectQuestion: (id: string) => void }) {
  const turns = useChatTurns();
  const { t, language } = useTheme();
  const toast = useToast();
  const subscribe = useCallback((fn: () => void) => turns?.subscribeAnswers(chatId, fn) ?? (() => {}), [turns, chatId]);
  const read = useCallback(() => turns?.chatAnswers(chatId)?.get(turnId)?.interrupts, [turns, chatId, turnId]);
  const interrupts = useSyncExternalStore(subscribe, read);
  const pause = interrupts?.[0];
  const pending = useRef<AbortController | null>(null);
  const [busy, setBusy] = useState(false);
  const attempt = useRef<{ choice: string; key: string } | null>(null);
  useEffect(() => { if (!interrupts) turns?.open(chatId, turnId); }, [turns, chatId, turnId, interrupts]);
  useEffect(() => () => pending.current?.abort(), []);
  const resume = async (choice: AgentResume) => {
    if (!turns || pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setBusy(true);
    try {
      const identity = JSON.stringify(choice);
      if (attempt.current?.choice !== identity) attempt.current = { choice: identity, key: crypto.randomUUID() };
      const response = await postAgentTurn(agentId, attempt.current.key, controller.signal,
        { threadId: chatId, messages: [], resume: [choice], forwardedProps: { language } });
      if (!response.ok) throw await httpErrorFrom(response);
      const id = response.headers.get('X-Chat-Turn-Id');
      if (!id || response.headers.get('X-Chat-Id') !== chatId) throw new Error('missing admission');
      // The session owns this reader from here; removing the card only ends a pending POST.
      pending.current = null;
      const questionId = turns.chatAnswers(chatId)?.get(turnId)?.questionId;
      if (questionId) selectQuestion(questionId);
      turns.accept(chatId, id, response, controller, { answer: { role: 'ai', content: '' } }, true);
    } catch (error) {
      if (!controller.signal.aborted) {
        toast.error(userErrorMessage(error, t, { fallbackKey: 'chatSendError' }));
        turns.open(chatId, turnId);
      }
    } finally {
      pending.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  };
  if (!pause) return <Skeleton aria-label={t('agentPaused')} className="h-10" />;
  if (pause.reason !== 'no_evidence' && pause.reason !== 'no_files') return <Notice>{t('agentPaused')}</Notice>;
  const web = pause.metadata?.actions?.find(action => action.id === 'web');
  return <Notice>{pause.message}
    {web && <Button disabled={busy} onClick={() => void resume({ interruptId: pause.id, status: 'resolved', payload: { actionId: 'web' } })}>{web.label}</Button>}
    <Button variant="outline" disabled={busy} onClick={() => void resume({ interruptId: pause.id, status: 'cancelled' })}>{t('cancel')}</Button>
  </Notice>;
}
