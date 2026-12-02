/**
 * Site-config keys that one control writes on its own, at once (the local-login
 * switch in the login-providers section). A section that saves its whole config
 * snapshot must leave them out: a snapshot loaded before the switch was flipped
 * would write the old value back.
 */
export const OWN_WRITER_KEYS: readonly string[] = ['local_auth_enabled'];

/** The configs a bulk save sends: everything but the keys with their own writer. */
export function bulkSiteConfigPayload(configs: Record<string, string>): Record<string, string> {
    return Object.fromEntries(Object.entries(configs).filter(([key]) => !OWN_WRITER_KEYS.includes(key)));
}
