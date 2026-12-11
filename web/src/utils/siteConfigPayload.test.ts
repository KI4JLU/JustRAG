import { describe, it, expect } from 'vitest';
import { bulkSiteConfigPayload } from './siteConfigPayload';

// Oracle: the local-login switch (LocalLoginSetting) is the only writer of local_auth_enabled;
// a stale snapshot saved by another section must not switch local login back on.
describe('bulkSiteConfigPayload', () => {
    it('drops the local-login switch and keeps the rest', () => {
        expect(bulkSiteConfigPayload({ local_auth_enabled: 'true', system_name: 'RAG', confluence_enabled: 'false' }))
            .toEqual({ system_name: 'RAG', confluence_enabled: 'false' });
    });
});
