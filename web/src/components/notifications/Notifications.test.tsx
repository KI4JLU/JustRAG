import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { translations } from '../../i18n/translations';
import { AppNavProvider, type AppNavContextValue } from '../../contexts/AppNavContext';
import { NotificationsProvider } from '../../notifications/NotificationsContext';
import { ACCOUNT_EMAIL_CHANGED, type AppNotification, type NotificationPage, type UnreadState } from '../../notifications/api';
import type { StreamHandlers } from '../../notifications/stream';
import { NotificationBell } from './NotificationBell';
import { NotificationsView } from '../../pages/NotificationsView';
import { NotificationPreferencesSection } from '../settings/NotificationPreferencesSection';
import { AccountEmailRow } from '../settings/AccountEmailRow';
import { EmailVerificationConfirm } from './EmailVerificationConfirm';
import { withRouter } from '../../test/withRouter';
import { AxiosError, AxiosHeaders } from 'axios';
import { useRouterState } from '@tanstack/react-router';
import { CHANGELOG_ENTRIES } from '../../changelog/entries';

/** The router's current query string, for assertions. */
function SearchProbe() {
  return <span data-testid="search">{useRouterState({ select: (s) => `${s.location.searchStr}#${s.location.hash}` })}</span>;
}

/** An axios error as the server sends it: status and `{ code }`. */
const refused = (status: number, code: string) => new AxiosError('refused', String(status), undefined, undefined, {
  status, statusText: '', headers: {}, config: { headers: new AxiosHeaders() }, data: { code, error: 'english text' },
});

/* The bell, its popover, the page and the preferences against a mocked API.
 * Oracles: Atlas#214's badge rules (0 → none, 1–99 → number, ≥100 → „99+",
 * announcements alone → a dot), the accessible name it prescribes, the API
 * contract (docs/api-contracts/notifications.md) for what is called, and the
 * German strings in translations.notifications.ts. */

const DE = Object.fromEntries(Object.entries(translations).map(([k, v]) => [k, (v as { de: string }).de]));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => DE[k] ?? k, language: 'de' }) }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ siteConfigs: { system_name: 'Atlas' }, user: { id: 'u1' }, token: 'tok' }) }));
const toast = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn(), info: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../shell/AppChrome', () => ({ AppChrome: ({ children }: { children: ReactNode }) => <>{children}</> }));
const openSettings = vi.hoisted(() => vi.fn());
const setSettingsTab = vi.hoisted(() => vi.fn());
vi.mock('../../hooks/settingsDialog', () => ({ openSettingsDialog: openSettings, setSettingsDialogTab: setSettingsTab }));
const showReleaseNotes = vi.hoisted(() => vi.fn());
vi.mock('../../changelog/releaseNotesRequest', () => ({ showReleaseNotes }));

const stream = vi.hoisted(() => ({ handlers: null as StreamHandlers | null }));
vi.mock('../../notifications/stream', () => ({
  runNotificationStream: (h: StreamHandlers) => { stream.handlers = h; return Promise.resolve(); },
}));

const api = vi.hoisted(() => ({
  fetchUnreadCount: vi.fn(),
  fetchNotifications: vi.fn(),
  markNotificationRead: vi.fn(),
  markNotificationUnread: vi.fn(),
  markAllNotificationsRead: vi.fn(),
  deleteNotification: vi.fn(),
  fetchNotificationPreferences: vi.fn(),
  saveNotificationPreferences: vi.fn(),
  fetchAccountEmail: vi.fn(),
  requestEmailChange: vi.fn(),
  confirmEmailChange: vi.fn(),
}));
vi.mock('../../notifications/api', async (orig) => ({ ...(await orig<object>()), ...api }));

/* Counts page-row renders: each NotificationPageRow render formats its time once. */
const rowRenders = vi.hoisted(() => ({ n: 0 }));
vi.mock('../../notifications/notificationCopy', async (orig) => {
  const mod = await orig<typeof import('../../notifications/notificationCopy')>();
  return { ...mod, pageTime: (...a: Parameters<typeof mod.pageTime>) => { rowRenders.n += 1; return mod.pageTime(...a); } };
});

const nav = {
  onOpenTopic: vi.fn(), onOpenSource: vi.fn(), onOpenChatById: vi.fn(), onViewNotifications: vi.fn(),
  onOpenTopicSettingsById: vi.fn(() => Promise.resolve()),
} as unknown as AppNavContextValue;

const item = (id: string, over: Partial<AppNotification> = {}): AppNotification => ({
  id, type: 'kb_updated', category: 'topics', createdAt: new Date().toISOString(), kbId: 'kb1',
  data: { kbTitle: `Thema ${id}`, count: 2 }, ...over,
});
const page = (items: AppNotification[], over: Partial<NotificationPage> = {}): NotificationPage => ({
  items, counts: { all: items.length, topics: items.length, shares: 0, processing: 0, announcements: 0 }, ...over,
});

function setup(unread: UnreadState, ui: ReactNode) {
  api.fetchUnreadCount.mockResolvedValue(unread);
  return render(
    <AppNavProvider value={nav}>
      <NotificationsProvider>{ui}</NotificationsProvider>
    </AppNavProvider>,
  );
}

beforeEach(() => {
  api.fetchNotifications.mockResolvedValue(page([]));
  // Radix Select scrolls its selected option into view and captures the pointer; jsdom implements neither.
  Element.prototype.scrollIntoView = vi.fn();
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.releasePointerCapture = vi.fn();
});
afterEach(() => {
  vi.clearAllMocks();
  stream.handlers = null;
});

describe('NotificationBell', () => {
  it.each([
    [{ count: 0, announcements: 0 }, DE.notifications, null],
    [{ count: 3, announcements: 0 }, 'Benachrichtigungen, 3 ungelesen', '3'],
    [{ count: 100, announcements: 4 }, 'Benachrichtigungen, 99+ ungelesen', '99+'],
  ])('badge for %j', async (unread, name, text) => {
    const { container } = setup(unread, <NotificationBell onPage={false} />);
    await screen.findByRole('button', { name });
    const badge = container.querySelector('[data-slot="count-badge-count"]');
    if (text) expect(badge).toHaveTextContent(text);
    else expect(badge).toBeNull();
    expect(container.querySelector('[data-slot="count-badge-dot"]')).toBeNull();
  });

  it('shows only a dot for announcements alone', async () => {
    const { container } = setup({ count: 0, announcements: 2 }, <NotificationBell onPage={false} />);
    await screen.findByRole('button', { name: DE.notifBellAnnouncements });
    expect(container.querySelector('[data-slot="count-badge-dot"]')).not.toBeNull();
    expect(container.querySelector('[data-slot="count-badge-count"]')).toBeNull();
  });

  it('follows the stream: a new unread state updates the badge, a new entry is announced politely', async () => {
    setup({ count: 1, announcements: 0 }, <NotificationBell onPage={false} />);
    await screen.findByRole('button', { name: 'Benachrichtigungen, 1 ungelesen' });
    act(() => {
      stream.handlers!.onNotification(item('n9', { data: { kbTitle: 'Neu', count: 1 } }));
      stream.handlers!.onUnread({ count: 2, announcements: 0 });
    });
    expect(screen.getByRole('button', { name: 'Benachrichtigungen, 2 ungelesen' })).toBeInTheDocument();
    expect(screen.getByTestId('notifications-live')).toHaveTextContent('Neue Benachrichtigung: „Neu" wurde aktualisiert');
    expect(screen.getByTestId('notifications-live')).toHaveAttribute('aria-live', 'polite');
  });

  it('opens a dialog with the five newest unread, marks all read, opens settings and the page', async () => {
    api.fetchNotifications.mockResolvedValue(page(['a', 'b', 'c', 'd', 'e'].map((id) => item(id))));
    api.markAllNotificationsRead.mockResolvedValue({ count: 0, announcements: 0 });
    setup({ count: 5, announcements: 0 }, <NotificationBell onPage={false} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Benachrichtigungen, 5 ungelesen' }));
    const dialog = await screen.findByRole('dialog', { name: DE.notifications });
    await waitFor(() => expect(within(dialog).getAllByRole('listitem')).toHaveLength(5));
    expect(api.fetchNotifications).toHaveBeenLastCalledWith({ filter: 'unread', category: undefined, limit: 5 }, expect.anything());
    // No read/unread switch: the page is the place for everything.
    expect(within(dialog).queryByRole('button', { name: 'Ungelesen (5)' })).toBeNull();

    await user.click(within(dialog).getByRole('button', { name: DE.notifMarkAllRead }));
    expect(api.markAllNotificationsRead).toHaveBeenCalledWith(undefined);
    await screen.findByRole('button', { name: DE.notifications });
    // The open popover empties: it lists unread entries only.
    expect(await within(dialog).findByText(DE.notifEmptyUnreadTitle)).toBeInTheDocument();
    expect(within(dialog).queryAllByRole('listitem')).toHaveLength(0);

    await user.click(within(dialog).getByRole('button', { name: DE.notifShowAll }));
    expect(nav.onViewNotifications).toHaveBeenCalled();
  });

  it('a row opens its topic and marks it read', async () => {
    api.fetchNotifications.mockResolvedValue(page([item('a')]));
    api.markNotificationRead.mockResolvedValue({ count: 0, announcements: 0 });
    setup({ count: 1, announcements: 0 }, <NotificationBell onPage={false} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Benachrichtigungen, 1 ungelesen' }));
    await user.click(await screen.findByRole('button', { name: /„Thema a" wurde aktualisiert/ }));
    expect(nav.onOpenTopic).toHaveBeenCalledWith('kb1');
    expect(api.markNotificationRead).toHaveBeenCalledWith('a');
  });

  // Oracle: useTopicSettings' contract — a topic's settings sit on its URL,
  // so „Feedback ansehen" goes through the one navigation that opens the
  // topic and then (once it is open) the section, not a topic jump followed
  // by a guess at when it finished.
  it('a feedback notification opens the topic with its Feedback settings in one navigation', async () => {
    api.fetchNotifications.mockResolvedValue(page([item('f', { type: 'feedback_received', data: { kbTitle: 'Plone', count: 1 } })]));
    api.markNotificationRead.mockResolvedValue({ count: 0, announcements: 0 });
    setup({ count: 1, announcements: 0 }, <NotificationBell onPage={false} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Benachrichtigungen, 1 ungelesen' }));
    await user.click(await screen.findByRole('button', { name: /Neue Rückmeldung zu „Plone“/ }));
    expect(nav.onOpenTopicSettingsById).toHaveBeenCalledWith('kb1', 'feedback');
    expect(nav.onOpenTopic).not.toHaveBeenCalled();
  });

  // Oracle: a release with notes opens them in the app's dialog, not the
  // public page in a new tab (that is the dialog's „Alle Neuigkeiten ansehen").
  it('a release with notes opens them in the dialog and marks it read', async () => {
    const open = vi.spyOn(window, 'open').mockImplementation(() => null);
    const version = CHANGELOG_ENTRIES[0].version;
    api.fetchNotifications.mockResolvedValue(page([item('r', {
      type: 'release', category: 'announcements', kbId: undefined, data: { version },
    })]));
    api.markNotificationRead.mockResolvedValue({ count: 0, announcements: 0 });
    setup({ count: 0, announcements: 1 }, <NotificationBell onPage={false} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: /^Benachrichtigungen/ }));
    await user.click(await screen.findByRole('button', { name: new RegExp(version.replace(/\./g, '\\.')) }));
    expect(showReleaseNotes).toHaveBeenCalledWith(version);
    expect(api.markNotificationRead).toHaveBeenCalledWith('r');
    expect(open).not.toHaveBeenCalled();
    open.mockRestore();
  });

  it('an announcement with a link opens the page, not the link, and marks it read', async () => {
    const open = vi.spyOn(window, 'open').mockImplementation(() => null);
    api.fetchNotifications.mockResolvedValue(page([item('m', {
      type: 'announcement', category: 'announcements', kbId: undefined,
      data: { title: 'Wartung', text: 'Freitag', tone: 'warning', linkUrl: 'mailto:ki@uni-giessen.de', linkLabel: 'schreibe dem KI-Team' },
    })]));
    let settle!: (v: { count: number; announcements: number }) => void;
    api.markNotificationRead.mockReturnValue(new Promise((r) => { settle = r; }));
    const onShowPage = vi.fn();
    setup({ count: 0, announcements: 1 }, <NotificationBell onPage={false} onShowPage={onShowPage} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: /^Benachrichtigungen/ }));
    await user.click(await screen.findByRole('button', { name: /Wartung/ }));
    expect(api.markNotificationRead).toHaveBeenCalledWith('m');
    // The page loads its list on arrival: it opens only once the read is stored.
    expect(nav.onViewNotifications).not.toHaveBeenCalled();
    await act(async () => { settle({ count: 0, announcements: 0 }); });
    await waitFor(() => expect(nav.onViewNotifications).toHaveBeenCalledTimes(1));
    expect(onShowPage).toHaveBeenCalledTimes(1);
    expect(open).not.toHaveBeenCalled();
    open.mockRestore();
  });

  it('the settings shortcut opens the notifications tab of the user settings', async () => {
    setup({ count: 0, announcements: 0 }, <NotificationBell onPage={false} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: DE.notifications }));
    await user.click(await screen.findByRole('button', { name: DE.notifSettings }));
    expect(openSettings).toHaveBeenCalledWith('notifications');
  });
});

describe('NotificationsView', () => {
  it('shows the empty state and the retention note', async () => {
    setup({ count: 0, announcements: 0 }, <NotificationsView />);
    expect(await screen.findByRole('heading', { name: DE.notifEmptyTitle })).toBeInTheDocument();
    expect(screen.getByText(DE.notifRetention)).toBeInTheDocument();
  });

  it('groups by day, counts the type chips, filters by category, pages by cursor', async () => {
    const yesterday = new Date(Date.now() - 86_400_000).toISOString();
    api.fetchNotifications.mockResolvedValueOnce(page(
      [item('a'), item('b', { createdAt: yesterday, readAt: yesterday })],
      { nextCursor: 'cur1', counts: { all: 3, topics: 2, shares: 1, processing: 0, announcements: 0 } },
    ));
    setup({ count: 1, announcements: 0 }, <NotificationsView />);
    expect(await screen.findByRole('heading', { name: DE.notifToday })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: DE.notifYesterday })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Themen 2' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Freigaben 1' })).toBeInTheDocument();

    api.fetchNotifications.mockResolvedValueOnce(page([item('z')]));
    fireEvent.click(screen.getByRole('button', { name: DE.notifLoadMore }));
    await waitFor(() => expect(api.fetchNotifications).toHaveBeenLastCalledWith({ filter: 'all', category: undefined, limit: 30, before: 'cur1' }));

    fireEvent.click(screen.getByRole('button', { name: 'Freigaben 1' }));
    await waitFor(() => expect(api.fetchNotifications).toHaveBeenLastCalledWith({ filter: 'all', category: 'shares', limit: 30 }, expect.anything()));
  });

  it('keeps the loaded pages when the list refetches on a sync', async () => {
    const first = Array.from({ length: 30 }, (_, i) => item(`p${i}`));
    api.fetchNotifications.mockResolvedValueOnce(page(first, { nextCursor: 'cur1' }));
    setup({ count: 0, announcements: 0 }, <NotificationsView />);
    await screen.findByText(/Thema p0/);
    api.fetchNotifications.mockResolvedValueOnce(page([item('q1'), item('q2')], { nextCursor: 'cur2' }));
    fireEvent.click(screen.getByRole('button', { name: DE.notifLoadMore }));
    await screen.findByText(/Thema q2/);

    // Back to the tab: the refetch covers all 32 shown rows, not only the first 30.
    api.fetchNotifications.mockResolvedValueOnce(page([...first, item('q1'), item('q2')], { nextCursor: 'cur2' }));
    act(() => { document.dispatchEvent(new Event('visibilitychange')); });
    await waitFor(() => expect(api.fetchNotifications).toHaveBeenLastCalledWith({ filter: 'all', category: undefined, limit: 32 }, expect.anything()));
    expect(await screen.findByText(/Thema q2/)).toBeInTheDocument();
  });

  // Oracle: the row's first menu action is the entry's own; a click on the
  // row runs it, as the bell's popover row does.
  it('a click on a page row runs its first menu action', async () => {
    api.fetchNotifications.mockResolvedValue(page([item('a'), item('r', {
      type: 'release', category: 'announcements', kbId: undefined, data: { version: CHANGELOG_ENTRIES[0].version },
    })]));
    api.markNotificationRead.mockResolvedValue({ count: 0, announcements: 0 });
    setup({ count: 1, announcements: 1 }, <NotificationsView />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: '„Thema a" wurde aktualisiert' }));
    expect(nav.onOpenTopic).toHaveBeenCalledWith('kb1');
    expect(api.markNotificationRead).toHaveBeenCalledWith('a');
    await user.click(screen.getByRole('button', { name: new RegExp(`^[^:]*: Version ${CHANGELOG_ENTRIES[0].version.replace(/\./g, '\\.')}$`) }));
    expect(showReleaseNotes).toHaveBeenCalledWith(CHANGELOG_ENTRIES[0].version);
  });

  it('marks a row read, removes one, and says so when it fails', async () => {
    api.fetchNotifications.mockResolvedValue(page([item('a'), item('b')]));
    api.markNotificationRead.mockResolvedValue({ count: 1, announcements: 0 });
    api.deleteNotification.mockRejectedValue(new Error('500'));
    setup({ count: 2, announcements: 0 }, <NotificationsView />);
    const user = userEvent.setup();
    const markButtons = await screen.findAllByRole('button', { name: new RegExp(`^${DE.notifMarkRead}: `) });
    await user.click(markButtons[0]);
    expect(api.markNotificationRead).toHaveBeenCalledWith('a');
    expect(await screen.findByRole('button', { name: new RegExp(`^${DE.notifMarkUnread}: `) })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: `${DE.notifMore}: „Thema b" wurde aktualisiert` }));
    await user.click(await screen.findByRole('menuitem', { name: DE.notifRemove }));
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(DE.notifActionFailed));
  });

  // ORACLE: CLAUDE.md § Frontend — one edit re-renders one row, also in a long list.
  it('re-renders only the row that changed in a list of 300', async () => {
    const many = Array.from({ length: 300 }, (_, i) => item(`r${i}`, { createdAt: new Date(Date.now() - i * 60_000).toISOString() }));
    api.fetchNotifications.mockResolvedValue(page(many));
    api.markNotificationRead.mockResolvedValue({ count: 299, announcements: 0 });
    setup({ count: 300, announcements: 0 }, <NotificationsView />);
    const markButtons = await screen.findAllByRole('button', { name: new RegExp(`^${DE.notifMarkRead}: `) });
    expect(markButtons).toHaveLength(300);

    rowRenders.n = 0;
    fireEvent.click(markButtons[7]);
    await screen.findByRole('button', { name: new RegExp(`^${DE.notifMarkUnread}: `) });
    await act(async () => {});
    expect(rowRenders.n).toBeLessThanOrEqual(2);

    // A new unread state from the stream touches no row.
    rowRenders.n = 0;
    act(() => { stream.handlers!.onUnread({ count: 298, announcements: 0 }); });
    expect(rowRenders.n).toBe(0);
  });

  it('removes a row: it goes, its neighbour stays', async () => {
    api.fetchNotifications.mockResolvedValue(page([item('a'), item('b')]));
    api.deleteNotification.mockResolvedValue({ count: 1, announcements: 0 });
    setup({ count: 2, announcements: 0 }, <NotificationsView />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: `${DE.notifMore}: „Thema b" wurde aktualisiert` }));
    await user.click(await screen.findByRole('menuitem', { name: DE.notifRemove }));
    expect(api.deleteNotification).toHaveBeenCalledWith('b');
    await waitFor(() => expect(screen.queryByText('„Thema b" wurde aktualisiert')).toBeNull());
    expect(screen.getByText('„Thema a" wurde aktualisiert')).toBeInTheDocument();
  });

  it('names each row control after its entry and says an entry is unread', async () => {
    api.fetchNotifications.mockResolvedValue(page([item('a')]));
    setup({ count: 1, announcements: 0 }, <NotificationsView />);
    expect(await screen.findByRole('button', { name: `${DE.notifMarkRead}: „Thema a" wurde aktualisiert` })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 3, name: `${DE.notifUnread}: „Thema a" wurde aktualisiert` })).toBeInTheDocument();
  });

  it('says when „load more" failed and retries from the same place', async () => {
    api.fetchNotifications.mockImplementation((q: { before?: string; limit: number }) => (q.before
      ? Promise.reject(new Error('offline'))
      : Promise.resolve(page([item('a')], q.limit === 1 ? {} : { nextCursor: 'c1' }))));
    setup({ count: 1, announcements: 0 }, <NotificationsView />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: DE.notifLoadMore }));
    expect(await screen.findByRole('alert')).toHaveTextContent(DE.notifLoadMoreFailed);
    api.fetchNotifications.mockImplementation((q: { before?: string }) => Promise.resolve(q.before ? page([item('z')]) : page([item('a')], { nextCursor: 'c1' })));
    await user.click(screen.getByRole('button', { name: DE.notifRetry }));
    expect(api.fetchNotifications.mock.calls.filter((c) => c[0].before === 'c1')).toHaveLength(2);
    expect(await screen.findByText('„Thema z" wurde aktualisiert')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps a superseded entry read and shows a short hint (409 notification_superseded)', async () => {
    const readAt = new Date().toISOString();
    api.fetchNotifications.mockResolvedValue(page([item('a', { readAt })]));
    api.markNotificationUnread.mockRejectedValue(refused(409, 'notification_superseded'));
    setup({ count: 0, announcements: 0 }, <NotificationsView />);
    fireEvent.click(await screen.findByRole('button', { name: new RegExp(`^${DE.notifMarkUnread}: `) }));
    await waitFor(() => expect(toast.info).toHaveBeenCalledWith(DE.notifSupersededHint));
    expect(toast.error).not.toHaveBeenCalled();
    expect(await screen.findByRole('button', { name: new RegExp(`^${DE.notifMarkUnread}: `) })).toBeInTheDocument();
  });

  it('refetches on an unread event nobody here caused, even with the same totals, but not on an echo', async () => {
    setup({ count: 0, announcements: 0 }, <NotificationsView />);
    await screen.findByRole('heading', { name: DE.notifEmptyTitle });
    let calls = api.fetchNotifications.mock.calls.length;
    // A read entry removed in another tab: same totals, the list is stale.
    act(() => stream.handlers!.onUnread({ count: 0, announcements: 0 }));
    await waitFor(() => expect(api.fetchNotifications.mock.calls.length).toBeGreaterThan(calls));
    // A new entry and its echo: applied in place, no first-page refetch.
    await waitFor(() => expect(screen.queryByRole('heading', { name: DE.notifToday })).toBeNull());
    calls = api.fetchNotifications.mock.calls.length;
    act(() => {
      stream.handlers!.onNotification(item('live'));
      stream.handlers!.onUnread({ count: 1, announcements: 0 });
    });
    expect(await screen.findByRole('heading', { name: DE.notifToday })).toBeInTheDocument();
    // Only the counts are refetched (limit 1), not the list.
    await waitFor(() => expect(api.fetchNotifications).toHaveBeenLastCalledWith({ filter: 'all', limit: 1 }));
    expect(api.fetchNotifications.mock.calls.slice(calls).every((c) => c[0].limit === 1)).toBe(true);
  });

  it('keeps a live entry that arrives while a first-page request is in flight', async () => {
    let answer: (p: NotificationPage) => void = () => {};
    api.fetchNotifications.mockImplementation((params: { limit: number }) => (params.limit === 1
      ? Promise.resolve(page([]))
      : new Promise((r) => { answer = r; })));
    setup({ count: 0, announcements: 0 }, <NotificationsView />);
    await waitFor(() => expect(api.fetchNotifications).toHaveBeenCalled());
    act(() => stream.handlers!.onNotification(item('live')));
    await act(async () => answer(page([item('old')])));
    const rows = await screen.findAllByRole('listitem');
    expect(rows[0]).toHaveTextContent('„Thema live" wurde aktualisiert');
    expect(rows).toHaveLength(2);
  });

  it('refetches the list when the stream (re)opens', async () => {
    setup({ count: 0, announcements: 0 }, <NotificationsView />);
    await screen.findByRole('heading', { name: DE.notifEmptyTitle });
    const calls = api.fetchNotifications.mock.calls.length;
    act(() => stream.handlers!.onOpen());
    await waitFor(() => expect(api.fetchNotifications.mock.calls.length).toBeGreaterThan(calls));
  });
});

describe('EmailVerificationConfirm', () => {
  it('confirms the change, toasts, tells an open profile and drops the parameter from the URL', async () => {
    const state = { userId: 'u1', available: true, email: 'ada@example.org', changeable: true };
    api.confirmEmailChange.mockResolvedValue(state);
    const heard = vi.fn();
    window.addEventListener(ACCOUNT_EMAIL_CHANGED, heard);
    render(withRouter(<><EmailVerificationConfirm token="tok1" /><SearchProbe /></>, '/notifications?x=1#verifyEmail=tok1'));
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(DE.accountEmailChanged.replace('{email}', 'ada@example.org')));
    expect(api.confirmEmailChange).toHaveBeenCalledWith('tok1');
    expect((heard.mock.calls[0][0] as CustomEvent).detail).toEqual(state);
    window.removeEventListener(ACCOUNT_EMAIL_CHANGED, heard);
    await waitFor(() => expect(screen.getByTestId('search')).toHaveTextContent(/^\?x=1#$/));
  });

  it('says so for an invalid or used link (400 verification_invalid)', async () => {
    api.confirmEmailChange.mockRejectedValue(refused(400, 'verification_invalid'));
    render(withRouter(<EmailVerificationConfirm token="tok2" />, '/notifications#verifyEmail=tok2'));
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(DE.notifVerificationInvalid));
  });
});

describe('EmailVerificationConfirm retry', () => {
  it('lets the same link be opened again after a network failure, but not after a 400', async () => {
    api.confirmEmailChange.mockRejectedValueOnce(new AxiosError('Network Error'));
    const first = render(withRouter(<EmailVerificationConfirm token="tok3" />, '/notifications#verifyEmail=tok3'));
    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    first.unmount();
    api.confirmEmailChange.mockResolvedValueOnce({ userId: 'u1', available: true, email: 'b@example.org', changeable: true });
    const second = render(withRouter(<EmailVerificationConfirm token="tok3" />, '/notifications#verifyEmail=tok3'));
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(DE.accountEmailChanged.replace('{email}', 'b@example.org')));
    second.unmount();

    api.confirmEmailChange.mockRejectedValueOnce(refused(400, 'verification_invalid'));
    const third = render(withRouter(<EmailVerificationConfirm token="tok4" />, '/notifications#verifyEmail=tok4'));
    await waitFor(() => expect(api.confirmEmailChange).toHaveBeenCalledWith('tok4'));
    third.unmount();
    const calls = api.confirmEmailChange.mock.calls.length;
    render(withRouter(<EmailVerificationConfirm token="tok4" />, '/notifications#verifyEmail=tok4'));
    await new Promise((r) => setTimeout(r, 0));
    expect(api.confirmEmailChange.mock.calls.length).toBe(calls);
  });
});

describe('NotificationPreferencesSection', () => {
  const prefs = (emailAvailable: boolean) => ({
    emailAvailable,
    email: emailAvailable ? 'grace@example.org' : undefined,
    preferences: [{ type: 'kb_shared', delivery: 'email' }, { type: 'kb_updated', delivery: 'off' }],
  });

  it('hides E-Mail without e-mail on the server and shows a stored „email" as In-App', async () => {
    api.fetchNotificationPreferences.mockResolvedValue(prefs(false));
    render(<NotificationPreferencesSection />);
    expect(await screen.findByText(DE.notifPrefsEmailUnavailable)).toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: DE.notifEmailAddressLabel })).toBeNull();
    const shared = screen.getByRole('combobox', { name: DE.notifPrefKbShared });
    expect(shared).toHaveTextContent(DE.notifDeliveryInApp);
    expect(screen.getByRole('combobox', { name: DE.notifPrefKbUpdated })).toHaveTextContent(DE.notifDeliveryOff);
    // Configurable types, excluding the two only system admins receive (publication_proposed,
    // publication_recommendation) and the reporter's receipt (tech_report_received, in-app only).
    expect(screen.getAllByRole('combobox')).toHaveLength(22);
    expect(screen.getByRole('combobox', { name: DE.notifPrefTechReportReviewing })).toBeInTheDocument();
  });

  it('offers E-Mail when available and saves one type on change', async () => {
    api.fetchNotificationPreferences.mockResolvedValue(prefs(true));
    api.saveNotificationPreferences.mockImplementation(async (p) => ({ emailAvailable: true, preferences: p }));
    render(<NotificationPreferencesSection />);
    const shared = await screen.findByRole('combobox', { name: DE.notifPrefKbShared });
    expect(shared).toHaveTextContent(DE.notifDeliveryEmail);
    const user = userEvent.setup();
    shared.focus();
    await user.keyboard('{Enter}');
    await user.click(await screen.findByRole('option', { name: DE.notifDeliveryOff }));
    expect(api.saveNotificationPreferences).toHaveBeenCalledWith([{ type: 'kb_shared', delivery: 'off' }]);
  });

  it('sends two quick changes of one type in order; a failed one falls back to the stored value', async () => {
    api.fetchNotificationPreferences.mockResolvedValue(prefs(true));
    const sent: string[] = [];
    let release: () => void = () => {};
    api.saveNotificationPreferences.mockImplementationOnce((p) => {
      sent.push(p[0].delivery);
      return new Promise((r) => { release = () => r({ emailAvailable: true, preferences: p }); });
    }).mockImplementationOnce((p) => { sent.push(p[0].delivery); return Promise.reject(new Error('500')); });
    render(<NotificationPreferencesSection />);
    const shared = await screen.findByRole('combobox', { name: DE.notifPrefKbShared });
    const user = userEvent.setup();
    const pick = async (name: string) => {
      shared.focus();
      await user.keyboard('{Enter}');
      await user.click(await screen.findByRole('option', { name }));
    };
    await pick(DE.notifDeliveryOff);
    await pick(DE.notifDeliveryInApp);
    // The second save waits for the first.
    expect(sent).toEqual(['off']);
    await act(async () => release());
    await waitFor(() => expect(sent).toEqual(['off', 'in_app']));
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(DE.notifPrefsSaveFailed));
    // Back to what the server stored last: „off", not the e-mail it started with.
    expect(shared).toHaveTextContent(DE.notifDeliveryOff);
  });

  it('shows where mail goes, has no address input and points to the profile', async () => {
    api.fetchNotificationPreferences.mockResolvedValue(prefs(true));
    render(<NotificationPreferencesSection />);
    expect(await screen.findByText(DE.notifEmailAddressAccount.replace('{email}', 'grace@example.org'))).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).toBeNull();
    await userEvent.setup().click(screen.getByRole('button', { name: DE.notifEmailAddressToProfile }));
    expect(setSettingsTab).toHaveBeenCalledWith('profile');
  });

  it('says so when the account has no address', async () => {
    api.fetchNotificationPreferences.mockResolvedValue({ ...prefs(true), email: undefined });
    render(<NotificationPreferencesSection />);
    expect(await screen.findByText(DE.notifEmailAddressMissing)).toBeInTheDocument();
  });
});

describe('AccountEmailRow', () => {
  it('changes a local account\'s address by link: pending until confirmed; maps send errors', async () => {
    api.fetchAccountEmail
      .mockResolvedValueOnce({ userId: 'u1', available: true, email: 'grace@example.org', changeable: true })
      .mockResolvedValue({ userId: 'u1', available: true, email: 'grace@example.org', pending: 'ada@example.org', changeable: true });
    api.requestEmailChange.mockResolvedValueOnce(undefined).mockRejectedValueOnce(refused(429, 'verification_too_soon'));
    render(<AccountEmailRow />);
    expect(await screen.findByText('grace@example.org')).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: DE.accountEmailChange }));
    const input = screen.getByRole('textbox', { name: DE.emailAddress });
    const send = screen.getByRole('button', { name: DE.notifEmailVerifySend });
    expect(send).toBeDisabled();
    await user.type(input, 'ada@example.org{Enter}');
    expect(api.requestEmailChange).toHaveBeenCalledWith('ada@example.org');
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(DE.notifEmailVerifySent.replace('{email}', 'ada@example.org')));
    expect(await screen.findByText(DE.accountEmailPending.replace('{pending}', 'ada@example.org'))).toBeInTheDocument();
    // The account address stays until the link is opened.
    expect(screen.getByText('grace@example.org')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: DE.accountEmailChange }));
    await user.type(screen.getByRole('textbox', { name: DE.emailAddress }), 'ada@example.org{Enter}');
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(DE.notifVerificationTooSoon));
  });

  it('takes the confirmed address from the confirmation event', async () => {
    api.fetchAccountEmail.mockResolvedValue({ userId: 'u1', available: true, email: 'grace@example.org', pending: 'ada@example.org', changeable: true });
    render(<AccountEmailRow />);
    await screen.findByText('grace@example.org');
    act(() => {
      window.dispatchEvent(new CustomEvent(ACCOUNT_EMAIL_CHANGED, { detail: { userId: 'u1', available: true, email: 'ada@example.org', changeable: true } }));
    });
    expect(await screen.findByText('ada@example.org')).toBeInTheDocument();
    expect(screen.queryByText(DE.accountEmailPending.replace('{pending}', 'ada@example.org'))).toBeNull();
  });

  it('keeps a confirmation that lands while the first load is in flight', async () => {
    let answer: (s: object) => void = () => {};
    api.fetchAccountEmail.mockReturnValueOnce(new Promise((r) => { answer = r; }));
    render(<AccountEmailRow />);
    act(() => {
      window.dispatchEvent(new CustomEvent(ACCOUNT_EMAIL_CHANGED, { detail: { userId: 'u1', available: true, email: 'ada@example.org', changeable: true } }));
    });
    await act(async () => answer({ userId: 'u1', available: true, email: 'grace@example.org', pending: 'ada@example.org', changeable: true }));
    expect(await screen.findByText('ada@example.org')).toBeInTheDocument();
    expect(screen.queryByText('grace@example.org')).toBeNull();
  });

  it('ignores a confirmation announced for another account', async () => {
    api.fetchAccountEmail.mockResolvedValue({ userId: 'u1', available: true, email: 'grace@example.org', changeable: true });
    render(<AccountEmailRow userId="u1" />);
    await screen.findByText('grace@example.org');
    act(() => {
      window.dispatchEvent(new CustomEvent(ACCOUNT_EMAIL_CHANGED, { detail: { userId: 'u2', available: true, email: 'bob@example.org', changeable: true } }));
    });
    expect(screen.getByText('grace@example.org')).toBeInTheDocument();
    expect(screen.queryByText('bob@example.org')).toBeNull();
  });

  it('is read-only for an LDAP or SSO account', async () => {
    api.fetchAccountEmail.mockResolvedValue({ userId: 'u1', available: true, email: 'sso@uni.de', changeable: false });
    render(<AccountEmailRow />);
    expect(await screen.findByText(DE.profileProviderNotice)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: DE.accountEmailChange })).toBeNull();
  });
});
