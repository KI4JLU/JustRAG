import { memo } from 'react';
import {
  ActionMenu, Button, CountBadge, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle, ItemTrigger,
} from '@ki4jlu/design-system';
import { ArrowRight, Check, CircleDot, Trash2 } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { useToast } from '../../contexts/ToastContext';
import { useNotificationActions } from '../../notifications/notificationsContextValue';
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
 * corner, in the bell badge's colour. A click on the row runs the menu's
 * first action — the entry's own (open the topic, the release notes, …) —
 * through its title (`ItemTrigger`, stretched over the row).
 */
export const NotificationPageRow = memo(function NotificationPageRow({ notification: n }: { notification: AppNotification }) {
  const { t, language } = useTheme();
  const { siteConfigs } = useAuth();
  const toast = useToast();
  const { markRead, markUnread, remove } = useNotificationActions();
  const { run } = useNotificationAction();
  const copy = notificationCopy(n, t, appNameFrom(siteConfigs).product, language);
  const visual = notificationVisual(n.type);
  const unread = !n.readAt;
  const fail = notificationFailure(toast, t);
  const action = copy.action;

  return (
    <Item
      role="listitem"
      size="sm"
      variant={unread ? 'highlight' : 'default'}
      data-unread={unread || undefined}
    >
      <ItemMedia>
        <Button
          variant="ghost"
          size="icon"
          className="size-auto p-0 hover:bg-transparent"
          aria-label={`${unread ? t('notifMarkRead') : t('notifMarkUnread')}: ${copy.title}`}
          onClick={() => (unread ? markRead(n.id) : markUnread(n.id)).catch(fail)}
        >
          <CountBadge count={0} dot={unread}>
            <IconTile tone={visual.tone} size="md">{visual.icon}</IconTile>
          </CountBadge>
        </Button>
      </ItemMedia>
      <ItemContent>
        <ItemTitle role="heading" aria-level={3} className={`block w-full truncate ${unread ? '' : 'font-normal'}`}>
          {unread && <><span className="sr-only">{`${t('notifUnread')}:`}</span>{' '}</>}
          {action ? <ItemTrigger onClick={() => run(n, action.target)}>{copy.title}</ItemTrigger> : copy.title}
        </ItemTitle>
        {copy.body && <ItemDescription className="truncate">{copy.body}</ItemDescription>}
      </ItemContent>
      <ItemActions className="gap-1">
        <time dateTime={n.createdAt} className="w-20 text-right text-label-sm text-on-surface-variant">
          {pageTime(n.createdAt, language)}
        </time>
        <ActionMenu
          label={`${t('notifMore')}: ${copy.title}`}
          align="end"
          actions={[
            ...(action ? [{
              label: action.label,
              icon: <ArrowRight aria-hidden="true" />,
              onSelect: () => run(n, action.target),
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
      </ItemActions>
    </Item>
  );
});

/**
 * One row of the bell's popover: a single button (icon tile,
 * title, time, unread dot) that runs the entry's action — open the topic or
 * the chat — or, without one or when it is a link, opens the page; and marks
 * it read.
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
  const copy = notificationCopy(n, t, appNameFrom(siteConfigs).product, language);
  const visual = notificationVisual(n.type);
  const unread = !n.readAt;
  const meta = popoverTime(n.createdAt, t, language);

  return (
    <div role="listitem">
      <Item asChild size="sm" variant={unread ? 'highlight' : 'default'}>
        {/* eslint-disable-next-line design-system/no-raw-ui-elements -- the whole row is the control: a DS Item rendered as a button (Item asChild) */}
        <button
          type="button"
          onClick={() => {
            // A link (an announcement's „schreibe dem KI-Team“, a mailto: or an
            // outside page) is not where a click in the bell should lead: the
            // row opens the page, where the link waits in the entry's menu.
            if (copy.action && copy.action.target.kind !== 'link') {
              run(n, copy.action.target);
              onDone();
              return;
            }
            // The page loads its list on arrival: it opens once the server has
            // the read, or it would show this entry as unread.
            void read(n).then(onOpenPage);
          }}
        >
          <ItemMedia>
            <IconTile tone={visual.tone} size="md">{visual.icon}</IconTile>
          </ItemMedia>
          <ItemContent>
            <ItemTitle className={`block w-full truncate text-sm ${unread ? '' : 'font-normal'}`}>{copy.title}</ItemTitle>
            <ItemDescription className="truncate text-label-sm">{meta}</ItemDescription>
          </ItemContent>
          {unread && (
            <span className="contents">
              <span className="sr-only">{t('notifUnread')}</span>
              <CountBadge count={0} dot tone="primary" />
            </span>
          )}
        </button>
      </Item>
    </div>
  );
}
