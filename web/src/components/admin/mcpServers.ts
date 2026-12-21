export interface McpServerSpec {
    name: string;
    url: string;
    headers?: Record<string, string> | null;
}

export const MCP_HEADER_MASK = '********';

// A staged token belongs only to the server the admin entered it for.
export function serverKey(server: McpServerSpec) {
    return JSON.stringify([server.name, server.url]);
}

export interface McpTool {
    name: string;
    description?: string;
}

export interface McpServerStatus {
    name: string;
    url: string;
    reachable: boolean;
    error?: string;
    tools?: McpTool[];
}

export interface McpStatus {
    builtins: McpTool[] | null;
    servers: McpServerStatus[];
    server_spec: McpServerSpec[];
}

// The registry supplies the list. Known built-ins also have localized descriptions and search terms.
export const MCP_BUILTIN_LABELS: Readonly<Record<string, string>> = {
    kb_search: 'admMcpTool_kb_search',
    keyword_search: 'admMcpTool_keyword_search',
    graph_search: 'admMcpTool_graph_search',
    chunk_read: 'admMcpTool_chunk_read',
    document_outline: 'admMcpTool_document_outline',
    table_query: 'admMcpTool_table_query',
    calculator: 'admMcpTool_calculator',
    count_mentions: 'admMcpTool_count_mentions',
    recent_documents: 'admMcpTool_recent_documents',
    memory_read: 'admMcpTool_memory_read',
    memory_write: 'admMcpTool_memory_write',
    sql_query: 'admMcpTool_sql_query',
    web_search: 'admMcpTool_web_search',
    code_exec: 'chatCodeExecEnabled',
};

export function parseServers(raw: string): { servers: McpServerSpec[]; error?: string } {
    let servers;
    try {
        servers = JSON.parse(raw.trim() || '[]');
    } catch {
        return { servers: [], error: 'admMcpInvalidJson' };
    }
    if (!Array.isArray(servers)) return { servers: [], error: 'admMcpErrNotArray' };
    for (const server of servers) {
        if (!server || typeof server !== 'object') return { servers: [], error: 'admMcpErrEntryObject' };
        if (typeof server.name !== 'string' || !server.name.trim()) return { servers: [], error: 'admMcpErrEntryName' };
        if (typeof server.url !== 'string' || !server.url.trim()) return { servers: [], error: 'admMcpErrEntryUrl' };
        const headers = server.headers;
        if (headers != null && (typeof headers !== 'object' || Array.isArray(headers)
            || Object.values(headers).some(value => typeof value !== 'string'))) {
            return { servers: [], error: 'admMcpErrHeaders' };
        }
    }
    return { servers };
}
