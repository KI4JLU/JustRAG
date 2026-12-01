import { useState } from 'react';
import {
  Button, CountBadge, Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, ItemGroup,
  ItemSkeleton, Popover, PopoverAction, PopoverBody, PopoverContent, PopoverFooter, PopoverHeader, PopoverTitle,
  PopoverTrigger, useSidebarCollapsed,
} from '@ki4jlu/design-system';
import { ArrowRight, Bell, BellOff, CheckCheck, Settings } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { useAppNav } from '../../contexts/AppNavContext';
import { useToast } from '../../contexts/ToastContext';
import { openSettingsDialog } from '../../hooks/settingsDialog';
import { useOptionalNotifications } from '../../notifications/notificationsContextValue';
import { useNotificationList } from '../../notifications/useNotificationList';
import { NotificationPopoverRow } from './NotificationRow';
import { notificationFailure } from './notificationFailure';
import { bellLabel } from '../../notifications/notificationCopy';

/** How many unread entries the popover shows; the page lists everything. */
const POPOVER_LIMIT = 5;

/**
 * The bell in the sidebar's header (AppShellLayout `sidebarHeaderActions`):
 * between the logo and the collapse button, in the collapsed rail directly
 * under the expand button. The badge counts unread entries outside the
 * announcements; announcements alone show a dot. Open, and on the page
 * (`aria-current="page"`), it takes the nav row's active tint (DS ghost button).
 *
 * Renders nothing outside a `NotificationsProvider` (shell stories and tests).
 */
export function NotificationBell({ onPage, onNavigate, onShowPage }: {
  onPage: boolean;
  /** After a jump to a topic or chat: on a phone the shell switches from the navigation to the content. */
  onNavigate?: () => void;
  /** After opening the notifications page: on a phone the overview shows its content pane. */
  onShowPage?: () => void;
}) {
  const notifications = useOptionalNotifications();
  const { t } = useTheme();
  const collapsed = useSidebarCollapsed();
  const [open, setOpen] = useState(false);
  if (!notifications) return null;
  const count = notifications.unread?.count ?? 0;
  const announcements = notifications.unread?.announcements ?? 0;
  const label = bellLabel(t, count, announcements);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          aria-label={label}
          title={collapsed ? label : undefined}
          aria-current={onPage ? 'page' : undefined}
        >
          <CountBadge count={count} dot={announcements > 0}>
            <Bell aria-hidden="true" className="size-5" />
          </CountBadge>
        </Button>
      </PopoverTrigger>
      <PopoverContent
        side={collapsed ? 'right' : 'bottom'}
        align="start"
        padding="none"
        aria-label={t('notifications')}
        size="lg"
      >
        {open && <NotificationPopoverBody onClose={() => setOpen(false)} onNavigate={onNavigate} onShowPage={onShowPage} />}
      </PopoverContent>
    </Popover>
  );
}

function NotificationPopoverBody({ onClose, onNavigate, onShowPage }: {
  onClose: () => void;
  onNavigate?: () => void;
  onShowPage?: () => void;
}) {
  const { t } = useTheme();
  const toast = useToast();
  const { onViewNotifications } = useAppNav();
  const notifications = useOptionalNotifications()!;
  // Only unread entries: the popover is the inbox, `/notifications` the
  // archive.
  const list = useNotificationList({ filter: 'unread', limit: POPOVER_LIMIT });
  // The shared list keeps rows read meanwhile (the page wants them); the
  // popover shows unread ones only, so „mark all read" empties it.
  const unreadItems = list.items.filter((n) => !n.readAt);
  const unreadCount = (notifications.unread?.count ?? 0) + (notifications.unread?.announcements ?? 0);
  const openPage = () => { onViewNotifications?.(); onClose(); onShowPage?.(); };

  return (
    <>
      <PopoverHeader>
        <PopoverTitle className="text-body-base font-semibold">{t('notifications')}</PopoverTitle>
        <PopoverAction>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t('notifMarkAllRead')}
            title={t('notifMarkAllRead')}
            disabled={unreadCount === 0}
            onClick={() => { notifications.markAllRead().catch(notificationFailure(toast, t)); }}
          >
            <CheckCheck aria-hidden="true" />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t('notifSettings')}
            title={t('notifSettings')}
            onClick={() => { onClose(); openSettingsDialog('notifications'); }}
          >
            <Settings aria-hidden="true" />
          </Button>
        </PopoverAction>
      </PopoverHeader>
      <PopoverBody>
        {list.status === 'loading' ? (
          <ItemGroup aria-hidden="true">
            {Array.from({ length: 3 }, (_, i) => <ItemSkeleton key={i} size="sm" lines={2} />)}
          </ItemGroup>
        ) : list.status === 'error' ? (
          <Empty size="sm">
            <EmptyHeader>
              <EmptyDescription>{t('notifLoadFailed')}</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button variant="outline" size="sm" onClick={list.retry}>{t('notifRetry')}</Button>
            </EmptyContent>
          </Empty>
        ) : unreadItems.length === 0 ? (
          <Empty size="sm">
            <EmptyHeader>
              <EmptyMedia variant="icon"><BellOff aria-hidden="true" /></EmptyMedia>
              <EmptyTitle>{t('notifEmptyUnreadTitle')}</EmptyTitle>
              <EmptyDescription className="text-label-sm">{t('notifEmptyUnreadText')}</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <ItemGroup>
            {unreadItems.slice(0, POPOVER_LIMIT).map((n) => (
              <NotificationPopoverRow key={n.id} notification={n} onDone={() => { onClose(); onNavigate?.(); }} onOpenPage={openPage} />
            ))}
          </ItemGroup>
        )}
      </PopoverBody>
      <PopoverFooter>
        <Button variant="ghost-primary" onClick={openPage}>
          {t('notifShowAll')}
          <ArrowRight aria-hidden="true" />
        </Button>
      </PopoverFooter>
    </>
  );
}
