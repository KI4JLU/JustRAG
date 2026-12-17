/** The login switch and the agent and MCP pages save independently of the bulk settings forms. */
export const OWN_WRITER_KEYS: readonly string[] = [
    'agent_chat_enabled', 'agent_chat_allow_chat_approval', 'agent_plugin_allowed_sources',
    'local_auth_enabled', 'mcp_servers', 'chat_use_mcp_tools', 'chat_code_exec_enabled',
];

/** The configs a bulk save sends: everything but the keys with their own writer. */
export function bulkSiteConfigPayload(configs: Record<string, string>): Record<string, string> {
    return Object.fromEntries(Object.entries(configs).filter(([key]) => !OWN_WRITER_KEYS.includes(key)));
}
