/** The login switch and the MCP page save independently of the bulk settings forms. */
export const OWN_WRITER_KEYS: readonly string[] = [
    'local_auth_enabled', 'mcp_servers', 'chat_use_mcp_tools', 'chat_code_exec_enabled',
];

/** The configs a bulk save sends: everything but the keys with their own writer. */
export function bulkSiteConfigPayload(configs: Record<string, string>): Record<string, string> {
    return Object.fromEntries(Object.entries(configs).filter(([key]) => !OWN_WRITER_KEYS.includes(key)));
}
