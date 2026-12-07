import { useChatHistory } from '../../contexts/ChatHistoryContext';
import { forwardRef, useCallback, useMemo, useState } from 'react';
import { MessageSquare, MessageSquarePlus } from 'lucide-react';
import { GlobalSearch, type SearchDefaultGroup } from './GlobalSearch';
import { setSearchPaletteOpen } from '../../hooks/useSearchPalette';
import { useTheme } from '../../contexts/ThemeContext';
import { useAccountSearchGroup } from '../../hooks/useAccountSearchGroup';
import { useKbCore } from '../../contexts/KbCoreContext';
import { useKbChat } from '../../contexts/KbChatContext';
import { useKbData } from '../../contexts/KbDataContext';
import { useAppNav } from '../../contexts/AppNavContext';
import { chatEntryFromTarget, type SearchChatTarget, type SearchSourceTarget } from '../../hooks/useSearchNavigation';
import { useKbSourceRights } from '../../hooks/useKbSourceRights';

/* ---------------------------------------------------------------------------
 * The topic header's scoped search.
 *
 * THE SAME COMPONENT AS THE SHELL HEADER'S, `GlobalSearch`, with
 * `scopeKbId={currentKb.id}`: every group is limited to this topic, the
 * Topics group is omitted, and a „search all topics" row widens the current
 * query. There is no second search component and no second debounce.
 *
 * WHERE A HIT GOES, and why it differs from the shell header:
 *  - A hit IN THIS TOPIC must not reopen the topic. The header's path
 *    (`AppNavContext.onOpen*` → `useSearchNavigation`) starts with
 *    `handleOpenKbById`, whose `handleSelectKB` calls `handleNewChat` — here
 *    that would throw away the chat on screen for nothing. Saved chat hits
 *    use the chat URL, which rechecks access without starting a new chat.
 *    Source hits preview the file in place.
 *  - A hit in ANOTHER topic (only reachable after widening) navigates like the
 *    header: through `AppNavContext`, topic first.
 *  - A topic hit for THIS topic (widened results can contain it) is a no-op
 *    beyond closing the list: the user is already there.
 *
 * `TopicSearchField` is the part with no context reads, so the geometry
 * story can render it on its own. The app shows it inside `SearchPalette`
 * (`AppChrome.tsx`).
 * ------------------------------------------------------------------------- */

export interface TopicSearchFieldProps {
  agentChatEnabled?: boolean;
  kbId: string;
  kbName: string;
  onOpenTopic: (kbId: string) => void;
  onOpenSource: (source: SearchSourceTarget) => void;
  /** Whether a source hit of THIS topic can be opened (previewSources);
   *  without it the topic's own source hits are not listed. Hits of other
   *  topics (a widened search) open that topic and stay. Default true. */
  canOpenOwnSources?: boolean;
  onOpenChat: (target: SearchChatTarget) => void;
  /** What the empty field offers (see `GlobalSearchProps.defaultGroups`). */
  defaultGroups?: SearchDefaultGroup[];
}

export const TopicSearchField = forwardRef<HTMLInputElement, TopicSearchFieldProps>(
  function TopicSearchField(
    { kbId, kbName, onOpenTopic, onOpenSource, agentChatEnabled, canOpenOwnSources = true, onOpenChat, defaultGroups },
    ref,
  ) {
    const [query, setQuery] = useState('');
    return (
      /* `w-full` on the wrapper: the field fills the slot, which the design
         system sizes (28rem, shrinking to 8rem) and centres on the bar — the
         same recipe as AppChrome's field. */
      <div className="w-full" data-testid="topic-search">
        <GlobalSearch agentChatEnabled={agentChatEnabled}
          // A new topic is a new scope: remount, so no widening or result of
          // the previous topic survives the switch.
          key={kbId}
          ref={ref}
          query={query}
          onQueryChange={setQuery}
          scopeKbId={kbId}
          scopeLabel={kbName}
          defaultGroups={defaultGroups}
          onOpenTopic={(hit) => onOpenTopic(hit.id)}
          onOpenSource={(hit) => onOpenSource({ id: hit.id, name: hit.name, kbId: hit.kbId })}
          canOpenSource={canOpenOwnSources ? undefined : (hit) => hit.kbId !== kbId}
          onOpenChat={(hit) => onOpenChat({
            chatId: hit.id, kbId: hit.kbId, title: hit.title, type: hit.type, timestamp: hit.updatedAt,
          })}
          onOpenMessage={(hit) => onOpenChat({
            chatId: hit.chatId, kbId: hit.kbId, title: hit.chatTitle, type: hit.chatType, timestamp: hit.createdAt,
          })}
          onClose={() => setSearchPaletteOpen(false)}
        />
      </div>
    );
  },
);

export function TopicSearch() {
  const { currentKb } = useKbCore();
  const { chat } = useKbChat();
  const { webTools } = useKbData();
  const appNav = useAppNav();
  const { newChat } = useChatHistory();
  const kbId = currentKb.id;
  const { chats, activeChatId, chatLoadFailed, handleSelectChat, handleNewChat } = chat;
  const { t } = useTheme();
  const accountSearchGroup = useAccountSearchGroup();
  const { handlePreviewSource } = webTools;
  // Opening a hit of this topic is the preview, which loads the file.
  const { previewSources } = useKbSourceRights();

  const openTopic = useCallback((id: string) => {
    if (id !== kbId) appNav.onOpenTopic(id);
  }, [kbId, appNav]);

  const openSource = useCallback((source: SearchSourceTarget) => {
    if (source.kbId !== kbId) {
      appNav.onOpenSource(source);
      return;
    }
    handlePreviewSource(source.id, source.name);
  }, [kbId, appNav, handlePreviewSource]);

  const openChat = useCallback((target: SearchChatTarget) => {
    if (target.type === 'chat' || target.type === 'agent' || target.kbId !== kbId) {
      appNav.onOpenChat(target);
      return;
    }
    // Legacy research sessions in this topic open in place.
    const entry = chats.find((c) => c.id === target.chatId) ?? chatEntryFromTarget(target);
    // Same rule as HistoryPanel.openItem: the chat already on screen is not
    // reloaded (a reload rebuilds the tree under a running answer).
    if (entry.id !== activeChatId || chatLoadFailed) void handleSelectChat(entry);
  }, [kbId, appNav, chats, activeChatId, chatLoadFailed, handleSelectChat]);

  /* The empty field offers a new chat, the topic's three most recent
     conversations — the same entries, opened the same way, as the history
     sidebar (HistoryPanel.openItem: the chat on screen is not reloaded) — and
     the account group, ending with „Abmelden". */
  const defaultGroups = useMemo<SearchDefaultGroup[]>(() => {
    const recent = chats.filter(row => row.type !== 'agent' || row.canSend !== undefined)
      .sort((a, b) => new Date(b.updatedAt).getTime() - new Date(a.updatedAt).getTime())
      .slice(0, 3);
    return [
      {
        heading: t('searchDefaultsChat'),
        items: [{
          id: 'new-chat',
          label: t('newChat'),
          icon: <MessageSquarePlus aria-hidden="true" />,
          onSelect: newChat ?? handleNewChat,
        }],
      },
      {
        heading: t('searchDefaultsRecentChats'),
        items: recent.map((entry) => ({
          id: `chat-${entry.id}`,
          label: entry.title,
          icon: <MessageSquare aria-hidden="true" />,
          onSelect: () => {
            if (entry.type === 'agent') { appNav.onOpenChatById?.(entry.id); return; }
            if (entry.id !== activeChatId || chatLoadFailed) void handleSelectChat(entry);
          },
        })),
      },
      accountSearchGroup,
    ];
  }, [chats, activeChatId, chatLoadFailed, handleSelectChat, handleNewChat, newChat, t, accountSearchGroup, appNav]);

  return (
    <TopicSearchField agentChatEnabled={appNav.agentChatEnabled}
      defaultGroups={defaultGroups}
      kbId={kbId}
      kbName={currentKb.name}
      onOpenTopic={openTopic}
      onOpenSource={openSource}
      canOpenOwnSources={previewSources}
      onOpenChat={openChat}
    />
  );
}
