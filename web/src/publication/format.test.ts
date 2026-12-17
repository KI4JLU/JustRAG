import { describe, expect, it } from 'vitest';
import { withRoles } from './format';
import { translations } from '../i18n/translations';

// Oracle: a text that names KB roles takes their names from the role
// translations, so renaming a role there renames it everywhere.
describe('withRoles', () => {
    it('fills the role names from the role translations', () => {
        const names: Record<string, string> = { kbRoleOwner: 'Leitung', kbRoleAdmin: 'Verwaltung', pubGroupTestingHint: translations.pubGroupTestingHint.de };
        expect(withRoles(k => names[k] ?? k, 'pubGroupTestingHint')).toBe('Es zählen nur Personen ohne die Rolle Leitung oder Verwaltung.');
    });
});
