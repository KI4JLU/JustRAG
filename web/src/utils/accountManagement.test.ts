import { describe, it, expect } from 'vitest';
import { assignableRoles, canManageAccount, isOwnSystemAccount, passwordLinkUrl, passwordProblem } from './accountManagement';

// Oracle: go-backend/internal/auth/roles.go (CanManageAccount, AssignableRoles) and
// internal/localauth.ValidatePassword (8 runes to 72 bytes).
describe('accountManagement', () => {
    it.each([
        ['admin', 'user', true], ['admin', 'api-user', true], ['admin', 'admin', false], ['admin', 'superadmin', false],
        ['superadmin', 'admin', true], ['superadmin', 'superadmin', true], ['user', 'user', false], ['api-user', 'user', false],
    ])('%s manages %s: %s', (viewer, target, want) => {
        expect(canManageAccount(viewer, target)).toBe(want);
    });

    it('lets nobody assign superadmin', () => {
        expect(assignableRoles('superadmin')).toEqual(['user', 'api-user', 'admin']);
        expect(assignableRoles('admin')).toEqual(['user', 'api-user']);
        expect(assignableRoles('user')).toEqual([]);
    });

    it('puts the token in the fragment', () => {
        expect(passwordLinkUrl('a-b_c', 'https://rag.example')).toBe('https://rag.example/setup-password#token=a-b_c');
    });

    it('counts characters for the minimum and bytes for the maximum', () => {
        expect(passwordProblem('1234567')).toBe('spTooShort');
        expect(passwordProblem('12345678')).toBeNull();
        expect(passwordProblem('ääääääää')).toBeNull(); // 8 characters, 16 bytes
        expect(passwordProblem('ä'.repeat(36))).toBeNull(); // 72 bytes
        expect(passwordProblem('ä'.repeat(37))).toBe('errorPasswordInvalid'); // 74 bytes
    });
});

// Oracle: localauth.IsSystemAccount — local and exactly a seed name; the
// server's flag wins whenever the stored user carries it.
describe('isOwnSystemAccount', () => {
    it('trusts the flag when present', () => {
        expect(isOwnSystemAccount({ username: 'admin', authMethod: 'local', systemAccount: false })).toBe(false);
        expect(isOwnSystemAccount({ username: 'alice', authMethod: 'local', systemAccount: true })).toBe(true);
    });
    it('falls back to the seed names for a user stored without the flag', () => {
        expect(isOwnSystemAccount({ username: 'admin', authMethod: 'local' })).toBe(true);
        expect(isOwnSystemAccount({ username: 'ilias-lfassistant', authMethod: 'local' })).toBe(true);
        expect(isOwnSystemAccount({ username: 'Admin', authMethod: 'local' })).toBe(false);
        expect(isOwnSystemAccount({ username: 'admin', authMethod: 'ldap' })).toBe(false);
    });
});
