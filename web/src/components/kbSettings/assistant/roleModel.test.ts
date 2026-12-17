import { describe, expect, it } from 'vitest';
import type { BehaviorCatalog } from './api';
import { activeRuleTexts, rulesFor } from './roleModel';

const catalog = {
    ruleGroups: [{
        id: 'lang', title: 'Sprache', rules: [
            { id: 'mirror', label: '', description: '', text: 'Spiegeln.', defaultOn: true },
            { id: 'formal', label: '', description: '', text: 'Sie.', offText: 'du.', defaultOn: false },
        ],
    }],
} as unknown as BehaviorCatalog;

// Oracle: kbbehavior.Compile (templateRule.sent) — a rule's text while on,
// its offText while switched off, nothing while the set does not name it.
describe('activeRuleTexts', () => {
    it('sends the off text of a rule switched off', () => {
        expect(activeRuleTexts(catalog, { rules: { mirror: true, formal: false }, customRules: [] })).toEqual(['Spiegeln.', 'du.']);
        expect(activeRuleTexts(catalog, { rules: { mirror: false, formal: true }, customRules: [] })).toEqual(['Sie.']);
    });

    it('sends nothing for a rule the set does not name', () => {
        expect(activeRuleTexts(catalog, { rules: {}, customRules: [] })).toEqual([]);
    });
});

// Oracle: kbbehavior.RulesFor — a template answers with its own set from the
// catalog („Vorlagen"), the catalog's defaults without one; an own role with
// its set, else the defaults; the legacy role with none.
describe('rulesFor', () => {
    const own = { rules: { mirror: false }, customRules: [{ id: 'r-1', text: 'Fett.', on: true }] };
    const withRoles = {
        ...catalog,
        roles: [{ id: 'chat', rules: own }, { id: 'old' }],
    } as unknown as BehaviorCatalog;
    const behavior = { version: 1 as const, activeRoleId: 'chat', customRoles: [], roleRules: {} };
    it('takes a template\'s set from the catalog', () => {
        expect(rulesFor(withRoles, behavior, 'chat')).toEqual(own);
    });
    it('falls back to the defaults for a template without one', () => {
        expect(rulesFor(withRoles, behavior, 'old')).toEqual({ rules: { mirror: true, formal: false }, customRules: [] });
    });
    it('gives the legacy role none', () => {
        expect(rulesFor(withRoles, behavior, 'legacy')).toEqual({ rules: {}, customRules: [] });
    });
});
