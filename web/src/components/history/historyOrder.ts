import type { ChatListEntry, ChatSection } from '../../types';
import { chatHistoryItem, type HistoryItem } from './historyItems';
import { filterHistory, groupHistory, isKeptChat, type HistoryFilterContext, type HistoryFilters } from './historyFilters';

/** The fold key of the built-in „Angepinnt"; a section of the user's own folds under its id. */
const PINNED_KEY = 'pinned';

/** A section of kept chats above „Verlauf": the built-in „Angepinnt" or one of the user's own. */
export interface KeptSection {
    /** Fold key and React key. */
    key: string;
    /** Null for „Angepinnt". */
    sectionId: string | null;
    label: string;
    /** The user's section; absent for „Angepinnt". */
    custom?: ChatSection;
    items: HistoryItem[];
}

const pinnedAt = (item: HistoryItem) => (item.source as ChatListEntry).pinnedAt;
/** Kept: pinned, or filed in one of the user's sections. */
export const isKept = (item: HistoryItem) => isKeptChat(item.source as ChatListEntry);
const pinTime = (item: HistoryItem) => new Date(pinnedAt(item) ?? 0).getTime();
const pinPosition = (item: HistoryItem) => (item.source as ChatListEntry).pinPosition ?? null;
const sectionIdOf = (item: HistoryItem) => (item.source as ChatListEntry).sectionId ?? null;
/** A kept section's order: chats without a place first, newest first, then the user's order. */
function byPinOrder(a: HistoryItem, b: HistoryItem): number {
    const [pa, pb] = [pinPosition(a), pinPosition(b)];
    if (pa === null && pb === null) return pinTime(b) - pinTime(a);
    if (pa === null) return -1;
    if (pb === null) return 1;
    return pa - pb;
}

/**
 * Kept chats stand above „Verlauf", each in its section: the built-in
 * „Angepinnt" (shown while it holds a chat) and the user's own (always
 * shown, so an empty one can be filled). Inside a section the order is the
 * user's — dragged, or moved from a row's menu — and a chat added since
 * comes first. A chat whose section is not in the list (deleted in another
 * tab) shows in „Angepinnt".
 */
export function buildKeptSections(allItems: HistoryItem[], sections: ChatSection[], pinnedLabel: string): KeptSection[] {
    const known = new Set(sections.map(section => section.id));
    const bySection = new Map<string | null, HistoryItem[]>();
    for (const item of allItems.filter(isKept)) {
        const id = sectionIdOf(item);
        const key = id !== null && known.has(id) ? id : null;
        bySection.set(key, [...(bySection.get(key) ?? []), item]);
    }
    const itemsOf = (id: string | null) => (bySection.get(id) ?? []).sort(byPinOrder);
    const pinned = itemsOf(null);
    return [
        ...(pinned.length > 0 ? [{ key: PINNED_KEY, sectionId: null, label: pinnedLabel, items: pinned }] : []),
        ...sections.map(section => ({
            key: section.id, sectionId: section.id, label: section.name, custom: section, items: itemsOf(section.id),
        })),
    ];
}

/**
 * The sidebar's chats from top to bottom, as the expanded history shows them:
 * the kept sections, then „Verlauf" as the filters let it through and group
 * it. Folding a section only hides it; its chats keep their place.
 */
export function sidebarChatOrder(input: {
    chats: ChatListEntry[];
    sections: ChatSection[];
    filters: HistoryFilters;
    ctx: HistoryFilterContext;
    t: (key: string) => string;
    language?: string;
}): ChatListEntry[] {
    const { chats, sections, filters, ctx, t, language } = input;
    // In the order given: `buildHistoryItems` would re-sort by creation date, after the filters sorted by their key.
    const itemsOf = (list: ChatListEntry[]) => list.map(chatHistoryItem).filter(item => item.kind === 'chat');
    const kept = buildKeptSections(itemsOf(chats), sections, '').flatMap(section => section.items);
    const recent = groupHistory(itemsOf(filterHistory(chats.filter(chat => !isKeptChat(chat)), filters, ctx)), filters, t, language)
        .flatMap(group => group.items);
    return [...kept, ...recent].map(item => item.source as ChatListEntry);
}
