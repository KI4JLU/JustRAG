import { useState, useCallback, useEffect, useMemo, type ComponentProps, type ReactNode } from 'react';
import { AppShellSidePanel, Badge, usePersistedWidth } from '@ki4jlu/design-system';
import { FileText, Files, Quote } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { SourcePanelContext, type SourcePanelApi, type SourcePanelTarget } from '../../contexts/SourcePanelContext';
import { IS_APPLE } from '../../utils/searchShortcut';
import { STORAGE_NAMESPACE } from '../../hooks/useStoredFlag';
import type { FileEntry, Message } from '../../types';
import { CitationsPanel } from '../sources/CitationsPanel';
import { SourcePanel } from '../sources/SourcePanel';

// The panel width is shared between chats and remembered per device.
const CITATION_TAB = 'citation';
const CITATIONS_TAB = 'citations';
// The user's file library (Dateien), to drag into Quellen or the composer.
const FILES_TAB = 'files';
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
  extraEntries?: readonly ChatPanelEntry[];
  children: ReactNode;
  messages: Message[];
  transcriptKey: number;
  files?: FileEntry[];
  filesPanel: ReactNode;
  seeCitations: boolean;
  sourceProps: Pick<ComponentProps<typeof SourcePanel>, 'canPreview' | 'canDownload' | 'onPdfOpen' | 'onPreviewSource' | 'onPreviewUserFile' | 'onAskAbout'>;
}

export function ChatContentPanel({ children, messages, transcriptKey, files, filesPanel, seeCitations, sourceProps, extraEntries }: ChatContentPanelProps) {
  const { t } = useTheme();
  // „In Quelle öffnen": one cited source beside the answers, closed again
  // whenever another chat's transcript is loaded.
  const [sourcePanelTarget, setSourcePanelTarget] = useState<SourcePanelTarget | null>(null);
  // The chat's side panel (set up below): whether it is shown, its open
  // tabs in strip order, and the shown one.
  const [sidePanelOpen, setSidePanelOpen] = useState(false);
  const [sidePanelMaximized, setSidePanelMaximized] = useState(false);
  const [sideTabs, setSideTabs] = useState<string[]>([]);
  const [activeSideTab, setActiveSideTab] = useState<string | null>(null);
  const [panelTranscriptKey, setPanelTranscriptKey] = useState(transcriptKey);
  if (panelTranscriptKey !== transcriptKey) {
    setPanelTranscriptKey(transcriptKey);
    // The cited source belongs to that transcript; the citation list
    // follows the chat and stays.
    setSourcePanelTarget(null);
    const rest = sideTabs.filter(tab => tab !== CITATION_TAB);
    if (rest.length !== sideTabs.length) {
      setSideTabs(rest);
      if (activeSideTab === CITATION_TAB) setActiveSideTab(rest[rest.length - 1] ?? null);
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
    />
  );
  return (
    <SourcePanelContext.Provider value={sourcePanelApi}>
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
        {activeSideTab === CITATION_TAB ? sourcePanel : entries.find(entry => entry.id === activeSideTab)?.content}
      </AppShellSidePanel>
    </SourcePanelContext.Provider>
  );
}
