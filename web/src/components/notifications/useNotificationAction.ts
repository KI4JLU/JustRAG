import { useCallback } from 'react';
import { useAppNav } from '../../contexts/AppNavContext';
import { useToast } from '../../contexts/ToastContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useNotifications } from '../../notifications/notificationsContextValue';
import type { AppNotification } from '../../notifications/api';
import type { NotificationAction } from '../../notifications/notificationCopy';
import { openExternal } from '../../utils/openExternal';
import { notificationFailure } from './notificationFailure';

/**
 * Runs a notification's action (open its topic, its file, its chat, its link)
 * and marks it read on the way. A failed mark-read is told in a toast; the
 * navigation happens regardless.
 */
export function useNotificationAction() {
  const { onOpenTopic, onOpenSource, onOpenChatById } = useAppNav();
  const { markRead } = useNotifications();
  const toast = useToast();
  const { t } = useTheme();

  const read = useCallback((n: AppNotification) => {
    if (!n.readAt) markRead(n.id).catch(notificationFailure(toast, t));
  }, [markRead, toast, t]);

  const run = useCallback((n: AppNotification, target: NotificationAction) => {
    read(n);
    switch (target.kind) {
      case 'open-topic': onOpenTopic(target.kbId); return;
      case 'replace-file': onOpenSource({ id: target.fileId, kbId: target.kbId, name: target.fileName }); return;
      case 'open-chat': onOpenChatById?.(target.chatId); return;
      case 'link': if (!openExternal(target.href)) window.location.assign(target.href); return;
    }
  }, [read, onOpenTopic, onOpenSource, onOpenChatById]);

  return { run, read };
}
