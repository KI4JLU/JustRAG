import { describe, expect, it } from 'vitest';
import { DEFAULT_SUGGESTIONS } from '../kbSettings/assistant/api';
import type { BehaviorCatalog } from '../kbSettings/assistant/api';
import { rulesIn, startIn, withRules, withStart, type TemplateRules } from './roleTemplatesApi';

const input = (questionsOn: boolean, fixedQuestions: string[]) => ({
    kind: 'input' as const, text: '', send: true, instruction: '',
    suggestions: { ...DEFAULT_SUGGESTIONS, questionsOn, questionMode: 'fixed' as const, fixedQuestions },
});

describe('withStart', () => {
    // Oracle: the untouched input field is no start of its own.
    it('drops the plain input field', () => {
        expect(withStart(null, 'de', startIn(null, 'de'))).toBeNull();
    });

    // Oracle: switching suggestions off keeps the questions, mode and count as a draft.
    it('keeps switched-off questions as a draft', () => {
        const on = withStart(null, 'de', input(true, ['Was?']));
        const off = withStart(on, 'de', input(false, ['Was?']));
        expect(off?.suggestions).toMatchObject({ questionsOn: false, questionMode: 'fixed', fixedQuestions: { de: ['Was?'] } });
        expect(startIn(off, 'de').suggestions).toMatchObject({ questionMode: 'fixed', fixedQuestions: ['Was?'] });
    });
});

// Oracle: kbbehavior.TemplateRules.In — the switches are shared, an own rule's
// text is lang's (an empty English one shows the German); never set = defaults.
describe('rulesIn / withRules', () => {
    const catalog = {
        ruleGroups: [{ id: 'g', title: '', rules: [{ id: 'short', label: '', description: '', text: 'Kurz.', defaultOn: true }] }],
    } as unknown as BehaviorCatalog;
    const stored: TemplateRules = {
        rules: { short: false },
        customRules: [{ id: 'r-1', text: { de: 'Fett.', en: '' }, on: true }, { id: 'r-2', text: { de: 'Zwei.', en: 'Two.' }, on: false }],
    };
    it('reads the rules in lang, the defaults when unset', () => {
        expect(rulesIn(null, 'de', catalog)).toEqual({ rules: { short: true }, customRules: [] });
        expect(rulesIn(stored, 'en', catalog).customRules.map(r => r.text)).toEqual(['Fett.', 'Two.']);
    });
    it('keeps an unchanged rule as stored, its empty English text too', () => {
        const shown = rulesIn(stored, 'en', catalog);
        expect(withRules(stored, 'en', { ...shown, rules: { short: true } }).customRules).toEqual(stored.customRules);
    });
    it('writes lang\'s texts and keeps the other language', () => {
        const next = withRules(stored, 'en', {
            rules: { short: true },
            customRules: [{ id: 'r-2', text: 'Second.', on: true }, { id: 'r-3', text: 'New.', on: true }],
        });
        expect(next).toEqual({
            rules: { short: true },
            customRules: [
                { id: 'r-2', on: true, text: { de: 'Zwei.', en: 'Second.' } },
                { id: 'r-3', on: true, text: { de: '', en: 'New.' } },
            ],
        });
    });
});
