import type { CitedSource } from '../../utils/sourceDisplay';
import { ClipboardList, Gauge, SquareMenu } from 'lucide-react';
import { AgentChatDetails } from './AgentChatDetails';
import { ChromeSheet } from '../shell/ChromeSheet';
import { approvalKey } from '../../chatTurns/agent';
import { AgentComposer } from './AgentComposer';
import { useAgentTopicMenu } from './useAgentTopicMenu';
import { useChatViewState, type ChatSidePanelState } from '../../hooks/chatViewState';
import { AgentFileSection } from './AgentFiles';
import { TopicWithdrawnNotice } from '../topics/TopicWithdrawnNotice';
import { TopicNotJoinedNotice } from '../topics/TopicNotJoinedNotice';
import { TopicRecommendationNotice } from '../topics/TopicRecommendationNotice';
import { lastAnswerSteps, useRecommendedTopics } from './recommendedTopics';
import { AgentTopicChip } from './AgentTopicChip';
import { useAgentChatTopics } from '../../hooks/useAgentChatTopics';
import { TopicReleasedNotice } from '../topics/TopicReleasedNotice';
import { StepTopicNamesContext } from '../agentSteps/topicNames';
import { useTopicRefresh } from '../../hooks/useTopicRefresh';
import { AgentProtocolPanel } from './AgentProtocolPanel';
import { StartGlow, TitleCard } from '../kbSettings/assistant/StartPageParts';
import { WorkStartContext, useWorkStart } from '../agentSteps/workTime';
import { isQueuedAnswer } from './queuedAnswer';
import { ToolCodeContext, type ToolCode } from '../agentSteps/toolCodeContext';
import { API_BASE_URL, authFetch } from '../../api';
import { WorkCompactingContext } from '../agentSteps/workState';
import { RequestCard } from '../agentSteps/RequestCard';
import { PendingStepContext, StepApprovalsContext, type PendingStep } from '../agentSteps/approvals';
import { ApprovalResult } from './AgentApproval';
import { useAgentActivity } from '../../hooks/useAgentActivity';
import { useAuth } from '../../contexts/AuthContext';
import { ChatSwitchShortcut } from '../history/ChatSwitchShortcut';
import { AgentContextIndicator, AgentCompactionNote } from './AgentContextIndicator';
import { AgentSummaryCards } from './AgentSummaryCards';
import { contextDividers } from './contextDividers';
import { useAgentContext } from '../../hooks/useAgentContext';
import { AgentInterruptCard } from './AgentInterruptCard';
import { usePauseDecisions } from './usePauseDecisions';
import type { OpenQuestion } from '../agentQuestion/useQuestionAnswering';
import { hasPendingAgentPrompt, subscribePendingAgentPrompt, takePendingAgentPrompt, type PendingAgentPrompt } from '../../hooks/pendingAgentPrompt';
import { parseQuestionForm } from '../agentQuestion/questionForm';
import { usePendingInterrupts } from './usePendingInterrupts';
import { Fragment, type FormEvent, useCallback, useEffect, useEffectEvent, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { Alert, AlertAction, AlertDescription, AlertTitle, Button, ChatStage, ChatStageColumn, MessageScroller, MessageScrollerProvider, MessageScrollerViewport, MessageScrollerContent, MessageScrollerItem,
  MessageScrollerButton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { ComposerDraftStore } from '../../hooks/composerDraft';
import { useChat } from '../../hooks/useChat';
import { fetchChat } from '../../hooks/useChatRoute';
import type { ChatAgent } from '../../hooks/useChatAgent';
import { useChatTurnMarker } from '../../chatTurns/context';
import { useAutoScrollEnabled, useChatWidth } from '../../hooks/useChatSuggestionPrefs';
import { messageSectionKey, useMessageSections } from '../../hooks/useMessageSections';
import { useVisibleTurnRead } from '../../hooks/useVisibleTurnRead';
import type { ChatEntry, FileEntry, KnowledgeBase, Message } from '../../types';
import type { PdfFocus } from '../../utils/passageMarks';
import { kbChatReadOnly, kbRequiresJoin, kbSourceRights } from '../../utils/kbAccess';
import { ChatContentPanel } from './ChatContentPanel';
import { ChatLoadingStage } from './ChatTranscriptSkeleton';
import MessageBubble from './MessageBubble';
import { LibrarySidePanel } from '../files/LibrarySidePanel';
import { useLibraryPreview } from '../files/useLibraryPreview';

interface Props {
  draftStore: ComposerDraftStore;
  agent: Pick<ChatAgent, 'id' | 'name'> & Partial<Pick<ChatAgent, 'description'>>;
  entry: ChatEntry | null;
  topics: ReadonlyMap<string, KnowledgeBase>;
  topicsStatus: 'loading' | 'loaded' | 'failed';
  /** Reads the topic lists again; resolves true once they are current. */
  reloadTopics: () => Promise<boolean>;
  /** Joins a public topic (POST /api/kb/{id}/join) and re-reads the topics. */
  onJoinTopic: (kbId: string) => Promise<unknown>;
  /** Reads one topic again; `topics` then holds its new row. */
  refreshTopic: (kbId: string, maxAgeMs?: number) => void;
  onNewChat?: () => void;
  onEntry: (entry: ChatEntry) => void;
  /** A branch of this chat was made; the frame shows it in this view. */
  onBranch: (entry: ChatEntry, open: boolean) => void;
}

const NO_FILES: FileEntry[] = [];
// One element for every render: the frame keeps the sheet's config while it does not change.
const detailsIcon = <SquareMenu aria-hidden="true" />;
const NO_IDS: ReadonlySet<string> = new Set();

/** The tool calls the answer to the question at index shows as step rows. */
function answerCallIds(messages: ReturnType<typeof useChat>['messages'], index: number): ReadonlySet<string> {
  const question = messages[index];
  const answer = messages.slice(index + 1).find(m => m.role === 'ai' && m.parentMessageId === question.id);
  const ids = answer?.trajectory?.flatMap(e => e.decision === 'agent_tool_call' && e.tool_call_id && !e.parent_call_id ? [e.tool_call_id] : []);
  return ids?.length ? new Set(ids) : NO_IDS;
}

/** The time the earlier runs of the last answer's turn worked: the paused answer's own while it is
 * on screen, else the latest earlier run's (its agent_worked already counts the runs before it). */
function carriedWork(last: Message | undefined, tree: ReadonlyMap<string, Message>, paused: boolean): number {
  if (last?.role !== 'ai') return 0;
  const worked = (m?: Message) => m?.trajectory?.find(e => e.stage === 'agent_worked')?.duration_ms ?? 0;
  if (paused) return worked(last);
  if (last.turnStatus === 'finished') return 0;
  const runs = (last.parentMessageId && tree.get(last.parentMessageId)?.childIds) || [];
  const own = last.id ? runs.indexOf(last.id) : -1;
  const earlier = (own === -1 ? runs.filter(id => id !== last.id) : runs.slice(0, own)).map(id => tree.get(id))
    .filter(m => m?.turnStatus === 'finished');
  return worked(earlier.at(-1));
}

/** One mounted view shows one chat. Its first admission replaces the new-chat URL. */
export function AgentChatView({ draftStore, agent, entry, topics, topicsStatus, reloadTopics, onJoinTopic, refreshTopic, onEntry, onBranch, onNewChat }: Props) {
  const { t } = useTheme();
  const { user } = useAuth();
  const isAdmin = user.role === 'admin' || user.role === 'superadmin';
  const { stepLimit, byQuestion } = useAgentActivity(entry?.id);
  // Each answer's approvals by tool call: its step list shows them on the calls' rows.
  const callApprovals = useMemo(() => new Map([...byQuestion].map(([question, approvals]) =>
    [question, new Map(approvals.map(approval => [approval.toolCallId, approval]))])), [byQuestion]);
  const readOnly = entry?.canSend === false || stepLimit !== undefined;
  const [width] = useChatWidth();
  const [autoScroll] = useAutoScrollEnabled();
  // The chat's topics (Atlas#357): a new chat's picks go with its first question.
  const chatTopics = useAgentChatTopics(entry, onEntry);
  const activeTopicIds = useMemo(() => chatTopics.topics.filter(topic => !topic.stopped).map(topic => topic.kbId), [chatTopics.topics]);

  const mounted = useRef(false);
  const entryRef = useRef(entry);
  useEffect(() => { entryRef.current = entry; }, [entry]);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const pendingTopics = chatTopics.pending;
  const clearPending = chatTopics.clearPending;
  const target = useMemo(() => ({
    agentId: agent.id, topicIds: pendingTopics,
    // A turn sent into a branch keeps the handlers of the chat it was branched from: the row
    // says which chat was admitted, and the entry on screen by then is the branch's.
    onAdmitted: (row: ChatEntry) => {
      const shown = entryRef.current;
      if (!mounted.current || shown?.id === row.id) return;
      clearPending();
      onEntry({ ...row, type: 'agent', agentId: agent.id, agentName: agent.name, canSend: true });
    },
    onBranched: (row: ChatEntry, open: boolean) => onBranch({ ...row, type: 'agent', agentId: agent.id, agentName: agent.name, canSend: true }, open && mounted.current),
    onKbUnavailable: () => {
      if (!mounted.current) return;
      clearPending();
      reloadTopics();
    },
    onKbMismatch: () => {
      const shown = entryRef.current;
      if (shown) void fetchChat(shown.id).then(result => {
        if (mounted.current && result.kind === 'found') onEntry(result.entry);
      });
    },
  }), [agent.id, agent.name, pendingTopics, clearPending, onEntry, onBranch, reloadTopics]);
  const chat = useChat({ draftStore, agent: target, currentKb: null, files: NO_FILES, enhance: null,
    reasoningEnabled: false, webSearchEnabled: undefined, reasoningLevel: 'low' });
  const select = useEffectEvent((row: ChatEntry | null) => {
    if (row) void chat.handleSelectChat(row);
    else chat.handleNewChat();
  });
  const initialEntry = useRef(entry);
  useEffect(() => { select(initialEntry.current); }, []);
  // A question handed over by the search palette („Atlas fragen") is this new chat's first message.
  // Taken a tick later, once the new chat's own start (`select` above) has run — in development
  // React runs that effect twice, and a turn sent in between would be cleared again. Its topics
  // are picked first; it is sent once the chat's pending topics hold them, so they go along.
  const promptWaiting = useSyncExternalStore(subscribePendingAgentPrompt, hasPendingAgentPrompt);
  const newChatReady = !entry && !chat.messages.length && !chat.loading && !chat.activeChatId;
  const [handedOver, setHandedOver] = useState<PendingAgentPrompt | null>(null);
  const takePrompt = useEffectEvent(() => {
    const prompt = takePendingAgentPrompt();
    if (!prompt) return;
    prompt.topicIds.forEach(id => void chatTopics.attach(id));
    setHandedOver(prompt);
  });
  useEffect(() => {
    if (!promptWaiting || !newChatReady) return;
    const timer = setTimeout(takePrompt, 0);
    return () => clearTimeout(timer);
  }, [promptWaiting, newChatReady]);
  const handedOverReady = !!handedOver && handedOver.topicIds.every(id => pendingTopics.includes(id));
  const sentHandover = useRef<PendingAgentPrompt | null>(null);
  const sendHandedOver = useEffectEvent(() => {
    if (!handedOver || sentHandover.current === handedOver) return;
    sentHandover.current = handedOver;
    chat.draft.set(handedOver.text);
    void chat.handleSendMessage({ preventDefault() {} } as FormEvent,
      { text: handedOver.text, revision: chat.draft.getRevision(), attachments: handedOver.attachments });
  });
  useEffect(() => {
    if (handedOverReady) sendHandedOver();
  }, [handedOverReady, handedOver]);
  // A branch keeps this view and changes its chat. Going back to the chat it came from
  // changes the entry again, to one the hook no longer holds: load it.
  const activeChat = chat.activeChatId;
  const followEntry = useEffectEvent((row: ChatEntry) => { if (activeChat && activeChat !== row.id) void chat.handleSelectChat(row); });
  const entryId = entry?.id;
  useEffect(() => { if (entry && entryId !== initialEntry.current?.id) followEntry(entry); initialEntry.current = entry; },
    // Only a changed chat, not a refreshed row of the same one.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [entryId]);
  const loading = !!entry && (chat.activeChatId !== entry.id || chat.chatLoadStatus === 'loading');
  useVisibleTurnRead(loading, chat.markShownTurnRead);
  // A topic can be taken offline or released while the chat is open.
  useTopicRefresh(activeTopicIds, refreshTopic, chat.loading, entry?.id);
  // An answer can add topics the agent searched: read the chat's list again when one ends.
  const answering = chat.loading;
  const readEntry = useEffectEvent(() => {
    const shown = entryRef.current;
    const current = chatTopics.readStarted();
    if (shown) void fetchChat(shown.id).then(result => {
      // A topic changed meanwhile: the screen is newer than this read.
      if (mounted.current && result.kind === 'found' && entryRef.current?.id === shown.id && current()) onEntry({ ...entryRef.current, topics: result.entry.topics });
    });
  });
  const wasAnswering = useRef(false);
  useEffect(() => {
    if (wasAnswering.current && !answering) readEntry();
    wasAnswering.current = answering;
  }, [answering]);
  // The last answer's recommended topics the user has not joined yet: a join button each (Atlas#357).
  const lastSteps = lastAnswerSteps(chat.messages);
  const recommended = useRecommendedTopics(lastSteps, topics);
  const marker = useChatTurnMarker(chat.activeChatId);
  const paused = !!marker?.turn?.approvalPending;
  const sections = useMessageSections();
  const context = useAgentContext(entry?.id, '', marker?.turn);
  // The topics the user attached, next to the files in the composer; the agent's own are under resources.
  // How this chat was left on screen, kept with the chat: its side panel and the details card.
  const viewState = useChatViewState(chat.activeChatId);
  const saveViewState = viewState.save;
  const savePanel = useCallback((panel: ChatSidePanelState) => saveViewState({ panel }), [saveViewState]);
  const shownChatId = chat.activeChatId;
  const [detailsOpen, setDetailsOpen] = useState(false);
  // The chat whose saved card state is applied; a new chat that was just saved keeps its card and saves it.
  const [detailsFor, setDetailsFor] = useState<string | null>(null);
  const [detailsChat, setDetailsChat] = useState(shownChatId);
  const [adoptDetails, setAdoptDetails] = useState(false);
  if (detailsChat !== shownChatId) {
    setDetailsChat(shownChatId);
    if (detailsChat === null && chat.loading) {
      setDetailsFor(shownChatId);
      setAdoptDetails(detailsOpen);
    } else setDetailsOpen(false);
  }
  if (shownChatId && detailsFor !== shownChatId && viewState.state && detailsChat === shownChatId) {
    setDetailsFor(shownChatId);
    setDetailsOpen(!!viewState.state.detailsOpen);
  }
  const keepAdopted = useEffectEvent(() => {
    setAdoptDetails(false);
    saveViewState({ detailsOpen: true });
  });
  useEffect(() => { if (adoptDetails && shownChatId) keepAdopted(); }, [adoptDetails, shownChatId]);
  const changeDetails = useCallback((open: boolean) => {
    setDetailsOpen(open);
    saveViewState({ detailsOpen: open });
  }, [saveViewState]);
  const composerTopics = chatTopics.topics.filter(topic => topic.addedBy === 'user' && !topic.stopped).map(topic => topic.kbId);
  const topicMenu = useAgentTopicMenu({ topics, topicsStatus, reloadTopics, exclude: activeTopicIds,
    disabled: chat.loading || paused, onAttach: id => void chatTopics.attach(id) });
  const agentUnavailable = entry?.sendDisabledReason === 'agent_unavailable';
  // The step limit pauses the chat; any other read-only chat has no composer at all.
  // Live from the activity, or after a reload from the chat's own reason: the same request card either way.
  const limited = (stepLimit !== undefined && entry?.canSend !== false) || entry?.sendDisabledReason === 'step_limit_reached';
  const contextIndicator = <AgentContextIndicator context={context} running={chat.loading || marker?.turn?.status === 'running'}
    canCompact={!agentUnavailable} />;
  const warningLevel = !!context.snapshot && context.snapshot.usedPercent >= context.snapshot.thresholdPercent;
  // Brackets stay literal until the first answer with sources: after it, a
  // later answer's unresolved [n] is a stale citation, not text. Earlier
  // answers keep their literal brackets.
  const firstCited = useMemo(() => chat.messages.findIndex(m => !!m.sources?.length), [chat.messages]);
  const dividers = useMemo(() => contextDividers(chat.messages, context.snapshot?.compactions), [chat.messages, context.snapshot?.compactions]);
  const summaryAt = (boundary: number) => {
    const cards = dividers.get(boundary);
    // The server leaves out what a topic hides from this reader.
    return cards && <AgentSummaryCards cards={cards} fresh={context.summarized} seeCitations />;
  };
  // A branch copies settled history: not while an approval is open, and not from a chat that takes no more turns.
  const branchable = !readOnly && !paused;
  // The decision a paused turn waits for sits in its answer's step list, under the call it is about.
  const pausedTurn = !readOnly && paused && entry ? marker?.turn?.id : undefined;
  const interrupts = usePendingInterrupts(pausedTurn && entry?.id, pausedTurn);
  const last = chat.messages[chat.messages.length - 1];
  const pausedAnswer = pausedTurn && last?.role === 'ai' ? last : undefined;
  const [chatApprovalRefused, setChatApprovalRefused] = useState<string | null>(null);
  // The resumed answer follows its question: an answer to it already on screen (the paused one)
  // stays until the resumed one replaces it, so the question never stands alone for a frame.
  // Read at admission from the current tree: the notification stream may have installed the resumed leaf already.
  const { setActiveLeafId, messageTree } = chat;
  const treeRef = useRef(messageTree);
  useEffect(() => { treeRef.current = messageTree; }, [messageTree]);
  const selectResumed = useCallback((questionId: string) => {
    setActiveLeafId(leaf => (leaf && treeRef.current.get(leaf)?.parentMessageId === questionId ? leaf : questionId));
  }, [setActiveLeafId]);
  // One answer per question: a resumed run continues the paused run's answer (its earlier sibling, see
  // pausedWorkedSQL on the server). It keeps the paused runs' text above its own and the same row, so its
  // work log stays mounted with the reader's folds.
  const shown = useMemo(() => chat.messages.map(message => {
    if (message.role !== 'ai' || !message.parentMessageId) return message;
    const runs = messageTree.get(message.parentMessageId)?.childIds?.filter(id => id !== message.id) ?? [];
    const own = message.id ? messageTree.get(message.parentMessageId)?.childIds?.indexOf(message.id) ?? -1 : -1;
    const earlier = (own === -1 ? runs : runs.slice(0, own))
      .map(id => messageTree.get(id)).filter(m => m?.turnStatus === 'finished' && m.content.trim()).map(m => m!.content.trim());
    const renderKey = `answer:${message.parentMessageId}`;
    if (!earlier.length) return { ...message, renderKey };
    const carriedText = earlier.join('\n\n');
    return { ...message, renderKey, carriedText, content: message.content ? `${carriedText}\n\n${message.content}` : carriedText };
  }), [chat.messages, messageTree]);
  const refuseChatApproval = useCallback(() => setChatApprovalRefused(pausedTurn ?? null), [pausedTurn]);
  const pause = usePauseDecisions({ chatId: entry?.id, turnId: pausedTurn, agentId: agent.id, interrupts,
    steps: pausedAnswer?.trajectory, onChatDisabled: refuseChatApproval, selectQuestion: selectResumed });
  const interruptCard = pausedTurn && entry && <AgentInterruptCard key={pausedTurn} pause={pause} steps={pausedAnswer?.trajectory}
    chatDisabled={chatApprovalRefused === pausedTurn} />;
  // The agent's questions are asked in the composer's drawer, one pause request after the other (t3code: pendingUserInputs[0]).
  const asking = interrupts?.find(item => item.reason === 'user_question' && !pause.decisions[item.id]);
  const questions = useMemo(() => parseQuestionForm(asking?.metadata?.requestedSchema), [asking]);
  const { decisions, decide, busy: deciding } = pause;
  const question: OpenQuestion | undefined = asking && {
    id: asking.id, questions, busy: deciding,
    onAnswer: content => decide({ ...decisions, [asking.id]: { reply: { action: 'accept', content } } }),
    onSkip: () => decide({ ...decisions, [asking.id]: { reply: { action: 'decline' } } }),
  };
  const pendingStep: PendingStep | null = pausedAnswer && interruptCard && interrupts !== null
    ? { card: interruptCard, toolCallIds: new Set(interrupts?.flatMap(item => item.toolCallId ? [item.toolCallId] : [])) } : null;
  // A decided pause works on until its resumed turn takes over: never settled in between.
  const decided = !!pausedAnswer && !pendingStep;
  // When the agent began the answer it is writing: the work log header counts up from here,
  // carrying the time the paused run already worked (the stored time counts it too).
  const workStart = useWorkStart((chat.loading && !(last && isQueuedAnswer(last))) || decided, carriedWork(last, messageTree, !!pausedAnswer),
    last?.role === 'ai' ? last.turnWorkStartedAt : undefined);
  const cancelEdit = useCallback(() => chat.setEditingMessageId(null), [chat]);
  // A source names the topic it was found in (Atlas#357): it opens there, with that topic's rights.
  const sourceTopics = useMemo(() => new Map(chat.messages.flatMap(message =>
    (message.sources ?? []).flatMap(source => (source.fileId && source.kbId ? [[source.fileId, source.kbId] as const] : [])))), [chat.messages]);
  const topicRights = useCallback((id: string | undefined) => {
    const topic = id ? topics.get(id) : undefined;
    return topic ? kbSourceRights(topic) : undefined;
  }, [topics]);
  // A search step names the topics it went through (Atlas#357).
  const topicName = useCallback((id: string) => topics.get(id)?.name, [topics]);
  const cited = useMemo(() => [...new Set(sourceTopics.values())].map(topicRights), [sourceTopics, topicRights]);
  const canPreview = cited.some(r => r?.previewSources);
  // A shown source's own topic decides what it offers, not any cited topic's rights.
  const sourceRights = useCallback((source: CitedSource) => {
    const rights = topicRights(source.fileId ? sourceTopics.get(source.fileId) : undefined);
    return { canPreview: !!rights?.previewSources, canDownload: !!rights?.downloadSources };
  }, [sourceTopics, topicRights]);
  // The open source's topic decides its download, not any cited topic's rights.
  const [openTopic, setOpenTopic] = useState<string | undefined>();
  const canDownload = !!topicRights(openTopic)?.downloadSources;
  const { openKbFile, previewHost } = useLibraryPreview({ canDownload });
  const openSource = useCallback((id: string, name: string, page?: number, focus?: PdfFocus) => {
    const topic = sourceTopics.get(id);
    if (topic && topicRights(topic)?.previewSources) {
      setOpenTopic(topic);
      openKbFile({ id, name, mime: '', kbId: topic, page, focus });
    }
  }, [sourceTopics, topicRights, openKbFile]);
  const preview = canPreview ? openSource : undefined;
  // A code step loads the code it ran when opened (the step list carries none); once per call.
  // A reader without citations sees no arguments, so no code either.
  const chatId = entry?.id;
  const codeVisible = true;
  const loadCode = useMemo(() => {
    if (!chatId || !codeVisible) return null;
    const cache = new Map<string, Promise<ToolCode>>();
    return (toolCallId: string) => {
      let code = cache.get(toolCallId);
      if (!code) {
        code = authFetch(`${API_BASE_URL}/api/chats/${chatId}/tool-calls/${encodeURIComponent(toolCallId)}/code`)
          .then(res => (res.ok ? res.json() as Promise<ToolCode> : Promise.reject(new Error(`tool code ${res.status}`))));
        // A failure is not kept: opening the step again tries again.
        code.catch(() => cache.delete(toolCallId));
        cache.set(toolCallId, code);
      }
      return code;
    };
  }, [chatId, codeVisible]);
  if (loading) return <ChatLoadingStage />;

  return (
    <ToolCodeContext.Provider value={loadCode}>
    <StepTopicNamesContext.Provider value={topicName}>
    <ChatContentPanel chatId={chat.activeChatId} savedPanel={viewState.state ? viewState.state.panel ?? false : null} onPanelChange={savePanel} sending={chat.loading} messages={shown} answering={chat.loading} transcriptKey={chat.transcriptKey} seeCitations
      sourceProps={{ canPreview, canDownload: false, onPdfOpen: preview, onPreviewSource: preview }} sourceRights={sourceRights}
      extraEntries={isAdmin && entry ? [{ id: 'agent-protocol', label: t('agentProtocol'), closeLabel: t('agentCloseProtocol'),
        shortcut: 'P', icon: <ClipboardList aria-hidden="true" />, badge: 'Admin',
        content: <AgentProtocolPanel key={marker?.turn?.revision ?? 0} chatId={entry.id} /> }] : undefined}
      filesPanel={<LibrarySidePanel chatFiles={<AgentFileSection messages={chat.messages} />} kbId="" canAdd={false} canAttach={false}
        canPreviewIn={id => topicRights(id)?.previewSources ?? true} />}>
      <ChatStage className="relative isolate" width={width} empty={!entry && !chat.messages.length} footer={context.compacting ? t(warningLevel ? 'contextCompactingFull' : 'contextCompactingFooter') : t('agentChatFooter')}
        composer={readOnly && !limited ? <Alert id="chat-message-input" tabIndex={-1} live="off" tone={agentUnavailable ? 'neutral' : 'warning'}>
          <AlertTitle>{t('agentReadOnly')}</AlertTitle>
          <AlertDescription>{agentUnavailable ? t('agentHistoricalReadOnly') : t('agentLimitTitle')}</AlertDescription>
          <AlertAction>{contextIndicator}{onNewChat && <Button onClick={onNewChat}>{t('agentStartNew')}</Button>}</AlertAction>
        </Alert> : <>
          {activeTopicIds.map(id => {
            const topic = topics.get(id);
            if (!topic) return null;
            return kbRequiresJoin(topic) ? <TopicNotJoinedNotice key={id} agent={agent.name} name={topic.name} onJoin={() => onJoinTopic(id)} />
              : kbChatReadOnly(topic) ? <TopicWithdrawnNotice key={id} agent={agent.name} name={topic.name} />
              : entry ? <TopicReleasedNotice key={id} kb={topic} messages={chat.messages} named /> : null;
          })}
          {recommended.map(topic => <TopicRecommendationNotice key={topic.id} agent={agent.name} name={topic.name} onJoin={() => onJoinTopic(topic.id)} />)}
          <AgentComposer agentId={agent.id} draft={chat.draft} textareaRef={chat.textareaRef} onSend={chat.handleSendMessage} busy={chat.loading}
            paused={paused} limited={limited} loadFailed={chat.chatLoadFailed} contextIndicator={contextIndicator} question={question}
            stop={chat.canStopTurn ? { onStop: chat.stopTurn, stopping: chat.stoppingTurn } : undefined}
            topicChips={composerTopics.length ? composerTopics.map(id => <AgentTopicChip key={id} topic={topics.get(id)} onRemove={() => void chatTopics.stop(id)} />) : undefined}
            menuItems={topicMenu.menuItem} />
          {topicMenu.picker}
        </>}>
        {chat.chatLoadFailed ? <ChatStageColumn><Alert tone="neutral" icon={null}><AlertDescription>{t('chatMessagesUnavailable')}</AlertDescription></Alert>
          <Button onClick={chat.retryChatLoad}>{t('chatReloadMessages')}</Button></ChatStageColumn> :
          !entry && !chat.messages.length ? <>
            {/* The start page of a topic chat: its glow and title block, for the agent. */}
            <StartGlow category={null} />
            <ChatStageColumn><div className="w-full max-w-2xl px-4 text-left">
              <TitleCard title={agent.name} category={null} description={agent.description ?? ''} />
            </div></ChatStageColumn>
          </> : (
            <MessageScrollerProvider key={chat.transcriptKey} autoScroll={autoScroll} defaultScrollPosition="last-anchor">
              <MessageScroller>
                <MessageScrollerViewport>
                  <ChatStageColumn asChild>
                    <MessageScrollerContent className="transcript" aria-busy={chat.loading && !context.compacting}>
                      {summaryAt(0)}
                      {shown.map((message, index) => {
                        const id = messageSectionKey(message);
                        const latest = index === chat.messages.length - 1;
                        const isPaused = !!pausedAnswer && message.id === pausedAnswer.id;
                        return <Fragment key={id}><MessageScrollerItem messageId={id} scrollAnchor={message.role === 'user'} className="transcript-row">
                            <PendingStepContext.Provider value={isPaused ? pendingStep : null}>
                            <StepApprovalsContext.Provider value={message.role === 'ai' && message.parentMessageId ? callApprovals.get(message.parentMessageId) ?? null : null}>
                            <WorkCompactingContext.Provider value={latest && chat.loading && message.role === 'ai' && context.compacting}>
                            <WorkStartContext.Provider value={latest && (chat.loading || decided) && message.role === 'ai' ? workStart : null}>
                              <MessageBubble message={message} blockRemoteMedia noSourcesNote={false} isLatest={latest}
                                isStreaming={latest && (chat.loading || (decided && isPaused))}
                                onEdit={branchable && message.role === 'user' ? (chat.editingMessageId === message.id ? chat.handleEditSubmit : chat.handleStartEdit) : undefined}
                                isEditing={chat.editingMessageId === message.id} onEditCancel={cancelEdit}
                                onFork={branchable && message.role === 'ai' ? chat.handleForkFromMessage : undefined}
                                onRegenerate={branchable && message.role === 'ai' && !chat.detachedTurnPending ? chat.handleRegenerate : undefined}
                                onRetrySend={message.retryRegenerate && !chat.detachedTurnPending && !chat.loading ? chat.handleRegenerate : undefined}
                                agentChat showCitations literalBrackets={firstCited < 0 || index < firstCited} onPdfOpen={preview} onPreviewSource={preview}
                                awaitingDecision={isPaused && !!pendingStep}
                                sourcesOpen={sections.isOpen(id, 'sources')} reasoningOpen={sections.isOpen(id, 'reasoning')} onToggleSection={sections.toggle} />
                            </WorkStartContext.Provider>
                            </WorkCompactingContext.Provider>
                            </StepApprovalsContext.Provider>
                            </PendingStepContext.Provider>
                          {/* An approval whose call has no step row (an answer stored before calls were steps) keeps its own line. */}
                          {message.id && byQuestion.get(message.id)?.filter(approval => !answerCallIds(chat.messages, index).has(approval.toolCallId))
                            .map(approval => <ApprovalResult key={approvalKey(approval)} approval={approval} />)}
                        </MessageScrollerItem>{summaryAt(index + 1)}</Fragment>;
                      })}
                      {/* A turn's compaction is its log's state; only one with no answer being written has its own note. */}
                      {context.compacting && !chat.loading && <AgentCompactionNote />}
                      {limited && <div role="status" aria-live="polite">
                        <RequestCard testId="agent-step-limit" icon={<Gauge aria-hidden="true" />} title={t('agentLimitTitle')}
                          description={stepLimit != null ? t('agentLimitExplanation').replace('{n}', String(stepLimit)) : undefined}
                          badge={t('detailsStatusLimit')}
                          actions={onNewChat && <Button onClick={onNewChat}>{t('agentStartNew')}</Button>} />
                      </div>}
                      {!pendingStep && interruptCard}
                    </MessageScrollerContent>
                  </ChatStageColumn>
                </MessageScrollerViewport>
                <MessageScrollerButton />
              </MessageScroller>
            </MessageScrollerProvider>
          )}
      </ChatStage>
      <ChromeSheet wide open={detailsOpen} onOpenChange={changeDetails} label={t('detailsTitle')} title={t('detailsTitle')} openLabel={t('detailsOpen')} closeLabel={t('detailsClose')} icon={detailsIcon}>
        {({ close }) => <AgentChatDetails messages={chat.messages} onFileOpened={close}
          topics={chatTopics.topics.map(topic => ({ ...topic, kb: topics.get(topic.kbId) }))}
          status={!entry && !chat.messages.length ? 'idle' : limited ? 'limit' : readOnly ? 'readOnly' : paused ? 'waiting' :
            chat.loading || marker?.turn?.status === 'running' ? 'answering' : 'ready'} />}
      </ChromeSheet>
      <ChatSwitchShortcut composer={chat.textareaRef} busy={chat.loading} transcriptKey={chat.transcriptKey} loadFailed={chat.chatLoadFailed} />
      {previewHost}
    </ChatContentPanel>
    </StepTopicNamesContext.Provider>
    </ToolCodeContext.Provider>
  );
}
