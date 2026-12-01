import { useMemo, useState } from 'react';
import {
  Button, Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle, FilterChips,
  IconAction, ItemGroup, ItemSkeleton, PageLayout, PageSection, SegmentedControl, Skeleton, Stack,
} from '@ki4jlu/design-system';
import { BellOff, CheckCheck, Settings } from 'lucide-react';
import { useTheme } from '../contexts/ThemeContext';
import { useToast } from '../contexts/ToastContext';
import { AppChrome } from '../components/shell/AppChrome';
import { NotificationPageRow } from '../components/notifications/NotificationRow';
import { CATEGORY_COLORS } from '../components/notifications/notificationVisuals';
import { notificationFailure } from '../components/notifications/notificationFailure';
import { EmailVerificationConfirm } from '../components/notifications/EmailVerificationConfirm';
import { verifyEmailToken } from '../notifications/verifyEmail';
import { openSettingsDialog } from '../hooks/settingsDialog';
import { useNotifications } from '../notifications/notificationsContextValue';
import { useNotificationList } from '../notifications/useNotificationList';
import { CATEGORY_LABEL_KEYS, dayGroupLabel, groupByDay } from '../notifications/notificationCopy';
import {
  NOTIFICATION_CATEGORIES, type NotificationCategory, type NotificationFilter,
} from '../notifications/api';

/* ---------------------------------------------------------------------------
 * „Benachrichtigungen" (/notifications): everything the bell's popover shows
 * five of. Laid out like „Entdecken": heading and description, then the
 * filter row — read state (Alle | Ungelesen) and the type chips with their
 * counts — then the entries grouped by day (Heute, Gestern, a date), newest
 * first, paged by cursor. The entries live 90 days (the footer says so).
 * ------------------------------------------------------------------------- */

/** Anchors the skip link; must match the `contentId` handed to `AppChrome`. */
const CONTENT_ID = 'notifications-content';
const PAGE_SIZE = 30;
const ALL_TYPES = 'all';

export function NotificationsView() {
  const { t, language } = useTheme();
  const toast = useToast();
  const { unread, markAllRead } = useNotifications();
  const [filter, setFilter] = useState<NotificationFilter>('all');
  const [category, setCategory] = useState<NotificationCategory | typeof ALL_TYPES>(ALL_TYPES);
  const list = useNotificationList({
    filter,
    category: category === ALL_TYPES ? undefined : category,
    limit: PAGE_SIZE,
  });
  const groups = useMemo(
    () => groupByDay(list.items, (iso) => dayGroupLabel(iso, t, language)),
    [list.items, t, language],
  );
  const unreadTotal = (unread?.count ?? 0) + (unread?.announcements ?? 0);
  const filtered = filter !== 'all' || category !== ALL_TYPES;
  // Arrived from the confirmation mail's link (`#verifyEmail=`): confirm, then clear the fragment.
  const verifyToken = verifyEmailToken();

  return (
    <AppChrome active="notifications" contentId={CONTENT_ID}>
      {verifyToken && <EmailVerificationConfirm token={verifyToken} />}
      <PageLayout
        id={CONTENT_ID}
        label={t('notifications')}
        title={t('notifications')}
        description={t('notifPageDescription')}
        filters={(
          <FilterChips
            aria-label={t('notifTypeFilterLabel')}
            value={category}
            onValueChange={(v) => setCategory(v === category ? ALL_TYPES : (v as NotificationCategory | typeof ALL_TYPES))}
            options={[
              { value: ALL_TYPES, label: t('notifCategoryAll'), count: list.counts?.all },
              ...NOTIFICATION_CATEGORIES.map((c) => ({
                value: c,
                label: t(CATEGORY_LABEL_KEYS[c]),
                color: CATEGORY_COLORS[c],
                count: list.counts?.[c],
              })),
            ]}
          />
        )}
        toolbarActions={(
          <>
            <SegmentedControl
              aria-label={t('notifFilterLabel')}
              value={filter}
              onValueChange={(v) => setFilter(v as NotificationFilter)}
              options={[
                { value: 'all', label: t('notifFilterAll') },
                {
                  value: 'unread',
                  label: unreadTotal > 0 ? t('notifFilterUnreadCount').replace('{n}', String(unreadTotal)) : t('notifFilterUnread'),
                },
              ]}
            />
            <IconAction
              variant="outline"
              label={t('notifMarkAllRead')}
              disabled={unreadTotal === 0}
              onClick={() => {
                markAllRead(category === ALL_TYPES ? undefined : category)
                  .catch(notificationFailure(toast, t));
              }}
            >
              <CheckCheck />
            </IconAction>
            <IconAction variant="outline" label={t('notifSettings')} onClick={() => openSettingsDialog('notifications')}>
              <Settings />
            </IconAction>
          </>
        )}
      >
        {list.status === 'loading' ? (
          <NotificationsSkeleton />
        ) : list.status === 'error' ? (
          <Empty>
            <EmptyHeader>
              <EmptyDescription>{t('notifLoadFailed')}</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button variant="outline" onClick={list.retry}>{t('notifRetry')}</Button>
            </EmptyContent>
          </Empty>
        ) : groups.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant="icon"><BellOff aria-hidden="true" /></EmptyMedia>
              <EmptyTitle role="heading" aria-level={2}>{t('notifEmptyTitle')}</EmptyTitle>
              <EmptyDescription>{t('notifEmptyText')}</EmptyDescription>
            </EmptyHeader>
            {filtered && (
              <EmptyContent>
                <Button variant="outline" onClick={() => { setFilter('all'); setCategory(ALL_TYPES); }}>
                  {t('notifShowAll')}
                </Button>
              </EmptyContent>
            )}
          </Empty>
        ) : (
          <>
            {groups.map((g) => (
              <PageSection key={g.key} heading={g.label}>
                <ItemGroup variant="card">
                  {g.items.map((n) => <NotificationPageRow key={n.id} notification={n} />)}
                </ItemGroup>
              </PageSection>
            ))}
            {list.hasMore && (
              <Stack align="center" gap="sm">
                {list.loadMoreFailed && (
                  <p role="alert" className="m-0 text-sm text-on-surface-variant">{t('notifLoadMoreFailed')}</p>
                )}
                <Button variant="outline" disabled={list.loadingMore} onClick={list.loadMore}>
                  {list.loadMoreFailed ? t('notifRetry') : t('notifLoadMore')}
                </Button>
              </Stack>
            )}
          </>
        )}

        <p className="m-0 text-center text-label-sm text-on-surface-variant">{t('notifRetention')}</p>
      </PageLayout>
    </AppChrome>
  );
}

/** The list at its final size while the first page loads: a day heading and four rows. */
function NotificationsSkeleton() {
  return (
    <PageSection heading={<Skeleton className="h-4 w-16" />} aria-hidden="true">
      <ItemGroup variant="card">
        {Array.from({ length: 4 }, (_, i) => <ItemSkeleton key={i} size="sm" lines={2} />)}
      </ItemGroup>
    </PageSection>
  );
}
