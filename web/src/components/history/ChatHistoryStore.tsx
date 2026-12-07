import { useCallback, useEffect, useImperativeHandle, useMemo, useRef, type ReactNode, type Ref } from 'react';
import type { ChatEntry, ChatListEntry, KnowledgeBase } from '../../types';
import { ChatHistoryProvider, type ChatHistoryContextValue } from '../../contexts/ChatHistoryContext';
import { useHistoryFilters } from '../../hooks/useHistoryFilters';
import type { ChatRenameOutcome } from '../../hooks/useChat';
import { useAllChats } from '../../hooks/useAllChats';
import { useTheme } from '../../contexts/ThemeContext';
import { useModalContext } from '../../contexts/ModalContext';
import { useToast } from '../../contexts/ToastContext';

/** What the app shell knows and the history needs: the open topic, and the chat actions that live with it. */
export type ChatHistoryHost = Pick<
  ChatHistoryContextValue,
  'activeChatId' | 'openTopicId' | 'openTopicPending' | 'sectionOf' | 'openChat' | 'newChat' | 'newTopic'
> & {
  renameChat: (id: string, currentTitle: string, onPending: (title: string) => void) => Promise<ChatRenameOutcome>;
  deleteChats: (ids: string[], onPending: (ids: string[]) => void) => Promise<string[] | null>;
};

export type ChatHistoryWrites = { insertChat: (row: ChatListEntry) => void; removeTopicChats: (kbId: string) => void };

interface ChatHistoryStoreProps {
  ref?: Ref<ChatHistoryWrites>;
  agent?: { id: string; name: string } | null;
  topics?: ReadonlyMap<string, KnowledgeBase>;
  host: ChatHistoryHost;
  /** The open topic's last server response, independent of optimistic edits. */
  liveChats: ChatEntry[];
  topicRevision: number;
  currentKb: KnowledgeBase | null;
  subscribedKey: string;
  children: ReactNode;
}

/**
 * Holds the sidebar history's own state — the chats of all topics, what the
 * user keeps at hand, their sections — and provides it.
 *
 * Its own component below the app shell, so that pinning, filing, sorting or
 * naming renders this provider and the history, and nothing else: the page
 * under it is `children`, which the shell made and which does not change.
 *
 * The actions it hands out keep their identity for good (they read the
 * shell's latest functions when called), so a row that takes them stays
 * memoised across every render of the shell.
 */
export function ChatHistoryStore({ ref, agent, topics, host, liveChats, topicRevision, currentKb, subscribedKey, children }: ChatHistoryStoreProps) {
  const { t } = useTheme();
  const toast = useToast();
  const { showConfirm } = useModalContext();

  const onPinError = useCallback((pinned: boolean) => {
    toast.error(t(pinned ? 'pinChatError' : 'unpinChatError'));
  }, [toast, t]);
  const onSectionError = useCallback((action: 'create' | 'rename' | 'delete') => {
    toast.error(t(action === 'create' ? 'sectionCreateError' : action === 'rename' ? 'sectionRenameError' : 'sectionDeleteError'));
  }, [toast, t]);
  const onPinOrderError = useCallback(() => { toast.error(t('pinOrderError')); }, [toast, t]);
  const { filters, set: setFilter, reset: resetFilters } = useHistoryFilters();
  const store = useAllChats({
    agent, topics, filters, openTopicId: host.openTopicId, sectionOf: host.sectionOf,
    liveChats, topicRevision, onPinError, onPinOrderError, onSectionError, currentKb, subscribedKey,
  });

  useImperativeHandle(ref, () => ({ insertChat: store.insertChat, removeTopicChats: store.removeTopicChats }), [store.insertChat, store.removeTopicChats]);

  // The latest of everything the actions call, read when an action runs.
  const latest = useRef({ host, store, t, showConfirm });
  useEffect(() => {
    latest.current = { host, store, t, showConfirm };
  });

  const actions = useMemo(() => {
    const now = () => latest.current;
    return {
      retry: () => {
        const { store } = now();
        if (store.status === 'more-error') store.loadMore();
        else void store.refresh();
      },
      openChat: (chat) => now().host.openChat(chat),
      deleteChats: async (ids) => {
        const deleted = await now().host.deleteChats(ids, now().store.pendingDelete);
        if (deleted === null) return false;
        now().store.finishDelete(ids, deleted);
        return true;
      },
      removeTopicChats: (kbId) => now().store.removeTopicChats(kbId),
      renameChat: async (id, title) => {
        const result = await now().host.renameChat(id, title, next => now().store.pendingTitle(id, next));
        if (result.status !== 'cancelled') now().store.finishRename(id, result.status === 'renamed' ? result.title : null);
      },
      pinChat: (id, pinned, sectionId = null) => { void now().store.setPinned(id, pinned, sectionId); },
      reorderPinned: (ids, sectionId) => { void now().store.setPinnedOrder(ids, sectionId); },
      fileChat: (id, sectionId, ids) => { void now().store.fileAt(id, sectionId, ids); },
      createSection: () => now().store.createSection(now().t('sectionNew')),
      renameSection: (section, name) => { void now().store.renameSection(section.id, name); },
      reorderSections: (ids) => { void now().store.setSectionOrder(ids); },
      deleteSection: (section) => {
        const { t: translate, showConfirm: confirm } = now();
        void confirm(translate('sectionDeleteConfirm').replace('{name}', section.name), undefined, { tone: 'destructive', confirmLabel: translate('delete') })
          .then((ok) => { if (ok) void now().store.deleteSection(section.id); });
      },
    } satisfies Partial<ChatHistoryContextValue>;
  }, []);

  const { activeChatId, openTopicId, openTopicPending, sectionOf, newChat, newTopic } = host;
  const value = useMemo<ChatHistoryContextValue>(() => ({
    ...actions,
    filters, setFilter, resetFilters, status: store.status, hasMore: store.hasMore, loadMore: store.loadMore,
    chats: store.chats,
    sections: store.sections,
    activeChatId, openTopicId, openTopicPending, sectionOf, newChat, newTopic,
  }), [actions, filters, setFilter, resetFilters, store.status, store.hasMore, store.loadMore, store.chats, store.sections, activeChatId, openTopicId, openTopicPending, sectionOf, newChat, newTopic]);

  return <ChatHistoryProvider value={value}>{children}</ChatHistoryProvider>;
}
