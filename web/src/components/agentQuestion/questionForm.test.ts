import { describe, expect, it } from 'vitest';
import {
  answerTexts, buildContent, trimText, carryIntoDraft, isOptionSelected, parseQuestionForm, questionProgress, resolveAnswer, setCustomAnswer, toggleOption,
  type FormQuestion,
} from './questionForm';

// Oracle: the form the server writes (TestQuestionSchema in agentchat_question_test.go).
const schema = {
  type: 'object', required: ['q1', 'q2'], properties: {
    q1: { type: 'string', title: 'Zeitraum', description: 'Welcher Zeitraum?', oneOf: [
      { const: '2025 (Empfohlen)', title: '2025 (Empfohlen)', description: 'Nur neue' },
      { const: 'Alle', title: 'Alle', preview: '1607 bis heute' }] },
    q2: { type: 'array', description: 'Welche Themen?', minItems: 1, uniqueItems: true, items: { anyOf: [
      { const: 'Physik', title: 'Physik' }, { const: 'Chemie', title: 'Chemie' }] } },
  },
};
const [period, topics] = parseQuestionForm(schema) as FormQuestion[];

describe('the question form', () => {
  it('reads the questions in the order asked', () => {
    expect(period).toEqual({ id: 'q1', header: 'Zeitraum', question: 'Welcher Zeitraum?', multiSelect: false,
      options: [{ label: '2025 (Empfohlen)', description: 'Nur neue' }, { label: 'Alle', preview: '1607 bis heute' }] });
    expect(topics).toMatchObject({ id: 'q2', header: '', multiSelect: true, options: [{ label: 'Physik' }, { label: 'Chemie' }] });
  });

  it('refuses what the server does not write', () => {
    for (const bad of [undefined, null, 'x', {}, { properties: {}, required: [] }, { properties: { q1: {} }, required: ['q1'] },
      { properties: { q1: { type: 'string', description: 'x', oneOf: [{ title: 'no const' }] } }, required: ['q1'] }]) {
      expect(parseQuestionForm(bad)).toBeUndefined();
    }
  });
});

// Oracle: t3code's pendingUserInput.ts — typed text replaces the options.
describe('answers', () => {
  it('a single choice takes one option, a click replaces it and drops typed text', () => {
    let draft = setCustomAnswer(period, undefined, 'seit 1607');
    expect(resolveAnswer(period, draft)).toBe('seit 1607');
    draft = toggleOption(period, draft, 'Alle');
    expect(draft).toEqual({ custom: '', selected: ['Alle'] });
    draft = toggleOption(period, draft, '2025 (Empfohlen)');
    expect(resolveAnswer(period, draft)).toBe('2025 (Empfohlen)');
    expect(toggleOption(period, draft, 'unknown')).toBe(draft);
  });

  it('a multiple choice toggles and needs one', () => {
    let draft = toggleOption(topics, undefined, 'Chemie');
    draft = toggleOption(topics, draft, 'Physik');
    expect(resolveAnswer(topics, draft)).toEqual(['Chemie', 'Physik']);
    draft = toggleOption(topics, toggleOption(topics, draft, 'Chemie'), 'Physik');
    expect(resolveAnswer(topics, draft)).toBeNull();
  });

  it('typed text hides the options and keeps them for when it is cleared', () => {
    let draft = toggleOption(topics, undefined, 'Physik');
    draft = setCustomAnswer(topics, draft, '');
    expect(isOptionSelected(topics, draft, 'Physik')).toBe(true);
    draft = setCustomAnswer(topics, draft, 'Biologie');
    expect(isOptionSelected(topics, draft, 'Physik')).toBe(false);
    expect(resolveAnswer(topics, draft)).toBe('Biologie');
    expect(resolveAnswer(topics, setCustomAnswer(topics, undefined, '  '))).toBeNull();
    expect(resolveAnswer(topics, setCustomAnswer(topics, undefined, 'ä'.repeat(1001)))).toBeNull();
  });

  it('the content answers every question; the model reads labels in the order offered', () => {
    const drafts = { q1: { selected: ['Alle'] }, q2: { selected: ['Chemie', 'Physik'] } };
    expect(buildContent([period, topics], { q1: drafts.q1 })).toBeNull();
    const content = buildContent([period, topics], drafts)!;
    expect(content).toEqual({ q1: 'Alle', q2: ['Chemie', 'Physik'] });
    expect(answerTexts([period, topics], content)).toEqual({ 'Welcher Zeitraum?': 'Alle', 'Welche Themen?': 'Physik, Chemie' });
  });

  it('progress moves on only past an answered question', () => {
    const p = questionProgress([period, topics], { q1: { selected: ['Alle'] } }, 0);
    expect(p).toMatchObject({ index: 0, isLast: false, canAdvance: true, isComplete: false });
    expect(questionProgress([period, topics], {}, 5)).toMatchObject({ index: 1, isLast: true, canAdvance: false });
  });

  it('trims like Go and in linear time', () => {
    expect(trimText('\u00a0 a b\u2003\n')).toBe('a b');
    const spaces = `a${' '.repeat(200_000)}b`;
    const start = performance.now();
    expect(trimText(spaces)).toBe(spaces);
    expect(performance.now() - start).toBeLessThan(50);
  });

  it('set-aside text goes to the end of the chat draft', () => {
    expect(carryIntoDraft('', ' eigene ')).toBe('eigene');
    expect(carryIntoDraft('Mein Entwurf\n', 'eigene')).toBe('Mein Entwurf\n\neigene');
    expect(carryIntoDraft('Mein Entwurf', ' ')).toBe('Mein Entwurf');
  });
});
