import { useCallback } from 'react';
import type { ChatEntry, KbSettingsSection, KnowledgeBase, SearchChatType } from '../types';
import { openTopicSettings } from './useTopicSettings';
import { kbSourceRights } from '../utils/kbAccess';
import { fetchChat } from './useChatRoute';

export interface SearchChatTarget {
  chatId: string;
  kbId: string;
  title: string;
  type: SearchChatType;
  /** RFC 3339; used only if the chat list does not return the entry. */
  timestamp: string;
}

export interface SearchSourceTarget {
  id: string;
  name: string;
  kbId: string;
}

interface UseSearchNavigationParams {
  /** `useKnowledgeBases.handleOpenKbById` — resolves to the opened KB, or null. */
  openKbById: (id: string) => Promise<KnowledgeBase | null>;
  /** `useWebTools.handlePreviewSource`. */
  previewSource: (id: string, name: string) => void;
  /** Remember the row and navigate directly to the chat. */
  openChatRoute: (entry: ChatEntry, verifyAccess: boolean) => void;
  /** Open a legacy research session after selecting its topic. */
  selectChat: (entry: ChatEntry) => Promise<unknown> | void;
}

/**
 * A `ChatEntry` built from a search hit alone — the fallback when the chat
 * list does not carry the chat. `type` is what `handleSelectChat` routes on;
 * the other fields are unknown here.
 */
export function chatEntryFromTarget(target: SearchChatTarget): ChatEntry {
  return {
    id: target.chatId,
    kbId: target.kbId,
    // Not in the hit; `handleSelectChat` does not read it.
    userId: '',
    title: target.title,
    type: target.type,
    createdAt: target.timestamp,
    updatedAt: target.timestamp,
  };
}

async function fetchChatEntry(chatId: string): Promise<ChatEntry | null> {
  const fetched = await fetchChat(chatId);
  return fetched.kind === 'found' ? fetched.entry : null;
}

export function useSearchNavigation({ openKbById, previewSource, openChatRoute, selectChat }: UseSearchNavigationParams) {
  const openTopic = useCallback((kbId: string) => {
    void openKbById(kbId);
  }, [openKbById]);

  const openSource = useCallback(async (source: SearchSourceTarget) => {
    const kb = await openKbById(source.kbId);
    if (!kb) return;
    // The preview loads the file: without previewSources the hit only opens
    // its topic. (The fallback ladder of kbSourceRights needs no role here —
    // without capabilities the preview is open to everyone.)
    if (!kbSourceRights(kb).previewSources) return;
    previewSource(source.id, source.name);
  }, [openKbById, previewSource]);

  const openChat = useCallback(async (target: SearchChatTarget) => {
    if (target.type === 'chat') {
      openChatRoute(chatEntryFromTarget(target), true);
      return;
    }
    const [opened, listed] = await Promise.all([
      openKbById(target.kbId),
      fetchChatEntry(target.chatId),
    ]);
    if (!opened) return;
    const entry: ChatEntry = listed ?? chatEntryFromTarget(target);
    // Only now: `handleNewChat` ran inside `openKbById`, so this selection is
    // the last write to the chat state rather than the first.
    await selectChat(entry);
  }, [openKbById, openChatRoute, selectChat]);

  /* A topic known only by id, with its settings on `section` (a
   * notification's „Feedback ansehen"). `?topic=` sits on the topic's URL,
   * and opening the topic may first have to fetch it: the settings open only
   * once that navigation has happened, never before (they would land on the
   * old page's URL and be dropped by the topic change). */
  const openTopicSettingsById = useCallback(async (kbId: string, section: KbSettingsSection) => {
    const opened = await openKbById(kbId);
    if (opened) openTopicSettings(section);
  }, [openKbById]);

  return { openTopic, openSource, openChat, openTopicSettingsById };
}
