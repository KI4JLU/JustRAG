import { useCallback, useRef } from 'react';
import type { ChatEntry, KbSettingsSection, KnowledgeBase, SearchChatType } from '../types';
import { openTopicSettings } from './useTopicSettings';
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
  /**
   * `useKnowledgeBases.handleOpenKbById` — resolves to the opened KB, or null.
   * With `isCurrent` it drops a late response (no select, no navigation).
   */
  openKbById: (id: string, isCurrent?: () => boolean) => Promise<KnowledgeBase | null>;
  /** The router's current location, read at call time — what the user last chose. */
  currentLocation: () => string;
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

export function useSearchNavigation({ openKbById, previewSource, openChatRoute, currentLocation }: UseSearchNavigationParams) {
  // A hit opens its topic over the network, so the user can choose something
  // else meanwhile (a sidebar chat, another hit, back). The last choice wins:
  // a pick is current while no newer hit was taken and the URL is where it was
  // when the user clicked.
  const latestPick = useRef(0);
  const startPick = useCallback(() => {
    const pick = ++latestPick.current;
    const location = currentLocation();
    return () => latestPick.current === pick && currentLocation() === location;
  }, [currentLocation]);

  const openTopic = useCallback((kbId: string) => {
    void openKbById(kbId, startPick());
  }, [openKbById, startPick]);

  const openSource = useCallback(async (source: SearchSourceTarget) => {
    const isCurrent = startPick();
    const kb = await openKbById(source.kbId, isCurrent);
    if (!kb) return;
    // The preview loads the file: without previewSources the hit only opens
    // its topic. (The fallback ladder of kbSourceRights needs no role here —
    // without capabilities the preview is open to everyone.)
    if (!kbSourceRights(kb).previewSources) return;
    previewSource(source.id, source.name);
  }, [openKbById, previewSource, startPick]);

  const openChat = useCallback((target: SearchChatTarget) => {
    latestPick.current++;
    openChatRoute(chatEntryFromTarget(target), true);
  }, [openChatRoute]);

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
