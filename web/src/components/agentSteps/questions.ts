import type { SurfaceAction } from '../../chatTurns/agent';
import type { Step, StepStatus } from './buildSteps';

/** The tool the agent asks the user with (Claude's AskUserQuestion). */
export const ASK_TOOL = 'AskUserQuestion';

// The server's bounds (agentchat_question.go).
const MAX_QUESTIONS = 4;
const MAX_QUESTION_RUNES = 500;

/** Trimmed as Go's strings.TrimSpace does (Unicode White_Space). */
const trimText = (text: string) => text.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '');

/** The question texts of a call's arguments, as the stored step has them (questionTexts on the server). */
export function parseQuestionTexts(raw: string): string[] | undefined {
    let args: unknown;
    try { args = JSON.parse(raw); } catch { return undefined; }
    const list = (args as { questions?: unknown } | null)?.questions;
    if (!Array.isArray(list)) return undefined;
    const texts = list.slice(0, MAX_QUESTIONS).flatMap(item => {
        const question = (item as { question?: unknown } | null)?.question;
        const text = typeof question === 'string' ? trimText(question) : '';
        return text ? [Array.from(text).slice(0, MAX_QUESTION_RUNES).join('')] : [];
    });
    return texts.length ? texts : undefined;
}

/**
 * The answers an answered card sends, by question, as the server will store
 * them (checkAnswers in agentchat_question.go); undefined when it was skipped.
 */
export function sentAnswers(questions: string[], { action }: SurfaceAction): Record<string, string> | undefined {
    if (action.name !== 'answer') return undefined;
    const list = Array.isArray(action.context.answers) ? action.context.answers as { selected?: string[]; other?: string }[] : [];
    return Object.fromEntries(questions.map((question, i) =>
        [question, [...(list[i]?.selected ?? []), trimText(list[i]?.other ?? '')].filter(Boolean).join(', ')]));
}

/** The answers in a call's result, undefined when the user skipped. */
export function parseAnswers(content: unknown): Record<string, string> | undefined {
    if (typeof content !== 'string') return undefined;
    try {
        const answers = (JSON.parse(content) as { answers?: unknown } | null)?.answers;
        if (!answers || typeof answers !== 'object') return undefined;
        const texts = Object.entries(answers).filter((entry): entry is [string, string] => typeof entry[1] === 'string');
        return texts.length ? Object.fromEntries(texts) : undefined;
    } catch {
        return undefined;
    }
}

/**
 * A question's row for its status: the answers in the line, each with its
 * question in the detail. While it waits the request card shows the questions;
 * one nobody answered (read-only, expired) lists them.
 */
export function askRow(t: (key: string) => string, step: Step, status: StepStatus): Partial<Step> {
    const questions = step.questions ?? [];
    const { answers } = step;
    if (status === 'waiting') return { title: t('stepAskWaiting') };
    if (status === 'stopped') return { title: t('stepAskUnanswered'), lines: questions };
    if (status !== 'done') return {};
    if (!answers) return { title: t('stepAskSkipped'), lines: questions };
    // In the order asked: the stored answers have none of their own.
    const order = [...questions.filter(q => q in answers), ...Object.keys(answers).filter(q => !questions.includes(q)).sort()];
    return { summary: order.map(q => answers[q]).join(' · '), lines: order.map(q => `${q} ${answers[q]}`) };
}
