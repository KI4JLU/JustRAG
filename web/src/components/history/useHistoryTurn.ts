import { WORK_STATE_KEY } from '../agentSteps/workState';
import type { SidebarItemStatus } from '@ki4jlu/design-system';
import { useChatTurnMarker } from '../../chatTurns/context';
import { turnNoticeKey } from '../../chatTurns/notice';
import { useTheme } from '../../contexts/ThemeContext';
import type { ChatEntry } from '../../types';
import type { HistoryItem } from './historyItems';

export function useHistoryTurn(item: HistoryItem) {
  const marker = useChatTurnMarker(item.kind === 'chat' ? item.id : null);
  const { t } = useTheme();
  const row = item.source as ChatEntry;
  const turn = marker ? marker.turn : row.turn;
  const status = turn?.status;
  const unread = marker?.unread ?? row.unread ?? false;
  const manualUnread = marker?.manualUnread ?? row.manualUnread;
  const unreadLabel = manualUnread ? t('chatMarkedUnread') : t('chatTurnUnread');
  // One state per row, in place of its icon; the icon only shows on a read
  // chat with nothing waiting. An open question stays until it is answered.
  const shown: SidebarItemStatus | undefined = status === 'running' ? 'running'
    : turn?.approvalPending ? 'attention'
    : !unread ? undefined
    : status === 'failed' && !manualUnread ? 'failed' : 'unread';
  // A turn's state in the work log's words (WORK_STATE_KEY).
  const label = shown === 'running' ? t(WORK_STATE_KEY.working)
    : shown === 'attention' ? t(WORK_STATE_KEY.waiting)
    : shown === 'failed' ? t('chatTurnFailedUnread')
    : shown === 'unread' ? unreadLabel : undefined;
  const notice = turnNoticeKey(status, turn?.reason);
  return { status: shown, unread, label, pending: marker?.pending, previewLabel: notice ? t(notice) : label };
}
