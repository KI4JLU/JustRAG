import { memo, useMemo, type ReactNode } from 'react';
import { AudioLines, MailOpen, MessageSquare, MessageSquareDot, Pencil, Pin, PinOff, Plus, RotateCw, Trash2 } from 'lucide-react';
import {
  Button,
  SidebarAction,
  SidebarCard,
  SidebarCardGroup,
  SidebarCardList,
  SidebarPanel,
  SidebarRail,
  SidebarRailItem,
  SidebarSection,
  Skeleton,
  useSidebarCollapsed,
} from '@ki4jlu/design-system';
import { useAppNav } from '../../contexts/AppNavContext';
import { useModalContext } from '../../contexts/ModalContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useFoldedSections } from '../../hooks/useFoldedSections';
import '../shell/sidebar-primitives.css';
import {
  type AgeRange,
  groupByAge,
  refreshTranscriptionHistory,
  transcriptionHistoryApi,
  useTranscriptionHistory,
} from './transcriptionHistory';
import type { TranscriptEntry } from './transcripts';
import type { TranscriptPatch } from './types';

/** The fold key of the list; remembered with the other sidebar sections. */
const FOLD_KEY = 'transcriptions';

const AGE_LABELS: Record<AgeRange, string> = {
  today: 'transcriptionHistoryToday',
  week: 'transcriptionHistoryWeek',
  month: 'transcriptionHistoryMonth',
  older: 'transcriptionHistoryOlder',
};

export interface TranscriptionHistoryPanelProps {
  /** The app's primary navigation rows, shown above the list (and in the collapsed rail). */
  nav?: ReactNode;
  /** The transcript that is open, if one is: its row is marked, and deleting it leaves the page. */
  activeId?: string | null;
}

/**
 * The sidebar's „Verlauf" while the transcription pages are open: the finished transcripts
 * instead of the chats, as ki-chat lists them beside its transcript page: the days („Heute", „Gestern",
 * a date) and a row per transcript („Transkript 1", all its files) that opens it. The chats' own
 * history is not touched; it is back as soon as another page is open.
 */
function TranscriptionHistoryPanelComp({ nav, activeId = null }: TranscriptionHistoryPanelProps) {
  const { t } = useTheme();
  const collapsed = useSidebarCollapsed();
  const { state, retry } = useTranscriptionHistory();
  const { onOpenTranscriptionResult, onViewTranscription } = useAppNav();
  const { showConfirm, showPrompt } = useModalContext();
  const toast = useToast();
  const folds = useFoldedSections();
  // As the chats: the pinned transcripts on top in „Angepinnt", the others by age below.
  const pinned = useMemo(() => state.transcripts.filter((entry) => entry.pinned), [state.transcripts]);
  const groups = useMemo(() => groupByAge(state.transcripts.filter((entry) => !entry.pinned)), [state.transcripts]);

  /** Changes a transcript on the server, then reads the list again; a refusal says so. */
  const update = async (entry: TranscriptEntry, patch: TranscriptPatch, errorKey: string): Promise<void> => {
    try {
      await transcriptionHistoryApi().updateTranscript(entry.id, patch);
    } catch {
      toast.error(t(errorKey));
      return;
    }
    void refreshTranscriptionHistory();
  };

  const open = (entry: TranscriptEntry): void => {
    onOpenTranscriptionResult?.(entry.id);
    // Opened is read: the dot goes.
    if (entry.unread) void update(entry, { unread: false }, 'chatReadStateError');
  };

  const rename = async (entry: TranscriptEntry): Promise<void> => {
    const next = await showPrompt(t('transcriptionRenamePrompt'), entry.name, t('transcriptionRename'));
    const name = next?.trim();
    if (!name || name === entry.name) return;
    await update(entry, { name }, 'transcriptionRenameError');
  };

  /** A row's menu, as a chat's in the history: pin, read state, rename, then delete apart. */
  const actionsOf = (entry: TranscriptEntry) => [
    entry.pinned
      ? { label: t('unpinChat'), icon: <PinOff size={16} aria-hidden="true" />, onSelect: () => { void update(entry, { pinned: false }, 'transcriptionPinError'); } }
      : { label: t('pinChat'), icon: <Pin size={16} aria-hidden="true" />, onSelect: () => { void update(entry, { pinned: true }, 'transcriptionPinError'); } },
    {
      label: t(entry.unread ? 'markChatRead' : 'markChatUnread'),
      icon: entry.unread ? <MailOpen size={16} aria-hidden="true" /> : <MessageSquareDot size={16} aria-hidden="true" />,
      onSelect: () => { void update(entry, { unread: !entry.unread }, 'chatReadStateError'); },
    },
    { label: t('transcriptionRename'), icon: <Pencil size={16} aria-hidden="true" />, onSelect: () => { void rename(entry); } },
    {
      label: t('transcriptionDelete'),
      icon: <Trash2 size={16} aria-hidden="true" />,
      destructive: true,
      separatorBefore: true,
      onSelect: () => { void remove(entry); },
    },
  ];

  const row = (entry: TranscriptEntry) => (
    <SidebarCard
      key={entry.id}
      // Exactly a chat row of „Mein Wissen": the chat icon, the title, and at the end the icon
      // of where it lives (there „Mein Wissen", here „Transkription"); the open one in the primary tint.
      icon={<MessageSquare />}
      title={entry.name}
      indicator={<AudioLines size={16} aria-hidden="true" />}
      onOpen={() => open(entry)}
      active={entry.id === activeId}
      // Not opened yet (or marked so): the DS dot of a finished, unseen entry, as an unread chat's.
      status={entry.unread ? 'unread' : undefined}
      statusLabel={entry.unread ? t('transcriptionUnread') : undefined}
      actionsLabel={t('transcriptionHistoryActions')}
      actions={actionsOf(entry)}
    />
  );

  const remove = async (entry: TranscriptEntry): Promise<void> => {
    const name = entry.name;
    const confirmed = await showConfirm(
      t('transcriptionDeleteConfirm').replace('{name}', name),
      t('transcriptionDeleteTitle'),
      { tone: 'destructive', confirmLabel: t('transcriptionDelete') },
    );
    if (!confirmed) return;
    try {
      await transcriptionHistoryApi().deleteTranscript(entry.id);
    } catch {
      toast.error(t('transcriptionDeleteFailed'));
      return;
    }
    // The result that is open is gone: back to the upload page.
    if (entry.id === activeId) onViewTranscription?.();
    void refreshTranscriptionHistory();
  };

  if (collapsed) {
    return (
      <>
        {onViewTranscription && (
          <SidebarRailItem variant="action" onClick={onViewTranscription} title={t('transcriptionNew')} aria-label={t('transcriptionNew')}>
            <Plus aria-hidden="true" />
          </SidebarRailItem>
        )}
        {nav}
        <SidebarRail>
          {state.transcripts.map((entry) => (
            <li key={entry.id}>
              <SidebarRailItem onClick={() => open(entry)} active={entry.id === activeId} aria-label={entry.name}>
                <AudioLines aria-hidden="true" />
              </SidebarRailItem>
            </li>
          ))}
        </SidebarRail>
      </>
    );
  }

  const empty = state.status === 'ready' && state.transcripts.length === 0;

  return (
    <SidebarPanel
      nav={nav}
      head={(
        <>
          {onViewTranscription && (
            <SidebarAction type="button" onClick={onViewTranscription} icon={<Plus />}>
              {t('transcriptionNew')}
            </SidebarAction>
          )}
        </>
      )}
    >
      <ul className="history-panel__groups" data-sidebar-card-groups="">
        <SidebarSection label={t('history')} open={folds.isOpen(FOLD_KEY)} onOpenChange={(next) => folds.setOpen(FOLD_KEY, next)}>
          {pinned.length > 0 && (
            <SidebarCardGroup label={t('pinnedChats')}>
              <SidebarCardList>{pinned.map(row)}</SidebarCardList>
            </SidebarCardGroup>
          )}
          {groups.map((group) => (
            <SidebarCardGroup key={group.range} label={t(AGE_LABELS[group.range])}>
              <SidebarCardList>{group.transcripts.map(row)}</SidebarCardList>
            </SidebarCardGroup>
          ))}
          {state.status === 'loading' && state.transcripts.length === 0 && (
            <div role="status" aria-label={t('transcriptionHistoryLoading')} aria-busy="true">
              <Skeleton className="h-6" />
              <Skeleton className="h-6" />
            </div>
          )}
          {state.status === 'error' && (
            <div>
              <p className="sidebar-ui__empty" role="status">{t('historyLoadError')}</p>
              <Button type="button" variant="ghost" size="sm" onClick={retry} aria-label={t('historyRetry')}>
                <RotateCw aria-hidden="true" />
                {t('historyRetry')}
              </Button>
            </div>
          )}
          {empty && <p className="sidebar-ui__empty">{t('transcriptionHistoryEmpty')}</p>}
        </SidebarSection>
      </ul>
    </SidebarPanel>
  );
}

export const TranscriptionHistoryPanel = memo(TranscriptionHistoryPanelComp);
