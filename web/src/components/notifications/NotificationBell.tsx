import { useState } from 'react';
import {
  Button, CountBadge, Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, ItemGroup,
  Popover, PopoverAction, PopoverBody, PopoverContent, PopoverFooter, PopoverHeader, PopoverTitle, PopoverTrigger,
  Skeleton, useSidebarCollapsed,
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
 * announcements; announcements alone show a dot. Active (popover open, or on
 * the page) it takes the nav row's active tint.
 *
 * Renders nothing outside a `NotificationsProvider` (shell stories and tests).
 */
export function NotificationBell({ onPage, onNavigate }: {
  onPage: boolean;
  /** After a jump to a view: on a phone the shell switches from the navigation to the content. */
  onNavigate?: () => void;
}) {
  const notifications = useOptionalNotifications();
  const { t } = useTheme();
  const collapsed = useSidebarCollapsed();
  const [open, setOpen] = useState(false);
  if (!notifications) return null;
  const count = notifications.unread?.count ?? 0;
  const announcements = notifications.unread?.announcements ?? 0;
  const active = open || onPage;
  const label = bellLabel(t, count, announcements);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          aria-label={label}
          title={collapsed ? label : undefined}
          className={active ? 'bg-primary/10 text-primary hover:bg-primary/10' : undefined}
          data-active={active || undefined}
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
        className="w-96 max-w-[calc(100vw-2rem)]"
      >
        {open && <NotificationPopoverBody onClose={() => setOpen(false)} onNavigate={onNavigate} />}
      </PopoverContent>
    </Popover>
  );
}

function NotificationPopoverBody({ onClose, onNavigate }: { onClose: () => void; onNavigate?: () => void }) {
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
  const openPage = () => { onViewNotifications?.(); onClose(); onNavigate?.(); };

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
          <div className="flex flex-col" aria-hidden="true">
            {Array.from({ length: 3 }, (_, i) => (
              <div key={i} className="flex items-center gap-2.5 px-4 py-3">
                <Skeleton className="size-9 shrink-0 rounded-(--ui-radius-tile)" />
                <span className="flex flex-1 flex-col gap-1.5">
                  <Skeleton className="h-4 w-4/5" />
                  <Skeleton className="h-3 w-2/5" />
                </span>
              </div>
            ))}
          </div>
        ) : list.status === 'error' ? (
          <Empty className="p-6 md:p-6">
            <EmptyHeader>
              <EmptyDescription>{t('notifLoadFailed')}</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button variant="outline" size="sm" onClick={list.retry}>{t('notifRetry')}</Button>
            </EmptyContent>
          </Empty>
        ) : unreadItems.length === 0 ? (
          <Empty className="p-6 md:p-6">
            <EmptyHeader>
              <EmptyMedia variant="icon"><BellOff aria-hidden="true" /></EmptyMedia>
              <EmptyTitle className="text-sm font-semibold">{t('notifEmptyUnreadTitle')}</EmptyTitle>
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
        <Button variant="ghost" className="w-full text-primary hover:text-primary" onClick={openPage}>
          {t('notifShowAll')}
          <ArrowRight aria-hidden="true" />
        </Button>
      </PopoverFooter>
    </>
  );
}
