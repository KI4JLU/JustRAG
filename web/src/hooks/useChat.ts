import { useState, useEffect, useRef, useMemo, useCallback } from 'react';
import axios from 'axios';
import type { KnowledgeBase, FileEntry, ChatEntry, ChatListEntry, ChatTurnSummary, MessageAttachment, Message, FeedbackDetails } from '../types';
import { API_BASE_URL } from '../api';
import { useChatTurnMarker, useChatTurns } from '../chatTurns/context';
import { mergeTurnAnswer, type TurnAnswer } from '../chatTurns/answer';
import { fetchChatMessages } from '../chatTurns/messages';
import { useTheme } from '../contexts/ThemeContext';

import { useModalContext } from '../contexts/ModalContext';
import { useToast } from '../contexts/ToastContext';
import { nextChatRead } from '../utils/chatReadSequence';
import { chatSourceSelection } from '../utils/kbAccess';
import { addMessageToTree, updateMessageInTree, buildMessageMap, getPathToRoot, findDefaultLeaf, isTempMessageId, nearestPersistedAncestorId } from '../utils/messageTree';
import { createComposerDraft, draftKeyFor } from './composerDraft';
import { submitAnswerFeedback } from './answerFeedback';
import { registerLiveDrafts, takeStashedDrafts } from '../utils/composerDraftStash';
import { useMessageTree } from './useMessageTree';
import { useChatStream, type RegenerateSend } from './useChatStream';
import { alignKbPreviewWithChat } from '../preview/kbPreview';

/** The role card a new chat starts from (the start page's „Rollenauswahl"). */
export interface RoleStart {
  /** null = the active role (the default role's card). */
  roleId: string | null;
  kind: 'input' | 'task' | 'file';
  text: string;
  send: boolean;
  instruction: string;
  /** The card's suggestions under the input field (an `input` card). */
  suggestions?: { questionsOn: boolean; questionMode: 'dynamic' | 'fixed'; dynamicCount: number; fixedQuestions: string[] };
}

export type ChatRenameOutcome =
  | { status: 'renamed'; title: string }
  | { status: 'cancelled' | 'failed' };

interface UseChatParams {
  agent?: import('./useChatAgent').AgentChatTarget;
  currentKb: KnowledgeBase | null;
  files: FileEntry[];
  enhance: 'rewrite' | 'expand' | 'spell' | null;
  reasoningEnabled: boolean;
  /** `undefined` omits `webSearch` from the chat request (gate closed). */
  webSearchEnabled: boolean | undefined;
  reasoningLevel: 'low' | 'medium' | 'high';
  onInsert?: (row: ChatListEntry) => void;
  onJoinRequired?: (kb: KnowledgeBase) => void;
  onReadOnly?: (kb: KnowledgeBase) => void;
  onOpenRunningTurn?: (chatId: string) => void;
  chatVisible?: boolean;
  /** The signed-in user: unsent composer text survives the end of a session for the same user only. */
  userId?: string;
}

/**
 * Whether the server retries this failed answer in place: nothing the server
 * has follows it, and its turn is of this chat. A branch copies the message
 * without the turn, so a message older than its branch has none. An answer of
 * this session (renderKey) carries the browser's clock and is never a copy.
 */
function isLastOwnAnswer(tree: ReadonlyMap<string, Message>, answerId: string, chat: ChatEntry | null): boolean {
  for (const message of tree.values()) {
    if (message.parentMessageId === answerId && message.id && !isTempMessageId(message.id)) return false;
  }
  const answer = tree.get(answerId);
  const written = answer?.renderKey ? undefined : answer?.createdAt;
  const copied = !!chat?.branchedFromChatId && !!written && Date.parse(written) < Date.parse(chat.createdAt);
  return !copied;
}

interface RegenerateAttempt {
  questionId: string;
  text: string;
  send: RegenerateSend;
}

interface ComposerSubmission {
  text: string;
  revision: number;
  parentId?: string | null;
  attachments?: MessageAttachment[];
  /** The upload-only start sends an instruction supplied by the topic. */
  uploadStart?: string | null;
}

export function useChat({
  agent, currentKb, files, enhance,
  reasoningEnabled, webSearchEnabled, reasoningLevel,
  onInsert, onJoinRequired, onReadOnly, onOpenRunningTurn, chatVisible = true, userId,
}: UseChatParams) {
  const { language, t } = useTheme();

  const { showConfirm, showPrompt } = useModalContext();
  const toast = useToast();
  const turns = useChatTurns();

  // Compose: message tree state and navigation
  const tree = useMessageTree();
  const {
    messageTree, setMessageTree, messageTreeRef,
    activeLeafId, setActiveLeafId, messages,
  } = tree;

  // Editing state
  const [editingMessageId, setEditingMessageId] = useState<string | null>(null);

  // An agent chat's topic is a setting of the chat, not a place: its new-chat
  // text stays put when the topic changes or disappears.
  const draftKb = agent ? null : currentKb?.id;
  const isAgentChat = !!agent;
  const [draft] = useState(() => createComposerDraft(draftKeyFor(draftKb, null)));

  // The role a NEW chat starts in (a role card on the start page). Sent
  // with the turn that opens the chat; the chat then carries it
  // (ChatEntry.roleId). Cleared by handleNewChat.
  const [pendingRoleId, setPendingRoleId] = useState<string | null>(null);
  // The role card the empty chat was started from („Rollenauswahl"): the
  // start page then gives way to the chat (or the card's upload area).
  const [roleStart, setRoleStart] = useState<RoleStart | null>(null);

  // Chat history state
  const [chats, setChats] = useState<ChatEntry[]>([]);
  const [historySnapshot, setHistorySnapshot] = useState({ rows: [] as ChatEntry[], revision: 0 });
  const currentKbIdRef = useRef(currentKb?.id);
  useEffect(() => { currentKbIdRef.current = currentKb?.id; }, [currentKb?.id]);
  const addChat = useCallback((chat: ChatEntry) => {
    // A stream or branch can finish after navigation. Only its originating
    // topic owns the local row; the sidebar still gets the new chat.
    if (currentKbIdRef.current === chat.kbId) {
      setChats(prev => {
        if (!chat.userId && prev.some(c => c.id === chat.id)) return prev;
        return [chat, ...prev.filter(c => c.kbId === chat.kbId && c.id !== chat.id)];
      });
    }
    if (currentKb && currentKb.id === chat.kbId) {
      onInsert?.({ ...chat, kbName: currentKb.name, kbRole: currentKb.myRole ?? 'view',
        kbVisibility: currentKb.visibility === 'public' || currentKb.isGlobal ? 'public' : 'private' });
    }
  }, [currentKb, onInsert]);
  const [activeChatId, setActiveChatIdState] = useState<string | null>(null);
  const activeChatIdRef = useRef<string | null>(null);
  const setActiveChatId = useCallback((id: string | null) => {
    activeChatIdRef.current = id;
    setActiveChatIdState(id);
  }, []);
  // The stream names a first send's new chat: the text typed meanwhile is
  // that chat's, so it moves to the chat's slot without being swapped out.
  const setActiveChatIdFromStream = useCallback((id: string | null) => {
    if (id) draft.rekey(draftKeyFor(currentKbIdRef.current, id));
    setActiveChatId(id);
  }, [draft, setActiveChatId]);
  // The same, for a first send whose chat is no longer on screen.
  // Each first send remembers the new-chat visit it was made from.
  const onFirstSend = useCallback((kbId: string) => {
    const visit = draft.visit();
    return (id: string) => draft.moveParked(draftKeyFor(kbId, null), draftKeyFor(null, id), visit);
  }, [draft]);

  // The composer shows the draft of the open chat. Switching chats does it in
  // the handlers below; this follows a topic switch that left the chat as it
  // was (the new-chat slot is per topic).
  useEffect(() => {
    draft.switchTo(draftKeyFor(draftKb, activeChatIdRef.current));
  }, [draft, draftKb]);

  // Unsent text of a session that ended: parked when it ended, taken back by
  // this user's composer (utils/composerDraftStash.ts).
  useEffect(() => {
    if (!userId) return undefined;
    const unregister = registerLiveDrafts(userId, draft.entries);
    const stashed = takeStashedDrafts(userId);
    if (stashed) draft.hydrate(stashed);
    return unregister;
  }, [draft, userId]);


  const fetchChats = useCallback(async (kbId: string, signal?: AbortSignal) => {
    try {
      const revision = nextChatRead();
      const res = await axios.get<ChatEntry[]>(`${API_BASE_URL}/api/kb/${kbId}/chats`, { signal });
      if (signal?.aborted || currentKbIdRef.current !== kbId) return;
      turns?.observeRows(res.data, revision);
      setHistorySnapshot({ rows: res.data, revision });
      setChats(res.data);
    } catch (err: unknown) {
      if (axios.isCancel(err)) return;
      console.error('Failed to fetch chats:', err);
      toast.error(t('chatListLoadError'));
    }
  }, [toast, t, turns]);

  // Refs
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  // Changes in the same update that installs a loaded chat's messages, so the
  // transcript scroller remounts onto THOSE messages (its opening position is
  // applied once, on mount). Keying it on activeChatId instead would remount
  // it on the previous chat's rows, before the fetch returns.
  const [transcriptKey, setTranscriptKey] = useState(0);
  const fetchChatsTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const forkFocusTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const chatSwitchingRef = useRef(false);

  const selectSeqRef = useRef(0);
  const unmountedRef = useRef(false);
  // The answer a fork was made at: the first question in the fork follows it, and the server checks that.
  const forkAnchor = useRef<{ chatId: string; messageId: string } | null>(null);
  const pendingTranscript = useRef<Promise<Message[]> | null>(null);
  // A chat reopened mid-generation may have loaded only the question. Merge
  // its saved answer after that load, preserving any newer local turn.
  const reconcileAnswer = useCallback(async (chatId: string, answerId: string) => {
    const selection = selectSeqRef.current;
    try {
      const [rows] = await Promise.all([fetchChatMessages(chatId), pendingTranscript.current]);
      if (selection !== selectSeqRef.current || activeChatIdRef.current !== chatId || chatSwitchingRef.current) return;
      const path = getPathToRoot(buildMessageMap(rows), answerId);
      if (!path.length) return;
      setMessageTree(prev => {
        let next = prev;
        for (const message of path) {
          if (!next.has(message.id!)) next = addMessageToTree(next, message);
          else if (message.id === answerId) next = updateMessageInTree(next, answerId, message);
        }
        return next;
      });
      // Reopening may have loaded only an earlier ancestor. A newer local
      // turn has its own leaf outside this path and stays selected.
      setActiveLeafId(leaf => !leaf || path.some(m => m.id === leaf) ? answerId : leaf);
    } catch (err) {
      if (selection === selectSeqRef.current) {
        console.error('Failed to reload saved answer:', err);
        toast.error(t('chatLoadError'));
      }
    }
  }, [setMessageTree, setActiveLeafId, t, toast]);

  const [runningTarget, setRunningTarget] = useState<{ chatId: string; turnId: string } | null>(null);
  const onBusy = useCallback((chatId: string, turnId: string) => {
    toast.error(t('chatTurnBusy'), {
      action: { label: t('chatTurnOpenRunning'), onClick: () => {
        setRunningTarget({ chatId, turnId });
        onOpenRunningTurn?.(chatId);
        turns?.open(chatId, turnId);
      } },
    });
  }, [onOpenRunningTurn, turns, toast, t]);

  // Compose: SSE streaming
  const stream = useChatStream({
    agent, currentKb, files, enhance,
    reasoningEnabled, webSearchEnabled, reasoningLevel, language,
    setMessageTree, messageTreeRef, setActiveLeafId,
    activeChatIdRef, currentKbIdRef, setActiveChatId: setActiveChatIdFromStream, onFirstSend, addChat,
    fetchChats, fetchChatsTimerRef, reconcileAnswer,
    onJoinRequired, onReadOnly, t, turns, onBusy,
  });
  const { loading: submitting, chatAbortRef, leaveChat } = stream;
  const marker = useChatTurnMarker(activeChatId);
  const [presented, setPresented] = useState<{ chatId: string; turnId: string; saved: boolean; stopping?: boolean } | null>(null);
  const currentTurn = presented?.chatId === activeChatId && presented.turnId === marker?.turn?.id ? presented : null;
  const runningTurnId = marker?.turn?.status === 'running' && !currentTurn?.saved ? marker.turn.id : null;
  const awaitingSettlement = currentTurn && !currentTurn.saved && marker?.turn?.status !== 'running';
  const detachedTurnPending = runningTurnId !== null || !!awaitingSettlement;
  const loading = submitting || detachedTurnPending;

  const stopTurn = useCallback(() => {
    if (!activeChatId || activeChatIdRef.current !== activeChatId || !runningTurnId) return;
    void turns?.cancel(activeChatId, runningTurnId).catch(() => toast.error(t('chatTurnStopFailed')));
  }, [activeChatId, runningTurnId, turns, toast, t]);

  // Cleanup timers and abort in-flight SSE on unmount. The ref *objects* are
  // captured locally so the cleanup reads their latest .current at unmount
  // (the timers/abort controller are assigned after mount).
  useEffect(() => {
    const fetchChatsTimer = fetchChatsTimerRef;
    const forkFocusTimer = forkFocusTimerRef;
    const chatAbort = chatAbortRef;
    unmountedRef.current = false;
    return () => {
      // A branch still being made must not load or send once the view is gone.
      unmountedRef.current = true;
      clearTimeout(fetchChatsTimer.current);
      clearTimeout(forkFocusTimer.current);
      chatAbort.current?.abort();
    };
  }, [chatAbortRef]);

  // Textarea height: sized by the design-system composer itself
  // (`field-sizing: content` in PromptInputAdaptiveTextarea, 22.09.2026) —
  // writing an explicit height here fought that and made the one-line /
  // multi-line switch flicker.

  /* Opening a chat — an old one or a new one — puts the caret in the prompt
     field, as chat apps do: the next thing a user does there is type, and a
     keyboard user would otherwise have to travel from the history to it. Only
     with a fine pointer (mouse, trackpad): on a touch screen focusing the
     field raises the on-screen keyboard over the chat just opened. After a
     frame, because the field of a chat that was not on screen is not mounted
     yet when the handler runs. */
  const focusPrompt = useCallback(() => {
    if (typeof window.matchMedia !== 'function' || !window.matchMedia('(pointer: fine)').matches) return;
    requestAnimationFrame(() => textareaRef.current?.focus());
  }, []);

  // Resolves true once the chat's messages are on screen. False for a load
  // that failed, or that a later selection (or a new chat) overtook: its late
  // response must not install one chat's messages under another's id.
  const selectedChat = useRef<ChatEntry | null>(null);
  // The refused regenerate whose error bubble is on screen: its retry repeats the same request.
  const failedRegenerate = useRef<RegenerateAttempt | null>(null);
  // The completion the loaded transcript is known to contain.
  const loadedTurn = useRef<ChatTurnSummary | null>(null);
  // The active chat's messages could not be loaded: its screen is empty and
  // sending is locked; selecting it again retries.
  const [chatLoadStatus, setChatLoadStatus] = useState<'idle' | 'loading' | 'failed' | 'missing'>('idle');
  const chatLoadFailed = chatLoadStatus === 'failed' || chatLoadStatus === 'missing';
  const handleSelectChat = useCallback(async (chat: ChatEntry, opts?: { carryDraft?: boolean }): Promise<boolean> => {
    if (chat.type !== 'agent') alignKbPreviewWithChat(chat);
    leaveChat();
    failedRegenerate.current = null;
    if (chat.seq !== undefined || !turns?.marker(chat.id)) turns?.observeRows([chat], nextChatRead());
    turns?.resumeRead(chat.id);
    selectedChat.current = chat;
    setActiveChatId(chat.id);
    // A branch takes the text that was being sent or edited along; any other
    // chat shows its own draft.
    if (opts?.carryDraft) draft.rekey(draftKeyFor(null, chat.id));
    else draft.switchTo(draftKeyFor(null, chat.id));
    // The send lock covers the load; an earlier failure is no longer this chat's.
    chatSwitchingRef.current = true;
    setChatLoadStatus('loading');
    const seq = ++selectSeqRef.current;
    const overtaken = () => seq !== selectSeqRef.current || activeChatIdRef.current !== chat.id;
    const known = turns?.marker(chat.id)?.turn;
    loadedTurn.current = null;
    try {
      pendingTranscript.current = chat.type === 'agent' && turns ? turns.readAgentMessages(chat.id) : fetchChatMessages(chat.id);
      const rawMessages = await pendingTranscript.current;
      if (overtaken()) return false;
      const newTree = buildMessageMap(rawMessages);
      const hint = turns?.marker(chat.id);
      const turn = hint?.turn;
      const hasRunningAnswer = rawMessages.some(message => message.turnStatus === 'running');
      if (chat.type === 'agent') {
        turns?.open(chat.id, undefined, rawMessages);
      } else if (turn?.status === 'running' || turn?.approvalPending || (turn && hint?.unread) || hasRunningAnswer || (!turn && rawMessages.some(message => message.turnStatus))) {
        const turnId = turn?.status === 'running' || !hasRunningAnswer ? turn?.id : undefined;
        turns?.open(chat.id, turnId, rawMessages, turn?.status === 'running' && hint?.unread);
      } else if (turn && known?.id === turn.id && known.revision === turn.revision) {
        loadedTurn.current = turn;
        // It may still say "unsaved" from before the chat was left.
        setPresented(null);
      }
      setMessageTree(newTree);
      setTranscriptKey(k => k + 1);
      setActiveLeafId(findDefaultLeaf(newTree));
      setChatLoadStatus('idle');
      chatSwitchingRef.current = false;
      return true;
    } catch (err: unknown) {
      if (overtaken()) return false;
      console.error('Failed to load chat messages:', err);
      toast.error(t('chatLoadError'));
      // The id and URL stay (selecting the chat again or a reload retries),
      // but the previous chat's messages go and the send lock stays until a
      // chat loads or a new one starts: nothing may be sent into this chat on
      // top of another chat's messages.
      setMessageTree(new Map());
      setTranscriptKey(k => k + 1);
      setActiveLeafId(null);
      setChatLoadStatus(axios.isAxiosError(err) && err.response?.status === 404 ? 'missing' : 'failed');
      return false;
    } finally {
      if (seq === selectSeqRef.current) pendingTranscript.current = null;
    }
  }, [leaveChat, setActiveChatId, setMessageTree, setActiveLeafId, draft, toast, t, turns]);

  // The store only publishes data for this chat. The selection guard also
  // covers work already queued when the user selected another transcript.
  useEffect(() => {
    if (!turns || !activeChatId || chatLoadStatus !== 'idle' || !chatVisible) return;
    const selection = selectSeqRef.current;
    const target = runningTarget?.chatId === activeChatId ? runningTarget : null;
    let last: ReadonlyMap<string, TurnAnswer> | undefined;
    const present = () => {
      if (selection !== selectSeqRef.current || activeChatIdRef.current !== activeChatId || chatSwitchingRef.current) return;
      const answers = turns.chatAnswers(activeChatId);
      if (!answers || answers === last) return;
      const changed = [...answers.values()].filter(answer => last?.get(answer.turnId) !== answer);
      last = answers;
      const latest = turns.marker(activeChatId)?.turn?.id;
      const current = latest ? answers.get(latest) : undefined;
      setMessageTree(prev => changed.reduce(mergeTurnAnswer, prev));
      const requestedAnswerId = target && answers.get(target.turnId)?.answerId;
      if (requestedAnswerId) {
        setActiveLeafId(requestedAnswerId);
        setRunningTarget(pending => pending === target ? null : pending);
      } else if (current?.answerId) {
        const { answerId, questionId, optimisticAnswer, persistedPath } = current;
        setActiveLeafId(leaf => {
          if (leaf === optimisticAnswer?.id || leaf === questionId || (!leaf && persistedPath?.length)
            || (leaf?.startsWith('temp-error-') && persistedPath?.length)) return answerId;
          // A resumed agent turn answers the paused one's question: it takes the paused answer's place
          // directly. In an agent chat every answer to one question is a run of the same turn (regenerate
          // and edit open a branch chat); a topic chat's sibling the reader shows stays.
          if (isAgentChat && leaf && questionId && leaf !== answerId && messageTreeRef.current.get(leaf)?.parentMessageId === questionId) return answerId;
          // Another device can add a new turn under the last visible answer.
          if (persistedPath?.at(-2)?.id === questionId && persistedPath?.at(-3)?.id === leaf) return answerId;
          return leaf;
        });
      }
      if (current) setPresented(prev => {
        const next = { chatId: activeChatId, turnId: current.turnId, saved: current.saved, stopping: current.stopping };
        return prev?.chatId === next.chatId && prev.turnId === next.turnId && prev.saved === next.saved && prev.stopping === next.stopping ? prev : next;
      });
    };
    const unsubscribe = turns.subscribeAnswers(activeChatId, present);
    present();
    if (target && !turns.chatAnswers(activeChatId)?.get(target.turnId)) turns.open(activeChatId, target.turnId);
    return unsubscribe;
  }, [turns, activeChatId, chatLoadStatus, chatVisible, transcriptKey, setMessageTree, setActiveLeafId, runningTarget, messageTreeRef, isAgentChat]);

  const latestTurn = marker?.turn;
  useEffect(() => {
    if (!chatVisible || chatLoadStatus !== 'idle' || !activeChatId || !latestTurn || !turns) return;
    const local = turns.chatAnswers(activeChatId)?.get(latestTurn.id);
    const loaded = loadedTurn.current;
    if (!local && loaded?.id === latestTurn.id && loaded.revision === latestTurn.revision) return;
    if (!local || (latestTurn.status !== 'running' && local.revision !== latestTurn.revision)) {
      turns.open(activeChatId, latestTurn.id);
    }
  }, [turns, activeChatId, chatVisible, chatLoadStatus, latestTurn]);

  // Key the acknowledgement to the rendered completion. Replay frames and
  // unrelated edits can change the transcript without changing this revision.
  const displayedRevision = chatVisible && chatLoadStatus === 'idle' && activeChatId && marker?.unread
    ? turns?.revisionShown(activeChatId, messages)
    : undefined;
  const markShownTurnRead = useCallback((signal?: AbortSignal) => {
    if (document.visibilityState !== 'hidden' && activeChatId && displayedRevision !== undefined) {
      void turns?.markRead(activeChatId, displayedRevision, signal);
    }
  }, [turns, activeChatId, displayedRevision]);

  useEffect(() => {
    if (transcriptKey && chatLoadStatus === 'idle' && selectedChat.current) focusPrompt();
  }, [transcriptKey, chatLoadStatus, focusPrompt]);

  const retryChatLoad = useCallback(() => {
    if (selectedChat.current) void handleSelectChat(selectedChat.current);
  }, [handleSelectChat]);

  const handleNewChat = useCallback(() => {
    leaveChat();
    failedRegenerate.current = null;
    selectedChat.current = null;
    pendingTranscript.current = null;
    // Drops a chat still loading: its late messages must not fill the new
    // chat, and its send lock must not block it.
    selectSeqRef.current++;
    chatSwitchingRef.current = false;
    setChatLoadStatus('idle');
    setActiveChatId(null);
    draft.switchTo(draftKeyFor(agent ? null : currentKbIdRef.current, null));
    setPendingRoleId(null);
    setRoleStart(null);
    setMessageTree(new Map());
    setActiveLeafId(null);
    setEditingMessageId(null);
    focusPrompt();
  }, [agent, leaveChat, setActiveChatId, setMessageTree, setActiveLeafId, draft, focusPrompt]);

  const handleDeleteChat = useCallback(async (id: string, e: React.MouseEvent) => {
    e.stopPropagation();
    if (!await showConfirm(t('confirmDeleteChat'), undefined, { tone: 'destructive', confirmLabel: t('delete') })) return;
    let snapshot: ChatEntry[] = [];
    setChats(prev => { snapshot = prev; return prev.filter(c => c.id !== id); });
    if (activeChatIdRef.current === id) {
      handleNewChat();
    }
    try {
      await axios.delete(`${API_BASE_URL}/api/chats/${id}`);
      // Only now: a chat that comes back keeps its text.
      draft.drop(draftKeyFor(null, id));
    } catch {
      setChats(snapshot);
      toast.error(t('deleteChatError'));
    }
  }, [handleNewChat, draft, showConfirm, t, toast]);

  // Batch delete from the history selection mode: one confirmation, optimistic
  // removal, and only the chats whose DELETE failed come back.
  const handleDeleteChats = useCallback(async (ids: string[], onPending?: (ids: string[]) => void) => {
    if (ids.length === 0) return null;
    if (!await showConfirm(t('confirmDeleteChats').replace('{count}', String(ids.length)), undefined, { tone: 'destructive', confirmLabel: t('delete') })) return null;
    onPending?.(ids);
    let snapshot: ChatEntry[] = [];
    setChats(prev => { snapshot = prev; return prev.filter(c => !ids.includes(c.id)); });
    if (activeChatIdRef.current && ids.includes(activeChatIdRef.current)) handleNewChat();
    const results = await Promise.allSettled(ids.map(id => axios.delete(`${API_BASE_URL}/api/chats/${id}`)));
    const failed = new Set(ids.filter((_, i) => results[i].status === 'rejected'));
    for (const id of ids) if (!failed.has(id)) draft.drop(draftKeyFor(null, id));
    if (failed.size > 0) {
      setChats(prev => [...prev, ...snapshot.filter(c => failed.has(c.id))]
        .sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime()));
      toast.error(t('deleteChatError'));
    }
    return ids.filter(id => !failed.has(id));
  }, [handleNewChat, draft, showConfirm, t, toast]);

  // Rename from the history list: prompt with the current title, optimistic
  // update, roll back on a failed PATCH.
  const handleRenameChat = useCallback(async (id: string, currentTitle: string, onPending?: (title: string) => void): Promise<ChatRenameOutcome> => {
    const next = await showPrompt(t('renameChatPrompt'), currentTitle, t('renameChat'));
    if (next === null) return { status: 'cancelled' };
    const title = next.trim();
    if (!title || title === currentTitle) return { status: 'cancelled' };
    onPending?.(title);
    setChats(prev => prev.map(c => c.id === id ? { ...c, title } : c));
    try {
      await axios.patch(`${API_BASE_URL}/api/chats/${id}`, { title });
    } catch {
      setChats(prev => prev.map(c => c.id === id && c.title === title ? { ...c, title: currentTitle } : c));
      toast.error(t('renameChatError'));
      return { status: 'failed' };
    }
    return { status: 'renamed', title };
  }, [showPrompt, t, toast]);

  // Orchestrating send: clears input, resets UI state, delegates to stream
  // hook. `attachments` are files already on the server: the composer's
  // uploads (useComposerUploads) or an edited question's attachments. Resolves to whether the turn was sent, so the
  // composer keeps its files when it was not (PromptInput clears them only
  // after a send that did not throw).
  const handleSendMessage = useCallback(async (e: React.FormEvent | React.KeyboardEvent, submitted?: ComposerSubmission): Promise<boolean> => {
    e.preventDefault();
    if (chatLoadFailed) {
      // Otherwise the send would just do nothing: say why again.
      toast.error(t('chatLoadError'));
      return false;
    }
    if ((!currentKb && !agent) || loading || chatSwitchingRef.current) return false;

    const { text, revision, attachments = [], uploadStart } = submitted ?? { text: draft.get(), revision: draft.getRevision() };
    // The first question typed into a fork of an agent chat names the answer it was forked at.
    const anchor = forkAnchor.current;
    forkAnchor.current = null;
    const parentId = submitted?.parentId !== undefined ? submitted.parentId
      : agent && anchor && anchor.chatId === activeChatIdRef.current && anchor.messageId === activeLeafId ? anchor.messageId : undefined;
    const userMessage = (uploadStart ?? text).trim();
    if (!userMessage) return false;

    // Guard: require a sendable source selection before clearing input
    // (at least one selected file — unless the caller may not select at all).
    if (!agent && !chatSourceSelection(currentKb, files).canSend) return false;

    const sendOpts = {
      ...(attachments.length > 0 ? { attachmentIds: attachments.map(a => a.userFileId), attachments } : {}),
      ...(pendingRoleId ? { roleId: pendingRoleId } : {}),
    };

    // Both blob conversion and branch creation can finish after another edit.
    // An upload-only start sends the topic's instruction, not the composer's text.
    let clearedRevision: number | undefined;
    if (uploadStart == null && draft.getRevision() === revision && draft.get() === text) {
      draft.set('');
      clearedRevision = draft.getRevision();
    }
    setEditingMessageId(null);
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
    }

    // Delegate actual streaming to useChatStream. A turn the server refused
    // (e.g. the attachments together exceed the budget) reports false, so the
    // composer keeps its attachments for a retry.
    // Resolves as soon as the server accepted the turn, not when the answer
    // has finished streaming: the composer clears its attachments on that.
    const selection = selectSeqRef.current;
    const origin = draft.getKey();
    // Until the server stored the question its text is in no draft (cleared
    // here, never in the composer, or replaced by newer typing): a session that
    // ends now (the request fails with a 401) takes it along from here.
    const inflight = uploadStart == null && (clearedRevision !== undefined || draft.get() !== text)
      ? draft.markInflight(text) : null;
    return new Promise<boolean>(resolve => {
      const settle = (accepted: boolean) => {
        if (inflight) draft.clearInflight(inflight);
        resolve(accepted);
      };
      Promise.resolve(stream.handleSendMessage(e, userMessage, activeLeafId, parentId, { ...sendOpts, onAccepted: () => { failedRegenerate.current = null; settle(true); } }))
        .then(accepted => {
          // The question was not stored: give the user their text back too —
          // unless they moved to another chat or edited the draft meanwhile.
          // A text that never was in the composer (an edited question) comes
          // back only into an empty one.
          if (!accepted && uploadStart == null) {
            if (selection !== selectSeqRef.current) draft.restore(origin, text);
            else if (clearedRevision !== undefined ? draft.getRevision() === clearedRevision : !draft.hasText()) draft.set(text);
          }
          settle(accepted);
        }, () => settle(false));
    });
  }, [draft, agent, currentKb, loading, files, activeLeafId, stream, pendingRoleId, chatLoadFailed, toast, t]);

  /**
   * A role card on the start page: a NEW chat in `start.roleId` (null = the
   * active role, the card of the default role). An instruction sent at once
   * goes out here; a prefilled one waits in the input field; the input-field
   * and file cards leave the start to the user (ChatView shows the card's
   * upload area for `kind: 'file'`). The role travels with the first turn.
   */
  const startRoleChat = useCallback((start: RoleStart) => {
    if (!currentKb || loading) return;
    handleNewChat();
    setPendingRoleId(start.roleId);
    setRoleStart(start);
    const text = start.kind === 'task' ? start.text.trim() : '';
    if (!text || !start.send || !chatSourceSelection(currentKb, files).canSend) {
      if (text) draft.set(text);
      if (start.kind !== 'file') requestAnimationFrame(() => textareaRef.current?.focus());
      return;
    }
    const e = { preventDefault: () => undefined } as unknown as React.FormEvent;
    const selection = selectSeqRef.current;
    void Promise.resolve(stream.handleSendMessage(e, text, null, null, start.roleId ? { roleId: start.roleId } : {})).then(accepted => {
      if (!accepted && selection === selectSeqRef.current && !draft.get()) draft.set(text);
    });
  }, [currentKb, loading, files, handleNewChat, stream, draft]);

  // The role of the chat on screen: the open chat's, or the pending one of a new chat.
  const chatRoleId = activeChatId ? (chats.find(c => c.id === activeChatId)?.roleId ?? null) : pendingRoleId;

  const handleStartEdit = useCallback((messageId: string) => {
    setEditingMessageId(messageId);
  }, []);

  /**
   * Every way of taking a conversation elsewhere opens a NEW chat (POST
   * /api/chats/{id}/branch), which joins the history with the branch icon and
   * opens; the original chat stays as it was:
   *  - „Verzweigen" on an answer — branched at that answer, ready for a
   *    different follow-up;
   *  - „Antwort neu generieren" — branched at the question, which the branch
   *    then answers (handleRegenerate; a failed answer is retried in place);
   *  - editing a question — branched at the turn before it (an empty branch
   *    for the first question), where the edit is then sent.
   * Resolves to the id of the copied message (undefined for an empty branch),
   * or null when branching failed (a toast says so).
   */
  const openBranch = useCallback(async (messageId: string | null): Promise<string | undefined | null> => {
    const chatId = activeChatIdRef.current;
    // While a chat loads, the id is already the new chat's and the screen
    // still shows the old one: a branch would copy the wrong chat.
    if (!chatId || chatSwitchingRef.current || (messageId && isTempMessageId(messageId))) return null;
    const selection = selectSeqRef.current;
    try {
      const res = await axios.post(`${API_BASE_URL}/api/chats/${chatId}/branch`, messageId ? { messageId } : {});
      const { copiedMessageId, workspaceOmitted, ...branch } = res.data as ChatEntry & { copiedMessageId?: string; workspaceOmitted?: boolean };
      if (workspaceOmitted) toast.info(t('chatBranchWithoutFiles'));
      addChat(branch);
      // The user went elsewhere while the branch was made (another chat, a new
      // one, another view): it joins the history, but must not pull them back
      // or send into it.
      if (activeChatIdRef.current !== chatId || selection !== selectSeqRef.current || unmountedRef.current) {
        agent?.onBranched?.(branch, false);
        return null;
      }
      // An agent chat is a URL of its own: the frame moves there before the branch loads.
      agent?.onBranched?.(branch, true);
      // Failed (toasted; the branch stays open, empty and locked) or
      // overtaken by another selection: the caller must not send.
      if (!(await handleSelectChat(branch, { carryDraft: true })) || unmountedRef.current) return null;
      return copiedMessageId;
    } catch (err: unknown) {
      console.error('Failed to branch chat:', err);
      toast.error(t('chatBranchFailed'));
      return null;
    }
  }, [activeChatIdRef, handleSelectChat, toast, t, addChat, agent]);

  const handleEditSubmit = useCallback(async (messageId: string, newContent: string) => {
    const msg = messageTreeRef.current.get(messageId);
    if (!msg || !newContent.trim()) return;
    setEditingMessageId(null);
    // The edited question goes out on its own: the composer's unsent text is a
    // follow-up, and it moves into the branch with it.
    const chatId = activeChatIdRef.current;
    const copied = await openBranch(msg.parentMessageId ?? null);
    if (copied === null) {
      // Not branched: the edit stays at hand unless the composer has text.
      if (activeChatIdRef.current === chatId && !draft.hasText()) draft.set(newContent);
      return;
    }
    // The first question belongs at the root of its empty branch. No revision
    // matches, so the composer keeps its text.
    const branchId = activeChatIdRef.current;
    const sent = await handleSendMessage({ preventDefault() {} } as React.FormEvent,
      { parentId: copied ?? null, text: newContent, revision: -1, attachments: msg.attachments });
    // Not sent before it left (no source selected, a turn running): the edit
    // waits in the branch's composer, if that is empty.
    if (!sent && activeChatIdRef.current === branchId) draft.restore(draftKeyFor(null, branchId), newContent);
  }, [messageTreeRef, draft, openBranch, handleSendMessage]);

  const handleForkFromMessage = useCallback(async (messageId: string) => {
    const copied = await openBranch(messageId);
    if (copied === null) return;
    if (copied && activeChatIdRef.current) forkAnchor.current = { chatId: activeChatIdRef.current, messageId: copied };
    forkFocusTimerRef.current = setTimeout(() => textareaRef.current?.focus(), 50);
  }, [openBranch, activeChatIdRef]);

  /**
   * "Antwort neu generieren" — a second answer under the SAME question.
   *
   * This deliberately does NOT go through the composer: re-typing the
   * question and re-sending it made the backend persist a second copy of it.
   * The new answer goes into a branch chat instead (openBranch), so a chat
   * never holds two versions of a turn.
   */
  // The requests of retries that may have reached the server: the next click repeats the same one.
  const failedRetries = useRef(new Map<string, RegenerateSend>());
  const regenerating = useRef(new Set<string>());
  const handleRegenerate = useCallback(async (aiMessageId: string) => {
    if (detachedTurnPending || chatSwitchingRef.current || regenerating.current.has(aiMessageId)) return;
    regenerating.current.add(aiMessageId);
    // A legacy send resolves only when its stream ends: by then the guard may belong to a newer click.
    let guarded = true;
    const release = () => {
      if (guarded) regenerating.current.delete(aiMessageId);
      guarded = false;
    };
    try {
      const failed = failedRegenerate.current;
      let attempt = failed?.send.refusedAnswerId === aiMessageId ? failed : null;
      if (!attempt) {
        const aiMsg = messageTreeRef.current.get(aiMessageId);
        if (!aiMsg || aiMsg.role !== 'ai' || isTempMessageId(aiMessageId)) return;

        // A display-only enhanced message can sit between the answer and its question.
        const userMessageId = nearestPersistedAncestorId(messageTreeRef.current, aiMsg.parentMessageId);
        const userMsg = userMessageId ? messageTreeRef.current.get(userMessageId) : undefined;
        if (!userMessageId || userMsg?.role !== 'user') return;

        // "Erneut versuchen": a failed answer is no version worth keeping, so the
        // new one takes its place in this chat and goes on with what was done.
        // Not once the chat went on after it: then it is answered anew in a branch.
        if (aiMsg.turnStatus === 'failed' && isLastOwnAnswer(messageTreeRef.current, aiMessageId, selectedChat.current)) {
          const chatId = activeChatIdRef.current;
          const send = failedRetries.current.get(aiMessageId) ?? {};
          const accepted = await stream.handleSendMessage({ preventDefault() {} } as React.FormEvent, userMsg.content, userMessageId, undefined,
            { retryOf: { aiMessageId, userMessageId }, regenerateRetry: send, onAccepted: release });
          if (accepted) failedRetries.current.delete(aiMessageId);
          else if (send.refusal && activeChatIdRef.current === chatId) {
            // Refused: a new click is a new request. Without an answer it may have arrived.
            failedRetries.current.set(aiMessageId, send.ambiguous ? { request: send.request } : {});
            toast.error(send.refusal);
          }
          return;
        }

        const questionId = await openBranch(userMessageId);
        if (!questionId) return;
        attempt = { questionId, text: userMsg.content, send: {} };
      }

      const { questionId, text, send } = attempt;
      const accepted = await stream.handleSendMessage(
        { preventDefault() {} } as React.FormEvent, text, questionId, undefined,
        {
          regenerateOf: { aiMessageId: questionId, userMessageId: questionId }, regenerateRetry: send,
          onAccepted: () => { failedRegenerate.current = null; release(); },
        },
      );
      if (!accepted && send.refusedAnswerId) failedRegenerate.current = attempt;
    } finally {
      release();
    }
  }, [messageTreeRef, stream, openBranch, detachedTurnPending]);

  const handleFollowUpClick = useCallback((question: string) => {
    draft.set(question);
    void handleSendMessage({ preventDefault() {} } as React.FormEvent);
  }, [draft, handleSendMessage]);

  const handleFeedback = useCallback(async (messageId: string, feedback: 'positive' | 'negative' | null, comment?: string, details?: FeedbackDetails) => {
    const chatId = activeChatIdRef.current;
    if (!chatId) return;
    const path = currentKb ? `/api/kb/${currentKb.id}/chats` : '/api/library/chats';
    const url = `${API_BASE_URL}${path}/${chatId}/messages/${messageId}/feedback`;
    if (!await submitAnswerFeedback(url, feedback, comment, details, toast, t)) return;
    setMessageTree(prev => {
      const updated = new Map(prev);
      const msg = updated.get(messageId);
      if (msg) {
        updated.set(messageId, { ...msg, feedback, feedbackComment: comment, feedbackReason: details?.reason, feedbackShared: details?.copyChat });
      }
      return updated;
    });
  }, [currentKb, setMessageTree, t, toast]);

  return useMemo(() => ({
    // Message tree
    messageTree,
    setMessageTree,
    activeLeafId,
    setActiveLeafId,
    messages,
    // Editing
    editingMessageId,
    setEditingMessageId,
    // Input
    draft,
    loading,
    detachedTurnPending,
    canStopTurn: runningTurnId !== null,
    stoppingTurn: !!currentTurn?.stopping,
    stopTurn,
    markShownTurnRead,
    // Chat history
    chats,
    historySnapshot,
    setChats,
    activeChatId,
    chatLoadStatus,
    chatLoadFailed,
    setActiveChatId,
    // Refs
    textareaRef,
    selectionGeneration: selectSeqRef,
    transcriptKey,
    // Handlers
    handleSelectChat,
    retryChatLoad,
    handleNewChat,
    handleDeleteChat,
    handleRenameChat,
    handleDeleteChats,
    handleSendMessage,
    handleStartEdit,
    handleEditSubmit,
    handleForkFromMessage,
    handleRegenerate,
    handleFollowUpClick,
    handleFeedback,
    fetchChats,
    // Roles
    chatRoleId,
    roleStart,
    startRoleChat,
  }), [
    chatRoleId,
    roleStart,
    startRoleChat,
    messageTree,
    setMessageTree,
    activeLeafId,
    setActiveLeafId,
    messages,
    setActiveChatId,
    editingMessageId,
    draft,
    loading,
    detachedTurnPending,
    runningTurnId,
    currentTurn?.stopping,
    stopTurn,
    markShownTurnRead,
    chats,
    historySnapshot,
    activeChatId,
    chatLoadStatus,
    chatLoadFailed,
    transcriptKey,
    handleSelectChat,
    retryChatLoad,
    handleNewChat,
    handleDeleteChat,
    handleRenameChat,
    handleDeleteChats,
    handleSendMessage,
    handleStartEdit,
    handleEditSubmit,
    handleForkFromMessage,
    handleRegenerate,
    handleFollowUpClick,
    handleFeedback,
    fetchChats,
  ]);
}
