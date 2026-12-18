import { ArrowUp, Check, ClipboardList, Gauge, Home, SquareMenu } from 'lucide-react';
import { AgentChatDetails } from './AgentChatDetails';
import { ChromeSheet } from '../shell/ChromeSheet';
import { approvalKey } from '../../chatTurns/agent';
import { AgentSkillMenu, SkillMenuTextarea } from './AgentSkillMenu';
import { useSkillPicker } from '../../hooks/useSkillPicker';
import { AgentComposerForm } from './AgentComposerForm';
import { useComposerNotch } from '../../hooks/useComposerNotch';
import { AgentFileSection } from './AgentFiles';
import { TopicWithdrawnNotice } from '../topics/TopicWithdrawnNotice';
import { TopicNotJoinedNotice } from '../topics/TopicNotJoinedNotice';
import { TopicRecommendationNotice } from '../topics/TopicRecommendationNotice';
import { lastAnswerSteps, recommendedTopics } from './recommendedTopics';
import { TopicReleasedNotice } from '../topics/TopicReleasedNotice';
import { useTopicRefresh } from '../../hooks/useTopicRefresh';
import { AgentProtocolPanel } from './AgentProtocolPanel';
import { StartGlow, TitleCard } from '../kbSettings/assistant/StartPageParts';
import { WorkStartContext, useWorkStart } from '../agentSteps/workTime';
import { isQueuedAnswer } from './queuedAnswer';
import { ToolCodeContext, type ToolCode } from '../agentSteps/toolCodeContext';
import { API_BASE_URL, authFetch } from '../../api';
import { WORK_STATE_KEY, WorkCompactingContext } from '../agentSteps/workState';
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
import { AgentQuestionDrawer } from '../agentQuestion/AgentQuestionDrawer';
import { QuestionActions, QuestionAnswerTextarea } from '../agentQuestion/AgentQuestionComposer';
import { useQuestionAnswering, type OpenQuestion } from '../agentQuestion/useQuestionAnswering';
import { parseQuestionForm } from '../agentQuestion/questionForm';
import { usePendingInterrupts } from './usePendingInterrupts';
import { Fragment, type ReactNode, useCallback, useEffect, useEffectEvent, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { Alert, AlertAction, AlertDescription, AlertTitle, Badge, Button, ChatStage, ChatStageColumn, InputGroupAddon, Notice, PromptInputActionMenuItem, PromptInputSubmit,
  MessageScroller, MessageScrollerProvider, MessageScrollerViewport, MessageScrollerContent, MessageScrollerItem,
  MessageScrollerButton, Skeleton, cn } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { ComposerDraft, ComposerDraftStore } from '../../hooks/composerDraft';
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
import { AgentTopicPicker } from './AgentTopicPicker';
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
  resolveTopic: (id: string) => Promise<KnowledgeBase | null>;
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

function AgentDraftSubmit({ draft, disabled }: { draft: ComposerDraft; disabled: boolean }) {
  const { t } = useTheme();
  const hasText = useSyncExternalStore(draft.subscribe, draft.hasText);
  return <PromptInputSubmit className="size-10" aria-label={t('sendMessage')} disabled={disabled || !hasText}>
    <ArrowUp aria-hidden="true" />
  </PromptInputSubmit>;
}

function AgentComposer({ agentId, chat, paused, limited, contextIndicator, menuItems, question }: { agentId: string; chat: ReturnType<typeof useChat>; paused: boolean; limited?: boolean; contextIndicator: ReactNode; menuItems?: ReactNode; question?: OpenQuestion }) {
  const { t } = useTheme();
  const { draft, textareaRef, chatLoadFailed, canStopTurn, stoppingTurn, stopTurn, loading } = chat;
  const answering = useQuestionAnswering(question, draft);
  // An open question takes the text field: its text is the answer, the chat's draft waits.
  const locked = (paused && !answering) || !!limited || chatLoadFailed;
  const menuLocked = locked || !!answering;
  // At its step limit the chat stays readable and the composer stays in place, switched off.
  const placeholder = t(limited ? 'agentChatPaused' : paused ? WORK_STATE_KEY.waiting : 'agentPrompt');
  const { notch, observeNotch } = useComposerNotch();
  const picker = useSkillPicker(agentId, draft, menuLocked, textareaRef);
  // The answer starts in the text field, as in t3code: ⌥+digit picks, typing answers in own words.
  const questionId = question?.id;
  useEffect(() => {
    if (questionId && !(document.activeElement instanceof HTMLInputElement || document.activeElement instanceof HTMLTextAreaElement)) textareaRef.current?.focus();
  }, [questionId, textareaRef]);
  // Laid out like the topic chat's composer: controls in the bottom corners, the text between them.
  return (
    <AgentSkillMenu picker={picker}>
    {answering && <AgentQuestionDrawer answering={answering} />}
    <AgentComposerForm chat={chat} locked={locked} attachLocked={menuLocked} actionsRef={observeNotch('left')} leading={picker.chipNode} onMenuCloseAutoFocus={picker.onMenuCloseAutoFocus}
      menuItems={<>{picker.menuItem}{menuItems}</>} onAnswer={answering?.advance}>
      {answering ? <QuestionAnswerTextarea id="chat-message-input" ref={textareaRef} answering={answering} className="px-4 text-base leading-normal"
        enterKeyHint="next" rows={1} inlineLeft={notch.left} inlineRight={notch.right} laneHeight={48} maxHeight={240} disabled={locked} /> :
      <SkillMenuTextarea id="chat-message-input" ref={textareaRef} draft={draft} picker={picker} className="px-4 text-base leading-normal"
        aria-label={t('agentPrompt')} aria-description={paused || limited ? placeholder : undefined} placeholder={placeholder} disabled={locked}
        enterKeyHint="send" rows={1} inlineLeft={notch.left} inlineRight={notch.right} laneHeight={48} maxHeight={240} />}
      {/* A pill's round end sits in the frame's, as far in as from its bottom; a circle keeps its place. */}
      <InputGroupAddon align="inline-end" ref={observeNotch('right')} className={cn('absolute bottom-1 gap-1 p-0', answering ? 'right-2.5' : 'right-3')}>
        {contextIndicator}
        {answering ? <QuestionActions answering={answering} /> : canStopTurn ? <PromptInputSubmit className="size-10" type="button" status="streaming" disabled={stoppingTurn}
          aria-label={t('chatTurnStop')} onClick={stopTurn} /> :
          <AgentDraftSubmit draft={draft} disabled={locked || loading} />}
      </InputGroupAddon>
    </AgentComposerForm>
    </AgentSkillMenu>
  );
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
export function AgentChatView({ draftStore, agent, entry, topics, topicsStatus, reloadTopics, onJoinTopic, refreshTopic, resolveTopic, onEntry, onBranch, onNewChat }: Props) {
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
  const [picked, setPicked] = useState<string>();
  const [topicOpen, setTopicOpen] = useState(false);
  const kbId = entry?.kbId || picked;
  const [resolved, setResolved] = useState<KnowledgeBase | null>();
  const kb = kbId ? topics.get(kbId) ?? (resolved?.id === kbId ? resolved : undefined) : undefined;
  useEffect(() => {
    if (!kbId || topics.has(kbId) || topicsStatus === 'loading') return;
    let active = true;
    void resolveTopic(kbId).then(result => { if (active) setResolved(result); });
    return () => { active = false; };
  }, [kbId, topics, topicsStatus, resolveTopic]);

  const mounted = useRef(false);
  const entryRef = useRef(entry);
  useEffect(() => { entryRef.current = entry; }, [entry]);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const target = useMemo(() => ({
    agentId: agent.id, kbId,
    // A turn sent into a branch keeps the handlers of the chat it was branched from: the row
    // says which chat was admitted, and the entry on screen by then is the branch's.
    onAdmitted: (row: ChatEntry) => {
      const shown = entryRef.current;
      if (!mounted.current || (shown?.id === row.id && shown.kbId === row.kbId)) return;
      onEntry(shown?.id === row.id ? { ...shown, kbId: row.kbId } : { ...row, type: 'agent', agentId: agent.id, agentName: agent.name, canSend: true });
    },
    onBranched: (row: ChatEntry, open: boolean) => onBranch({ ...row, type: 'agent', agentId: agent.id, agentName: agent.name, canSend: true }, open && mounted.current),
    onKbUnavailable: () => {
      if (!mounted.current) return;
      setPicked(undefined);
      reloadTopics();
    },
    onKbMismatch: () => {
      const shown = entryRef.current;
      if (shown) void fetchChat(shown.id).then(result => {
        if (mounted.current && result.kind === 'found') onEntry(result.entry);
      });
    },
  }), [agent.id, agent.name, kbId, onEntry, onBranch, reloadTopics]);
  const chat = useChat({ draftStore, agent: target, currentKb: kb ?? null, files: NO_FILES, enhance: null,
    reasoningEnabled: false, webSearchEnabled: undefined, reasoningLevel: 'low' });
  const select = useEffectEvent((row: ChatEntry | null) => {
    if (row) void chat.handleSelectChat(row);
    else chat.handleNewChat();
  });
  const initialEntry = useRef(entry);
  useEffect(() => { select(initialEntry.current); }, []);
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
  // The topic can be taken offline or released while the chat is open.
  useTopicRefresh(entry?.kbId, refreshTopic, chat.loading, entry?.id);
  // The picker lists what can be picked now: a topic withdrawn or left since the list was read drops out.
  // Until this read is back nothing can be picked; a failed one offers the retry.
  const [pickerStatus, setPickerStatus] = useState<'loading' | 'loaded' | 'failed'>('loading');
  const readPickerTopics = useCallback(() => {
    setPickerStatus('loading');
    void Promise.resolve(reloadTopics()).then(ok => { if (mounted.current) setPickerStatus(ok ? 'loaded' : 'failed'); });
  }, [reloadTopics]);
  // The last answer's recommended topics the user has not joined yet: a join button each (Atlas#357).
  const lastSteps = lastAnswerSteps(chat.messages);
  const recommended = useMemo(() => recommendedTopics(lastSteps, topics), [lastSteps, topics]);
  const marker = useChatTurnMarker(chat.activeChatId);
  const paused = !!marker?.turn?.approvalPending;
  const sections = useMessageSections();
  const rights = kbSourceRights(kb ?? null);
  const context = useAgentContext(entry?.id, entry?.kbId, marker?.turn);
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
    return cards && <AgentSummaryCards cards={cards} fresh={context.summarized} seeCitations={!kbId || (!!kb && rights.seeCitations)} />;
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
  const pause = usePauseDecisions({ chatId: entry?.id, turnId: pausedTurn, agentId: agent.id, kbId, interrupts,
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
    const topic = id ? topics.get(id) ?? (id === kbId ? kb : undefined) : undefined;
    return topic ? kbSourceRights(topic) : undefined;
  }, [topics, kbId, kb]);
  const cited = useMemo(() => [...new Set(sourceTopics.values())].map(topicRights), [sourceTopics, topicRights]);
  const canPreview = (!!kb && rights.previewSources) || cited.some(r => r?.previewSources);
  const canDownload = (!!kb && rights.downloadSources) || cited.some(r => r?.downloadSources);
  const { openKbFile, previewHost } = useLibraryPreview({ canDownload });
  const openSource = useCallback((id: string, name: string, page?: number, focus?: PdfFocus) => {
    const topic = sourceTopics.get(id) ?? kbId;
    if (topic && topicRights(topic)?.previewSources) openKbFile({ id, name, mime: '', kbId: topic, page, focus });
  }, [sourceTopics, kbId, topicRights, openKbFile]);
  const preview = canPreview ? openSource : undefined;
  // A code step loads the code it ran when opened (the step list carries none); once per call.
  // A reader without citations sees no arguments, so no code either.
  const chatId = entry?.id;
  const codeVisible = !kbId || (!!kb && rights.seeCitations);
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
    <ChatContentPanel messages={shown} answering={chat.loading} transcriptKey={chat.transcriptKey} seeCitations={!kbId || (!!kb && rights.seeCitations)}
      sourceProps={{ canPreview, canDownload, onPdfOpen: preview, onPreviewSource: preview }}
      extraEntries={isAdmin && entry ? [{ id: 'agent-protocol', label: t('agentProtocol'), closeLabel: t('agentCloseProtocol'),
        shortcut: 'P', icon: <ClipboardList aria-hidden="true" />, badge: 'Admin',
        content: <AgentProtocolPanel key={marker?.turn?.revision ?? 0} chatId={entry.id} /> }] : undefined}
      filesPanel={<LibrarySidePanel chatFiles={<AgentFileSection messages={chat.messages} />} kbId={kbId ?? ''} canAdd={false} canAttach={false}
        canPreviewIn={id => (id === kbId ? !!kb && rights.previewSources : topicRights(id)?.previewSources ?? true)} />}>
      <ChatStage className="relative isolate" width={width} empty={!entry && !chat.messages.length} footer={context.compacting ? t(warningLevel ? 'contextCompactingFull' : 'contextCompactingFooter') : t('agentChatFooter')}
        header={entry?.kbId ? (kb ? <Badge>{t('agentBoundTopic').replace('{name}', kb.name)}</Badge> :
          resolved === null ? <Notice>{t('agentBoundTopicGone')}</Notice> : <Skeleton aria-label={t('loading')} className="h-6 w-32" />) :
          // A topic picked in the + menu, before the first message binds it.
          !readOnly && kb ? <Badge>{t('agentBoundTopic').replace('{name}', kb.name)}</Badge> : undefined}
        composer={readOnly && !limited ? <Alert id="chat-message-input" tabIndex={-1} live="off" tone={agentUnavailable ? 'neutral' : 'warning'}>
          <AlertTitle>{t('agentReadOnly')}</AlertTitle>
          <AlertDescription>{agentUnavailable ? t('agentHistoricalReadOnly') : t('agentLimitTitle')}</AlertDescription>
          <AlertAction>{contextIndicator}{onNewChat && <Button onClick={onNewChat}>{t('agentStartNew')}</Button>}</AlertAction>
        </Alert> : <>
          {kb && kbRequiresJoin(kb) ? <TopicNotJoinedNotice agent={agent.name} onJoin={() => onJoinTopic(kb.id)} />
            : kbChatReadOnly(kb ?? null) ? <TopicWithdrawnNotice agent={agent.name} />
            : <TopicReleasedNotice kb={entry?.kbId ? kb : undefined} messages={chat.messages} />}
          {recommended.map(topic => <TopicRecommendationNotice key={topic.id} agent={agent.name} name={topic.name} onJoin={() => onJoinTopic(topic.id)} />)}
          <AgentComposer agentId={agent.id} chat={chat} paused={paused} limited={limited} contextIndicator={contextIndicator} question={question}
            menuItems={entry?.kbId ? undefined : <PromptInputActionMenuItem role="menuitemcheckbox" aria-checked={!!kb} selected={!!kb}
              disabled={chat.loading || paused}
              // After the menu's own close: Radix hands focus back to the trigger first, then the dialog takes it.
              onSelect={() => setTimeout(() => { setTopicOpen(true); readPickerTopics(); }, 0)}>
              <Home className="mr-2 size-4" aria-hidden="true" />
              <span className="flex-1">{t('agentTopic')}</span>
              {kb && <Check size={14} aria-hidden="true" />}
            </PromptInputActionMenuItem>} />
          {!entry?.kbId && <AgentTopicPicker topics={topics} status={topicsStatus === 'loaded' ? pickerStatus : topicsStatus}
            open={topicOpen} onOpenChange={setTopicOpen} onSelect={setPicked} retry={readPickerTopics} />}
        </>}>
        {chat.chatLoadFailed ? <ChatStageColumn><Notice>{t('chatMessagesUnavailable')}</Notice>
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
                                agentChat kbId={kbId} showCitations={!kbId || (!!kb && rights.seeCitations)} literalBrackets={!kbId && (firstCited < 0 || index < firstCited)} onPdfOpen={preview} onPreviewSource={preview}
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
      <ChromeSheet wide label={t('detailsTitle')} title={t('detailsTitle')} openLabel={t('detailsOpen')} closeLabel={t('detailsClose')} icon={detailsIcon}>
        {({ close }) => <AgentChatDetails messages={chat.messages} kb={kb} onFileOpened={close}
          status={!entry && !chat.messages.length ? 'idle' : limited ? 'limit' : readOnly ? 'readOnly' : paused ? 'waiting' :
            chat.loading || marker?.turn?.status === 'running' ? 'answering' : 'ready'} />}
      </ChromeSheet>
      <ChatSwitchShortcut composer={chat.textareaRef} busy={chat.loading} transcriptKey={chat.transcriptKey} loadFailed={chat.chatLoadFailed} />
      {previewHost}
    </ChatContentPanel>
    </ToolCodeContext.Provider>
  );
}
