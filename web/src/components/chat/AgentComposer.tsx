import { useEffect, useSyncExternalStore, type ReactNode, type RefObject } from 'react';
import { InputGroupAddon, PromptInputSubmit, cn } from '@ki4jlu/design-system';
import { ArrowUp } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import type { ComposerDraft } from '../../hooks/composerDraft';
import { useComposerNotch } from '../../hooks/useComposerNotch';
import { useSkillPicker } from '../../hooks/useSkillPicker';
import { WORK_STATE_KEY } from '../agentSteps/workState';
import { AgentQuestionDrawer } from '../agentQuestion/AgentQuestionDrawer';
import { QuestionActions, QuestionAnswerTextarea } from '../agentQuestion/AgentQuestionComposer';
import { useQuestionAnswering, type OpenQuestion } from '../agentQuestion/useQuestionAnswering';
import { AgentSkillMenu, SkillMenuTextarea } from './AgentSkillMenu';
import { AgentComposerForm, type AgentComposerSend } from './AgentComposerForm';

export interface AgentComposerProps {
  agentId: string;
  /** The text being written; a skill chosen from the list is its `/<command> ` prefix. */
  draft: ComposerDraft;
  textareaRef: RefObject<HTMLTextAreaElement | null>;
  onSend: AgentComposerSend;
  /** A message is on its way: no second send (the chat's `loading`). */
  busy?: boolean;
  /** The turn waits for an approval: the text field is off until it is decided. */
  paused?: boolean;
  /** The chat reached its step limit: the composer stays in place, switched off. */
  limited?: boolean;
  /** The chat's messages could not be read: nothing can be sent into it. */
  loadFailed?: boolean;
  /** A running turn: the send arrow becomes its stop button. */
  stop?: { onStop: () => void; stopping: boolean };
  /** Before the send arrow (the chat's context indicator). */
  contextIndicator?: ReactNode;
  /** Further entries of the + menu, below the skills and „attach files" (the topic). */
  menuItems?: ReactNode;
  /** The agent's open question: its answer takes the text field. */
  question?: OpenQuestion;
  /** The topics attached to the message, before the files. */
  topicChips?: ReactNode;
  /** The text field's id; the agent chat's (`chat-message-input`) unless another composer is on screen with it. */
  inputId?: string;
}

function AgentDraftSubmit({ draft, disabled }: { draft: ComposerDraft; disabled: boolean }) {
  const { t } = useTheme();
  const hasText = useSyncExternalStore(draft.subscribe, draft.hasText);
  return <PromptInputSubmit className="size-10" aria-label={t('sendMessage')} disabled={disabled || !hasText}>
    <ArrowUp aria-hidden="true" />
  </PromptInputSubmit>;
}

/**
 * The agent's composer: + menu (files, skills, topics), the text between the
 * corner controls, and the send arrow. One component for every place that
 * writes to the agent — the agent chat and the search palette's „Atlas fragen"
 * — so they cannot drift apart. It knows no chat: the caller's `onSend` does.
 */
export function AgentComposer({
  agentId, draft, textareaRef, onSend, busy = false, paused = false, limited = false, loadFailed = false,
  stop, contextIndicator, menuItems, question, topicChips, inputId = 'chat-message-input',
}: AgentComposerProps) {
  const { t } = useTheme();
  const answering = useQuestionAnswering(question, draft);
  // An open question takes the text field: its text is the answer, the chat's draft waits.
  const locked = (paused && !answering) || limited || loadFailed;
  const menuLocked = locked || !!answering;
  const placeholder = t(limited ? 'agentChatPaused' : paused ? WORK_STATE_KEY.waiting : 'agentPrompt');
  const { notch, observeNotch } = useComposerNotch();
  const picker = useSkillPicker(agentId, draft, menuLocked, textareaRef);
  // The answer starts in the text field, as in t3code: ⌥+digit picks, typing answers in own words.
  const questionId = question?.id;
  useEffect(() => {
    if (questionId && !(document.activeElement instanceof HTMLInputElement || document.activeElement instanceof HTMLTextAreaElement)) textareaRef.current?.focus();
  }, [questionId, textareaRef]);
  // Laid out like the topic chat's composer: controls in the bottom corners, the text between them.
  return (
    <AgentSkillMenu picker={picker}>
    {answering && <AgentQuestionDrawer answering={answering} />}
    <AgentComposerForm draft={draft} busy={busy} onSend={onSend} locked={locked} attachLocked={menuLocked} actionsRef={observeNotch('left')}
      leading={picker.chipNode} onMenuCloseAutoFocus={picker.onMenuCloseAutoFocus}
      leadingMenuItems={picker.menuItem} menuItems={menuItems} onAnswer={answering?.advance} topicChips={topicChips}>
      {answering ? <QuestionAnswerTextarea id={inputId} ref={textareaRef} answering={answering} className="px-4 text-base leading-normal"
        enterKeyHint="next" rows={1} inlineLeft={notch.left} inlineRight={notch.right} laneHeight={48} maxHeight={240} disabled={locked} /> :
      <SkillMenuTextarea id={inputId} ref={textareaRef} draft={draft} picker={picker} className="px-4 text-base leading-normal"
        aria-label={t('agentPrompt')} aria-description={paused || limited ? placeholder : undefined} placeholder={placeholder} disabled={locked}
        enterKeyHint="send" rows={1} inlineLeft={notch.left} inlineRight={notch.right} laneHeight={48} maxHeight={240} />}
      {/* A pill's round end sits in the frame's, as far in as from its bottom; a circle keeps its place. */}
      <InputGroupAddon align="inline-end" ref={observeNotch('right')} className={cn('absolute bottom-1 gap-1 p-0', answering ? 'right-2.5' : 'right-3')}>
        {contextIndicator}
        {answering ? <QuestionActions answering={answering} /> : stop ? <PromptInputSubmit className="size-10" type="button" status="streaming" disabled={stop.stopping}
          aria-label={t('chatTurnStop')} onClick={stop.onStop} /> :
          <AgentDraftSubmit draft={draft} disabled={locked || busy} />}
      </InputGroupAddon>
    </AgentComposerForm>
    </AgentSkillMenu>
  );
}
