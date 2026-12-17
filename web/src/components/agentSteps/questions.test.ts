import { describe, expect, it } from 'vitest';
import { buildSteps, groupSteps, summarizeSteps, type BuildStepsOptions } from './buildSteps';
import { parseAnswers, parseQuestionTexts } from './questions';
import { ToolStepTracker } from '../../chatTurns/toolSteps';
import { translations } from '../../i18n/translations';
import type { TrajectoryEvent } from '../../types';

const t = (k: string) => translations[k as keyof typeof translations]?.de ?? k;
const call = (questions?: string[], id = 'a'): TrajectoryEvent =>
    ({ stage: 'decision', decision: 'agent_tool_call', reason: 'AskUserQuestion', tool_call_id: id, ...(questions && { questions }) });
const result = (answers?: Record<string, string>, id = 'a'): TrajectoryEvent =>
    ({ stage: 'decision', decision: 'agent_tool_call_result', reason: 'AskUserQuestion', tool_call_id: id, ...(answers && { answers }) });
const row = (events: TrajectoryEvent[], opts?: BuildStepsOptions) => buildSteps(events, undefined, t, opts)[0];

// Oracle: the server's readers (questionTexts, questionAnswers in agentchat_question.go).
describe('question arguments and results', () => {
    it('reads the question texts as the stored step has them', () => {
        expect(parseQuestionTexts('{"questions":[{"question":" Wer? "},{"question":" "},{"header":"x"},{"question":"Wann?"},{"question":"fünfte"}]}')).toEqual(['Wer?', 'Wann?']);
        expect(parseQuestionTexts(JSON.stringify({ questions: [{ question: 'ä'.repeat(501) }] }))).toEqual(['ä'.repeat(500)]);
        for (const raw of ['{}', '{', 'null', '{"questions":"x"}', '{"questions":[]}']) expect(parseQuestionTexts(raw)).toBeUndefined();
    });

    it('reads the answers, none when skipped', () => {
        expect(parseAnswers('{"answers":{"Wer?":"ich"}}')).toEqual({ 'Wer?': 'ich' });
        for (const raw of ['{"result":"skipped"}', '{"answers":{}}', 'x', undefined]) expect(parseAnswers(raw)).toBeUndefined();
    });
});

// Oracle: the steps the server stores for the same events (TestAgentQuestionPausesAndResumes).
it('gives the live steps the stored ones have, over the pause', () => {
    let steps: TrajectoryEvent[] = [];
    const apply = (tracker: ToolStepTracker, event: Record<string, unknown>) => { steps = tracker.receive(event, steps) ?? steps; };
    const paused = new ToolStepTracker();
    apply(paused, { type: 'TOOL_CALL_START', toolCallId: 'a', toolCallName: 'AskUserQuestion' });
    apply(paused, { type: 'TOOL_CALL_ARGS', toolCallId: 'a', delta: '{"questions":[{"question":"Wer?","options":[]}]}' });
    apply(paused, { type: 'TOOL_CALL_END', toolCallId: 'a' });
    apply(paused, { type: 'TOOL_CALL_RESULT', toolCallId: 'a', content: '{"error":"tool \\"AskUserQuestion\\": requires confirmation, please approve or reject"}' });
    expect(steps).toEqual([call(['Wer?'])]);
    apply(new ToolStepTracker(), { type: 'TOOL_CALL_RESULT', toolCallId: 'a', content: '{"answers":{"Wer?":"ich"}}' });
    expect(steps).toEqual([call(['Wer?']), result({ 'Wer?': 'ich' })]);
});

describe('the question row', () => {
    it('shows the answers in the order asked', () => {
        expect(row([call(['Wer?', 'Wann?']), result({ 'Wann?': 'heute', 'Wer?': 'ich' })]))
            .toMatchObject({ status: 'done', title: 'Rückfrage beantwortet', summary: 'ich · heute', lines: ['Wer? ich', 'Wann? heute'] });
    });
    it('names a waiting, a skipped and an unanswered question', () => {
        const waiting = row([call(['Wer?'])], { live: false, waiting: new Set(['a']) });
        expect(waiting).toMatchObject({ status: 'waiting', title: 'Rückfrage wartet auf deine Antwort' });
        expect(waiting.lines).toBeUndefined();
        expect(row([call(['Wer?']), result()])).toMatchObject({ title: 'Rückfrage übersprungen', lines: ['Wer?'] });
        // A read-only view of an open question, or one that expired.
        expect(row([call(['Wer?'])])).toMatchObject({ status: 'stopped', title: 'Rückfrage ohne Antwort', lines: ['Wer?'] });
    });
    it('is never grouped and is no work of the agent', () => {
        const steps = buildSteps([call(['Wer?']), result({ 'Wer?': 'ich' }), call(['Wann?'], 'b'), result({ 'Wann?': 'heute' }, 'b')], undefined, t);
        expect(groupSteps(steps, t)).toHaveLength(2);
        expect(summarizeSteps(steps, t)).toBe('');
    });
});
