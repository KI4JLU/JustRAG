import { ActionMenu, Button, CountBadge, IconTile, Item } from '@ki4jlu/design-system';
import { ArrowRight, Check, CircleDot, Trash2 } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { useToast } from '../../contexts/ToastContext';
import { useNotifications } from '../../notifications/notificationsContextValue';
import type { AppNotification } from '../../notifications/api';
import { notificationCopy, pageTime, popoverTime } from '../../notifications/notificationCopy';
import { appNameFrom } from '../../utils/appName';
import { notificationVisual } from './notificationVisuals';
import { useNotificationAction } from './useNotificationAction';
import { notificationFailure } from './notificationFailure';

/**
 * One row of the „Benachrichtigungen" page: the type's icon tile, title, one
 * line of body, the time and the „more" menu (the entry's action, mark
 * read/unread, Entfernen). Two lines at most: title and body truncate. The
 * whole icon tile is the read toggle; an unread entry wears a dot on its
 * corner, in the bell badge's colour.
 */
export function NotificationPageRow({ notification: n }: { notification: AppNotification }) {
  const { t, language } = useTheme();
  const { siteConfigs } = useAuth();
  const toast = useToast();
  const { markRead, markUnread, remove } = useNotifications();
  const { run } = useNotificationAction();
  const copy = notificationCopy(n, t, appNameFrom(siteConfigs).product);
  const visual = notificationVisual(n.type);
  const unread = !n.readAt;
  const fail = notificationFailure(toast, t);

  return (
    <li
      className={`flex items-center gap-stack-md rounded-(--ui-radius-row) px-3 py-2.5 ${unread ? 'bg-primary/[0.035]' : ''}`}
      data-unread={unread || undefined}
    >
      <Button
        variant="ghost"
        size="icon"
        className="size-auto shrink-0 p-0 hover:bg-transparent"
        aria-label={`${unread ? t('notifMarkRead') : t('notifMarkUnread')}: ${copy.title}`}
        onClick={() => (unread ? markRead(n.id) : markUnread(n.id)).catch(fail)}
      >
        <CountBadge count={0} dot={unread}>
          <IconTile tone={visual.tone} size="md">{visual.icon}</IconTile>
        </CountBadge>
      </Button>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <h3 className={`m-0 truncate text-body-base text-on-surface ${unread ? 'font-semibold' : 'font-normal'}`}>
          {unread && <><span className="sr-only">{`${t('notifUnread')}:`}</span>{' '}</>}
          {copy.title}
        </h3>
        {copy.body && <p className="m-0 truncate text-sm text-on-surface-variant">{copy.body}</p>}
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <time dateTime={n.createdAt} className="w-20 text-right text-label-sm text-on-surface-variant">
          {pageTime(n.createdAt, language)}
        </time>
        <ActionMenu
          label={`${t('notifMore')}: ${copy.title}`}
          align="end"
          actions={[
            ...(copy.action ? [{
              label: copy.action.label,
              icon: <ArrowRight aria-hidden="true" />,
              onSelect: () => run(n, copy.action!.target),
            }] : []),
            {
              label: unread ? t('notifMarkRead') : t('notifMarkUnread'),
              icon: unread ? <Check aria-hidden="true" /> : <CircleDot aria-hidden="true" />,
              onSelect: () => { (unread ? markRead(n.id) : markUnread(n.id)).catch(fail); },
            },
            {
            label: t('notifRemove'),
            icon: <Trash2 aria-hidden="true" />,
            destructive: true,
            onSelect: () => { remove(n.id).catch(fail); },
            },
          ]}
        />
      </div>
    </li>
  );
}

/**
 * One row of the bell's popover: a single button (icon tile,
 * title, time, unread dot) that runs the entry's action — or, without one, opens
 * the page — and marks it read.
 */
export function NotificationPopoverRow({ notification: n, onDone, onOpenPage }: {
  notification: AppNotification;
  /** Called after the row was used: closes the popover. */
  onDone: () => void;
  onOpenPage: () => void;
}) {
  const { t, language } = useTheme();
  const { siteConfigs } = useAuth();
  const { run, read } = useNotificationAction();
  const copy = notificationCopy(n, t, appNameFrom(siteConfigs).product);
  const visual = notificationVisual(n.type);
  const unread = !n.readAt;
  const meta = popoverTime(n.createdAt, t, language);

  return (
    <li>
      <Item asChild size="sm" className={`w-full items-start gap-3 rounded-none px-4 py-3 text-left hover:bg-hover ${unread ? 'bg-primary/[0.035]' : ''}`}>
        {/* eslint-disable-next-line design-system/no-raw-ui-elements -- the whole row is the control: a DS Item rendered as a button (Item asChild) */}
        <button
          type="button"
          onClick={() => {
            if (copy.action) run(n, copy.action.target);
            else { read(n); onOpenPage(); }
            onDone();
          }}
        >
          <IconTile tone={visual.tone} size="md">{visual.icon}</IconTile>
          <span className="flex min-w-0 flex-1 flex-col gap-0.5 self-center">
            <span className={`truncate text-[13px] leading-snug text-on-surface ${unread ? 'font-semibold' : 'font-normal'}`}>{copy.title}</span>
            <span className="truncate text-label-sm leading-snug text-on-surface-variant">{meta}</span>
          </span>
          {unread && <span role="img" aria-label={t('notifUnread')} className="size-2 shrink-0 self-center rounded-full bg-primary" />}
        </button>
      </Item>
    </li>
  );
}
