import { describe, expect, it } from 'vitest';
import type { ChatListEntry } from '../../types';
import { DEFAULT_HISTORY_FILTERS } from './historyFilters';
import { sidebarChatOrder } from './historyOrder';

const chat = (id: string, createdAt: string, updatedAt: string, extra: Partial<ChatListEntry> = {}) =>
    ({ id, kbId: 'kb1', kbName: 'Haushalt', title: id, createdAt, updatedAt, ...extra }) as ChatListEntry;

const order = (chats: ChatListEntry[], filters = DEFAULT_HISTORY_FILTERS) =>
    sidebarChatOrder({
        chats, sections: [], filters, ctx: { openTopicId: 'kb1', sectionOf: () => 'my-topics' },
        t: (key: string) => key,
    }).map(entry => entry.id);

describe('sidebarChatOrder', () => {
    it('follows the sort key, not the creation date: an older chat updated later comes first', () => {
        const older = chat('a', '2026-08-01T00:00:00Z', '2026-08-20T00:00:00Z');
        const newer = chat('b', '2026-08-10T00:00:00Z', '2026-08-11T00:00:00Z');
        expect(order([newer, older])).toEqual(['a', 'b']);
    });

    it('puts kept chats (pinned or filed in a section) above the rest', () => {
        const filed = chat('s', '2026-08-01T00:00:00Z', '2026-08-01T00:00:00Z', { sectionId: 'sec' });
        const pinned = chat('p', '2026-08-02T00:00:00Z', '2026-08-02T00:00:00Z', { pinnedAt: '2026-08-03T00:00:00Z' });
        const plain = chat('c', '2026-08-30T00:00:00Z', '2026-08-30T00:00:00Z');
        const ids = sidebarChatOrder({
            chats: [plain, filed, pinned], sections: [{ id: 'sec', name: 'Sec' }] as never,
            filters: DEFAULT_HISTORY_FILTERS, ctx: { openTopicId: 'kb1', sectionOf: () => 'my-topics' }, t: (k: string) => k,
        }).map(entry => entry.id);
        expect(ids.indexOf('c')).toBe(2);
        expect(ids.slice(0, 2).sort()).toEqual(['p', 's']);
    });
});
