/*
 * An AskUserQuestion pause as the server sends it: an elicitation form
 * (`metadata.requestedSchema`, docs/api-contracts/agent-chat.md § Questions to
 * the user), and the answer logic of t3code's pending user input
 * (packages/client-runtime/src/state/pendingUserInput.ts, apps/web/src/pendingUserInput.ts):
 * a typed answer replaces the chosen options, a single choice takes one
 * option, a multiple choice at least one.
 */

export interface QuestionOption {
  label: string;
  description?: string;
  preview?: string;
}

export interface FormQuestion {
  /** The form property: q1 … qN. */
  id: string;
  header: string;
  question: string;
  multiSelect: boolean;
  options: QuestionOption[];
}

export interface QuestionDraft {
  selected?: readonly string[];
  custom?: string;
}

export type QuestionAnswer = string | readonly string[];

/** The server's bound on the user's own answer (maxOtherAnswerRunes). */
export const MAX_CUSTOM_ANSWER_CHARS = 1000;

const text = (value: unknown) => (typeof value === 'string' ? value : '');

/** The questions of a form, in the order asked; undefined when it is not one the server writes. */
export function parseQuestionForm(schema: unknown): FormQuestion[] | undefined {
  if (!schema || typeof schema !== 'object') return undefined;
  const { properties, required } = schema as { properties?: unknown; required?: unknown };
  if (!properties || typeof properties !== 'object' || !Array.isArray(required) || !required.length) return undefined;
  const questions: FormQuestion[] = [];
  for (const id of required) {
    const property = typeof id === 'string' ? (properties as Record<string, unknown>)[id] : undefined;
    if (!property || typeof property !== 'object') return undefined;
    const p = property as { type?: unknown; title?: unknown; description?: unknown; oneOf?: unknown; items?: unknown };
    const multiSelect = p.type === 'array';
    const list = multiSelect ? (p.items as { anyOf?: unknown } | undefined)?.anyOf : p.oneOf;
    if (!Array.isArray(list) || !list.length || !text(p.description)) return undefined;
    const options = list.map((item): QuestionOption | undefined => {
      const o = item as { const?: unknown; title?: unknown; description?: unknown; preview?: unknown } | null;
      const label = text(o?.const);
      if (!label) return undefined;
      return { label: text(o?.title) || label, ...(text(o?.description) && { description: text(o?.description) }),
        ...(text(o?.preview) && { preview: text(o?.preview) }) };
    });
    if (options.some(o => !o)) return undefined;
    questions.push({ id: id as string, header: text(p.title), question: text(p.description), multiSelect, options: options as QuestionOption[] });
  }
  return questions;
}

const WHITE_SPACE = /^\p{White_Space}$/u;

/** Trimmed as Go's strings.TrimSpace does (Unicode White_Space); linear, so a pasted run of spaces costs nothing. */
export function trimText(value: string) {
  let start = 0;
  let end = value.length;
  while (start < end && WHITE_SPACE.test(value[start])) start++;
  while (end > start && WHITE_SPACE.test(value[end - 1])) end--;
  return value.slice(start, end);
}

/** The draft's selections that name an offered option, deduplicated, in selection order. */
function selectedOptions(question: FormQuestion, draft: QuestionDraft | undefined): string[] {
  const offered = new Set(question.options.map(o => o.label));
  return [...new Set((draft?.selected ?? []).filter(label => offered.has(label)))];
}

/** The answer to send for one question, or null while it has none. */
export function resolveAnswer(question: FormQuestion, draft: QuestionDraft | undefined): QuestionAnswer | null {
  const custom = trimText(draft?.custom ?? '');
  if (custom) return [...custom].length > MAX_CUSTOM_ANSWER_CHARS ? null : custom;
  const selected = selectedOptions(question, draft);
  if (question.multiSelect) return selected.length ? selected : null;
  return selected[0] ?? null;
}

/** Whether the option shows as chosen: typed text replaces the options. */
export function isOptionSelected(question: FormQuestion, draft: QuestionDraft | undefined, label: string) {
  return !trimText(draft?.custom ?? '') && selectedOptions(question, draft).includes(label);
}

/** The draft with the option toggled (multiple choice) or chosen (single); typed text goes. */
export function toggleOption(question: FormQuestion, draft: QuestionDraft | undefined, label: string): QuestionDraft {
  if (!question.options.some(o => o.label === label)) return draft ?? {};
  if (!question.multiSelect) return { custom: '', selected: [label] };
  const selected = selectedOptions(question, draft);
  const next = selected.includes(label) ? selected.filter(v => v !== label) : [...selected, label];
  return { custom: '', ...(next.length && { selected: next }) };
}

/** The draft with the user's own text; a non-blank text drops the chosen options. */
export function setCustomAnswer(question: FormQuestion, draft: QuestionDraft | undefined, custom: string): QuestionDraft {
  const selected = trimText(custom) ? [] : selectedOptions(question, draft);
  return { custom, ...(selected.length && { selected }) };
}

/** The form's content to accept with, or null while a question still needs an answer. */
export function buildContent(questions: readonly FormQuestion[], drafts: Readonly<Record<string, QuestionDraft>>) {
  const content: Record<string, QuestionAnswer> = {};
  for (const question of questions) {
    const answer = resolveAnswer(question, drafts[question.id]);
    if (answer === null) return null;
    content[question.id] = answer;
  }
  return content;
}

export interface QuestionProgress {
  index: number;
  active: FormQuestion | undefined;
  draft: QuestionDraft | undefined;
  custom: string;
  isLast: boolean;
  canAdvance: boolean;
  isComplete: boolean;
}

export function questionProgress(questions: readonly FormQuestion[], drafts: Readonly<Record<string, QuestionDraft>>, index: number): QuestionProgress {
  const at = questions.length ? Math.max(0, Math.min(index, questions.length - 1)) : 0;
  const active = questions[at];
  const draft = active ? drafts[active.id] : undefined;
  return {
    index: at, active, draft, custom: draft?.custom ?? '',
    isLast: at >= questions.length - 1,
    canAdvance: !!active && resolveAnswer(active, draft) !== null,
    isComplete: buildContent(questions, drafts) !== null,
  };
}

/** The answers the model reads for accepted content, by question text (checkAnswers on the server). */
export function answerTexts(questions: readonly FormQuestion[], content: Readonly<Record<string, QuestionAnswer>>): Record<string, string> {
  return Object.fromEntries(questions.map(question => {
    const answer = content[question.id];
    const value = typeof answer === 'string' ? answer
      : question.options.filter(o => answer?.includes(o.label)).map(o => o.label).join(', ');
    return [question.question, value];
  }));
}

const DISPLACED_SEPARATOR = '\n\n';

/** The chat draft with the set-aside answer text at its end (t3code: carryDisplacedCustomAnswerIntoPrompt). */
export function carryIntoDraft(draft: string, displaced: string) {
  const textToCarry = trimText(displaced);
  if (!textToCarry) return draft;
  if (!trimText(draft)) return textToCarry;
  return `${draft.trimEnd()}${DISPLACED_SEPARATOR}${textToCarry}`;
}

/** The element that names the active question for the answer field (aria-describedby) and announces each new one. */
export const questionAnnouncementId = (pauseId: string) => `agent-question-${encodeURIComponent(pauseId)}`;
