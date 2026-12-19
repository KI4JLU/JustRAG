import { describe, expect, it } from 'vitest';
import { withRoles } from './format';
import { translations } from '../i18n/translations';

// Oracle: a text that names a KB role takes its name from the role
// translations, so renaming the role there renames it everywhere.
describe('withRoles', () => {
    it('fills the role name from the role translations', () => {
        const names: Record<string, string> = { kbRoleAdmin: 'Verwaltung', pubGroupTestingHint: translations.pubGroupTestingHint.de };
        expect(withRoles(k => names[k] ?? k, 'pubGroupTestingHint')).toBe('Es zählen nur Personen ohne die Rolle „Verwaltung“.');
    });
});
