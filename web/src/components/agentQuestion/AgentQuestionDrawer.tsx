import { memo, useCallback, useEffect, useId, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';
import { flushSync } from 'react-dom';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  PromptInputChoice, PromptInputChoiceDescription, PromptInputChoiceGroup, PromptInputChoiceLabel, PromptInputChoicePreview,
  PromptInputDrawer, PromptInputDrawerContent, PromptInputDrawerCount, PromptInputDrawerDismiss, PromptInputDrawerHeader,
  PromptInputDrawerSummary, PromptInputDrawerText, PromptInputDrawerTitle, PromptInputDrawerTrigger,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { IS_APPLE } from '../../utils/searchShortcut';
import { readQuestionState, useQuestionState } from './questionDrafts';
import { isOptionSelected, questionAnnouncementId, questionProgress, type FormQuestion } from './questionForm';
import type { QuestionAnswering } from './useQuestionAnswering';

const REMARK = [remarkGfm];
/** t3code's delay before a single choice moves on: long enough to see the pick. */
const AUTO_ADVANCE_MS = 200;
/** Marks the composer's text field while it is a question's answer: there a digit types, ⌥+digit picks. */
export const ANSWER_FIELD_ATTR = 'data-question-answer';

const isAnswerField = (target: EventTarget | null) => target instanceof Element && target.closest(`[${ANSWER_FIELD_ATTR}]`) !== null;

function isEditable(target: EventTarget | null) {
  return target instanceof HTMLElement && (target.isContentEditable || target.closest('input, textarea, select, [contenteditable="true"]') !== null);
}

/**
 * ⌥+digit, and ^+digit on macOS; the digit comes from `code`, so a layout where
 * ⌥ makes another character still picks. Numpad is left out (Alt+numpad enters
 * characters on Windows). On macOS ⌥+digit that types printable ASCII (UK `#`)
 * keeps typing. t3code: answerBoxShortcutDigit.
 */
function answerFieldDigit(event: KeyboardEvent): number {
  if (event.metaKey || event.shiftKey) return NaN;
  const optionDigit = event.altKey && !event.ctrlKey;
  const controlDigit = event.ctrlKey && !event.altKey && IS_APPLE;
  if (!optionDigit && !controlDigit) return NaN;
  if (optionDigit && IS_APPLE && /^[!-/:-~]$/.test(event.key)) return NaN;
  const match = /^Digit([1-9])$/.exec(event.code);
  return match ? Number(match[1]) : NaN;
}

function subscribeFocus(onChange: () => void) {
  document.addEventListener('focusin', onChange);
  document.addEventListener('focusout', onChange);
  return () => {
    document.removeEventListener('focusin', onChange);
    document.removeEventListener('focusout', onChange);
  };
}
const answerFieldFocused = () => isAnswerField(document.activeElement);

/**
 * The agent's questions on top of the composer, one at a time — t3code's
 * ComposerPendingUserInputPanel. The composer's text is the active question's
 * own answer and its submit moves on (AgentComposer).
 */
export const AgentQuestionDrawer = memo(function AgentQuestionDrawer({ answering }: { answering: QuestionAnswering }) {
  const { question } = answering;
  if (!question.questions) return <BrokenQuestion onSkip={question.onSkip} busy={question.busy} />;
  return <QuestionCard key={question.id} answering={answering} questions={question.questions} />;
});

function BrokenQuestion({ onSkip, busy }: { onSkip: () => void; busy: boolean }) {
  const { t } = useTheme();
  return <PromptInputDrawer data-testid="agent-question">
    <PromptInputDrawerHeader>
      <PromptInputDrawerTrigger expandLabel={t('agentQuestionExpand')} collapseLabel={t('agentQuestionCollapse')}>
        <PromptInputDrawerTitle>{t('agentQuestionTitle')}</PromptInputDrawerTitle>
      </PromptInputDrawerTrigger>
      <PromptInputDrawerDismiss label={t('agentQuestionSkip')} disabled={busy} onClick={onSkip} />
    </PromptInputDrawerHeader>
    <PromptInputDrawerContent><PromptInputDrawerText>{t('agentQuestionBroken')}</PromptInputDrawerText></PromptInputDrawerContent>
  </PromptInputDrawer>;
}

function QuestionCard({ answering, questions }: { answering: QuestionAnswering; questions: FormQuestion[] }) {
  const { t } = useTheme();
  const { question: pause, toggle, advance } = answering;
  const state = useQuestionState(pause.id);
  const progress = questionProgress(questions, state.answers, state.index);
  const active = progress.active;
  const disabled = pause.busy;
  const [collapsedId, setCollapsedId] = useState<string | null>(null);
  const collapsed = !!active && collapsedId === active.id;
  // The pick shows at once; the store has it too, but the move to the next question waits.
  const [optimistic, setOptimistic] = useState<{ questionId: string; label: string } | null>(null);
  if (optimistic && active && (optimistic.questionId !== active.id || (!active.multiSelect && isOptionSelected(active, progress.draft, optimistic.label)))) {
    setOptimistic(null);
  }
  const timer = useRef<number | null>(null);
  const optionsRef = useRef<HTMLDivElement>(null);
  const textId = useId();
  const activeId = active?.id;
  // A new question, a busy pause or leaving: a pending move is dropped.
  useEffect(() => {
    const clear = () => {
      if (timer.current !== null) window.clearTimeout(timer.current);
      timer.current = null;
    };
    if (disabled || activeId === undefined) clear();
    return clear;
  }, [activeId, disabled]);

  const choose = (questionId: string, label: string) => {
    if (disabled || !active) return;
    if (active.multiSelect) {
      toggle(questionId, label);
      return;
    }
    if (!toggle(questionId, label)) return;
    setOptimistic({ questionId, label });
    if (timer.current !== null) window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      timer.current = null;
      // Typed text since the pick replaced it: the typed answer is not sent on its behalf.
      if (!isOptionSelected(active, readQuestionState(pause.id).answers[questionId], label)) return;
      const hadFocus = optionsRef.current?.contains(document.activeElement) ?? false;
      flushSync(advance);
      // The next question's options replace the focused one; focus would fall to <body>.
      const options = optionsRef.current;
      if (!hadFocus || !options || options.contains(document.activeElement)) return;
      (options.querySelector<HTMLElement>('[aria-pressed="true"]') ?? options.querySelector<HTMLElement>('button'))?.focus();
    }, AUTO_ADVANCE_MS);
  };
  // One callback for every render: the rows are memoised, and a keystroke re-renders none of them.
  const chooseRef = useRef(choose);
  useLayoutEffect(() => { chooseRef.current = choose; });
  const onChoose = useCallback((questionId: string, label: string) => chooseRef.current(questionId, label), []);

  const shortcutCount = active && !disabled && !collapsed ? Math.min(active.options.length, 9) : 0;
  const fieldFocused = useSyncExternalStore(subscribeFocus, answerFieldFocused, () => false);
  const keyPrefix = shortcutCount > 0 && fieldFocused ? (IS_APPLE ? '⌥' : 'Alt+') : '';

  useEffect(() => {
    if (!active || shortcutCount === 0) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || event.keyCode === 229) return;
      const target = event.target;
      let digit: number;
      if (isAnswerField(target)) {
        digit = answerFieldDigit(event);
      } else {
        if (event.metaKey || event.ctrlKey || event.altKey || isEditable(target)) return;
        if (target instanceof Element && target.closest('[role="dialog"], [aria-modal="true"], [role="menu"], [role="listbox"], [role="combobox"]')) return;
        digit = Number.parseInt(event.key, 10);
      }
      if (Number.isNaN(digit) || digit < 1 || digit > shortcutCount) return;
      const option = active.options[digit - 1];
      event.preventDefault();
      if (event.repeat) return;
      onChoose(active.id, option.label);
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [active, shortcutCount, onChoose]);

  if (!active) return null;
  return (
    <PromptInputDrawer data-testid="agent-question" open={!collapsed} onOpenChange={open => setCollapsedId(open ? null : active.id)}>
      <PromptInputDrawerHeader>
        <PromptInputDrawerTrigger expandLabel={t('agentQuestionExpand')} collapseLabel={t('agentQuestionCollapse')}>
          <PromptInputDrawerTitle>{active.header || t('agentQuestionTitle')}</PromptInputDrawerTitle>
          <PromptInputDrawerSummary>{active.question}</PromptInputDrawerSummary>
          {questions.length > 1 && <PromptInputDrawerCount>{progress.index + 1}/{questions.length}</PromptInputDrawerCount>}
        </PromptInputDrawerTrigger>
        <PromptInputDrawerDismiss label={t('agentQuestionSkip')} disabled={disabled} onClick={pause.onSkip} />
      </PromptInputDrawerHeader>
      {/* Read with the answer field, which keeps the focus while the questions change. */}
      <span id={questionAnnouncementId(pause.id)} className="sr-only" aria-live="polite">
        {questions.length > 1 ? `${progress.index + 1}/${questions.length}: ${active.question}` : active.question}
      </span>
      {/* A new question starts at the top, not at the previous one's scroll offset. */}
      <PromptInputDrawerContent key={active.id}>
        <PromptInputDrawerText id={textId} className="[&_p]:m-0 [&_p+p]:mt-2">
          <ReactMarkdown remarkPlugins={REMARK}>{active.question}</ReactMarkdown>
        </PromptInputDrawerText>
        <PromptInputChoiceGroup ref={optionsRef} aria-labelledby={textId}>
          {active.options.map((option, index) => {
            const checked = (optimistic?.questionId === active.id && optimistic.label === option.label)
              || isOptionSelected(active, progress.draft, option.label);
            return <QuestionOption key={`${active.id}:${option.label}`} questionId={active.id} label={option.label}
              description={option.description} preview={option.preview} multiSelect={active.multiSelect} checked={checked}
              shortcut={index < 9 ? `${keyPrefix}${index + 1}` : undefined} disabled={disabled} onChoose={onChoose} />;
          })}
        </PromptInputChoiceGroup>
      </PromptInputDrawerContent>
    </PromptInputDrawer>
  );
}

const QuestionOption = memo(function QuestionOption({ questionId, label, description, preview, multiSelect, checked, shortcut, disabled, onChoose }: {
  questionId: string; label: string; description?: string; preview?: string; multiSelect: boolean; checked: boolean;
  shortcut?: string; disabled: boolean; onChoose: (questionId: string, label: string) => void;
}) {
  return <div>
    <PromptInputChoice indicator={multiSelect ? 'checkbox' : 'radio'} checked={checked} shortcut={shortcut} disabled={disabled}
      onClick={() => onChoose(questionId, label)}>
      <PromptInputChoiceLabel>{label}</PromptInputChoiceLabel>
      {description && description !== label && <PromptInputChoiceDescription>{description}</PromptInputChoiceDescription>}
    </PromptInputChoice>
    {preview && <PromptInputChoicePreview>{preview}</PromptInputChoicePreview>}
  </div>;
});
