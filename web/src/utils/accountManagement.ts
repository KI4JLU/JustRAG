/**
 * Who may manage which account in the admin users panel. Mirrors the backend
 * (go-backend/internal/auth/roles.go): `CanManageAccount` and
 * `AssignableRoles`. The server enforces both; the panel only hides what
 * would be refused. Change them together.
 */

/** An admin manages users and api-users; an admin or superadmin account is a superadmin's. */
export function canManageAccount(viewerRole: string, targetRole: string): boolean {
    if (targetRole === 'admin' || targetRole === 'superadmin') return viewerRole === 'superadmin';
    return viewerRole === 'admin' || viewerRole === 'superadmin';
}

/** The roles a caller may give an account. Nobody assigns superadmin. */
export function assignableRoles(viewerRole: string): string[] {
    if (viewerRole === 'superadmin') return ['user', 'api-user', 'admin'];
    if (viewerRole === 'admin') return ['user', 'api-user'];
    return [];
}

/**
 * The setup/reset link handed to the account's owner. The token sits in the
 * fragment, which the browser never sends to the server, so no access log
 * holds it; the page `/setup-password` reads it from there.
 */
export function passwordLinkUrl(token: string, origin = window.location.origin): string {
    return `${origin}/setup-password#token=${encodeURIComponent(token)}`;
}

/** The token of a `#token=…` fragment, or null. */
export function tokenFromHash(hash: string): string | null {
    if (!hash.startsWith('#')) return null;
    const token = new URLSearchParams(hash.slice(1)).get('token');
    return token ? token : null;
}

/** The path of the public password page. */
export const SETUP_PASSWORD_PATH = '/setup-password';

/** The shortest password the backend accepts (localauth: 8 characters to 72 bytes). */
export const MIN_PASSWORD_LENGTH = 8;

/** The longest password the backend accepts, in UTF-8 bytes (bcrypt's limit). */
export const MAX_PASSWORD_BYTES = 72;

/**
 * The translation key of what is wrong with a new password, or null. Counts
 * characters (code points) for the minimum and UTF-8 bytes for the maximum,
 * as the backend does.
 */
export function passwordProblem(password: string): string | null {
    if (Array.from(password).length < MIN_PASSWORD_LENGTH) return 'spTooShort';
    if (new TextEncoder().encode(password).length > MAX_PASSWORD_BYTES) return 'errorPasswordInvalid';
    return null;
}

/**
 * Whether the signed-in user is a seed account whose password the deployment
 * sets. The login answer carries `systemAccount`; a user kept in the browser
 * from before that field existed lacks it, so the seed names decide then —
 * exactly as written and local only, as localauth.IsSystemAccount does.
 */
export function isOwnSystemAccount(user: { username: string; authMethod?: string; systemAccount?: boolean }): boolean {
    if (user.systemAccount !== undefined) return user.systemAccount;
    return user.authMethod === 'local' && (user.username === 'admin' || user.username === 'ilias-lfassistant');
}
