import { useState } from 'react';
import {
  Button, CountBadge, Popover, PopoverContent, PopoverTrigger, SegmentedControl, Skeleton, useSidebarCollapsed,
} from '@ki4jlu/design-system';
import { Bell, BellOff, CheckCheck, ChevronRight, Settings } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { useAppNav } from '../../contexts/AppNavContext';
import { useToast } from '../../contexts/ToastContext';
import { openSettingsDialog } from '../../hooks/settingsDialog';
import { useOptionalNotifications } from '../../notifications/notificationsContextValue';
import { useNotificationList } from '../../notifications/useNotificationList';
import type { NotificationFilter } from '../../notifications/api';
import { NotificationPopoverRow } from './NotificationRow';
import { notificationFailure } from './notificationFailure';
import { bellLabel } from '../../notifications/notificationCopy';

/** How many entries the popover shows. */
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
        aria-label={t('notifications')}
        className="flex w-96 max-w-[calc(100vw-2rem)] flex-col gap-0 p-0"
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
  const [filter, setFilter] = useState<NotificationFilter>('all');
  const list = useNotificationList({ filter, limit: POPOVER_LIMIT });
  const unreadCount = (notifications.unread?.count ?? 0) + (notifications.unread?.announcements ?? 0);
  const openPage = () => { onViewNotifications?.(); onClose(); onNavigate?.(); };

  return (
    <>
      <div className="flex items-center gap-1 px-4 pt-3 pb-2">
        <h2 className="m-0 flex-1 text-body-base font-semibold text-on-surface">{t('notifications')}</h2>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t('notifMarkAllRead')}
          title={t('notifMarkAllRead')}
          disabled={unreadCount === 0}
          onClick={() => { notifications.markAllRead().catch(notificationFailure(toast, t)); }}
        >
          <CheckCheck aria-hidden="true" />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t('notifSettings')}
          title={t('notifSettings')}
          onClick={() => { onClose(); openSettingsDialog('notifications'); }}
        >
          <Settings aria-hidden="true" />
        </Button>
      </div>
      <div className="px-4 pb-2">
        <SegmentedControl
          aria-label={t('notifFilterLabel')}
          value={filter}
          onValueChange={(v) => setFilter(v as NotificationFilter)}
          options={[
            { value: 'all', label: t('notifFilterAll') },
            {
              value: 'unread',
              label: unreadCount > 0 ? t('notifFilterUnreadCount').replace('{n}', String(unreadCount)) : t('notifFilterUnread'),
            },
          ]}
        />
      </div>
      <div className="max-h-[min(26rem,60vh)] overflow-y-auto px-1.5 pb-1.5">
        {list.status === 'loading' ? (
          <ul className="m-0 flex list-none flex-col p-0" aria-hidden="true">
            {Array.from({ length: 3 }, (_, i) => (
              <li key={i} className="flex items-start gap-stack-md px-3 py-2.5">
                <Skeleton className="size-7 shrink-0 rounded-(--ui-radius-tile)" />
                <span className="flex flex-1 flex-col gap-1.5">
                  <Skeleton className="h-4 w-4/5" />
                  <Skeleton className="h-3 w-2/5" />
                </span>
              </li>
            ))}
          </ul>
        ) : list.status === 'error' ? (
          <div className="flex flex-col items-center gap-2 px-4 py-6 text-center">
            <p className="m-0 text-sm text-on-surface-variant">{t('notifLoadFailed')}</p>
            <Button variant="outline" size="sm" onClick={list.retry}>{t('notifRetry')}</Button>
          </div>
        ) : list.items.length === 0 ? (
          <div className="flex flex-col items-center gap-1 px-4 py-8 text-center">
            <BellOff aria-hidden="true" className="mb-1 size-6 text-on-surface-variant" />
            <p className="m-0 text-sm font-semibold text-on-surface">
              {filter === 'unread' ? t('notifEmptyUnreadTitle') : t('notifEmptyTitle')}
            </p>
            <p className="m-0 text-label-sm text-on-surface-variant">
              {filter === 'unread' ? t('notifEmptyUnreadText') : t('notifEmptyText')}
            </p>
          </div>
        ) : (
          <ul className="m-0 flex list-none flex-col p-0">
            {list.items.slice(0, POPOVER_LIMIT).map((n) => (
              <NotificationPopoverRow key={n.id} notification={n} onDone={() => { onClose(); onNavigate?.(); }} onOpenPage={openPage} />
            ))}
          </ul>
        )}
      </div>
      <div className="border-t border-outline-variant p-1.5">
        <Button variant="ghost" className="w-full justify-between" onClick={openPage}>
          {t('notifShowAll')}
          <ChevronRight aria-hidden="true" />
        </Button>
      </div>
    </>
  );
}
