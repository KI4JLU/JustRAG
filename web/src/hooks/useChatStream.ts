import { continuedSteps, withThinking } from '../chatTurns/toolSteps';
import { postAgentTurn } from '../chatTurns/agent';
import { useState, useRef, useCallback, useEffect } from 'react';
import type { Message, MessageSource, MessageVerification, StructuredTable, KnowledgeBase, FileEntry, ChatEntry, TrajectoryEvent, MessageConflict, MessageAttachment } from '../types';
import { API_BASE_URL, authFetch } from '../api';
import { HAPTIC_PATTERNS, triggerHaptic } from '../utils/haptics';
import { chatSourceSelection } from '../utils/kbAccess';
import {
  addMessageToTree, updateMessageInTree, remapMessageId, nearestPersistedAncestorId, removeSubtree,
} from '../utils/messageTree';
import { parseSseStream, SseIdleTimeoutError } from '../utils/sseParser';
import { errorInfoFromBody, isFileErrorCode, userErrorMessage } from '../utils/userErrors';
import type { ChatTurnStore } from '../chatTurns/store';
import { getKbPreview } from '../preview/kbPreview';

interface SendAttempt {
  body: string;
  key: string;
}

export interface RegenerateSend {
  request?: SendAttempt;
  refusedAnswerId?: string;
  /** Why a refused retry of a failed answer did not start. */
  refusal?: string;
  /** The server did not answer: the request may have reached it. */
  ambiguous?: boolean;
}

interface UseChatStreamParams {
  agent?: import('./useChatAgent').AgentChatTarget;
  currentKb: KnowledgeBase | null;
  files: FileEntry[];
  enhance: 'rewrite' | 'expand' | 'spell' | null;
  reasoningEnabled: boolean;
  /** `webSearch` for the request body; `undefined` omits the field (see
   *  utils/chatWebSearch.ts `chatWebSearchRequestField`). */
  webSearchEnabled: boolean | undefined;
  reasoningLevel: 'low' | 'medium' | 'high';
  language: string;
  // Tree state setters from useMessageTree
  setMessageTree: React.Dispatch<React.SetStateAction<Map<string, Message>>>;
  messageTreeRef: React.MutableRefObject<Map<string, Message>>;
  setActiveLeafId: React.Dispatch<React.SetStateAction<string | null>>;
  // Chat state from useChat
  activeChatIdRef: React.MutableRefObject<string | null>;
  currentKbIdRef: React.RefObject<string | undefined>;
  setActiveChatId: (id: string | null) => void;
  /** Called as a first send starts; what it returns runs if the send names
   *  its new chat after the user left it. */
  onFirstSend?: () => ((chatId: string) => void) | undefined;
  addChat: (chat: ChatEntry) => void;
  reconcileAnswer: (chatId: string, answerId: string) => Promise<void>;
  fetchChats: (kbId: string) => Promise<void>;
  fetchChatsTimerRef: React.MutableRefObject<ReturnType<typeof setTimeout> | undefined>;
  onJoinRequired?: (kb: KnowledgeBase) => void;
  /** The send was refused with kb_not_published_readonly: the topic's chats are read-only now. */
  onReadOnly?: (kb: KnowledgeBase) => void;
  turns?: ChatTurnStore | null;
  onBusy?: (chatId: string, turnId: string) => void;
  // Translation
  t: (key: string) => string;
}

/**
 * Hook for SSE streaming of chat messages.
 *
 * Owns the loading state, abort controllers and the sequential request
 * counter for staleness detection.
 *
 * `loading` covers generation only: it ends with the `aiMessageId` frame, when
 * the answer is saved. The stream then keeps running for the post-response
 * frames (verification, follow-ups, conflicts), which land on that answer by
 * id, while the composer is free for the next question.
 */
export function useChatStream({
  agent, currentKb, files, enhance,
  reasoningEnabled, webSearchEnabled, reasoningLevel, language,
  setMessageTree, messageTreeRef, setActiveLeafId,
  activeChatIdRef, currentKbIdRef, setActiveChatId, onFirstSend, addChat,
  fetchChats, fetchChatsTimerRef, reconcileAnswer,
  onJoinRequired, onReadOnly, t, turns, onBusy,
}: UseChatStreamParams) {
  const [loading, setLoading] = useState(false);
  // The stream that is still generating; a new send or a cancel aborts it.
  const chatAbortRef = useRef<AbortController | null>(null);
  // Requests owned by this view, including streams finishing after navigation.
  const viewRequestsRef = useRef<Set<AbortController>>(new Set());
  const requestIdRef = useRef(0);
  const selectionRef = useRef(0);
  const attempts = useRef(new Map<string, SendAttempt>());
  // A turn continues saving on the server after navigation. Release this
  // composer's loading state so the newly selected chat can send.
  const leaveChat = useCallback(() => {
    selectionRef.current++;
    requestIdRef.current++;
    chatAbortRef.current = null;
    setLoading(false);
  }, []);
  useEffect(() => {
    const requests = viewRequestsRef.current;
    // Counters, not nodes: the cleanup bumps the live values.
    const selection = selectionRef;
    const requestId = requestIdRef;
    return () => {
      selection.current++;
      requestId.current++;
      requests.forEach(controller => controller.abort());
    };
  }, []);
  // Optimistic questions of sends the server refused before storing them.
  // They stay on screen with their error bubble; the next send from below one
  // replaces it (removeSubtree), since the composer got its text back.
  const refusedQuestionIdsRef = useRef<Set<string>>(new Set());

  const handleSendMessage = useCallback(async (
    _e: React.FormEvent | React.KeyboardEvent,
    userMessage: string,
    activeLeafId: string | null,
    // `null` means "this message is the root of the chat" and is NOT the same
    // as `undefined` ("caller has no opinion, use the active leaf"). Editing
    // the first question of a chat produces the former; collapsing the two
    // appended the edited question to the very answer it replaces.
    editParentId?: string | null,
    opts?: {
      // Chat attachments of this question: ids for the request, chip data for
      // the optimistic message.
      attachmentIds?: string[];
      attachments?: MessageAttachment[];
      // Called once the server accepted the turn (the question is stored),
      // before the answer streams — the composer clears its files then.
      onAccepted?: () => void;
      // The role a NEW chat starts in (a starter question with a role); sent
      // only while the turn opens the chat — an existing chat keeps its role.
      roleId?: string;
      // "Antwort neu generieren": no new question is written. The answer
      // hangs under the named, already-persisted question as a sibling of
      // `aiMessageId`, so the prompt appears exactly once.
      regenerateOf?: { aiMessageId: string; userMessageId: string };
      regenerateRetry?: RegenerateSend;
      // "Erneut versuchen" on a failed answer: the new answer takes its place
      // once the server takes the turn, and goes on with its steps. Refused,
      // the failed answer stays as it was.
      retryOf?: { aiMessageId: string; userMessageId: string };
    },
  ): Promise<boolean> => {
    // A caller who cannot see the source list sends no selectedFileIds (the
    // turn uses the whole KB); see chatSourceSelection.
    const selection = chatSourceSelection(currentKb, files);
    if (!userMessage.trim() || chatAbortRef.current || (!agent && (!currentKb || !selection.canSend))) return false;
    const kbId = agent ? undefined : currentKb?.id;
    // A new agent chat's topics go with its first question; a later one adds them itself (PUT …/topics).
    const topicIds = agent && !activeChatIdRef.current ? agent.topicIds ?? [] : [];
    triggerHaptic(HAPTIC_PATTERNS.send);

    const retryOf = opts?.retryOf;
    const regenerateOf = opts?.regenerateOf ?? retryOf;
    const regenerateRetry = opts?.regenerateRetry;
    const previousErrorId = regenerateRetry?.refusedAnswerId;

    // The active leaf can be an unpersisted temp id (e.g. a temp-error node from
    // a failed send). Resolve to the nearest persisted ancestor so we never post
    // a temp id as parentMessageId — doing so hits the uuid `messages` columns
    // and drops the whole conversation history (SQLSTATE 22P02).
    const rawParentId = editParentId !== undefined ? editParentId : activeLeafId;
    const parentId = nearestPersistedAncestorId(messageTreeRef.current, rawParentId) ?? undefined;
    // A retry from below a refused question replaces it: it was never stored.
    let refusedQuestionId: string | undefined;
    for (let cur = rawParentId ?? undefined; cur && cur !== parentId; cur = messageTreeRef.current.get(cur)?.parentMessageId ?? undefined) {
      if (refusedQuestionIdsRef.current.has(cur)) refusedQuestionId = cur;
    }
    const requestKey = Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, '0')).join('');
    const tempUserMsgId = `temp-user-${requestKey}`;
    const sentAt = new Date().toISOString();
    const tempAiMsgId = `temp-ai-${requestKey}`;

    // Everything below hangs off the turn's question. On a regenerate that is
    // the existing, already-persisted one; otherwise it is the placeholder we
    // are about to insert.
    const userNodeId = regenerateOf?.userMessageId ?? tempUserMsgId;

    const question: Message | undefined = regenerateOf ? undefined : {
      id: tempUserMsgId,
      createdAt: sentAt,
      parentMessageId: parentId,
      role: 'user',
      content: userMessage,
      ...(opts?.attachments?.length ? { attachments: opts.attachments } : {}),
    };
    const answer: Message = {
      id: tempAiMsgId, createdAt: sentAt, parentMessageId: userNodeId, role: 'ai', content: '',
    };
    if (retryOf && agent) {
      const steps = continuedSteps(messageTreeRef.current.get(retryOf.aiMessageId)?.trajectory);
      if (steps.length) answer.trajectory = steps;
    }
    // A refused retry puts the failed answer back.
    const restoreFailed = () => {
      setMessageTree(prev => removeSubtree(prev, tempAiMsgId));
      setActiveLeafId(retryOf!.aiMessageId);
    };
    if (refusedQuestionId) refusedQuestionIdsRef.current.delete(refusedQuestionId);
    setMessageTree(prev => {
      const replaced = previousErrorId ?? refusedQuestionId;
      let tree = replaced ? removeSubtree(prev, replaced) : prev;
      if (question) tree = addMessageToTree(tree, question);
      return addMessageToTree(tree, answer);
    });
    setActiveLeafId(tempAiMsgId);
    const thisRequestId = ++requestIdRef.current;
    let originChatId = activeChatIdRef.current;
    const onHiddenChatCreated = originChatId ? undefined : onFirstSend?.();
    const preview = getKbPreview();
    const previewRole = preview && preview.kbId === kbId ? preview.role : null;
    const originSelection = selectionRef.current;
    const leftChat = () => selectionRef.current !== originSelection || (!agent && currentKbIdRef.current !== kbId)
      || activeChatIdRef.current !== originChatId;
    const identifyChat = (id: string) => {
      if (originChatId) return;
      const visible = !leftChat() && !signal.aborted;
      originChatId = id;
      if (visible) setActiveChatId(id);
      else if (!signal.aborted) onHiddenChatCreated?.(id);
      const now = new Date().toISOString();
      if (!agent && kbId && !signal.aborted) addChat({
        id, kbId, userId: '', title: userMessage.substring(0, 50), createdAt: now, updatedAt: now,
        ...(opts?.roleId ? { roleId: opts.roleId } : {}),
        ...(previewRole ? { previewRole } : {}),
      });
    };
    const refreshChats = () => {
      if (agent || !kbId || currentKbIdRef.current !== kbId) return;
      clearTimeout(fetchChatsTimerRef.current);
      fetchChatsTimerRef.current = setTimeout(() => {
        if (currentKbIdRef.current === kbId) void fetchChats(kbId);
      }, 1000);
    };
    setLoading(true);
    // When the turn began: the answer's agent_worked step measures from here
    // once it is saved, as the stored answer's does on the server.
    const turnStart = Date.now();
    // Whether the server took the turn (the question is stored from then on).
    // The composer keeps its attachments when it did not, for a retry.
    let accepted = false;
    // The reason shown in the error bubble when the server refused the turn
    // for a cause the user can fix; anything else shows the generic error.
    let refusal: string | null = null;
    // The tree node this request writes to: the temp id until the
    // `aiMessageId` frame, the saved id after it. Request-local, so a stream
    // still finishing writes to its own answer after the next send.
    let aiNodeId = tempAiMsgId;
    // True once the answer is saved (the `aiMessageId` frame).
    let answerSaved = false;
    let busyTurnId: string | undefined;
    const abortController = new AbortController();
    chatAbortRef.current = abortController;
    // An agent chat's view unmounts with the chat. Its request goes on: the server may already
    // hold the question, and an abort would hand it back as a draft.
    const admissionSession = agent ? turns : null;
    const signal = admissionSession ? admissionSession.admissionSignal(abortController.signal) : abortController.signal;
    if (!admissionSession) viewRequestsRef.current.add(abortController);

    try {
      const agentRequest = {
        ...(originChatId && { threadId: originChatId }),
        forwardedProps: {
          language, ...(kbId && { kbId }), ...(topicIds.length && { topicIds }),
          ...(opts?.attachmentIds?.length && { attachmentIds: opts.attachmentIds }),
          // In a branch the server checks the anchor: a new answer names its stored question,
          // an edited question the message it follows. An ordinary send follows the latest message.
          ...(retryOf ? { retryOfMessageId: retryOf.aiMessageId }
            : regenerateOf ? { regenerateOfMessageId: regenerateOf.aiMessageId }
            : editParentId && parentId ? { parentId } : {}),
        },
      };
      const body = JSON.stringify(agent ? { ...agentRequest, message: userMessage } : {
        message: userMessage,
        method: 'semantic',
        enhance: enhance,
        chatId: originChatId,
        // Mutually exclusive: a regenerate names the answer to replace and
        // the backend derives the question (and its parent) from it. Sending
        // a parent alongside would insert a second copy of the question.
        ...(regenerateOf
          ? { regenerateOfMessageId: regenerateOf.aiMessageId }
          : { parentMessageId: parentId }),
        reasoningEnabled: reasoningEnabled,
        reasoningLevel: reasoningLevel,
        // Per-turn capability from the composer's + menu: hands the answer
        // LLM the web_search tool for this turn (chat/web_search_turn.go).
        // Omitted entirely while the admin gate is closed, so the answer
        // tools behave as upstream (API.md: absent ≠ false).
        ...(webSearchEnabled === undefined ? {} : { webSearch: webSearchEnabled }),
        language,
        ...(selection.selectedFileIds ? { selectedFileIds: selection.selectedFileIds } : {}),
        ...(opts?.roleId && !activeChatIdRef.current ? { roleId: opts.roleId } : {}),
        // Chat attachments as context (API.md § Chat): files uploaded for
        // this question.
        ...(opts?.attachmentIds?.length ? { attachmentIds: opts.attachmentIds } : {}),
      });
      // A refused or ambiguous request can be retried from its chat. A new
      // blank composer has its own identity until the server gives it a chat.
      const scope = JSON.stringify([agent?.agentId, kbId, originChatId ?? originSelection, previewRole]);
      const previousAttempt = attempts.current.get(scope);
      const attempt = regenerateRetry?.request ?? (previousAttempt?.body === body ? previousAttempt : { body, key: requestKey });
      if (regenerateRetry) regenerateRetry.request = attempt;
      else attempts.current.set(scope, attempt);
      const response = agent ? await postAgentTurn(agent.agentId, attempt.key, signal, {
        // A new answer sends no message: the question is the stored one.
        ...agentRequest, messages: regenerateOf ? [] : [{ id: attempt.key, role: 'user', content: userMessage }],
      }) : await authFetch(`${API_BASE_URL}/api/kb/${kbId}/chat?stream=true`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Idempotency-Key': `"${attempt.key}"` },
        body: attempt.body,
        signal,
      });
      if (signal.aborted) return false;

      if (!response.ok) {
        const errorData: unknown = await response.json().catch(() => ({}));
        const info = errorInfoFromBody(response.status, errorData);
        if (response.status === 409 && agent && originChatId && (info.code === 'step_limit_reached' || info.code === 'thread_has_open_interrupt')) {
          if (info.code === 'step_limit_reached') turns?.updateAgentActivity(originChatId, [], null);
          turns?.open(originChatId);
          if (!leftChat()) {
            if (retryOf) restoreFailed();
            else {
              setMessageTree(prev => removeSubtree(prev, tempUserMsgId));
              setActiveLeafId(parentId ?? null);
            }
          }
          return false;
        }
        if ((info.code === 'kb_not_found' || info.code === 'topic_join_required' || info.code === 'topic_unavailable') && !leftChat()) agent?.onKbUnavailable();
        if (info.code === 'thread_kb_mismatch' && !leftChat()) agent?.onKbMismatch();
        if (info.code === 'kb_join_required' && currentKb && !leftChat() && requestIdRef.current === thisRequestId) {
          onJoinRequired?.(currentKb);
        }
        if (info.code === 'kb_not_published_readonly' && currentKb && !leftChat() && requestIdRef.current === thisRequestId) {
          onReadOnly?.(currentKb);
        }
        if (info.code === 'chat_turn_busy') {
          const id = (errorData as { runningTurnId?: unknown } | null)?.runningTurnId;
          if (typeof id === 'string') busyTurnId = id;
        }
        // A send refers to its attachments by id; a file refusal carries the
        // attachment's fileName so the message can say which one to remove.
        const fileName = (errorData as { fileName?: unknown } | null)?.fileName;
        if (info.code === 'too_large_for_context') {
          refusal = t('chatAttachmentsTooLongTogether');
        } else if (isFileErrorCode(info.code) && typeof fileName === 'string' && fileName) {
          refusal = `${userErrorMessage(info, t, { name: fileName, locale: language })} ${t('chatAttachmentRemoveHint')}`;
        } else if (isFileErrorCode(info.code)) {
          refusal = t('chatAttachmentsUnusable');
        } else {
          refusal = userErrorMessage(info, t, { fallbackKey: 'chatSendError' });
        }
        throw new Error(`chat send refused: ${response.status}`);
      }

      const turnId = response.headers?.get('X-Chat-Turn-Id');
      const chatId = response.headers?.get('X-Chat-Id');
      if (agent && (!turns || !turnId || !chatId)) {
        await response.body?.cancel();
        throw new Error('Missing agent chat admission');
      }
      accepted = true;
      // Also after a change of chats: back in this one, its transcript may be older than the retry.
      if (retryOf) {
        setMessageTree(prev => removeSubtree(prev, retryOf.aiMessageId));
        setActiveLeafId(leaf => leaf === retryOf.aiMessageId ? retryOf.userMessageId : leaf);
      }
      if (attempts.current.get(scope) === attempt) attempts.current.delete(scope);
      if (turns && turnId && chatId) {
        identifyChat(chatId);
        turns.accept(chatId, turnId, response, abortController, { question, answer }, !!agent);
        if (agent && !leftChat()) agent.onAdmitted({
          id: chatId, agentId: agent.agentId, type: 'agent', kbId: '', title: userMessage.slice(0, 50),
          userId: '', createdAt: sentAt, updatedAt: sentAt, topics: topicIds.map(id => ({ kbId: id, addedBy: 'user' as const })),
        });
        if (!leftChat()) opts?.onAccepted?.();
        refreshChats();
        return true;
      }
      opts?.onAccepted?.();
      const reader = response.body?.getReader();
      if (!reader) throw new Error(t('noReaderError'));

      let aiMessageContent = '';
      let aiSources: MessageSource[] = [];
      let enhancedShown = false;

      await parseSseStream(reader, {
        // Watchdog against a silently hung server: orchestrators stream
        // trajectory/token events steadily, but a single long LLM call can
        // legitimately go quiet for tens of seconds — so the window is
        // generous. On timeout the parser cancels the stream and throws
        // SseIdleTimeoutError, which the catch below reports as a timeout.
        idleTimeoutMs: 120_000,
        isStale: () => signal.aborted,
        onParseError: (e) => { console.error('Error parsing SSE data:', e); },
        onEvent: (data: unknown) => {
          const event = data as Record<string, unknown>;
          if (typeof event.chatId === 'string' && event.chatId) identifyChat(event.chatId);
          if (leftChat()) {
            if (typeof event.aiMessageId === 'string') {
              aiNodeId = event.aiMessageId;
              answerSaved = true;
            }
            return;
          }

          // Never on a regenerate: the enhanced query renders as a second
          // user bubble under the question, which is precisely the duplicate
          // prompt this path exists to avoid. The backend suppresses the
          // enhancer for a regenerate; this is the client-side half of it.
          if (event.enhancedQuery && !enhancedShown && !regenerateOf) {
            enhancedShown = true;
            const enhancedMsgId = `temp-enhanced-${Date.now()}`;
            const aiTempId = aiNodeId;
            setMessageTree(prev => {
              const tree = new Map(prev);
              const aiNode = tree.get(aiTempId);
              if (aiNode) {
                const enhancedMsg: Message = {
                  id: enhancedMsgId,
                  parentMessageId: tempUserMsgId,
                  role: 'user',
                  content: `\u2728 ${event.enhancedQuery}`,
                  isEnhanced: true,
                  childIds: [aiTempId],
                };
                tree.set(enhancedMsgId, enhancedMsg);

                const userNode = tree.get(tempUserMsgId);
                if (userNode) {
                  tree.set(tempUserMsgId, {
                    ...userNode,
                    childIds: (userNode.childIds || []).map(id => id === aiTempId ? enhancedMsgId : id),
                  });
                }

                tree.set(aiTempId, { ...aiNode, parentMessageId: enhancedMsgId });
              }
              return tree;
            });
          }

          if (event.deepSearch) {
            setMessageTree(prev => updateMessageInTree(prev, aiNodeId, {
              isDeepSearch: true,
            }));
          }

          if (event.deepSearchStatus) {
            // Status updates from deep search (e.g. "Searching...", "Synthesizing...")
            // Currently unused in UI, but available for future display
          }

          if (event.agentTrajectory) {
            // Unified agent-trajectory envelope (Phase 1 §1.1). Append to
            // the AI message's `trajectory` array — the renderer derives
            // the reasoning panel from that array.
            //
            // AP-A2: when the event is `refine_complete` and carries the
            // refined text, replace the streamed answer in place so the
            // painted answer reflects the corrected version. The diff
            // remains on the trajectory entry so the step timeline can
            // highlight changed words, but the diff itself is
            // newline-lossy (see go-backend refine_diff.go) and must NOT
            // be used to reconstruct the message body.
            const evt = event.agentTrajectory as TrajectoryEvent;
            const aiTempId = aiNodeId;
            setMessageTree(prev => {
              const node = prev.get(aiTempId);
              if (!node) return prev;
              const nextTrajectory = [...(node.trajectory ?? []), evt];
              const update: Partial<Message> = { trajectory: nextTrajectory };
              if (evt.stage === 'refine_complete' && evt.refined_text) {
                update.content = evt.refined_text;
              }
              return updateMessageInTree(prev, aiTempId, update);
            });
          }

          // Legacy `planExecuteStage` / `agenticHop` events: backwards-compat
          // shim while the unified `agentTrajectory` envelope rolls out. The
          // backend emits both shapes for one release; once it stops, this
          // block becomes dead code and can be deleted.
          if (event.planExecuteStage || event.agenticHop) {
            if (typeof console !== 'undefined' && console.debug) {
              console.debug('[trajectory.legacy]', event);
            }
          }

          if (event.userMessageId) {
            setMessageTree(prev => remapMessageId(prev, tempUserMsgId, event.userMessageId as string));
          }

          if (event.aiMessageId) {
            const prevAiTempId = aiNodeId;
            aiNodeId = event.aiMessageId as string;
            // Atomically remap the tree node and update the active leaf in a single state update
            // to prevent an intermediate render where activeLeafId points to a non-existent node
            setMessageTree(prev => {
              const tree = remapMessageId(prev, prevAiTempId, event.aiMessageId as string);
              // The time worked, as the stored answer carries it (agent_worked): the work log's
              // header reads the same before and after a reload.
              const node = tree.get(aiNodeId);
              if (!node || node.trajectory?.some(e => e.stage === 'agent_worked')) return tree;
              return updateMessageInTree(tree, aiNodeId, {
                trajectory: [...(node.trajectory ?? []), { stage: 'agent_worked', duration_ms: Math.max(1, Date.now() - turnStart) }],
              });
            });
            if (requestIdRef.current === thisRequestId) {
              setActiveLeafId(aiNodeId);
              if (!answerSaved && originChatId) turns?.legacyAnswerSaved(originChatId, aiNodeId);
            }
            // The answer is saved: free the composer and keep this stream
            // for the post-response frames.
            answerSaved = true;
            if (chatAbortRef.current === abortController) {
              chatAbortRef.current = null;
            }
            if (requestIdRef.current === thisRequestId) setLoading(false);
          }

          if (event.error) {
            // The frame's text is the backend's (English, technical); the
            // user sees a localized message, after whatever already streamed.
            console.error('[Chat] Server error:', event.error);
            const notice = t('errorAnswerFailed');
            setMessageTree(prev => updateMessageInTree(prev, aiNodeId, {
              content: aiMessageContent ? `${aiMessageContent}\n\n${notice}` : notice,
            }));
          }
          if (event.sources) {
            aiSources = event.sources as MessageSource[];
          }
          if (event.reasoning) {
            setMessageTree(prev => {
              const existing = prev.get(aiNodeId);
              // Each stretch of thinking is a step of its own where it happened,
              // with its text — what the backend stores (messages.trajectory),
              // so a reload shows the same rows in the same order.
              return updateMessageInTree(prev, aiNodeId, {
                reasoning: (existing?.reasoning || '') + (event.reasoning as string),
                sources: aiSources,
                trajectory: withThinking(existing?.trajectory ?? [], event.reasoning as string),
              });
            });
          }
          if (typeof event.replaceText === 'string' || event.content) {
            aiMessageContent = typeof event.replaceText === 'string' ? event.replaceText : aiMessageContent + (event.content as string);
            setMessageTree(prev => updateMessageInTree(prev, aiNodeId, {
              content: aiMessageContent,
              sources: aiSources,
            }));
          }
          if (event.followUpQuestions) {
            setMessageTree(prev => updateMessageInTree(prev, aiNodeId, {
              followUpQuestions: event.followUpQuestions as string[],
            }));
          }
          if (event.verification) {
            setMessageTree(prev => updateMessageInTree(prev, aiNodeId, {
              verification: event.verification as MessageVerification,
            }));
          }
          if (event.structuredTable) {
            setMessageTree(prev => updateMessageInTree(prev, aiNodeId, {
              structured_table: event.structuredTable as StructuredTable,
            }));
          }
          if (event.conflicts) {
            setMessageTree(prev => updateMessageInTree(prev, aiNodeId, {
              conflicts: event.conflicts as MessageConflict[],
            }));
          }
        },
      });

      refreshChats();
    } catch (err: unknown) {
      if (leftChat()) return accepted;
      // Ignore abort errors (user navigated away or sent a new message)
      if (err instanceof DOMException && err.name === 'AbortError') return accepted;
      // A failure after the answer was saved only costs the post-response
      // frames; the answer stands and the next turn may already be running.
      if (answerSaved) {
        console.error('Chat post-response stream failed:', err);
        return accepted;
      }
      console.error('Chat failed:', err);
      if (!accepted && !regenerateOf) refusedQuestionIdsRef.current.add(tempUserMsgId);
      if (retryOf && !accepted) {
        if (regenerateRetry) regenerateRetry.refusal = refusal ?? t(err instanceof TypeError ? 'errorServiceUnavailable' : 'aiGenericError');
        if (regenerateRetry) regenerateRetry.ambiguous = err instanceof TypeError;
        restoreFailed();
        if (busyTurnId && originChatId) onBusy?.(originChatId, busyTurnId);
        return false;
      }
      const errorMsgId = `temp-error-${requestKey}`;
      if (!accepted && regenerateRetry) regenerateRetry.refusedAnswerId = errorMsgId;
      let content = refusal ?? t('aiGenericError');
      if (err instanceof SseIdleTimeoutError) content = t('errorAnswerTimeout');
      else if (err instanceof TypeError) content = t('errorServiceUnavailable'); // fetch: network failure
      setMessageTree(prev => {
        const tree = regenerateRetry ? removeSubtree(prev, tempAiMsgId) : prev;
        return addMessageToTree(tree, {
          id: errorMsgId, parentMessageId: userNodeId, role: 'ai', content,
          ...(regenerateRetry && !accepted && { retryRegenerate: true }),
        });
      });
      setActiveLeafId(errorMsgId);
      if (busyTurnId && originChatId) onBusy?.(originChatId, busyTurnId);
    } finally {
      if (!signal.aborted && leftChat() && answerSaved && originChatId && activeChatIdRef.current === originChatId) {
        void reconcileAnswer(originChatId, aiNodeId);
      }
      viewRequestsRef.current.delete(abortController);
      if (chatAbortRef.current === abortController) chatAbortRef.current = null;
      // Only reset loading if this is still the active request.
      // Prevents a stale finally from an aborted request clearing loading
      // while a newer request is in-flight.
      if (requestIdRef.current === thisRequestId) {
        setLoading(false);
      }
    }
    return accepted;
  }, [agent, currentKb, files, enhance, reasoningEnabled, webSearchEnabled, reasoningLevel, language, fetchChats, reconcileAnswer, onJoinRequired, onReadOnly, t, activeChatIdRef, currentKbIdRef, fetchChatsTimerRef, messageTreeRef, setActiveChatId, onFirstSend, setActiveLeafId, addChat, setMessageTree, turns, onBusy]);

  const cancelStream = useCallback(() => {
    chatAbortRef.current?.abort();
  }, []);

  return {
    loading,
    handleSendMessage,
    cancelStream,
    leaveChat,
  };
}
