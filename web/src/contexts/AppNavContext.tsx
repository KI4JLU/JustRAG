import { createContext, useContext, type ReactNode } from 'react';
import type { TranscriptionTab } from '../routing/navigation';
import type { SearchChatTarget, SearchSourceTarget } from '../hooks/useSearchNavigation';
import type { KbSettingsSection, KnowledgeBase } from '../types';
import type { PublicPageType } from '../routing/legal';

/**
 * Top-level navigation destinations that are reachable from a chrome element
 * rather than from page content — today the overview's action row, from KI-696
 * onwards the shell's sidebar.
 *
 * WHAT BELONGS HERE. Exactly the view jumps (router navigations) that are rendered by the
 * shell's sidebar rather than by a page's body. A sidebar owned by the shell
 * cannot receive a callback threaded through the page's props without the
 * shell becoming a second prop-drilling layer, which is the problem KI-770
 * exists to remove. Logout is deliberately absent: it is already published by
 * `AuthContext` as `logout`, and re-publishing it here would give one action
 * two sources of truth.
 *
 * KI-783 ADDED THE FOURTH AND FIFTH, and they are the same kind of thing
 * rather than an exception to the rule. „Geteilte Knowledge Bases" became a
 * top-level view, so the sidebar now has a second destination AND — because
 * the sidebar is drawn on both views by one `AppChrome` — a way back to the
 * overview. Both are chrome-rendered view jumps, i.e. the criterion
 * above verbatim. The alternative was a prop on `HomeView`, which is precisely
 * the drilling layer KI-770 removed.
 *
 * Deliberately NOT extended to the legal pages (`Footer` keeps its own
 * `onNavigate`).
 */
export interface AppNavContextValue {
  /** „Mein Wissen" — the topics this user owns. */
  onViewMyTopics: () => void;
  /** „Geteiltes Wissen" — private shares plus globally visible topics. */
  onViewSharedTopics: () => void;
  /** „Entdecken" — the catalog of global topics not held yet. */
  onViewDiscover: () => void;
  /** „Übersetzung" — the translation extension; the entry shows only while it is switched on. */
  onViewTranslator: () => void;
  /** Dateien, the user's file store. */
  onViewFiles: () => void;
  /** „Mein Profil" — the settings window on its Profil tab. */
  onViewProfile: () => void;
  /** One of the public pages (legal pages, changelog), from the user menu's "Hilfe" submenu; opens a new tab. */
  onViewLegal: (page: PublicPageType) => void;
  /*
   * KI-837: THE HEADER SEARCH'S DESTINATIONS. Same criterion as every row
   * above — a jump rendered by the chrome, not by page content — except that
   * these land inside a topic. The sequencing (topic first, then the thing
   * inside it) lives in `useSearchNavigation`; see there for the ordering
   * trap it exists to avoid.
   */
  /** Open a topic hit. */
  onOpenTopic: (kbId: string) => void;
  /** Open a source hit: its topic, then the source's preview. */
  onOpenSource: (source: SearchSourceTarget) => void;
  /** Open a chat or message hit: its topic, then that chat. */
  onOpenChat: (chat: SearchChatTarget) => void;
  /**
   * Open a topic with its „Thema-Einstellungen" on `section` — „Teilen" on the
   * topic cards opens Mitglieder. The caller gates the entry point with
   * canOpenKbTopicSettings; the topic view applies the same gate again.
   */
  onOpenTopicSettings: (kb: KnowledgeBase, section: KbSettingsSection) => void;
  /**
   * The same for a topic known only by id (a notification): settles once the
   * topic is open and its settings are on `section`. Optional: shells without
   * notifications omit it.
   */
  onOpenTopicSettingsById?: (kbId: string, section: KbSettingsSection) => Promise<void>;
  /**
   * Open a topic's RAG configuration (the full-page KbSettingsPanel, no URL of
   * its own), from „RAG-Settings" in the row menu of the admin dialog's
   * KB-Übersicht — its one entry point, for system admins.
   */
  onOpenRagSettings: (kb: { id: string; name: string }) => void;
  /**
   * A topic's settings were edited outside its own view (the admin console's
   * Globale Themen): the KB lists, the open topic and its start page re-read.
   */
  onTopicSettingsEdited?: (kbId: string) => void;
  /** „Benachrichtigungen" — the page behind the sidebar's bell. Optional: shells without the bell omit it. */
  onViewNotifications?: () => void;
  /** „Transkription" — audio files to text; the entry shows only while the extension is switched on. */
  onViewTranscription?: () => void;
  /**
   * One completed transcription, in one of its views (the preview when left out). `replace` swaps the
   * history entry (a page that stands in for another, so „back" does not lead into it again).
   */
  onOpenTranscriptionResult?: (transcriptId: string, tab?: TranscriptionTab, opts?: { replace?: boolean }) => void;
  /** „Export" before there is a transcript: the export on an example (`/transcription/export`). */
  onViewTranscriptionExport?: () => void;
  /** Open a chat by its id alone (a notification's „Chat öffnen"); the chat knows its topic. */
  onOpenChatById?: (chatId: string) => void;
}

const AppNavContext = createContext<AppNavContextValue | null>(null);

export function AppNavProvider({ value, children }: { value: AppNavContextValue; children: ReactNode }) {
  return <AppNavContext.Provider value={value}>{children}</AppNavContext.Provider>;
}

/** useAppNav for a component that also renders outside the app shell (tests, stories): null there. */
export function useOptionalAppNav(): AppNavContextValue | null {
  return useContext(AppNavContext);
}

export function useAppNav(): AppNavContextValue {
  const ctx = useContext(AppNavContext);
  if (!ctx) throw new Error('useAppNav must be used within AppNavProvider');
  return ctx;
}
