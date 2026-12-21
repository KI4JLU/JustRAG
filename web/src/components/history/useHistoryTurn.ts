import { WORK_STATE_KEY } from '../agentSteps/workState';
import type { SidebarItemStatus } from '@ki4jlu/design-system';
import { useChatTurnMarker } from '../../chatTurns/context';
import { useChatHasDraft } from '../../contexts/ComposerDraftsContext';
import { turnNoticeKey } from '../../chatTurns/notice';
import { useTheme } from '../../contexts/ThemeContext';
import type { ChatEntry } from '../../types';
import type { HistoryItem } from './historyItems';

/** `open`: the chat's composer is on screen, so its draft is not marked. */
export function useHistoryTurn(item: HistoryItem, open = false) {
  const marker = useChatTurnMarker(item.kind === 'chat' ? item.id : null);
  const draft = useChatHasDraft(item.kind === 'chat' && !open ? item.id : null);
  const { t } = useTheme();
  const row = item.source as ChatEntry;
  const turn = marker ? marker.turn : row.turn;
  const status = turn?.status;
  const unread = marker?.unread ?? row.unread ?? false;
  const manualUnread = marker?.manualUnread ?? row.manualUnread;
  const unreadLabel = manualUnread ? t('chatMarkedUnread') : t('chatTurnUnread');
  // One state per row, in place of its icon; the icon only shows on a read
  // chat with nothing waiting. An open question stays until it is answered;
  // unsent text in the composer is the weakest state.
  const shown: SidebarItemStatus | undefined = status === 'running' ? 'running'
    : turn?.approvalPending ? 'attention'
    : unread ? (status === 'failed' && !manualUnread ? 'failed' : 'unread')
    : draft ? 'draft' : undefined;
  // A turn's state in the work log's words (WORK_STATE_KEY).
  const label = shown === 'running' ? t(WORK_STATE_KEY.working)
    : shown === 'attention' ? t(WORK_STATE_KEY.waiting)
    : shown === 'failed' ? t('chatTurnFailedUnread')
    : shown === 'unread' ? unreadLabel
    : shown === 'draft' ? t('chatDraftUnsent') : undefined;
  const notice = turnNoticeKey(status, turn?.reason);
  // A draft after a stopped or failed answer: the preview names both.
  const previewLabel = notice && shown === 'draft' ? `${t(notice)} · ${label}` : notice ? t(notice) : label;
  return { status: shown, unread, label, pending: marker?.pending, previewLabel };
}
