import { useCallback } from 'react';
import type { ChatEntry, KnowledgeBase, SearchChatType } from '../types';
import { kbSourceRights } from '../utils/kbAccess';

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

export function useSearchNavigation({ openKbById, previewSource, openChatRoute }: UseSearchNavigationParams) {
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

  const openChat = useCallback((target: SearchChatTarget) => {
    openChatRoute(chatEntryFromTarget(target), true);
  }, [openChatRoute]);

  return { openTopic, openSource, openChat };
}
