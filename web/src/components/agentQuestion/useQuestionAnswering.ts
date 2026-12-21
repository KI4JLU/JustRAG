import { useLayoutEffect, useMemo, useRef } from 'react';
import type { ComposerDraft } from '../../hooks/composerDraft';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { readQuestionState, updateQuestionState } from './questionDrafts';
import {
  buildContent, carryIntoDraft, questionProgress, setCustomAnswer, toggleOption, trimText,
  type FormQuestion, type QuestionAnswer,
} from './questionForm';

/** An open AskUserQuestion pause the composer answers. */
export interface OpenQuestion {
  /** The interrupt id: the drafts are kept under it. */
  id: string;
  /** Undefined when the form cannot be read: it can only be skipped. */
  questions: FormQuestion[] | undefined;
  busy: boolean;
  onAnswer: (content: Record<string, QuestionAnswer>) => void;
  onSkip: () => void;
}

export interface QuestionAnswering {
  question: OpenQuestion;
  /** Chooses or toggles an option; false when it could not be taken. */
  toggle: (questionId: string, label: string) => boolean;
  /** The composer's text, as the active question's own answer. */
  setCustom: (questionId: string, value: string) => void;
  /** Next question, or the answers once the last one is answered (the composer's submit). */
  advance: () => void;
  previous: () => void;
}

/**
 * The answer handlers of t3code's pending user input (usePendingThreadRequests):
 * they read the drafts when called, so they are stable and nothing subscribes
 * to them. An option replaces text typed for the question: that text is the
 * user's, so it goes into the chat's own draft instead of being lost.
 */
export function useQuestionAnswering(question: OpenQuestion | undefined, chatDraft: ComposerDraft): QuestionAnswering | undefined {
  const { t } = useTheme();
  const toast = useToast();
  const latest = useRef({ question, chatDraft, t, toast });
  useLayoutEffect(() => { latest.current = { question, chatDraft, t, toast }; });
  const handlers = useMemo(() => {
    const progress = () => {
      const q = latest.current.question;
      if (!q?.questions) return undefined;
      const state = readQuestionState(q.id);
      return { q, questions: q.questions, state, p: questionProgress(q.questions, state.answers, state.index) };
    };
    return {
      toggle: (questionId: string, label: string) => {
        const q = latest.current.question;
        const asked = q?.questions?.find(entry => entry.id === questionId);
        if (!q || !asked || q.busy) return false;
        const displaced = readQuestionState(q.id).answers[questionId]?.custom ?? '';
        if (trimText(displaced)) {
          const { chatDraft: draft, t, toast } = latest.current;
          draft.set(carryIntoDraft(draft.get(), displaced));
          toast.info(t('agentQuestionTextSetAside'));
        }
        updateQuestionState(q.id, state => ({ ...state, answers: { ...state.answers, [questionId]: toggleOption(asked, state.answers[questionId], label) } }));
        return true;
      },
      setCustom: (questionId: string, value: string) => {
        const q = latest.current.question;
        const asked = q?.questions?.find(entry => entry.id === questionId);
        if (!q || !asked) return;
        updateQuestionState(q.id, state => ({ ...state, answers: { ...state.answers, [questionId]: setCustomAnswer(asked, state.answers[questionId], value) } }));
      },
      advance: () => {
        const current = progress();
        if (!current || current.q.busy) return;
        const { q, questions, state, p } = current;
        if (p.isLast) {
          const content = buildContent(questions, state.answers);
          if (content) q.onAnswer(content);
          return;
        }
        if (p.canAdvance) updateQuestionState(q.id, s => ({ ...s, index: p.index + 1 }));
      },
      previous: () => {
        const current = progress();
        if (!current) return;
        updateQuestionState(current.q.id, s => ({ ...s, index: Math.max(current.p.index - 1, 0) }));
      },
    };
  }, []);
  return question ? { question, ...handlers } : undefined;
}
