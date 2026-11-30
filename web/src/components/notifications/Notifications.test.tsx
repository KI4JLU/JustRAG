import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { translations } from '../../i18n/translations';
import { AppNavProvider, type AppNavContextValue } from '../../contexts/AppNavContext';
import { NotificationsProvider } from '../../notifications/NotificationsContext';
import type { AppNotification, NotificationPage, UnreadState } from '../../notifications/api';
import type { StreamHandlers } from '../../notifications/stream';
import { NotificationBell } from './NotificationBell';
import { NotificationsView } from '../../pages/NotificationsView';
import { NotificationPreferencesSection } from '../settings/NotificationPreferencesSection';
import { EmailVerificationConfirm } from './EmailVerificationConfirm';
import { withRouter } from '../../test/withRouter';
import { AxiosError, AxiosHeaders } from 'axios';
import { useRouterState } from '@tanstack/react-router';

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
vi.mock('../../hooks/settingsDialog', () => ({ openSettingsDialog: openSettings }));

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
  requestEmailVerification: vi.fn(),
  confirmEmailVerification: vi.fn(),
}));
vi.mock('../../notifications/api', async (orig) => ({ ...(await orig<object>()), ...api }));

const nav = {
  onOpenTopic: vi.fn(), onOpenSource: vi.fn(), onOpenChatById: vi.fn(), onViewNotifications: vi.fn(),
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
  it('confirms the token, toasts, and drops the parameter from the URL', async () => {
    api.confirmEmailVerification.mockResolvedValue({ emailAvailable: true, emailVerified: true, preferences: [] });
    render(withRouter(<><EmailVerificationConfirm token="tok1" /><SearchProbe /></>, '/notifications?x=1#verifyEmail=tok1'));
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(DE.notifEmailVerified));
    expect(api.confirmEmailVerification).toHaveBeenCalledWith('tok1');
    await waitFor(() => expect(screen.getByTestId('search')).toHaveTextContent(/^\?x=1#$/));
  });

  it('says so for an invalid or used link (400 verification_invalid)', async () => {
    api.confirmEmailVerification.mockRejectedValue(refused(400, 'verification_invalid'));
    render(withRouter(<EmailVerificationConfirm token="tok2" />, '/notifications#verifyEmail=tok2'));
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(DE.notifVerificationInvalid));
  });
});

describe('EmailVerificationConfirm retry', () => {
  it('lets the same link be opened again after a network failure, but not after a 400', async () => {
    api.confirmEmailVerification.mockRejectedValueOnce(new AxiosError('Network Error'));
    const first = render(withRouter(<EmailVerificationConfirm token="tok3" />, '/notifications#verifyEmail=tok3'));
    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    first.unmount();
    api.confirmEmailVerification.mockResolvedValueOnce({ emailAvailable: true, emailVerified: true, preferences: [] });
    const second = render(withRouter(<EmailVerificationConfirm token="tok3" />, '/notifications#verifyEmail=tok3'));
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(DE.notifEmailVerified));
    second.unmount();

    api.confirmEmailVerification.mockRejectedValueOnce(refused(400, 'verification_invalid'));
    const third = render(withRouter(<EmailVerificationConfirm token="tok4" />, '/notifications#verifyEmail=tok4'));
    await waitFor(() => expect(api.confirmEmailVerification).toHaveBeenCalledWith('tok4'));
    third.unmount();
    const calls = api.confirmEmailVerification.mock.calls.length;
    render(withRouter(<EmailVerificationConfirm token="tok4" />, '/notifications#verifyEmail=tok4'));
    await new Promise((r) => setTimeout(r, 0));
    expect(api.confirmEmailVerification.mock.calls.length).toBe(calls);
  });
});

describe('NotificationPreferencesSection', () => {
  const prefs = (emailAvailable: boolean, emailVerified = true) => ({
    emailAvailable,
    emailVerified,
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
    expect(screen.getAllByRole('combobox')).toHaveLength(10);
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

  it('takes a new address, mails the link to it, shows it as unconfirmed; maps send errors', async () => {
    const none = { ...prefs(true, false), email: undefined };
    api.fetchNotificationPreferences
      .mockResolvedValueOnce(none)
      .mockResolvedValue({ ...none, email: 'ada@example.org' });
    api.requestEmailVerification.mockResolvedValueOnce(undefined).mockRejectedValueOnce(refused(429, 'verification_too_soon'));
    render(<NotificationPreferencesSection />);
    expect(await screen.findByText(DE.notifEmailAddressNone)).toBeInTheDocument();
    const input = screen.getByRole('textbox', { name: DE.notifEmailAddressLabel });
    const send = screen.getByRole('button', { name: DE.notifEmailVerifySend });
    expect(send).toBeDisabled();
    const user = userEvent.setup();
    await user.type(input, 'ada@example.org');
    await user.click(send);
    expect(api.requestEmailVerification).toHaveBeenCalledWith('ada@example.org');
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(DE.notifEmailVerifySent.replace('{email}', 'ada@example.org')));
    expect(await screen.findByText(DE.notifEmailAddressPending.replace('{email}', 'ada@example.org'))).toBeInTheDocument();
    // Unconfirmed: the link can be sent again (Enter submits too).
    await waitFor(() => expect(send).toBeEnabled());
    await user.type(input, '{Enter}');
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(DE.notifVerificationTooSoon));
  });

  it('a confirmed address needs no link until it is changed', async () => {
    api.fetchNotificationPreferences.mockResolvedValue(prefs(true, true));
    render(<NotificationPreferencesSection />);
    expect(await screen.findByText(DE.notifEmailAddressConfirmed.replace('{email}', 'grace@example.org'))).toBeInTheDocument();
    const send = screen.getByRole('button', { name: DE.notifEmailVerifySend });
    expect(send).toBeDisabled();
    const user = userEvent.setup();
    const input = screen.getByRole('textbox', { name: DE.notifEmailAddressLabel });
    await user.clear(input);
    await user.type(input, 'grace@uni-giessen.de');
    expect(send).toBeEnabled();
  });
});
