import { describe, it, expect } from 'vitest';
import { bulkSiteConfigPayload } from './siteConfigPayload';

// Oracle: the local-login switch (LocalLoginSetting) is the only writer of local_auth_enabled;
// a stale snapshot saved by another section must not switch local login back on.
describe('bulkSiteConfigPayload', () => {
    it('leaves the MCP registry and its switches to the tools page', () => {
        expect(bulkSiteConfigPayload({
            mcp_servers: '[]', chat_use_mcp_tools: 'false', chat_code_exec_enabled: 'false', default_top_k: '8',
        })).toEqual({ default_top_k: '8' });
    });

    it('leaves both agent chat switches to the Agenten page', () => {
        expect(bulkSiteConfigPayload({
            agent_chat_enabled: 'false', agent_chat_allow_chat_approval: 'true', agent_plugin_allowed_sources: '[]', default_top_k: '8',
        })).toEqual({ default_top_k: '8' });
    });

    it('drops the local-login switch and keeps the rest', () => {
        expect(bulkSiteConfigPayload({ local_auth_enabled: 'true', system_name: 'RAG', confluence_enabled: 'false' }))
            .toEqual({ system_name: 'RAG', confluence_enabled: 'false' });
    });
});
