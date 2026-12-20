import { useState, lazy, Suspense, useCallback, useEffect, useMemo, useRef, type ReactNode } from 'react';
import { Loader2 } from 'lucide-react';
import { Alert, AlertDescription, BreadcrumbBack, Button } from '@ki4jlu/design-system';
import type { ChatEntry, KnowledgeBase } from '../types';
import { useTheme } from '../contexts/ThemeContext';
import { useAuth } from '../contexts/AuthContext';
import { ModalProvider } from '../contexts/ModalContext';
import { useToast } from '../contexts/ToastContext';
import type { KbCoreContextValue } from '../contexts/KbCoreContext';
import type { KbChatContextValue } from '../contexts/KbChatContext';
import type { KbDataContextValue } from '../contexts/KbDataContext';
import type { KbLayoutContextValue } from '../contexts/KbLayoutContext';
import { AppNavProvider, type AppNavContextValue } from '../contexts/AppNavContext';
import { KbSearchProvider } from '../contexts/KbSearchContext';
import { ChatHistoryStore, type ChatHistoryHost, type ChatHistoryWrites } from '../components/history/ChatHistoryStore';
import { ChatSwitchShortcut } from '../components/history/ChatSwitchShortcut';
import { topicSection } from '../utils/topicSection';

// Hooks
import { useSidebarResize } from '../hooks/useSidebarResize';
import { useSessionComposerDrafts } from '../hooks/useSessionComposerDrafts';
import { ComposerDraftsProvider } from '../contexts/ComposerDraftsContext';
import { useChat } from '../hooks/useChat';
import { useFileManagement } from '../hooks/useFileManagement';
import { useUploadStorageNotice } from '../hooks/useUploadStorageNotice';
import { UploadStorageNoticeDialog } from '../components/sources/UploadStorageNoticeDialog';
import { useWebTools } from '../hooks/useWebTools';
import { useKbPreviewSync } from '../preview/useKbPreviewSync';
import { useKnowledgeBases } from '../hooks/useKnowledgeBases';
import { useJoinInvite } from '../hooks/useJoinInvite';
import { useJoinGlossary } from '../hooks/useJoinGlossary';
import { useKbSearchState } from '../hooks/useKbSearchState';
import { useSearchNavigation } from '../hooks/useSearchNavigation';
import { useRssFeeds } from '../hooks/useRssFeeds';
import { useConfluenceSources } from '../hooks/useConfluenceSources';
import { useGitRepoSources } from '../hooks/useGitRepoSources';
import { useWebSources } from '../hooks/useWebSources';
import { useViewState } from '../hooks/useViewState';
import { useLocation, useRouter } from '@tanstack/react-router';
import { toShortId } from '../routing/shortId';
import { useAppNavigate, useAppRoute } from '../routing/navigation';
import { PUBLIC_PATHS } from '../routing/legal';
import { useKbSettings } from '../hooks/useKbSettings';
import { useKbLifecycle } from '../hooks/useKbLifecycle';
import { openTopicSettings, useTopicSettings } from '../hooks/useTopicSettings';
import { openSettingsDialog } from '../hooks/settingsDialog';
import { useChatRoute, useChatTopic } from '../hooks/useChatRoute';

// Components
import { MyTopicsView } from '../pages/MyTopicsView';
import { SharedTopicsView } from '../pages/SharedTopicsView';
import { DiscoverView } from '../pages/DiscoverView';
import { TranslatorView } from '../pages/TranslatorView';
import { NotificationsView } from '../pages/NotificationsView';
import { ChatCopyRoute } from '../components/publication/ChatCopyRoute';
import { ChatTurnSession } from '../chatTurns/ChatTurnSession';
import { useChatTurns } from '../chatTurns/context';
import { NotificationsProvider } from '../notifications/NotificationsContext';
import { FilesView } from '../pages/FilesView';
import { VersionDialogs } from '../components/files/VersionDialogs';
import { AppFrame, TopicProviders, type AppChromeView, type TopicFrame } from '../components/shell/AppChrome';
import { ChatLoadingStage, ChatLoadingStatus } from '../components/chat/ChatTranscriptSkeleton';
import { useChatAgent } from '../hooks/useChatAgent';
import { AgentComposerSourcesProvider, type AgentComposerSources } from '../contexts/AgentComposerSourcesContext';
import { AgentChatView } from '../components/chat/AgentChatView';
import { ChatView } from '../components/chat/ChatView';
import { TopicModals } from '../components/topics/TopicModals';

// Lazy load heavy components
const KbSettingsPanel = lazy(() => import('../components/kbSettings/KbSettingsPanel').then(module => ({ default: module.KbSettingsPanel })));

import { PolicyAcceptanceGate } from '../components/shell/PolicyAcceptanceDialog';
import { JoinInviteDialog } from '../components/shell/JoinInviteDialog';
import { JoinGlossaryDialog } from '../components/shell/JoinGlossaryDialog';
import { viewportHeight } from '../utils/viewport';
import { chatWebSearchRequestField } from '../utils/chatWebSearch';
import { kbSourceRights } from '../utils/kbAccess';
import { RatingRequestHost } from '../components/publication/TopicRatingDialog';
import { ReleaseNotesHost } from '../components/changelog/ReleaseNotesHost';

// Lazy Loaded Components

const LoadingFallback = () => (
  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', height: '100%', width: '100%' }}>
    <Loader2 className="animate-spin" size={32} color="var(--accent-primary)" />
  </div>
);

export default function AuthenticatedApp() {
  /* The toast provider sits at the root (AppRoot), not here: the public
   * pages outside this tree (the login, the legal pages, the password setup)
   * toast too, and a second provider would split the store in two.
   * `ModalProvider` stays here: every `useModalContext()` call site is inside
   * this signed-in tree (`grep -rn "useModalContext()" src`). */
  const { user } = useAuth();

  return (
    <ModalProvider>
      {/* Over every view: the AI-use notice until the user accepted it. */}
      <PolicyAcceptanceGate>
        {/* One notification stream per tab, for every authenticated view. */}
        <ChatTurnSession key={user?.id}>
          <NotificationsProvider>
            <AuthenticatedAppInner />
          </NotificationsProvider>
        </ChatTurnSession>
      </PolicyAcceptanceGate>
      <UploadStorageNoticeDialog />
      {/* „Neue Version?" after an upload, „Durch neuere Version ersetzen" (Atlas#242). */}
      <VersionDialogs />
    </ModalProvider>
  );
}

function AuthenticatedAppInner() {
  // `resolvedTheme`, not `theme`: since KI-779 `theme` can be `'system'`, and
  // `data-theme="system"` matches no design-system rule. This attribute is a
  // NESTED mirror of the one the DS ThemeProvider writes on <html>, so it has
  // to carry the resolved value or the container would silently stop matching
  // `[data-theme="dark"]` for every OS-following user.
  const { resolvedTheme, t } = useTheme();
  const { user, token, siteConfigs } = useAuth();
  const toast = useToast();

  // The URL names the view (routing/routes.ts); `navigateTo` changes it.
  const route = useAppRoute();
  const { view } = route;
  const navigateTo = useAppNavigate();

  // Local state kept here to avoid circular deps with useKnowledgeBases
  const [currentKb, setCurrentKb] = useState<KnowledgeBase | null>(null);
  // Bumped when a topic's settings were edited from the admin console: the
  // open topic's start page and the Discover catalog re-read.
  const [topicSettingsRevision, setTopicSettingsRevision] = useState(0);
  // A chat URL (`/c/<id>`) names the chat alone; its topic is the chat's own.
  const routeChatId = route.view === 'chat' ? route.chatId : null;
  const chatTopic = useChatTopic(routeChatId);
  /** A topic's view: its new chat (`/kb/<id>`) or one of its chats (`/c/<id>`). */
  const agentEntry = chatTopic.topic?.status === 'found' && chatTopic.topic.entry?.type === 'agent' ? chatTopic.topic.entry : null;
  const { agent, failed: discoveryFailed, retry: retryDiscovery } = useChatAgent();
  const visibleAgent = agentEntry
    ? (agentEntry.agentId && agentEntry.agentName && agentEntry.canSend !== undefined
      ? { id: agentEntry.agentId, name: agentEntry.agentName } : null)
    : agent;
  const onAgent = view === 'agent-start' || !!agentEntry;
  const onTopic = view === 'kb' || (view === 'chat' && !agentEntry);
  const [agentDraftKey, setAgentDraftKey] = useState(0);
  const [admittedDraft, setAdmittedDraft] = useState<{ chatId: string; key: number | string } | null>(null);
  // Once the saved route owns this composer, a later visit to /chat needs a fresh draft.
  if (agentEntry && admittedDraft?.chatId === agentEntry.id && agentDraftKey === admittedDraft.key) {
    setAgentDraftKey(agentDraftKey + 1);
  }
  const agentViewKey = agentEntry
    ? (agentEntry.id === admittedDraft?.chatId ? admittedDraft.key : agentEntry.id)
    : agentDraftKey;

  /* The advanced settings page (RAG settings, evals, workflow; KbSettingsPanel)
   * deliberately has NO URL: it is experimental and partly deprecated, so it
   * is reachable from „RAG-Settings" in the admin console's KB-Übersicht
   * (system admins) but is not part of the URL schema. Opening it pushes a
   * history entry with the same URL — the console's `?admin=kb-overview` —
   * that names the topic in its state, and the page is that state. So leaving
   * it, by its breadcrumb or the browser's back, returns to the KB-Übersicht,
   * and any other navigation closes it. */
  const router = useRouter();
  const currentLocation = useCallback(() => router.history.location.href, [router]);
  const advanced = (useLocation().state as { ragSettingsKb?: { id: string; name: string } } | undefined)?.ragSettingsKb ?? null;
  const openAdvancedSettings = useCallback((kb: { id: string; name: string }) => {
    router.history.push(router.history.location.href, { ragSettingsKb: { id: kb.id, name: kb.name } });
  }, [router]);

  // New extracted hooks
  const kbSettings = useKbSettings();
  const goHome = useCallback(() => navigateTo({ view: 'my-topics' }), [navigateTo]);
  const viewState = useViewState({
    // The swipe follows the tabs AppFrame renders (no 'files'
    // without seeSources).
    showFilesTab: kbSourceRights(currentKb, user?.role, user?.id).seeSources,
  });



  // Sidebar resize
  const sidebar = useSidebarResize();
  // Existing hooks
  // A user's first source upload raises the notice on how long uploads are kept.
  const { confirm: confirmStorageNotice } = useUploadStorageNotice(user.id, 'source');
  const fileMgmt = useFileManagement({ currentKb, confirmUpload: confirmStorageNotice, userId: user?.id });

  const historyWrites = useRef<ChatHistoryWrites>(null);
  const insertChat = useCallback<ChatHistoryWrites['insertChat']>(row => historyWrites.current?.insertChat(row), []);
  // The server refused a send with kb_join_required: the caller holds no
  // membership (any more). A member falls back to the public view; a system
  // admin or superadmin keeps their rung's role and gets the join bar too.
  // The refusal also says the topic is published now — a system admin may
  // have opened it while it was staged.
  const onJoinRequired = useCallback((refusedKb: KnowledgeBase) => {
    // By id: a re-read of the topic (settings save, refetch) while the send
    // was in flight replaces the object, not the topic.
    setCurrentKb(current => current?.id === refusedKb.id
      ? {
          ...current, myRole: undefined, isPublished: true, chatReadOnly: false,
          ...(current.roleOrigin === 'systemAdmin' || current.roleOrigin === 'superadmin'
            ? {} : { roleOrigin: 'public', effectiveRole: 'view' }),
        }
      : current);
  }, []);
  // The server refused a send as read-only (kb_not_published_readonly): the
  // topic was staged since it was loaded; show the chat read-only.
  const onReadOnly = useCallback((refusedKb: KnowledgeBase) => {
    setCurrentKb(current => current?.id === refusedKb.id ? { ...current, chatReadOnly: true } : current);
  }, []);
  const openRunningTurn = useCallback((chatId: string) => navigateTo({ view: 'chat', chatId }), [navigateTo]);
  const draftStore = useSessionComposerDrafts(user.id);
  const chat = useChat({
    onJoinRequired,
    onReadOnly,
    draftStore,
    onOpenRunningTurn: openRunningTurn,
    chatVisible: onTopic,
    onInsert: insertChat,
    currentKb, files: fileMgmt.files, enhance: kbSettings.enhance,
    reasoningEnabled: kbSettings.reasoningEnabled,
    // Gate open: the toggle's value. Gate closed: undefined, so `webSearch` is
    // left out of the request — never `true` (a 422) and never `false` (which
    // would override chat_answer_tools_enabled). Same predicate the composer
    // hides the toggle by.
    webSearchEnabled: chatWebSearchRequestField(siteConfigs, kbSettings.webSearchEnabled),
    reasoningLevel: kbSettings.reasoningLevel,
  });

  /* The topic the URL names, once it is the open one. A topic view renders
   * from this, never from `currentKb` directly: after back/forward the URL
   * already names the next topic while `currentKb` is still the previous one
   * until the route sync below has loaded it.
   *
   * A chat URL whose chat is the one on screen belongs to the open topic, with
   * no lookup: a new chat's first answer switches `/kb/<id>` to `/c/<chat>`,
   * and waiting even one render for the chat's topic would drop the topic view
   * for a spinner and mount it again — a visible flicker mid-answer. */
  const routeKbId = onAgent ? null : 'kbId' in route ? route.kbId
    : routeChatId && routeChatId === chat.activeChatId && currentKb ? currentKb.id
    : chatTopic.topic?.status === 'found' ? chatTopic.topic.kbId
    : null;
  // A search result can outlive membership, including in the currently open topic.
  const { remember } = chatTopic;
  const searchEntry = chatTopic.topic?.status === 'found' && chatTopic.topic.verifyAccess ? chatTopic.topic.entry : null;
  const routeKb = !searchEntry && currentKb && currentKb.id === routeKbId ? currentKb : null;
  // Thema-Einstellungen: open for one topic at a time (see useTopicSettings).
  const topicSettings = useTopicSettings(onTopic && routeKb !== null);

  const webTools = useWebTools({
    currentKb,
    fetchFiles: fileMgmt.fetchFiles,
    files: fileMgmt.files,
  });

  const { rssFeeds, rssLoading, fetchRssFeeds, addRssFeed, updateRssFeed, deleteRssFeeds, pollFeedNow, pollingFeedIds } = useRssFeeds({
    currentKb,
    fetchFiles: fileMgmt.fetchFiles,
  });

  const confluenceHook = useConfluenceSources({
    currentKb,
    fetchFiles: fileMgmt.fetchFiles,
  });

  const gitRepoHook = useGitRepoSources({
    currentKb,
    fetchFiles: fileMgmt.fetchFiles,
  });

  const removeTopicChats = useCallback((kbId: string) => historyWrites.current?.removeTopicChats(kbId), []);
  const webSourcesHook = useWebSources({
    currentKb,
    files: fileMgmt.files,
    fetchFiles: fileMgmt.fetchFiles,
  });

  const kbMgmt = useKnowledgeBases({
    onTopicChatsRemoved: removeTopicChats,
    onKBSelected: chat.handleNewChat,
    handleGoHome: goHome,
    setCurrentKb, setIsPro: kbSettings.setIsPro, navigateTo,
  });

  // „Thema ansehen als": the open topic as a lower role (preview/kbPreview).
  useKbPreviewSync({ currentKb, setCurrentKb, newChat: chat.handleNewChat });

  /* URL -> open topic. When the URL names a topic that is not the open one —
   * a deep link, a reload, back/forward between topics — load it and open it
   * without navigating (the URL is already right). A topic opened by a click
   * sets `currentKb` before it navigates, so this finds nothing to do.
   *
   * A search hit requests a fresh access check even for the open topic.
   * The callbacks are read from a ref so a list
   * refresh or a new callback identity mid-request does not cancel and
   * repeat the request. */
  const routeSync = useRef({ route, resolveKbForRoute: kbMgmt.resolveKbForRoute, applyKbSelection: kbMgmt.applyKbSelection, navigateTo });
  useEffect(() => {
    routeSync.current = { route, resolveKbForRoute: kbMgmt.resolveKbForRoute, applyKbSelection: kbMgmt.applyKbSelection, navigateTo };
  });
  const { handleNewChat: resetChat, setChats } = chat;
  const { isKbDenied } = kbMgmt;
  const currentKbId = currentKb?.id ?? null;
  useEffect(() => {
    if (!routeKbId || (routeKbId === currentKbId && !searchEntry)) return;
    let cancelled = false;
    const sync = routeSync.current;
    void sync.resolveKbForRoute(routeKbId, !!searchEntry).then((kb) => {
      if (cancelled) return;
      if (!kb) {
        if (routeKbId === currentKbId && isKbDenied(routeKbId)) {
          setCurrentKb(null);
          resetChat();
          setChats([]);
        }
        // Gone, hidden or malformed — already toasted. Replace, so back does
        // not return to the same dead URL.
        sync.navigateTo({ view: 'my-topics' }, { replace: true });
        return;
      }
      // A search hit names a chat but lacks its persisted preview role. Let
      // useChatRoute take the topic list row or read GET /api/chats/{id}.
      if (searchEntry) remember(searchEntry.id, kb.id);
      if (kb.id === currentKbId) setCurrentKb(kb);
      else sync.applyKbSelection(kb);
      // The server's spelling of the id (e.g. an upper-case UUID typed into
      // the URL) — otherwise the two ids never agree and this runs forever.
      const r = sync.route;
      if (kb.id !== routeKbId && r.view === 'kb') {
        sync.navigateTo({ view: r.view, kbId: kb.id }, { replace: true });
      }
    });
    return () => { cancelled = true; };
  }, [routeKbId, currentKbId, searchEntry, remember, isKbDenied, resetChat, setChats]);

  /* URLs the signed-in user may not open land somewhere they may, by
   * replacing the URL: an unknown path (the old public-topic editor
   * `/kb/<id>/admin` among them), a chat that cannot be opened, an invite link.
   * (The admin console itself is a dialog with its own parameter, `?admin=`,
   * guarded in AppAccountDialogs.) */
  const redirect: Parameters<typeof navigateTo>[0] | null =
    onAgent && !visibleAgent && (agentEntry || (agent === null && !discoveryFailed)) ? { view: 'my-topics' }
    : view === 'not-found' ? { view: 'my-topics' }
    // A chat that is not the caller's, gone, a library chat, or whose lookup failed (already toasted).
    : view === 'chat' && (chatTopic.topic?.status === 'missing' || chatTopic.topic?.status === 'failed'
      || (routeChatId === chat.activeChatId && chat.chatLoadStatus === 'missing')) ? { view: 'my-topics' }
    // A glossary invite link reached inside the running app: its token goes to the join dialog (below).
    : view === 'join-glossary' ? { view: 'my-topics' }
    : null;
  // A dead URL is replaced, so back does not return to it. That holds for a
  // chat lookup that merely FAILED (network, 5xx) too: pushed, back would land
  // on the link again, fail again and push again, and the user could not go
  // back past it while the server is down.
  // Keyed on the serialised target so the effect fires once per target, not
  // per render; the target itself is read from a ref, typed.
  const redirectRef = useRef(redirect);
  useEffect(() => { redirectRef.current = redirect; });
  const redirectKey = redirect ? JSON.stringify(redirect) : null;
  useEffect(() => {
    const target = redirectRef.current;
    if (redirectKey && target) navigateTo(target, { replace: true });
  }, [redirectKey, navigateTo]);

  // The chat on screen and the chat in the URL (/c/<id>, or /kb/<id> for a new chat).
  const routeChatPending = useChatRoute({
    kbId: onTopic && routeKb ? routeKb.id : null,
    routeChatId,
    routeChatEntry: chatTopic.topic?.status === 'found' ? chatTopic.topic.entry : null,
    rememberTopic: chatTopic.remember,
    activeChatId: chat.activeChatId,
    chats: chat.chats,
    sending: chat.loading,
    chatLoadFailed: chat.chatLoadFailed,
    selectChat: chat.handleSelectChat,
    newChat: chat.handleNewChat,
    navigateTo,
  });

  const openChatRoute = useCallback((entry: ChatEntry, verifyAccess = false) => {
    remember(entry.id, entry.kbId, entry, verifyAccess);
    navigateTo({ view: 'chat', chatId: entry.id });
  }, [remember, navigateTo]);

  // The invite link the user arrived with, resolved once they are signed in;
  // the join dialog below asks before anything is joined.
  const joinInvite = useJoinInvite({
    openKbById: kbMgmt.handleOpenKbById,
    refreshKbs: () => kbMgmt.fetchKBs({ silent: true }),
    joinTopic: kbMgmt.joinTopic,
  });

  // The glossary invite link, the same way: resolved once signed in, joined only on accept.
  const joinGlossary = useJoinGlossary({
    openTranslator: () => navigateTo({ view: 'translator' }),
    routeToken: route.view === 'join-glossary' ? route.token : null,
  });

  /* The header search's state (cards KI-787, KI-837). Held HERE rather than
     inside a provider component, exactly like `appNav` below:
     every top-level view is a separate `return` from this component, and the
     dropdown's „show all in Discover" row lands on „Entdecken" WITH the query
     and the caret — behaviour that must not depend on how React reconciles
     sibling branches. See `useKbSearchState`. */
  const kbSearch = useKbSearchState();

  // Sources open in their topic. Ordinary chats go straight to their own URL.
  const searchNav = useSearchNavigation({
    openKbById: kbMgmt.handleOpenKbById,
    previewSource: webTools.handlePreviewSource,
    openChatRoute,
    currentLocation,
  });

  // Lifecycle effects
  useKbLifecycle({
    token, currentKb,
    fetchKBs: kbMgmt.fetchKBs,
    fetchAvailableConfigs: kbSettings.fetchAvailableConfigs,
    fetchFiles: fileMgmt.fetchFiles,
    fetchChats: chat.fetchChats,
    fetchRssFeeds,
    fetchConfluenceSources: confluenceHook.fetchSources,
    fetchConfluenceConnectionInfo: confluenceHook.fetchConnectionInfo,
  });

  const { fetchGitRepoSources } = gitRepoHook;
  useEffect(() => {
    if (currentKb) {
      fetchGitRepoSources(currentKb.id);
    }
  }, [currentKb, fetchGitRepoSources]);

  // Refetch the overview whenever the user lands back on it. useKbLifecycle
  // fetches once per token, so anything that changed a KB's visibility
  // elsewhere in the session — publishing one from the admin UI is the case
  // this exists for — only reached the overview after a full page reload.
  const { fetchKBs } = kbMgmt;
  useEffect(() => {
    // Every view that renders `kbs`/`globalKbs`: a topic shared or published
    // while the user was elsewhere in the session would otherwise be missing
    // from the very view that exists to show it, until a full page reload.
    if (view === 'my-topics' || view === 'shared-topics' || view === 'discover' || view === 'files') {
      void fetchKBs({ silent: true });
    }
  }, [view, fetchKBs]);

  // Resolves true once the PATCH succeeded, false when it was declined or
  // failed (already toasted), so a caller can keep its drafts on screen.
  const handleUpdateKBSettings = async (data: Record<string, unknown>): Promise<boolean> => {
    if (!currentKb) return false;

    try {
      await kbMgmt.saveKbSettings(currentKb.id, data);
      if (typeof data.isPro === 'boolean') kbSettings.setIsPro(data.isPro);
      return true;
    } catch (err: unknown) {
      console.error('Failed to update KB settings:', err);
      toast.error(t('settingsUpdateError'));
      return false;
    }
  };

  /* The app-level navigation jumps, published to whatever chrome renders the
   * sidebar. Defined HERE, above the early returns, rather than inside the
   * 'my-topics' branch where KI-770 put it: there are now FOUR views that
   * mount `AppChrome`, and a second inline copy of this object would be two
   * places for one set of destinations to go stale. `logout` is absent on
   * purpose — `AuthContext` already publishes it.
   *
   * A plain object, not `useMemo`: it was recreated on every render of the
   * home branch before too, so nothing about re-render behaviour changes, and
   * a memo here would have to sit above every early return for no gain. */
  const appNav: AppNavContextValue = {
    agentChatEnabled: !!agent,
    onTopicSettingsEdited: (kbId) => {
      void kbMgmt.fetchKBs({ silent: true });
      setTopicSettingsRevision(n => n + 1);
      if (currentKb?.id === kbId) void kbMgmt.refreshKb(kbId);
    },
    onViewMyTopics: goHome,
    onViewSharedTopics: () => navigateTo({ view: 'shared-topics' }),
    onViewDiscover: () => navigateTo({ view: 'discover' }),
    onViewTranslator: () => navigateTo({ view: 'translator' }),
    onViewNotifications: () => navigateTo({ view: 'notifications' }),
    onOpenChatById: (chatId) => navigateTo({ view: 'chat', chatId }),
    onViewFiles: () => navigateTo({ view: 'files' }),
    onViewProfile: () => openSettingsDialog('profile'),
    // A new tab: the legal pages are public, outside this tree, so the same tab
    // would unmount the app with its unsent drafts and running answers.
    onViewLegal: (page) => { window.open(router.buildLocation({ to: PUBLIC_PATHS[page] }).href, '_blank', 'noopener'); },
    onOpenTopic: searchNav.openTopic,
    onOpenSource: (source) => { void searchNav.openSource(source); },
    onOpenChat: target => {
      // The search lists an agent chat only where it opens, also read-only.
      if (target.type === 'agent') navigateTo({ view: 'chat', chatId: target.chatId });
      else void searchNav.openChat(target);
    },
    // The topic first, then its settings: `?topic=` sits on the topic's URL,
    // and a navigation to another topic drops it (see useTopicSettings).
    onOpenTopicSettings: (kb, section) => {
      kbMgmt.handleSelectKB(kb);
      openTopicSettings(section);
    },
    onOpenTopicSettingsById: searchNav.openTopicSettingsById,
    onOpenRagSettings: openAdvancedSettings,
  };

  const joinedKey = useMemo(() => kbMgmt.globalKbs.map(kb => kb.id).sort().join(','), [kbMgmt.globalKbs]);
  const topics = useMemo(() => new Map([...kbMgmt.kbs, ...kbMgmt.globalKbs].map(kb => [kb.id, kb])), [kbMgmt.kbs, kbMgmt.globalKbs]);
  const agentId = agent?.id;
  const composerSources = useMemo<AgentComposerSources | null>(() => (agentId ? {
    agentId, topics, topicsStatus: kbMgmt.kbsStatus, reloadTopics: kbMgmt.fetchKBs,
  } : null), [agentId, topics, kbMgmt.kbsStatus, kbMgmt.fetchKBs]);
  const sectionOf = useMemo<ChatHistoryHost['sectionOf']>(() => {
    const ids = new Set(joinedKey.split(','));
    return c => topicSection({
      isPublic: c.kbVisibility === 'public',
      isOwner: c.kbRole === 'owner',
      isJoined: ids.has(c.kbId),
    });
  }, [joinedKey]);

  /* The sidebar's chat history: every topic's chats in one list, on every
   * view. A chat of the open topic is selected in place; any other is opened
   * by its URL, which brings its topic along (useChatRoute). */
  const { handleSelectChat, handleDeleteChats, handleRenameChat, handleNewChat } = chat;
  const openingChat = !!searchEntry || routeChatPending || chat.chatLoadStatus === 'loading';
  const verifyingActiveChat = searchEntry && routeChatId === chat.activeChatId && searchEntry.kbId === currentKbId;
  const topicKb = onTopic ? (verifyingActiveChat ? currentKb : routeKb) : null;
  const turns = useChatTurns();
  const hostActions = {
    openChat: (c) => {
      if (c.id === chat.activeChatId && !chat.chatLoadFailed) turns?.resumeRead(c.id);
      if (c.type !== 'agent' && topicKb && !searchEntry && c.kbId === topicKb.id) {
        // The chat already on screen is not loaded again: that would replace
        // the local state of a running answer. Unless its load failed: then
        // it is empty, and selecting it again retries.
        remember(c.id, c.kbId, c);
        if (c.id !== chat.activeChatId || chat.chatLoadFailed) void handleSelectChat(c);
        return;
      }
      openChatRoute(c, !!searchEntry && c.kbId === searchEntry.kbId);
    },
    deleteChats: async (ids, pending) => {
      const deleted = await handleDeleteChats(ids, pending);
      if (agentEntry && deleted?.includes(agentEntry.id) && router.history.location.pathname === `/c/${toShortId(agentEntry.id)}`) {
        navigateTo({ view: 'agent-start' }, { replace: true });
      }
      return deleted;
    },
    renameChat: handleRenameChat,
    newChat: agent ? () => {
      setAgentDraftKey(key => key + 1);
      navigateTo({ view: 'agent-start' });
    } : handleNewChat,
    newTopic: () => { void kbMgmt.handleCreateKB(); },
  } satisfies Pick<ChatHistoryHost, 'openChat' | 'deleteChats' | 'renameChat' | 'newChat' | 'newTopic'>;
  const latestActions = useRef(hostActions);
  useEffect(() => { latestActions.current = hostActions; });
  const actions = useMemo(() => ({
    openChat: (c) => latestActions.current.openChat(c),
    deleteChats: (ids, pending) => latestActions.current.deleteChats(ids, pending),
    renameChat: (id, title, pending) => latestActions.current.renameChat(id, title, pending),
    newChat: () => latestActions.current.newChat(),
    newTopic: () => latestActions.current.newTopic(),
  }) satisfies Partial<ChatHistoryHost>, []);
  const activeChatId = agentEntry ? agentEntry.id : topicKb ? chat.activeChatId : null;
  const openTopicId = onTopic ? routeKbId : null;
  const openTopicPending = onTopic && routeKbId === null;
  const canStartChat = !!agent || topicKb !== null;
  const chatHistory = useMemo<ChatHistoryHost>(() => ({
    ...actions, sectionOf, activeChatId, openTopicId, openTopicPending,
    newChat: canStartChat ? actions.newChat : null,
  }), [actions, sectionOf, activeChatId, openTopicId, openTopicPending, canStartChat]);

  // Until the redirect effect has replaced the URL.
  if (redirect) return <LoadingFallback />;

  // Early returns for non-KB views
  // Per-KB RAG settings / evals / workflow — the URL-less page above
  // (`advanced`). The operator tuning surface; every endpoint it calls is
  // kbAdvancedChain. Entry point: „RAG-Settings" in the row menu of the admin
  // console's KB-Übersicht (KBOverviewDashboard) — system admins, shared and
  // public topics. Its breadcrumb goes back to that list.
  if (advanced) {
    return (
      <div className="app-container" data-theme={resolvedTheme}>
        <div style={{ display: 'flex', flexDirection: 'column', height: viewportHeight('100dvh', '100vh'), width: '100%', overflow: 'auto' }}>
          <div className="flex flex-col gap-1" style={{ padding: '1rem 1.5rem 0' }}>
            <BreadcrumbBack
              trail={[t('adminSettings'), t('adminTabKbOverview')]}
              onClick={() => { kbMgmt.fetchKBs(); router.history.back(); }}
            />
            <h1 className="m-0 text-2xl font-semibold text-on-surface">{advanced.name}</h1>
          </div>
          <div style={{ padding: '1.25rem 1.5rem 2rem' }}>
            <Suspense fallback={<LoadingFallback />}>
              <KbSettingsPanel kbId={advanced.id} />
            </Suspense>
          </div>
        </div>
      </div>
    );
  }

  /* The overview pages and the topic view share ONE shell (`AppFrame`),
   * returned from this one place, so the sidebar stays mounted when the main
   * area changes. Everything below builds what goes into it. */
  let topic: TopicFrame | null = null;
  if (topicKb) {
  const coreValue: KbCoreContextValue = {
      currentKb: topicKb,
      isPro: kbSettings.isPro,
      availableConfigs: kbSettings.availableConfigs,
      kbMgmt,
      handleUpdateKBSettings,
    };

    const chatValue: KbChatContextValue = {
      chat,
      openingChat,
      routeChatId,
      enhance: kbSettings.enhance,
      setEnhance: kbSettings.setEnhance,
      reasoningEnabled: kbSettings.reasoningEnabled,
      setReasoningEnabled: kbSettings.setReasoningEnabled,
      webSearchEnabled: kbSettings.webSearchEnabled,
      setWebSearchEnabled: kbSettings.setWebSearchEnabled,
      reasoningLevel: kbSettings.reasoningLevel,
      setReasoningLevel: kbSettings.setReasoningLevel,
    };

    const dataValue: KbDataContextValue = {
      fileMgmt,
      webTools,
      rssFeeds,
      rssLoading,
      fetchRssFeeds,
      addRssFeed,
      updateRssFeed,
      deleteRssFeeds,
      pollFeedNow,
      pollingFeedIds,
      confluenceSources: confluenceHook.confluenceSources,
      confluenceConnection: confluenceHook.confluenceConnection,
      confluenceLoading: confluenceHook.confluenceLoading,
      fetchConfluenceSources: confluenceHook.fetchSources,
      fetchConfluenceConnectionInfo: confluenceHook.fetchConnectionInfo,
      saveConfluenceConnection: confluenceHook.saveConnection,
      addConfluenceSource: confluenceHook.addSource,
      updateConfluenceSource: confluenceHook.updateSource,
      deleteConfluenceSources: confluenceHook.deleteSources,
      syncConfluenceNow: confluenceHook.syncNow,
      fetchConfluenceSpaces: confluenceHook.fetchSpaces,
      fetchConfluenceSpacePages: confluenceHook.fetchSpacePages,
      fetchConfluencePageChildren: confluenceHook.fetchPageChildren,
      fetchConfluenceAllSpacePages: confluenceHook.fetchAllSpacePages,
      gitRepoSources: gitRepoHook.gitRepoSources,
      gitRepoLoading: gitRepoHook.gitRepoLoading,
      fetchGitRepoSources: gitRepoHook.fetchGitRepoSources,
      addGitRepoSource: gitRepoHook.addGitRepoSource,
      updateGitRepoSource: gitRepoHook.updateGitRepoSource,
      deleteGitRepoSources: gitRepoHook.deleteGitRepoSources,
      syncGitRepoNow: gitRepoHook.syncGitRepoNow,
      webSources: webSourcesHook.webSources,
      updateWebSource: webSourcesHook.updateWebSource,
      deleteWebSources: webSourcesHook.deleteWebSources,
      syncWebSourceNow: webSourcesHook.syncWebSourceNow,
      syncingWebSourceIds: webSourcesHook.syncingWebSourceIds,
    };

    const layoutValue: KbLayoutContextValue = {
      sidebar,
      systemPromptOpen: topicSettings.open,
      setSystemPromptOpen: topicSettings.setOpen,
      systemPromptSection: topicSettings.section,
      setSystemPromptSection: topicSettings.setSection,
      settingsRevision: topicSettingsRevision,
    };

    topic = {
      core: coreValue, chat: chatValue, data: dataValue, layout: layoutValue,
      mobileTab: viewState.mobileTab,
      setMobileTab: viewState.setMobileTab,
      swipeHandlers: viewState.swipeHandlers,
    };
  }

  let active: AppChromeView | null = null;
  let main: ReactNode;
  if (route.view === 'feedback-copy' || route.view === 'tech-report-copy') {
    main = <ChatCopyRoute route={route} />;
  } else if (onAgent) {
    main = visibleAgent ? <AgentChatView key={agentViewKey} draftStore={draftStore} agent={visibleAgent} entry={agentEntry} topics={topics} onNewChat={agent ? hostActions.newChat : undefined}
      topicsStatus={kbMgmt.kbsStatus} reloadTopics={kbMgmt.fetchKBs} onJoinTopic={kbMgmt.joinTopic} refreshTopic={kbMgmt.refreshKb}
      // A branch is shown by the view that made it (same key), so the turn it then starts keeps its stream.
      onBranch={(entry, open) => {
        // No turn is admitted for a plain fork: the branch joins the history here.
        const topic = entry.kbId ? topics.get(entry.kbId) : undefined;
        insertChat({ ...entry, kbName: topic?.name ?? '', kbVisibility: topic?.visibility ?? '', kbRole: topic?.myRole ?? '' });
        remember(entry.id, entry.kbId, entry);
        if (!open) return;
        setAdmittedDraft({ chatId: entry.id, key: agentViewKey });
        navigateTo({ view: 'chat', chatId: entry.id }, { keepSearch: true });
      }}
      onEntry={entry => {
        remember(entry.id, entry.kbId, entry);
        if (!agentEntry) {
          setAdmittedDraft({ chatId: entry.id, key: agentDraftKey });
          navigateTo({ view: 'chat', chatId: entry.id }, { replace: true, keepSearch: true });
        }
      }} /> : discoveryFailed ? <Alert tone="neutral" icon={null}><AlertDescription>{t('agentDiscoveryFailed')} <Button onClick={retryDiscovery}>{t('agentLogRetry')}</Button></AlertDescription></Alert>
        : <ChatLoadingStage />;
  } else if (view === 'notifications') {
    active = 'notifications';
    main = <NotificationsView />;
  } else if (view === 'files') {
    active = 'files';
    main = (
      <FilesView
        kbs={[...kbMgmt.kbs, ...kbMgmt.globalKbs]}
        onOpenKbById={kbMgmt.handleOpenKbById}
      />
    );
  } else if (view === 'discover') {
    active = 'discover';
    main = (
      <DiscoverView
        onJoinTopic={kbMgmt.joinTopic}
        onOpenKbById={kbMgmt.handleOpenKbById}
        catalogRevision={topicSettingsRevision}
      />
    );
  } else if (view === 'translator') {
    active = 'translator';
    main = <TranslatorView />;
  } else if (view === 'shared-topics') {
    active = 'shared-topics';
    main = (
      <SharedTopicsView
        kbs={kbMgmt.kbs}
        globalKbs={kbMgmt.globalKbs}
        loading={kbMgmt.kbsStatus === 'loading'}
        loadFailed={kbMgmt.kbsStatus === 'failed'}
        onRetryLoad={() => { void kbMgmt.fetchKBs(); }}
        onSelectKB={kbMgmt.handleSelectKB}
        onDeleteKB={kbMgmt.handleDeleteKB}
        removingKb={kbMgmt.removingKb}
        onRenameKB={kbMgmt.handleRenameKB}
        onToggleFavorite={kbMgmt.handleToggleFavorite}
      />
    );
  } else if (view === 'my-topics') {
    active = 'my-topics';
    main = (
      <MyTopicsView
        kbs={kbMgmt.kbs}
        loading={kbMgmt.kbsStatus === 'loading'}
        loadFailed={kbMgmt.kbsStatus === 'failed'}
        onRetryLoad={() => { void kbMgmt.fetchKBs(); }}
        onCreateKB={kbMgmt.handleCreateKB}
        onSelectKB={kbMgmt.handleSelectKB}
        onDeleteKB={kbMgmt.handleDeleteKB}
        removingKb={kbMgmt.removingKb}
        onRenameKB={kbMgmt.handleRenameKB}
        onToggleFavorite={kbMgmt.handleToggleFavorite}
      />
    );
  } else if (topic) {
    main = <ChatView />;
  } else if (routeChatId) {
    main = <ChatLoadingStage />;
  } else {
    // A topic URL whose topic is still loading: the spinner, in the main area.
    main = (
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', height: '100%', width: '100%' }}>
        <Loader2 className="animate-spin" size={32} color="var(--accent-primary)" />
      </div>
    );
  }

  return (
    /* `AppFrame` reads both contexts on every view: `useAppNav` for its nav
       rows and user menu, `useKbSearch` for the search palette. */
    <AppNavProvider value={appNav}>
      <ComposerDraftsProvider value={draftStore}>
      <KbSearchProvider value={kbSearch}>
      <AgentComposerSourcesProvider value={composerSources}>
        <ChatLoadingStatus loading={onTopic && openingChat} />
        <ChatHistoryStore
          host={chatHistory}
          liveChats={chat.historySnapshot.rows}
          topicRevision={chat.historySnapshot.revision}
          currentKb={currentKb}
          ref={historyWrites}
          joinedKey={joinedKey}
        >
          <AppFrame active={active} topic={topic} chatLabel={onAgent ? visibleAgent?.name : undefined} contentId={onAgent ? 'chat-message-input' : undefined}>
            {main}
          </AppFrame>
          {/* The rating dialog a `rating_requested` notification opens, over any view. */}
          <RatingRequestHost />
          {/* A release notification's notes, over any view. */}
          <ReleaseNotesHost />
          {/* Beside the frame, not in its history pane: below `lg` only one pane is mounted. */}
          {!onAgent && <ChatSwitchShortcut
            composer={chat.textareaRef}
            // Also while a topic's record or the URL's chat loads: no chat is
            // active yet to move from.
            busy={chat.loading || (onTopic && !topic) || (routeChatId !== null && routeChatId !== chat.activeChatId)}
            transcriptKey={chat.transcriptKey}
            loadFailed={chat.chatLoadFailed}
          />}
        </ChatHistoryStore>
        {topic && (
          <TopicProviders value={topic}>
            <TopicModals />
          </TopicProviders>
        )}
        <JoinInviteDialog
          invite={joinInvite.invite}
          busy={joinInvite.busy}
          onAccept={() => void joinInvite.accept()}
          onClose={joinInvite.close}
          onAddFavorite={() => void joinInvite.addFavorite()}
          onOpenKb={() => void joinInvite.openKb()}
          onJoinPublic={() => void joinInvite.joinPublic()}
        />
        <JoinGlossaryDialog
          invite={joinGlossary.invite}
          busy={joinGlossary.busy}
          onAccept={() => void joinGlossary.accept()}
          onClose={joinGlossary.close}
          onOpen={joinGlossary.open}
        />
      </AgentComposerSourcesProvider>
      </KbSearchProvider>
      </ComposerDraftsProvider>
    </AppNavProvider>
  );
}
