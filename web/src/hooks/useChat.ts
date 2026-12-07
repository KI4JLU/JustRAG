import { userErrorMessage } from '../utils/userErrors';
import { useState, useEffect, useRef, useMemo, useCallback } from 'react';
import axios from 'axios';
import type { Message, MessageSource, MessageVerification, StructuredTable, KnowledgeBase, FileEntry, ChatEntry, ChatListEntry, MessageConflict, MessageAttachment, TrajectoryEvent, FeedbackDetails } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';

import { useModalContext } from '../contexts/ModalContext';
import { useToast } from '../contexts/ToastContext';
import { nextChatRead } from '../utils/chatReadSequence';
import { chatSourceSelection } from '../utils/kbAccess';
import { addMessageToTree, updateMessageInTree, buildMessageMap, getPathToRoot, findDefaultLeaf, isTempMessageId, nearestPersistedAncestorId } from '../utils/messageTree';
import { createComposerDraft } from './composerDraft';
import { useMessageTree } from './useMessageTree';
import { useChatStream } from './useChatStream';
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

interface RawChatMessage {
  id: string;
  createdAt?: string;
  parentMessageId?: string | null;
  role: 'user' | 'ai';
  content: string;
  sources?: string | MessageSource[];
  isEnhanced?: boolean;
  reasoning?: string;
  feedback?: 'positive' | 'negative' | null;
  feedbackReason?: FeedbackDetails['reason'];
  feedbackShared?: boolean;
  verification?: MessageVerification | null;
  traceId?: string | null;
  structured_table?: StructuredTable | null;
  conflicts?: MessageConflict[];
  attachments?: MessageAttachment[];
  trajectory?: TrajectoryEvent[];
}

async function fetchChatMessages(chatId: string): Promise<Message[]> {
  const res = await axios.get<RawChatMessage[]>(`${API_BASE_URL}/api/chats/${chatId}/messages`);
  return res.data.map((m) => ({
    id: m.id,
    createdAt: m.createdAt,
    parentMessageId: m.parentMessageId || undefined,
    role: m.role,
    content: m.content,
    sources: typeof m.sources === 'string' ? (() => { try { return JSON.parse(m.sources as string); } catch { return []; } })() : m.sources,
    isEnhanced: m.isEnhanced,
    reasoning: m.reasoning,
    feedback: m.feedback,
    ...(m.feedbackReason ? { feedbackReason: m.feedbackReason } : {}),
    ...(m.feedbackShared ? { feedbackShared: true } : {}),
    verification: m.verification ?? null,
    traceId: m.traceId ?? null,
    structured_table: m.structured_table ?? null,
    conflicts: m.conflicts,
    ...(m.trajectory?.length ? { trajectory: m.trajectory } : {}),
    ...(m.attachments?.length ? { attachments: m.attachments } : {}),
  }));
}

export type ChatRenameOutcome =
  | { status: 'renamed'; title: string }
  | { status: 'cancelled' | 'failed' };

interface UseChatParams {
  currentKb: KnowledgeBase | null;
  files: FileEntry[];
  enhance: 'rewrite' | 'expand' | 'spell' | null;
  reasoningEnabled: boolean;
  /** `undefined` omits `webSearch` from the chat request (gate closed). */
  webSearchEnabled: boolean | undefined;
  reasoningLevel: 'low' | 'medium' | 'high';
  onInsert?: (row: ChatListEntry) => void;
  onResearchLoaded?: () => void;
  onJoinRequired?: (kb: KnowledgeBase) => void;
  onReadOnly?: (kb: KnowledgeBase) => void;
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
  currentKb, files, enhance,
  reasoningEnabled, webSearchEnabled, reasoningLevel,
  onResearchLoaded, onInsert, onJoinRequired, onReadOnly,
}: UseChatParams) {
  const { language, t } = useTheme();

  const { showConfirm, showPrompt } = useModalContext();
  const toast = useToast();

  // Compose: message tree state and navigation
  const tree = useMessageTree();
  const {
    messageTree, setMessageTree, messageTreeRef,
    activeLeafId, setActiveLeafId, messages,
  } = tree;

  // Editing state
  const [editingMessageId, setEditingMessageId] = useState<string | null>(null);

  const [draft] = useState(createComposerDraft);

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

  // Research session loaded from history
  const [loadedResearchSession, setLoadedResearchSession] = useState<{
    id: string; goal: string; report: string; findings: { content: string; sources: { fileName: string; fileId: string; pages?: number[] }[]; relevanceScore: number }[];
  } | null>(null);

  const fetchChats = useCallback(async (kbId: string, signal?: AbortSignal) => {
    try {
      const revision = nextChatRead();
      const res = await axios.get<ChatEntry[]>(`${API_BASE_URL}/api/kb/${kbId}/chats`, { signal });
      if (signal?.aborted || currentKbIdRef.current !== kbId) return;
      setHistorySnapshot({ rows: res.data, revision });
      setChats(res.data);
    } catch (err: unknown) {
      if (axios.isCancel(err)) return;
      console.error('Failed to fetch chats:', err);
      toast.error(t('chatListLoadError'));
    }
  }, [toast, t]);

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

  // Compose: SSE streaming
  const stream = useChatStream({
    currentKb, files, enhance,
    reasoningEnabled, webSearchEnabled, reasoningLevel, language,
    setMessageTree, messageTreeRef, setActiveLeafId,
    activeChatIdRef, currentKbIdRef, setActiveChatId, addChat,
    fetchChats, fetchChatsTimerRef, reconcileAnswer,
    onJoinRequired, onReadOnly, t,
  });
  const { loading, chatAbortRef, leaveChat } = stream;

  // Cleanup timers and abort in-flight SSE on unmount. The ref *objects* are
  // captured locally so the cleanup reads their latest .current at unmount
  // (the timers/abort controller are assigned after mount).
  useEffect(() => {
    const fetchChatsTimer = fetchChatsTimerRef;
    const forkFocusTimer = forkFocusTimerRef;
    const chatAbort = chatAbortRef;
    return () => {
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
  // The active chat's messages could not be loaded: its screen is empty and
  // sending is locked; selecting it again retries.
  const [chatLoadStatus, setChatLoadStatus] = useState<'idle' | 'loading' | 'failed' | 'missing'>('idle');
  const chatLoadFailed = chatLoadStatus === 'failed' || chatLoadStatus === 'missing';
  const handleSelectChat = useCallback(async (chat: ChatEntry): Promise<boolean> => {
    alignKbPreviewWithChat(chat);
    if (chat.type === 'research') {
      try {
        const res = await axios.get(`${API_BASE_URL}/api/chats/${chat.id}/messages`);
        const msgs = Array.isArray(res.data) ? res.data : [];
        const userMsg = msgs.find((m: RawChatMessage) => m.role === 'user');
        const aiMsg = msgs.find((m: RawChatMessage) => m.role === 'ai');
        const goal = userMsg?.content || '';
        const report = aiMsg?.content || '';
        type ResearchFinding = { content: string; sources: { fileName: string; fileId: string; pages?: number[] }[]; relevanceScore: number };
        let findings: ResearchFinding[] = [];
        try {
          findings = aiMsg?.sources ? (typeof aiMsg.sources === 'string' ? JSON.parse(aiMsg.sources) : aiMsg.sources) as ResearchFinding[] : [];
        } catch { findings = []; }
        setLoadedResearchSession({ id: chat.id, goal, report, findings });
        onResearchLoaded?.();
      } catch (err: unknown) {
        console.error('Failed to load research session:', err);
        toast.error(t('researchLoadError'));
      }
      return false;
    }

    leaveChat();
    selectedChat.current = chat;
    setActiveChatId(chat.id);
    // The send lock covers the load; an earlier failure is no longer this chat's.
    chatSwitchingRef.current = true;
    setChatLoadStatus('loading');
    const seq = ++selectSeqRef.current;
    const overtaken = () => seq !== selectSeqRef.current || activeChatIdRef.current !== chat.id;
    try {
      pendingTranscript.current = fetchChatMessages(chat.id);
      const rawMessages = await pendingTranscript.current;
      if (overtaken()) return false;
      const newTree = buildMessageMap(rawMessages);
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
  }, [onResearchLoaded, leaveChat, setActiveChatId, setMessageTree, setActiveLeafId, toast, t]);

  useEffect(() => {
    if (transcriptKey && chatLoadStatus === 'idle' && selectedChat.current) focusPrompt();
  }, [transcriptKey, chatLoadStatus, focusPrompt]);

  const retryChatLoad = useCallback(() => {
    if (selectedChat.current) void handleSelectChat(selectedChat.current);
  }, [handleSelectChat]);

  const handleNewChat = useCallback(() => {
    leaveChat();
    selectedChat.current = null;
    pendingTranscript.current = null;
    // Drops a chat still loading: its late messages must not fill the new
    // chat, and its send lock must not block it.
    selectSeqRef.current++;
    chatSwitchingRef.current = false;
    setChatLoadStatus('idle');
    setActiveChatId(null);
    setPendingRoleId(null);
    setRoleStart(null);
    setMessageTree(new Map());
    setActiveLeafId(null);
    setEditingMessageId(null);
    setLoadedResearchSession(null);
    focusPrompt();
  }, [leaveChat, setActiveChatId, setMessageTree, setActiveLeafId, focusPrompt]);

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
    } catch {
      setChats(snapshot);
      toast.error(t('deleteChatError'));
    }
  }, [handleNewChat, showConfirm, t, toast]);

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
    if (failed.size > 0) {
      setChats(prev => [...prev, ...snapshot.filter(c => failed.has(c.id))]
        .sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime()));
      toast.error(t('deleteChatError'));
    }
    return ids.filter(id => !failed.has(id));
  }, [handleNewChat, showConfirm, t, toast]);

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
    if (!currentKb || loading || chatSwitchingRef.current) return false;

    const { text, revision, attachments = [], parentId, uploadStart } = submitted ?? { text: draft.get(), revision: draft.getRevision() };
    const userMessage = (uploadStart ?? text).trim();
    if (!userMessage) return false;

    // Guard: require a sendable source selection before clearing input
    // (at least one selected file — unless the caller may not select at all).
    if (!chatSourceSelection(currentKb, files).canSend) return false;

    const sendOpts = {
      ...(attachments.length > 0 ? { attachmentIds: attachments.map(a => a.userFileId), attachments } : {}),
      ...(pendingRoleId ? { roleId: pendingRoleId } : {}),
    };

    // Both blob conversion and branch creation can finish after another edit.
    let clearedRevision: number | undefined;
    if (draft.getRevision() === revision && draft.get() === text) {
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
    return new Promise<boolean>(resolve => {
      Promise.resolve(stream.handleSendMessage(e, userMessage, activeLeafId, parentId, { ...sendOpts, onAccepted: () => resolve(true) }))
        .then(accepted => {
          // The question was not stored: give the user their text back too —
          // unless they moved to another chat or edited the draft meanwhile.
          if (!accepted && uploadStart == null && selection === selectSeqRef.current && draft.getRevision() === clearedRevision) draft.set(text);
          resolve(accepted);
        }, () => resolve(false));
    });
  }, [draft, currentKb, loading, files, activeLeafId, stream, pendingRoleId, chatLoadFailed, toast, t]);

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
      draft.set(text);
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
   *    then answers (handleRegenerate);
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
    try {
      const res = await axios.post(`${API_BASE_URL}/api/chats/${chatId}/branch`, messageId ? { messageId } : {});
      const { copiedMessageId, ...branch } = res.data as ChatEntry & { copiedMessageId?: string };
      addChat(branch);
      // The user went elsewhere while the branch was made: it joins the
      // history, but must not pull them back or send into it.
      if (activeChatIdRef.current !== chatId) return null;
      // Failed (toasted; the branch stays open, empty and locked) or
      // overtaken by another selection: the caller must not send.
      if (!(await handleSelectChat(branch))) return null;
      return copiedMessageId;
    } catch (err: unknown) {
      console.error('Failed to branch chat:', err);
      toast.error(t('chatBranchFailed'));
      return null;
    }
  }, [activeChatIdRef, handleSelectChat, toast, t, addChat]);

  const handleEditSubmit = useCallback(async (messageId: string, newContent: string) => {
    const msg = messageTreeRef.current.get(messageId);
    if (!msg || !newContent.trim()) return;
    setEditingMessageId(null);
    draft.set(newContent);
    const revision = draft.getRevision();
    const copied = await openBranch(msg.parentMessageId ?? null);
    if (copied === null) return;
    // The first question belongs at the root of its empty branch.
    await handleSendMessage({ preventDefault() {} } as React.FormEvent,
      { parentId: copied ?? null, text: newContent, revision, attachments: msg.attachments });
  }, [messageTreeRef, draft, openBranch, handleSendMessage]);

  const handleForkFromMessage = useCallback(async (messageId: string) => {
    if (await openBranch(messageId) === null) return;
    forkFocusTimerRef.current = setTimeout(() => textareaRef.current?.focus(), 50);
  }, [openBranch]);

  /**
   * "Antwort neu generieren" — a second answer under the SAME question.
   *
   * This deliberately does NOT go through the composer: re-typing the
   * question and re-sending it made the backend persist a second copy of it.
   * The new answer goes into a branch chat instead (openBranch), so a chat
   * never holds two versions of a turn.
   */
  const handleRegenerate = useCallback(async (aiMessageId: string) => {
    if (chatSwitchingRef.current) return;

    const aiMsg = messageTreeRef.current.get(aiMessageId);
    if (!aiMsg || aiMsg.role !== 'ai' || isTempMessageId(aiMessageId)) return;

    // An enhanced turn carries a display-only "✨ …" node between question and
    // answer, so the answer's parent is not always the persisted question.
    const userMessageId = nearestPersistedAncestorId(messageTreeRef.current, aiMsg.parentMessageId);
    if (!userMessageId) return;
    const userMsg = messageTreeRef.current.get(userMessageId);
    if (!userMsg || userMsg.role !== 'user') return;

    // A new answer is a new branch: copy the chat up to the question, then
    // have the branch answer its copy of it (regenerateOfMessageId naming
    // the question). The original keeps its answer untouched.
    const question = await openBranch(userMessageId);
    if (!question) return;
    await stream.handleSendMessage(
      { preventDefault: () => {} } as React.FormEvent,
      userMsg.content,
      question,
      undefined,
      { regenerateOf: { aiMessageId: question, userMessageId: question } },
    );
  }, [messageTreeRef, stream, openBranch]);

  const handleFollowUpClick = useCallback((question: string) => {
    draft.set(question);
    void handleSendMessage({ preventDefault() {} } as React.FormEvent);
  }, [draft, handleSendMessage]);

  const handleFeedback = useCallback(async (messageId: string, feedback: 'positive' | 'negative' | null, comment?: string, details?: FeedbackDetails) => {
    const chatId = activeChatIdRef.current;
    if (!chatId) return;
    const path = currentKb ? `/api/kb/${currentKb.id}/chats` : '/api/library/chats';
    try {
      await axios.post(`${API_BASE_URL}${path}/${chatId}/messages/${messageId}/feedback`,
        {
          feedback,
          ...(comment !== undefined ? { comment } : {}),
          ...(details?.reason ? { reason: details.reason } : {}),
          ...(details?.copyChat ? { copyChat: true } : {}),
          ...(details?.named ? { named: true } : {}),
          ...(details?.technicalKind ? { technicalKind: details.technicalKind } : {}),
        }
      );
      // Update local message tree
      setMessageTree(prev => {
        const updated = new Map(prev);
        const msg = updated.get(messageId);
        if (msg) {
          updated.set(messageId, { ...msg, feedback, feedbackComment: comment, feedbackReason: details?.reason, feedbackShared: details?.copyChat });
        }
        return updated;
      });
    } catch (error: unknown) {
      console.error('Failed to submit feedback', error);
      toast.error(userErrorMessage(error, t, { fallbackKey: 'feedbackError' }));
    }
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
    // Chat history
    chats,
    historySnapshot,
    setChats,
    activeChatId,
    chatLoadStatus,
    chatLoadFailed,
    setActiveChatId,
    // Research
    loadedResearchSession,
    setLoadedResearchSession,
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
    chats,
    historySnapshot,
    activeChatId,
    chatLoadStatus,
    chatLoadFailed,
    loadedResearchSession,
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
