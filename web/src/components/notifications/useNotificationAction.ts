import { useCallback } from 'react';
import { useRouter } from '@tanstack/react-router';
import { useAppNav } from '../../contexts/AppNavContext';
import { useToast } from '../../contexts/ToastContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useNotificationActions } from '../../notifications/notificationsContextValue';
import type { AppNotification } from '../../notifications/api';
import type { NotificationAction } from '../../notifications/notificationCopy';
import { openExternal } from '../../utils/openExternal';
import { isExternalNoticeHref } from '../../utils/systemNotice';
import { notificationFailure } from './notificationFailure';
import { openAdminDialog } from '../../hooks/adminDialog';
import { requestRating } from '../../publication/ratingRequest';
import { PUBLIC_PATHS } from '../../routing/legal';
import { showReleaseNotes } from '../../changelog/releaseNotesRequest';

/**
 * Runs a notification's action (open its topic, its file, its chat, its link)
 * and marks it read on the way. A failed mark-read is told in a toast; the
 * navigation happens regardless.
 */
export function useNotificationAction() {
  const { onOpenTopic, onOpenTopicSettingsById, onOpenChatById } = useAppNav();
  const { markRead } = useNotificationActions();
  const toast = useToast();
  const { t } = useTheme();
  const router = useRouter();

  /** Marks `n` read; settles once the server has it (or the failure was told), never rejects. */
  const read = useCallback((n: AppNotification): Promise<void> => {
    if (n.readAt) return Promise.resolve();
    return markRead(n.id).catch(notificationFailure(toast, t));
  }, [markRead, toast, t]);

  const run = useCallback((n: AppNotification, target: NotificationAction) => {
    void read(n);
    switch (target.kind) {
      case 'open-topic': onOpenTopic(target.kbId); return;
      case 'rate-topic': requestRating({ kbId: target.kbId, kbName: target.kbName }); return;
      case 'open-topic-settings':
        // Settings belong to the topic's URL: the topic first (which may
        // have to be fetched), then the section — onOpenTopicSettingsById
        // waits for the first before it does the second.
        if (onOpenTopicSettingsById) void onOpenTopicSettingsById(target.kbId, target.section);
        else onOpenTopic(target.kbId);
        return;
      case 'open-admin': openAdminDialog(target.section); return;
      case 'open-chat': onOpenChatById?.(target.chatId); return;
      case 'open-changelog': {
        // A release with notes opens them in a dialog over the app; the
        // dialog leads on to the whole changelog.
        if (target.version) { showReleaseNotes(target.version); return; }
        // Without notes: the public page outside the app, in a new tab like
        // the legal pages.
        const href = router.buildLocation({
          to: PUBLIC_PATHS.changelog,
        }).href;
        window.open(href, '_blank', 'noopener');
        return;
      }
      case 'link':
        if (isExternalNoticeHref(target.href)) openExternal(target.href);
        else window.location.assign(target.href);
        return;
    }
  }, [read, onOpenTopic, onOpenTopicSettingsById, onOpenChatById, router]);

  return { run, read };
}
