import type { CitedSource } from '../../utils/sourceDisplay';
import { useState, useCallback, useEffect, useEffectEvent, useMemo, useRef, type ComponentProps, type ReactNode } from 'react';
import { AppShellSidePanel, Badge, usePersistedWidth } from '@ki4jlu/design-system';
import { FileText, Files, Quote } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { FilePanelContext, type FilePanelApi } from '../../contexts/FilePanelContext';
import { previewKindOf } from '../../utils/previewKind';
import { useLibraryPreview } from '../files/useLibraryPreview';
import { AnswerFilePanel } from './AnswerFilePanel';
import { SourcePanelContext, type SourcePanelApi, type SourcePanelTarget } from '../../contexts/SourcePanelContext';
import { IS_APPLE } from '../../utils/searchShortcut';
import { STORAGE_NAMESPACE } from '../../hooks/useStoredFlag';
import type { ChatSidePanelState } from '../../hooks/chatViewState';
import type { FileEntry, Message, MessageAttachment } from '../../types';
import { CitationsPanel } from '../sources/CitationsPanel';
import { SourcePanel } from '../sources/SourcePanel';

// The panel width is shared between chats and remembered per device.
const CITATION_TAB = 'citation';
const CITATIONS_TAB = 'citations';
// One file of an answer, to read beside the chat.
const ANSWER_FILE_TAB = 'answer-file';
// What the panel shows itself; every other kind has its own viewer.
const PANEL_KINDS = new Set(['markdown', 'text', 'document', 'spreadsheet']);
// The user's file library (Dateien), to drag into Quellen or the composer.
const FILES_TAB = 'files';
const panelShows = (file: MessageAttachment) => PANEL_KINDS.has(previewKindOf({ name: file.name, type: file.mime }) ?? '');
const fileKey = (file: MessageAttachment) => JSON.stringify([file.userFileId, file.name]);
const SIDE_PANEL_CHORD = IS_APPLE ? 'Meta+Alt' : 'Control+Alt';
const isSidePanelChord = (e: KeyboardEvent) =>
  e.altKey && !e.shiftKey && (IS_APPLE ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey);
const SIDE_PANEL_WIDTH_KEY = `${STORAGE_NAMESPACE}kb.sidepanel.width`;
const SIDE_PANEL_BOUNDS = { min: 360, max: 900, default: 480 } as const;


export interface ChatPanelEntry {
  id: string;
  label: string;
  icon: ReactNode;
  shortcut: string;
  badge?: string;
  closeLabel: string;
  content: ReactNode;
}

interface ChatContentPanelProps {
  /** The chat on screen: its side panel is kept with the chat and comes back as it was left. Null for a new chat. */
  chatId?: string | null;
  /** The chat's saved panel (`useChatViewState`): null until read, false when the chat has none. */
  savedPanel?: ChatSidePanelState | false | null;
  /** Saves the chat's panel when the user changes it. */
  onPanelChange?: (panel: ChatSidePanelState) => void;
  /**
   * A message is on its way. A new chat gets its id while its first message is sent: it keeps
   * the panel it shows. An id that arrives otherwise is another chat being opened.
   */
  sending?: boolean;
  extraEntries?: readonly ChatPanelEntry[];
  /** An answer is being written: a file it hands over opens beside the chat. */
  answering?: boolean;
  children: ReactNode;
  messages: Message[];
  transcriptKey: number;
  files?: FileEntry[];
  filesPanel: ReactNode;
  seeCitations: boolean;
  sourceProps: Pick<ComponentProps<typeof SourcePanel>, 'canPreview' | 'canDownload' | 'onPdfOpen' | 'onPreviewSource' | 'onPreviewUserFile' | 'onAskAbout'>;
  /** A chat whose sources come from several topics: the rights of the shown
   *  source's own topic, in place of sourceProps' (an agent chat). */
  sourceRights?: (source: CitedSource) => { canPreview: boolean; canDownload: boolean };
}

export function ChatContentPanel({ chatId = null, savedPanel = null, onPanelChange, sending = false, children, messages, transcriptKey, files, filesPanel, seeCitations, sourceProps, sourceRights, extraEntries, answering = false }: ChatContentPanelProps) {
  const { t } = useTheme();
  // „In Quelle öffnen": one cited source beside the answers, closed again
  // whenever another chat's transcript is loaded.
  const [sourcePanelTarget, setSourcePanelTarget] = useState<SourcePanelTarget | null>(null);
  const [answerFile, setAnswerFile] = useState<MessageAttachment | null>(null);
  // The chat's side panel (set up below): whether it is shown, its open
  // tabs in strip order, and the shown one.
  // Each chat keeps how it was left, on the server (useChatViewState): shown or not, maximised, its
  // open tabs. Another chat starts closed until its own is read; a new chat that was just saved
  // keeps what it shows and saves it as its own.
  const [sidePanelOpen, setSidePanelOpen] = useState(false);
  const [sidePanelMaximized, setSidePanelMaximized] = useState(false);
  const [sideTabs, setSideTabs] = useState<string[]>([]);
  const [activeSideTab, setActiveSideTab] = useState<string | null>(null);
  const [panelChat, setPanelChat] = useState(chatId);
  // The chat whose saved panel is on screen (or was taken over from the new chat): until then nothing is saved.
  const [appliedFor, setAppliedFor] = useState<string | null>(null);
  if (panelChat !== chatId) {
    setPanelChat(chatId);
    if (panelChat === null && sending) setAppliedFor(chatId);
    else {
      setSidePanelOpen(false);
      setSidePanelMaximized(false);
      setSideTabs([]);
      setActiveSideTab(null);
      setSourcePanelTarget(null);
      setAnswerFile(null);
    }
  }
  if (chatId && appliedFor !== chatId && savedPanel !== null && panelChat === chatId) {
    setAppliedFor(chatId);
    if (savedPanel) {
      setSidePanelOpen(savedPanel.open);
      setSidePanelMaximized(savedPanel.maximized);
      setSideTabs(savedPanel.tabs);
      setActiveSideTab(savedPanel.active);
    }
  }
  // A cited source and an answer's file belong to the moment, not to the chat: not kept.
  const keptTabs = sideTabs.filter(tab => tab !== CITATION_TAB && tab !== ANSWER_FILE_TAB);
  const keptActive = activeSideTab && keptTabs.includes(activeSideTab) ? activeSideTab : keptTabs[keptTabs.length - 1] ?? null;
  const panelToSave = JSON.stringify({ open: sidePanelOpen && keptTabs.length > 0, maximized: sidePanelMaximized, tabs: keptTabs, active: keptActive });
  const lastSaved = useRef<{ chatId: string; panel: string } | null>(null);
  const savePanel = useEffectEvent((panel: string) => onPanelChange?.(JSON.parse(panel) as ChatSidePanelState));
  // What the chat had when its panel was applied: showing it again is not a change.
  const isSaved = useEffectEvent((panel: string) => !!savedPanel && JSON.stringify({
    open: savedPanel.open && savedPanel.tabs.length > 0, maximized: savedPanel.maximized, tabs: savedPanel.tabs,
    active: savedPanel.active && savedPanel.tabs.includes(savedPanel.active) ? savedPanel.active : savedPanel.tabs[savedPanel.tabs.length - 1] ?? null,
  }) === panel);
  useEffect(() => {
    if (!chatId || appliedFor !== chatId) return;
    const before = lastSaved.current;
    if (before?.chatId === chatId ? before.panel === panelToSave : isSaved(panelToSave)) {
      lastSaved.current = { chatId, panel: panelToSave };
      return;
    }
    // Debounced: a run of tab clicks is one write.
    const timer = setTimeout(() => {
      lastSaved.current = { chatId, panel: panelToSave };
      savePanel(panelToSave);
    }, 400);
    return () => clearTimeout(timer);
  }, [chatId, appliedFor, panelToSave]);
  const [panelTranscriptKey, setPanelTranscriptKey] = useState(transcriptKey);
  if (panelTranscriptKey !== transcriptKey) {
    setPanelTranscriptKey(transcriptKey);
    // The cited source and the answer's file belong to that transcript; the
    // citation list follows the chat and stays.
    setSourcePanelTarget(null);
    setAnswerFile(null);
    const rest = sideTabs.filter(tab => tab !== CITATION_TAB && tab !== ANSWER_FILE_TAB);
    if (rest.length !== sideTabs.length) {
      setSideTabs(rest);
      if (activeSideTab === CITATION_TAB || activeSideTab === ANSWER_FILE_TAB) setActiveSideTab(rest[rest.length - 1] ?? null);
      if (rest.length === 0) setSidePanelOpen(false);
    }
  }
  // The side panel beside the chat (the shell's AppShellSidePanel): a cited
  // source is a tab in it. Its toggle hides the panel and keeps the tab;
  // closing the tab hides the panel, as closing the last tab does.
  const [sidePanelWidth, setSidePanelWidth] = usePersistedWidth(SIDE_PANEL_WIDTH_KEY, {
    defaultWidth: SIDE_PANEL_BOUNDS.default, minWidth: SIDE_PANEL_BOUNDS.min, maxWidth: SIDE_PANEL_BOUNDS.max,
  });
  const showSideTab = useCallback((id: string) => {
    setSideTabs(prev => (prev.includes(id) ? prev : [...prev, id]));
    setActiveSideTab(id);
    setSidePanelOpen(true);
  }, [setActiveSideTab, setSidePanelOpen]);
  // The tab that takes a closed one's place becomes active; closing the
  // last one hides the panel.
  const closeSideTab = useCallback((id: string) => {
    const index = sideTabs.indexOf(id);
    if (index < 0) return;
    const rest = sideTabs.filter(tab => tab !== id);
    setSideTabs(rest);
    if (id === CITATION_TAB) setSourcePanelTarget(null);
    if (id === ANSWER_FILE_TAB) setAnswerFile(null);
    if (id === activeSideTab) setActiveSideTab(rest[Math.min(index, rest.length - 1)] ?? null);
    if (rest.length === 0) setSidePanelOpen(false);
  }, [sideTabs, activeSideTab, setSourcePanelTarget, setActiveSideTab, setSidePanelOpen]);
  // ⌥⌘B (Ctrl+Alt+B) shows and hides the side panel, ⌥⌘F maximises it.
  // By `code`: with ⌥ held, macOS reports another character as `key`.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isSidePanelChord(e)) return;
      if (e.code === 'KeyB') {
        e.preventDefault();
        setSidePanelOpen(open => !open);
      } else if (e.code === 'KeyF') {
        e.preventDefault();
        setSidePanelOpen(true);
        setSidePanelMaximized(max => !max);
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, []);
  const sourcePanelApi = useMemo<SourcePanelApi>(() => ({
    target: sourcePanelTarget,
    open: (target) => { setSourcePanelTarget(target); showSideTab(CITATION_TAB); },
    close: () => closeSideTab(CITATION_TAB),
  }), [sourcePanelTarget, showSideTab, closeSideTab, setSourcePanelTarget]);
  const { openPreview, previewHost } = useLibraryPreview();
  const filePanelApi = useMemo<FilePanelApi>(() => ({
    openFile: sidePanelOpen && activeSideTab === ANSWER_FILE_TAB ? answerFile : null,
    open: (file) => {
      if (panelShows(file)) {
        setAnswerFile(file);
        showSideTab(ANSWER_FILE_TAB);
      } else openPreview({ id: file.userFileId, name: file.name, mime: file.mime, kbs: [] });
    },
  }), [answerFile, sidePanelOpen, activeSideTab, showSideTab, openPreview]);
  // Opens the file an answer hands over while it is written, once — not one a
  // loaded chat already has, and not over the chat on a narrow screen.
  const before = useRef<ReadonlySet<string> | null>(null);
  const startAnswer = useEffectEvent(() => { before.current = new Set(messages.flatMap(message => message.attachments?.map(fileKey) ?? [])); });
  useEffect(() => { before.current = null; }, [transcriptKey]);
  useEffect(() => { if (answering) startAnswer(); }, [answering, transcriptKey]);
  const last = messages[messages.length - 1];
  const handedOver = last?.role === 'ai' ? last.attachments : undefined;
  const openHandedOver = useEffectEvent((files: MessageAttachment[]) => {
    const known = before.current;
    const file = known && files.find(f => !known.has(fileKey(f)) && panelShows(f));
    if (!file) return;
    before.current = null;
    if (window.matchMedia('(min-width: 1024px)').matches) filePanelApi.open(file);
  });
  useEffect(() => { if (handedOver?.length) openHandedOver(handedOver); }, [handedOver]);
  const sourcePanelFile = sourcePanelTarget?.source.fileId
    ? files?.find(f => f.id === sourcePanelTarget.source.fileId)
    : undefined;

  const entries: ChatPanelEntry[] = [
    ...(seeCitations ? [{ id: CITATIONS_TAB, label: t('sidePanelCitations'), closeLabel: t('sidePanelCloseCitations'),
      icon: <Quote aria-hidden="true" />, shortcut: t('sidePanelCitationsKey'),
      content: <CitationsPanel messages={messages} target={sourcePanelTarget} onOpen={sourcePanelApi.open} /> }] : []),
    { id: FILES_TAB, label: t('filesNav'), closeLabel: t('sidePanelCloseFiles'),
      icon: <Files aria-hidden="true" />, shortcut: t('sidePanelFilesKey'), content: filesPanel },
    ...(extraEntries ?? []),
  ];
  const sourcePanel = sourcePanelTarget && (
    <SourcePanel
      target={sourcePanelTarget} onClose={sourcePanelApi.close}
      onPassage={passage => setSourcePanelTarget(prev => prev && { ...prev, passage })}
      onNavigate={setSourcePanelTarget} fileOrigin={sourcePanelFile?.origin} fileType={sourcePanelFile?.type}
      {...sourceProps}
      {...sourceRights?.(sourcePanelTarget.source)}
    />
  );
  return (
    <SourcePanelContext.Provider value={sourcePanelApi}>
    <FilePanelContext.Provider value={filePanelApi}>
      {children}
      <AppShellSidePanel
        label={t('sidePanelLabel')}
        isOpen={sidePanelOpen}
        onOpenChange={setSidePanelOpen}
        expandLabel={t('sidePanelShow')}
        collapseLabel={t('sidePanelHide')}
        tabs={sideTabs.flatMap(id => {
          const entry = entries.find(item => item.id === id);
          if (entry) return [{ id, title: entry.label, icon: entry.icon, closeLabel: entry.closeLabel }];
          if (id === ANSWER_FILE_TAB && answerFile) return [{ id, title: answerFile.name, icon: <FileText aria-hidden="true" />, closeLabel: t('sidePanelCloseFile') }];
          return id === CITATION_TAB && sourcePanelTarget ? [{ id, title: sourcePanelTarget.source.title,
            icon: <FileText aria-hidden="true" />, closeLabel: t('sourcePanelClose') }] : [];
        })}
        activeTabId={activeSideTab}
        onTabChange={setActiveSideTab}
        onTabClose={closeSideTab}
        tabListLabel={t('sidePanelTabs')}
        launchers={entries.map(entry => entry.badge ? { ...entry, icon: <Badge>{entry.badge}</Badge> } : entry)}
        onLaunch={showSideTab}
        addLabel={t('sidePanelAdd')}
        maximizeLabel={t('sidePanelMaximize')}
        restoreLabel={t('sidePanelRestore')}
        isMaximized={sidePanelMaximized}
        onMaximizedChange={setSidePanelMaximized}
        toggleKeyShortcuts={`${SIDE_PANEL_CHORD}+B`}
        maximizeKeyShortcuts={`${SIDE_PANEL_CHORD}+F`}
        width={sidePanelWidth}
        resize={{
          minWidth: SIDE_PANEL_BOUNDS.min,
          maxWidth: SIDE_PANEL_BOUNDS.max,
          onWidthChange: setSidePanelWidth,
          label: t('sidePanelResize'),
        }}
      >
        {activeSideTab === CITATION_TAB ? sourcePanel
          : activeSideTab === ANSWER_FILE_TAB ? answerFile && <AnswerFilePanel key={answerFile.userFileId} file={answerFile} /> : entries.find(entry => entry.id === activeSideTab)?.content}
      </AppShellSidePanel>
      {previewHost}
    </FilePanelContext.Provider>
    </SourcePanelContext.Provider>
  );
}
