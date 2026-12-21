import { useCallback, useSyncExternalStore } from 'react';
import type { QuestionDraft } from './questionForm';

/*
 * The answers being written to an open question, and which question is
 * shown, by interrupt. Outside React so that leaving the chat (a new chat,
 * the settings) keeps them, and in the session storage so that a reload
 * while the turn is paused does too. A resolved pause drops its entry.
 */

export interface QuestionState {
  answers: Readonly<Record<string, QuestionDraft>>;
  index: number;
}

const EMPTY: QuestionState = { answers: {}, index: 0 };
const PREFIX = 'agentQuestion:';
const states = new Map<string, QuestionState>();
const listeners = new Map<string, Set<() => void>>();

function load(id: string): QuestionState {
  let state = states.get(id);
  if (state) return state;
  state = EMPTY;
  try {
    const raw = sessionStorage.getItem(PREFIX + id);
    const parsed = raw ? (JSON.parse(raw) as Partial<QuestionState> | null) : null;
    if (parsed && typeof parsed === 'object' && parsed.answers && typeof parsed.answers === 'object') {
      state = { answers: parsed.answers, index: typeof parsed.index === 'number' ? parsed.index : 0 };
    }
  } catch {
    // No storage (private window, blocked site data): the drafts live as long as the page.
  }
  states.set(id, state);
  return state;
}

export function readQuestionState(id: string): QuestionState {
  return load(id);
}

export function updateQuestionState(id: string, update: (state: QuestionState) => QuestionState) {
  const prev = load(id);
  const next = update(prev);
  if (next === prev) return;
  states.set(id, next);
  try {
    sessionStorage.setItem(PREFIX + id, JSON.stringify(next));
  } catch {
    // See load.
  }
  listeners.get(id)?.forEach(fn => fn());
}

/** Forgets a pause once it is resolved. */
export function clearQuestionState(id: string) {
  states.delete(id);
  try {
    sessionStorage.removeItem(PREFIX + id);
  } catch {
    // See load.
  }
  listeners.get(id)?.forEach(fn => fn());
}

function subscribe(id: string, fn: () => void) {
  let set = listeners.get(id);
  if (!set) listeners.set(id, set = new Set());
  set.add(fn);
  return () => {
    set.delete(fn);
    if (!set.size) listeners.delete(id);
  };
}

/** The state of the pause `id`; the empty state without one. */
export function useQuestionState(id: string | undefined): QuestionState {
  const sub = useCallback((fn: () => void) => (id ? subscribe(id, fn) : () => {}), [id]);
  const read = useCallback(() => (id ? load(id) : EMPTY), [id]);
  return useSyncExternalStore(sub, read);
}

/** The active question's own text alone, so that a keystroke re-renders only what shows it. */
export function useQuestionCustomText(id: string | undefined, questionId: string | undefined): string {
  const sub = useCallback((fn: () => void) => (id ? subscribe(id, fn) : () => {}), [id]);
  const read = useCallback(() => (id && questionId ? load(id).answers[questionId]?.custom ?? '' : ''), [id, questionId]);
  return useSyncExternalStore(sub, read);
}

/** Which question is shown alone. */
export function useQuestionIndex(id: string | undefined): number {
  const sub = useCallback((fn: () => void) => (id ? subscribe(id, fn) : () => {}), [id]);
  const read = useCallback(() => (id ? load(id).index : 0), [id]);
  return useSyncExternalStore(sub, read);
}
