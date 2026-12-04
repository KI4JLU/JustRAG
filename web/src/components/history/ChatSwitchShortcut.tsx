import { useCallback, useEffect, useRef, useState, type RefObject } from 'react';
import { useTheme } from '../../contexts/ThemeContext';
import { useChatHistory } from '../../contexts/ChatHistoryContext';
import { readHistoryFilters } from '../../hooks/useHistoryFilters';
import { sidebarChatOrder } from './historyOrder';
import { dialogOpen, useChatSwitchShortcut, type ChatSwitchDirection } from './chatSwitchKeys';

interface ChatSwitchShortcutProps {
    /** The composer: the key works in it, and focus goes back to it after a switch. */
    composer: RefObject<HTMLTextAreaElement | null>;
    /** No switch now: an answer is streaming (its remaining events would land in the chat switched to), or the chat to move from is still loading. */
    busy: boolean;
    /** Changes whenever a chat's messages were put on screen, or its load failed. */
    transcriptKey: number;
    /** The active chat's load failed. */
    loadFailed: boolean;
}

/**
 * Alt/Option+↑/↓: the key handler for the sidebar history and its
 * screen-reader announcement. Mounted by the app beside the shell, not in
 * the history panel: below `lg` the shell mounts only the visible pane, and
 * the topic's own view goes while a chat of another topic loads.
 *
 * The order is the sidebar's, across topics: the kept sections, then
 * „Verlauf" as filtered and grouped (historyOrder.ts). The chat opens the way
 * a click on its row opens it (`openChat`).
 */
export function ChatSwitchShortcut({ composer, busy, transcriptKey, loadFailed }: ChatSwitchShortcutProps) {
    const { t, language } = useTheme();
    const { chats, sections, activeChatId, openTopicId, sectionOf, openChat, hasMore, loadMore } = useChatHistory();

    // The filters are the panel's, read when the key is pressed: the panel
    // may not be mounted, and it stores every change.
    const order = useCallback(() => sidebarChatOrder({
        chats, sections, filters: readHistoryFilters(), ctx: { openTopicId, sectionOf }, t, language,
    }), [chats, sections, openTopicId, sectionOf, t, language]);

    // Cleared first, so the same text twice in a row (two chats with one
    // title, the end of the list twice) is announced again. A newer press,
    // or leaving, cancels what is still pending.
    const [announcement, setAnnouncement] = useState('');
    const timers = useRef<ReturnType<typeof setTimeout>[]>([]);
    const later = useCallback((fn: () => void, ms: number) => { timers.current.push(setTimeout(fn, ms)); }, []);
    const cancelPending = useCallback(() => { timers.current.splice(0).forEach(clearTimeout); }, []);
    useEffect(() => cancelPending, [cancelPending]);
    const announce = useCallback((text: string) => {
        setAnnouncement('');
        later(() => setAnnouncement(text), 50);
    }, [later]);

    /* The switch being waited for. It is done when a transcript is on screen
       with its chat active: then focus and announcement follow — not before,
       since a chat of another topic first brings its topic along. The chat
       moved from finishing its own load meanwhile (an earlier press) does not
       end the wait; any other chat becoming active does (a click overtook
       the press), and so does a newer press. A failed load says nothing more
       (the failure has its toast). */
    const pending = useRef<{ id: string; from: string | null; title: string; key: number } | null>(null);
    const latestKey = useRef(transcriptKey);
    useEffect(() => {
        latestKey.current = transcriptKey;
        const wanted = pending.current;
        if (!wanted) return;
        if (activeChatId !== null && activeChatId !== wanted.id && activeChatId !== wanted.from) {
            pending.current = null;
            return;
        }
        if (transcriptKey === wanted.key) return;
        if (activeChatId !== wanted.id) { wanted.key = transcriptKey; return; }
        pending.current = null;
        if (loadFailed) return;
        later(() => { if (!dialogOpen()) composer.current?.focus(); }, 0);
        announce(t('chatSwitchedAnnouncement').replace('{title}', () => wanted.title));
    }, [transcriptKey, activeChatId, loadFailed, composer, announce, later, t]);

    // ↓ at the end of the loaded page while more is on the server: load it,
    // then move on from the chat we stood on ('' = from the top).
    const awaitingMore = useRef<string | null>(null);

    const switchTo = useCallback((id: string) => {
        const chat = chats.find(c => c.id === id);
        if (!chat) return;
        awaitingMore.current = null;
        cancelPending();
        pending.current = { id, from: activeChatId, title: chat.title, key: latestKey.current };
        openChat(chat);
    }, [chats, activeChatId, cancelPending, openChat]);

    const ids = useCallback(() => order().map(chat => chat.id), [order]);

    const atEnd = useCallback((dir: ChatSwitchDirection) => {
        cancelPending();
        if (dir === 'down' && hasMore) {
            awaitingMore.current = activeChatId ?? '';
            loadMore();
            return;
        }
        awaitingMore.current = null;
        announce(t(dir === 'up' ? 'chatSwitchFirst' : 'chatSwitchLast'));
    }, [announce, cancelPending, t, hasMore, loadMore, activeChatId]);

    useEffect(() => {
        const from = awaitingMore.current;
        if (from === null) return;
        const list = ids();
        const next = list[list.indexOf(from) + 1];
        if (next) switchTo(next);
        else if (hasMore) loadMore();
        else {
            awaitingMore.current = null;
            later(() => announce(t('chatSwitchLast')), 0);
        }
    }, [chats, hasMore, ids, switchTo, loadMore, announce, later, t]);
    // On every view: with no chat open (an overview page, a topic's start
    // page) ↓ opens the first chat of the list, like a new chat above it.
    useChatSwitchShortcut(ids, activeChatId, composer, switchTo, atEnd, !busy);

    return <span className="sr-only" role="status">{announcement}</span>;
}
