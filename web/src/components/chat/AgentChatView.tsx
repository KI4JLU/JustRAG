import { ArrowUp, Check, ClipboardList, Home, SquareMenu } from 'lucide-react';
import { AgentChatDetails } from './AgentChatDetails';
import { ChromeSheet } from '../shell/ChromeSheet';
import { approvalKey } from '../../chatTurns/agent';
import { AgentComposerForm } from './AgentComposerForm';
import { useComposerNotch } from '../../hooks/useComposerNotch';
import { AgentFileSection } from './AgentFiles';
import { AgentProtocolPanel } from './AgentProtocolPanel';
import { StartGlow, TitleCard } from '../kbSettings/assistant/StartPageParts';
import { AgentWorkContext, useWorkingFor } from '../agentSteps/workTime';
import { ApprovalResult } from './AgentApproval';
import { useAgentActivity } from '../../hooks/useAgentActivity';
import { useAuth } from '../../contexts/AuthContext';
import { ChatSwitchShortcut } from '../history/ChatSwitchShortcut';
import { AgentContextIndicator, AgentCompactionNote } from './AgentContextIndicator';
import { AgentSummaryCards } from './AgentSummaryCards';
import { contextDividers } from './contextDividers';
import { useAgentContext } from '../../hooks/useAgentContext';
import { AgentInterruptCard } from './AgentInterruptCard';
import { Fragment, type ReactNode, useCallback, useEffect, useEffectEvent, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { Alert, AlertAction, AlertDescription, AlertTitle, Badge, Button, ChatStage, ChatStageColumn, InputGroupAddon, PromptInputActionMenuItem, PromptInputAdaptiveTextarea, PromptInputSubmit,
  MessageScroller, MessageScrollerProvider, MessageScrollerViewport, MessageScrollerContent, MessageScrollerItem,
  MessageScrollerButton, Skeleton, Spinner, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useChat } from '../../hooks/useChat';
import { fetchChat } from '../../hooks/useChatRoute';
import type { ChatAgent } from '../../hooks/useChatAgent';
import { useChatTurnMarker } from '../../chatTurns/context';
import { useAutoScrollEnabled, useChatWidth } from '../../hooks/useChatSuggestionPrefs';
import { messageSectionKey, useMessageSections } from '../../hooks/useMessageSections';
import { useVisibleTurnRead } from '../../hooks/useVisibleTurnRead';
import type { ChatEntry, FileEntry, KnowledgeBase } from '../../types';
import type { PdfFocus } from '../../utils/passageMarks';
import { kbSourceRights } from '../../utils/kbAccess';
import { ChatContentPanel } from './ChatContentPanel';
import { AgentTopicPicker } from './AgentTopicPicker';
import { ChatLoadingStage } from './ChatTranscriptSkeleton';
import MessageBubble from './MessageBubble';
import { LibrarySidePanel } from '../files/LibrarySidePanel';
import { useLibraryPreview } from '../files/useLibraryPreview';

interface Props {
  agent: Pick<ChatAgent, 'id' | 'name'> & Partial<Pick<ChatAgent, 'description'>>;
  entry: ChatEntry | null;
  topics: ReadonlyMap<string, KnowledgeBase>;
  topicsStatus: 'loading' | 'loaded' | 'failed';
  reloadTopics: () => void;
  resolveTopic: (id: string) => Promise<KnowledgeBase | null>;
  onNewChat?: () => void;
  onEntry: (entry: ChatEntry) => void;
  /** A branch of this chat was made; the frame shows it in this view. */
  onBranch: (entry: ChatEntry, open: boolean) => void;
}

const NO_FILES: FileEntry[] = [];
// One element for every render: the frame keeps the sheet's config while it does not change.
const detailsIcon = <SquareMenu aria-hidden="true" />;
const pluginActivityLabels = { skill: 'pluginLoadingSkill', subagent: 'pluginRunningAgent', connector: 'pluginRunningConnector' };

function AgentComposer({ chat, paused, limited, contextIndicator, menuItems }: { chat: ReturnType<typeof useChat>; paused: boolean; limited?: boolean; contextIndicator: ReactNode; menuItems?: ReactNode }) {
  const { t } = useTheme();
  const { draft, textareaRef, chatLoadFailed, canStopTurn, stoppingTurn, stopTurn, loading } = chat;
  const text = useSyncExternalStore(draft.subscribe, draft.get);
  const locked = paused || !!limited || chatLoadFailed;
  // At its step limit the chat stays readable and the composer stays in place, switched off.
  const placeholder = t(limited ? 'agentChatPaused' : paused ? 'agentWaiting' : 'agentPrompt');
  const { notch, observeNotch } = useComposerNotch();
  // Laid out like the topic chat's composer: controls in the bottom corners, the text between them.
  return (
    <AgentComposerForm chat={chat} locked={locked} actionsRef={observeNotch('left')} menuItems={menuItems}>
      <PromptInputAdaptiveTextarea id="chat-message-input" ref={textareaRef} value={text} className="px-4 text-base leading-normal"
        aria-label={t('agentPrompt')} aria-description={paused || limited ? placeholder : undefined} placeholder={placeholder} disabled={locked}
        enterKeyHint="send" rows={1} inlineLeft={notch.left} inlineRight={notch.right} laneHeight={48} maxHeight={240}
        onChange={event => draft.set(event.target.value)} />
      <InputGroupAddon align="inline-end" ref={observeNotch('right')} className="absolute right-3 bottom-1 gap-1 p-0">
        {contextIndicator}
        {canStopTurn ? <PromptInputSubmit className="size-10" type="button" status="streaming" disabled={stoppingTurn}
          aria-label={t('chatTurnStop')} onClick={stopTurn} /> :
          <PromptInputSubmit className="size-10" aria-label={t('sendMessage')} disabled={locked || loading || !text.trim()}>
            <ArrowUp aria-hidden="true" />
          </PromptInputSubmit>}
      </InputGroupAddon>
    </AgentComposerForm>
  );
}

/** One mounted view owns one chat or one blank draft. Its first admission replaces the draft URL. */
export function AgentChatView({ agent, entry, topics, topicsStatus, reloadTopics, resolveTopic, onEntry, onBranch, onNewChat }: Props) {
  const { t } = useTheme();
  const { user } = useAuth();
  const isAdmin = user.role === 'admin' || user.role === 'superadmin';
  const { stepLimit, byQuestion } = useAgentActivity(entry?.id);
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
  const chat = useChat({ agent: target, currentKb: kb ?? null, files: NO_FILES, enhance: null,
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
  const marker = useChatTurnMarker(chat.activeChatId);
  const paused = !!marker?.turn?.approvalPending;
  const sections = useMessageSections();
  const rights = kbSourceRights(kb ?? null);
  const context = useAgentContext(entry?.id, entry?.kbId, marker?.turn);
  const agentUnavailable = entry?.sendDisabledReason === 'agent_unavailable';
  // The step limit pauses the chat; any other read-only chat has no composer at all.
  const limited = stepLimit !== undefined && entry?.canSend !== false;
  // When the agent began the answer it is writing: the step header counts up from here.
  const [workStart, setWorkStart] = useState<number | null>(null);
  useEffect(() => {
    // The clock is read when the answer starts, which only an effect may do.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setWorkStart(chat.loading ? Date.now() : null);
  }, [chat.loading]);
  const workingFor = useWorkingFor(workStart);
  const contextIndicator = <AgentContextIndicator context={context} running={chat.loading || marker?.turn?.status === 'running'}
    canCompact={!agentUnavailable} />;
  const warningLevel = !!context.snapshot && context.snapshot.usedPercent >= context.snapshot.thresholdPercent;
  const dividers = useMemo(() => contextDividers(chat.messages, context.snapshot?.compactions), [chat.messages, context.snapshot?.compactions]);
  const summaryAt = (boundary: number) => {
    const cards = dividers.get(boundary);
    return cards && <AgentSummaryCards cards={cards} fresh={context.summarized} seeCitations={!kbId || (!!kb && rights.seeCitations)} />;
  };
  // A branch copies settled history: not while an approval is open, and not from a chat that takes no more turns.
  const branchable = !readOnly && !paused;
  const cancelEdit = useCallback(() => chat.setEditingMessageId(null), [chat]);
  const { openKbFile, previewHost } = useLibraryPreview({ canDownload: !!kb && rights.downloadSources });
  const openSource = useCallback((id: string, name: string, page?: number, focus?: PdfFocus) => {
    if (kbId && kb && rights.previewSources) openKbFile({ id, name, mime: '', kbId, page, focus });
  }, [kbId, kb, rights.previewSources, openKbFile]);
  const preview = kb && rights.previewSources ? openSource : undefined;
  if (loading) return <ChatLoadingStage />;

  return (
    <ChatContentPanel messages={chat.messages} transcriptKey={chat.transcriptKey} seeCitations={!kbId || (!!kb && rights.seeCitations)}
      sourceProps={{ canPreview: !!kb && rights.previewSources, canDownload: !!kb && rights.downloadSources, onPdfOpen: preview, onPreviewSource: preview }}
      extraEntries={isAdmin && entry ? [{ id: 'agent-protocol', label: t('agentProtocol'), closeLabel: t('agentCloseProtocol'),
        shortcut: 'P', icon: <ClipboardList aria-hidden="true" />, badge: 'Admin',
        content: <AgentProtocolPanel key={marker?.turn?.revision ?? 0} chatId={entry.id} /> }] : undefined}
      filesPanel={<LibrarySidePanel chatFiles={<AgentFileSection messages={chat.messages} />} kbId={kbId ?? ''} canAdd={false} canAttach={false}
        canPreviewIn={id => id !== kbId || (!!kb && rights.previewSources)} />}>
      <ChatStage className="relative isolate" width={width} empty={!entry && !chat.messages.length} footer={context.compacting ? t(warningLevel ? 'contextCompactingFull' : 'contextCompactingFooter') : t('agentChatFooter')}
        header={entry?.kbId ? (kb ? <Badge>{t('agentBoundTopic').replace('{name}', kb.name)}</Badge> :
          resolved === null ? <Alert tone="neutral" icon={null}><AlertDescription>{t('agentBoundTopicGone')}</AlertDescription></Alert> : <Skeleton aria-label={t('loading')} className="h-6 w-32" />) :
          // A topic picked in the + menu, before the first message binds it.
          !readOnly && kb ? <Badge>{t('agentBoundTopic').replace('{name}', kb.name)}</Badge> : undefined}
        composer={readOnly && !limited ? <Alert id="chat-message-input" tabIndex={-1} live="off" tone={agentUnavailable ? 'neutral' : 'warning'}>
          <AlertTitle>{t('agentReadOnly')}</AlertTitle>
          <AlertDescription>{agentUnavailable ? t('agentHistoricalReadOnly') : t('agentLimitTitle')}</AlertDescription>
          <AlertAction>{contextIndicator}{onNewChat && <Button onClick={onNewChat}>{t('agentStartNew')}</Button>}</AlertAction>
        </Alert> : <>
          <AgentComposer chat={chat} paused={paused} limited={limited} contextIndicator={contextIndicator}
            menuItems={entry?.kbId ? undefined : <PromptInputActionMenuItem role="menuitemcheckbox" aria-checked={!!kb} selected={!!kb}
              disabled={chat.loading || paused}
              // After the menu's own close: Radix hands focus back to the trigger first, then the dialog takes it.
              onSelect={() => setTimeout(() => setTopicOpen(true), 0)}>
              <Home className="mr-2 size-4" aria-hidden="true" />
              <span className="flex-1">{t('agentTopic')}</span>
              {kb && <Check size={14} aria-hidden="true" />}
            </PromptInputActionMenuItem>} />
          {!entry?.kbId && <AgentTopicPicker topics={topics} status={topicsStatus} open={topicOpen} onOpenChange={setTopicOpen}
            onSelect={setPicked} retry={reloadTopics} />}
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
                      {chat.messages.map((message, index) => {
                        const id = messageSectionKey(message);
                        const activity = message.pluginActivity;
                        const latest = index === chat.messages.length - 1;
                        return <Fragment key={id}><MessageScrollerItem messageId={id} scrollAnchor={message.role === 'user'} className="transcript-row">
                          {latest && chat.loading && message.role === 'ai' && !message.content && !message.turnQueued ?
                            <Stack direction="row" gap="sm" align="center" className="text-sm text-on-surface-variant">
                              <Spinner variant="dots" label={t('preparingAnswer')} />
                              {workingFor && <span>{workingFor}</span>}
                              {activity && <span role="status">{t(pluginActivityLabels[activity.kind])}{activity.name && ' · ' + activity.name}</span>}
                            </Stack> :
                            <AgentWorkContext.Provider value={latest && chat.loading && message.role === 'ai' ? workStart : null}>
                              <MessageBubble message={message} blockRemoteMedia noSourcesNote={false} isLatest={latest} isStreaming={latest && chat.loading}
                                onEdit={branchable && message.role === 'user' ? (chat.editingMessageId === message.id ? chat.handleEditSubmit : chat.handleStartEdit) : undefined}
                                isEditing={chat.editingMessageId === message.id} onEditCancel={cancelEdit}
                                onFork={branchable && message.role === 'ai' ? chat.handleForkFromMessage : undefined}
                                onRegenerate={branchable && message.role === 'ai' && !chat.detachedTurnPending ? chat.handleRegenerate : undefined}
                                onRetrySend={message.retryRegenerate && !chat.detachedTurnPending && !chat.loading ? chat.handleRegenerate : undefined}
                                kbId={kbId} showCitations={!kbId || (!!kb && rights.seeCitations)} literalBrackets={!kbId && !message.sources?.length} onPdfOpen={preview} onPreviewSource={preview}
                                sourcesOpen={sections.isOpen(id, 'sources')} reasoningOpen={sections.isOpen(id, 'reasoning')} onToggleSection={sections.toggle} />
                            </AgentWorkContext.Provider>}
                          {message.id && byQuestion.get(message.id)?.map(approval => <ApprovalResult key={approvalKey(approval)} approval={approval} />)}
                        </MessageScrollerItem>{summaryAt(index + 1)}</Fragment>;
                      })}
                      {context.compacting && <AgentCompactionNote />}
                      {limited && <Alert tone="warning" live="polite">
                        <AlertTitle>{t('agentLimitTitle')}</AlertTitle>
                        {stepLimit != null && <AlertDescription>{t('agentLimitExplanation').replace('{n}', String(stepLimit))}</AlertDescription>}
                        {onNewChat && <AlertAction><Button onClick={onNewChat}>{t('agentStartNew')}</Button></AlertAction>}
                      </Alert>}
                      {!readOnly && paused && entry && marker?.turn && <AgentInterruptCard key={marker.turn.id} chatId={entry.id} turnId={marker.turn.id} agentId={agent.id} kbId={kbId} selectQuestion={chat.setActiveLeafId} />}
                    </MessageScrollerContent>
                  </ChatStageColumn>
                </MessageScrollerViewport>
                <MessageScrollerButton />
              </MessageScroller>
            </MessageScrollerProvider>
          )}
      </ChatStage>
      <ChromeSheet wide label={t('detailsTitle')} title={t('detailsTitle')} openLabel={t('detailsOpen')} closeLabel={t('detailsClose')} icon={detailsIcon}>
        {() => <AgentChatDetails agentName={agent.name} messages={chat.messages} startedAt={entry?.createdAt} kb={kb} toolUse={context.snapshot?.toolUse}
          status={!entry && !chat.messages.length ? 'idle' : limited ? 'limit' : readOnly ? 'readOnly' : paused ? 'waiting' :
            chat.loading || marker?.turn?.status === 'running' ? 'answering' : 'ready'} />}
      </ChromeSheet>
      <ChatSwitchShortcut composer={chat.textareaRef} busy={chat.loading} transcriptKey={chat.transcriptKey} loadFailed={chat.chatLoadFailed} />
      {previewHost}
    </ChatContentPanel>
  );
}
