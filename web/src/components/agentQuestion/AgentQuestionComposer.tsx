import type { ComponentProps } from 'react';
import { PromptInputAdaptiveTextarea, PromptInputButton, PromptInputSubmit } from '@ki4jlu/design-system';
import { ChevronLeft } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { useQuestionCustomText, useQuestionIndex, useQuestionState } from './questionDrafts';
import { questionAnnouncementId, questionProgress } from './questionForm';
import { ANSWER_FIELD_ATTR } from './AgentQuestionDrawer';
import type { QuestionAnswering } from './useQuestionAnswering';

/**
 * The composer's text field while a question is open: the active question's
 * own answer, kept per question. The chat's draft waits until the questions
 * are answered. Only this field re-renders on a keystroke.
 */
export function QuestionAnswerTextarea({ answering, ...props }: { answering: QuestionAnswering }
  & Omit<ComponentProps<typeof PromptInputAdaptiveTextarea>, 'value' | 'onChange'>) {
  const { t } = useTheme();
  const { question, setCustom } = answering;
  const index = useQuestionIndex(question.id);
  const active = question.questions && questionProgress(question.questions, {}, index).active;
  const value = useQuestionCustomText(question.id, active?.id);
  return <PromptInputAdaptiveTextarea {...props} {...{ [ANSWER_FIELD_ATTR]: '' }} value={value}
    disabled={props.disabled || question.busy || !active} placeholder={t('agentQuestionOwnAnswer')} aria-label={t('agentQuestionOwnAnswer')}
    aria-describedby={active ? questionAnnouncementId(question.id) : undefined}
    onChange={event => { if (active) setCustom(active.id, event.target.value); }}
    // The chat draft's files are not the answer's: Backspace in an empty answer removes none, a pasted file is not attached.
    onKeyDown={event => { if (event.key === 'Backspace' && !event.currentTarget.value) event.preventDefault(); }}
    onPaste={event => { if ([...event.clipboardData.items].some(item => item.kind === 'file')) event.preventDefault(); }} />;
}

/** "Previous" and the submit that answers: "Next question", then "Submit answer(s)" (t3code's labels). */
export function QuestionActions({ answering }: { answering: QuestionAnswering }) {
  const { t } = useTheme();
  const { question, previous } = answering;
  const state = useQuestionState(question.id);
  if (!question.questions) return null;
  const p = questionProgress(question.questions, state.answers, state.index);
  const label = question.busy ? t('agentQuestionSending')
    : !p.isLast ? t('agentQuestionNext') : t(p.index > 0 ? 'agentQuestionSubmitAll' : 'agentQuestionSubmit');
  // A narrow composer keeps room for the text: "Weiter" / "Senden", as t3code's compact labels.
  const short = question.busy ? label : t(p.isLast ? 'agentQuestionSubmitShort' : 'agentQuestionNextShort');
  return <>
    {p.index > 0 && <PromptInputButton variant="tonal" size="pill" disabled={question.busy} onClick={previous}
      // The text field keeps the focus.
      onPointerDown={event => event.preventDefault()}>
      <ChevronLeft aria-hidden="true" />{t('agentQuestionPrevious')}
    </PromptInputButton>}
    <PromptInputSubmit size="pill" aria-label={label} disabled={question.busy || (p.isLast ? !p.isComplete : !p.canAdvance)}
      onPointerDown={event => event.preventDefault()}>
      <span className="sm:hidden">{short}</span><span className="max-sm:hidden">{label}</span>
    </PromptInputSubmit>
  </>;
}
