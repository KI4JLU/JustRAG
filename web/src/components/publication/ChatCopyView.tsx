import { useCallback, useEffect, useMemo, useState } from 'react';
import { ArrowLeft, FileText, Quote } from 'lucide-react';
import {
    Alert, AlertAction, AlertDescription, AppShellSidePanel, Badge, Button, ChatStage, ChatStageColumn,
    MessageScroller, MessageScrollerButton, MessageScrollerContent, MessageScrollerItem, MessageScrollerProvider,
    MessageScrollerViewport, usePersistedWidth,
} from '@ki4jlu/design-system';
import { SourcePanelContext, type SourcePanelApi, type SourcePanelTarget } from '../../contexts/SourcePanelContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useChatWidth } from '../../hooks/useChatSuggestionPrefs';
import { messageSectionKey, useMessageSections } from '../../hooks/useMessageSections';
import { STORAGE_NAMESPACE } from '../../hooks/useStoredFlag';
import type { FeedbackSnapshot } from '../../publication/api';
import type { Message } from '../../types';
import { formatDaySeparator, sameLocalDay } from '../../utils/chatDates';
import { errorInfo } from '../../utils/userErrors';
import MessageBubble from '../chat/MessageBubble';
import { ChatTranscriptSkeleton } from '../chat/ChatTranscriptSkeleton';
import { CitationsPanel } from '../sources/CitationsPanel';
import { SourcePanel } from '../sources/SourcePanel';

const CITATIONS_TAB = 'citations';
const CITATION_TAB = 'citation';
// The chat's side panel width: the copy opens its sources as wide as a chat does.
const SIDE_PANEL_WIDTH_KEY = `${STORAGE_NAMESPACE}kb.sidepanel.width`;
const SIDE_PANEL_BOUNDS = { min: 360, max: 900, default: 480 } as const;

interface Props {
    load: (signal: AbortSignal) => Promise<FeedbackSnapshot>;
    onBack: () => void;
}

/**
 * A frozen chat copy (kb_feedback_snapshots), shown as the chat itself: the
 * same stage, bubbles and source panel, read-only. In place of the composer it
 * says what the copy is. The sources come from the copy alone, so a deleted
 * file still shows its passages, and no file is previewed or downloaded.
 */
export function ChatCopyView({ load, onBack }: Props) {
    const { t, language } = useTheme();
    const [chatWidth] = useChatWidth();
    const [snapshot, setSnapshot] = useState<FeedbackSnapshot | null>(null);
    // 'gone': the copy does not exist or is not the caller's to see (404/403) —
    // retrying cannot help. 'error': network or server trouble, worth a retry.
    const [failed, setFailed] = useState<false | 'gone' | 'error'>(false);
    const [retry, setRetry] = useState(0);
    useEffect(() => {
        const abort = new AbortController();
        setFailed(false);
        load(abort.signal).then(setSnapshot, (err) => {
            if (abort.signal.aborted) return;
            const { status } = errorInfo(err);
            setFailed(status === 403 || status === 404 ? 'gone' : 'error');
        });
        return () => abort.abort();
    }, [load, retry]);

    const messages = useMemo<Message[]>(() => (snapshot?.messages ?? []).map((message, index) => ({
        ...message, id: `copy-${index}`, sources: message.sources ?? undefined,
    })), [snapshot]);
    const sections = useMessageSections();

    const [target, setTarget] = useState<SourcePanelTarget | null>(null);
    const [tabs, setTabs] = useState<string[]>([]);
    const [activeTab, setActiveTab] = useState<string | null>(null);
    const [panelOpen, setPanelOpen] = useState(false);
    const [maximized, setMaximized] = useState(false);
    const [panelWidth, setPanelWidth] = usePersistedWidth(SIDE_PANEL_WIDTH_KEY, {
        defaultWidth: SIDE_PANEL_BOUNDS.default, minWidth: SIDE_PANEL_BOUNDS.min, maxWidth: SIDE_PANEL_BOUNDS.max,
    });
    const showTab = useCallback((id: string) => {
        setTabs(prev => (prev.includes(id) ? prev : [...prev, id]));
        setActiveTab(id);
        setPanelOpen(true);
    }, []);
    const closeTab = useCallback((id: string) => {
        const index = tabs.indexOf(id);
        if (index < 0) return;
        const rest = tabs.filter(tab => tab !== id);
        setTabs(rest);
        if (id === CITATION_TAB) setTarget(null);
        if (id === activeTab) setActiveTab(rest[Math.min(index, rest.length - 1)] ?? null);
        if (rest.length === 0) setPanelOpen(false);
    }, [tabs, activeTab]);
    const sourcePanel = useMemo<SourcePanelApi>(() => ({
        target,
        open: (next) => { setTarget(next); showTab(CITATION_TAB); },
        close: () => closeTab(CITATION_TAB),
    }), [target, showTab, closeTab]);

    const header = (
        <>
            <Button variant="ghost" size="sm" onClick={onBack}>
                <ArrowLeft className="size-4" aria-hidden="true" /> {t('back')}
            </Button>
            <Badge tone="neutral">{t('feedbackCopyTitle')}</Badge>
        </>
    );
    // Where a chat has its composer: what this copy is, and that the person who
    // rated it saw the answers without their sources.
    const notice = (
        <div className="flex flex-col gap-2" data-testid="chat-copy-notice">
            <Alert icon={null} tone="neutral"><AlertDescription>{t('feedbackCopyDescription')}</AlertDescription></Alert>
            {snapshot?.citationsHidden && <Alert icon={null} tone="neutral"><AlertDescription>{t('feedbackCopyCitationsHidden')}</AlertDescription></Alert>}
        </div>
    );

    return (
        <SourcePanelContext.Provider value={sourcePanel}>
            <ChatStage width={chatWidth} header={header} composer={notice} footer={t('chatFooter')} aria-busy={!snapshot && !failed}>
                {failed === 'gone' ? (
                    <ChatStageColumn>
                        <Alert tone="info">
                            <AlertDescription>{t('feedbackCopyNotFound')}</AlertDescription>
                            <AlertAction><Button variant="outline" size="sm" onClick={onBack}>{t('back')}</Button></AlertAction>
                        </Alert>
                    </ChatStageColumn>
                ) : failed ? (
                    <ChatStageColumn>
                        <Alert tone="warning">
                            <AlertDescription>{t('feedbackCopyFailed')}</AlertDescription>
                            <AlertAction><Button variant="outline" size="sm" onClick={() => setRetry(retry + 1)}>{t('asstRetry')}</Button></AlertAction>
                        </Alert>
                    </ChatStageColumn>
                ) : !snapshot ? (
                    <ChatTranscriptSkeleton />
                ) : (
                    <MessageScrollerProvider autoScroll={false} defaultScrollPosition="last-anchor">
                        <MessageScroller>
                            <MessageScrollerViewport>
                                <ChatStageColumn asChild>
                                    <MessageScrollerContent className="transcript gap-0">
                                        {messages.map((message, index) => {
                                            const prevAt = messages.slice(0, index).reverse().find(m => m.createdAt)?.createdAt;
                                            const daySeparator = message.createdAt && (!prevAt || !sameLocalDay(prevAt, message.createdAt))
                                                ? formatDaySeparator(message.createdAt, language)
                                                : null;
                                            const key = messageSectionKey(message);
                                            return (
                                                <MessageScrollerItem key={message.id} messageId={message.id} scrollAnchor={message.role === 'user'} className="transcript-row">
                                                    {daySeparator && (
                                                        <div className="mb-4 text-center text-sm text-on-surface-variant">{daySeparator}</div>
                                                    )}
                                                    <MessageBubble
                                                        readOnly
                                                        message={message}
                                                        reasoningOpen={sections.isOpen(key, 'reasoning')}
                                                        sourcesOpen={sections.isOpen(key, 'sources')}
                                                        confidenceOpen={sections.isOpen(key, 'confidence')}
                                                        conflictsOpen={sections.isOpen(key, 'conflicts')}
                                                        onToggleSection={sections.toggle}
                                                    />
                                                </MessageScrollerItem>
                                            );
                                        })}
                                    </MessageScrollerContent>
                                </ChatStageColumn>
                            </MessageScrollerViewport>
                            <MessageScrollerButton />
                        </MessageScroller>
                    </MessageScrollerProvider>
                )}
            </ChatStage>
            <AppShellSidePanel
                label={t('sidePanelLabel')}
                isOpen={panelOpen}
                onOpenChange={setPanelOpen}
                expandLabel={t('sidePanelShow')}
                collapseLabel={t('sidePanelHide')}
                tabs={tabs.flatMap(id => (
                    id === CITATIONS_TAB
                        ? [{ id, title: t('sidePanelCitations'), icon: <Quote aria-hidden="true" />, closeLabel: t('sidePanelCloseCitations') }]
                        : target ? [{ id, title: target.source.title, icon: <FileText aria-hidden="true" />, closeLabel: t('sourcePanelClose') }] : []
                ))}
                activeTabId={activeTab}
                onTabChange={setActiveTab}
                onTabClose={closeTab}
                tabListLabel={t('sidePanelTabs')}
                launchers={[{ id: CITATIONS_TAB, label: t('sidePanelCitations'), icon: <Quote aria-hidden="true" /> }]}
                onLaunch={showTab}
                addLabel={t('sidePanelAdd')}
                maximizeLabel={t('sidePanelMaximize')}
                restoreLabel={t('sidePanelRestore')}
                isMaximized={maximized}
                onMaximizedChange={setMaximized}
                width={panelWidth}
                resize={{ minWidth: SIDE_PANEL_BOUNDS.min, maxWidth: SIDE_PANEL_BOUNDS.max, onWidthChange: setPanelWidth, label: t('sidePanelResize') }}
            >
                {activeTab === CITATIONS_TAB ? (
                    <CitationsPanel messages={messages} target={target} onOpen={sourcePanel.open} />
                ) : target && (
                    <SourcePanel
                        target={target}
                        onClose={sourcePanel.close}
                        onPassage={(passage) => setTarget(prev => (prev ? { ...prev, passage } : prev))}
                        onNavigate={setTarget}
                        canPreview={false}
                        canDownload={false}
                    />
                )}
            </AppShellSidePanel>
        </SourcePanelContext.Provider>
    );
}
