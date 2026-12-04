import type { ReactNode } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn, screen, waitFor, within } from 'storybook/test';
import axios from 'axios';
import MockAdapter from 'axios-mock-adapter';
import { AuthProvider } from '../../contexts/AuthContext';
import { ModalProvider } from '../../contexts/ModalContext';
import { AppNavProvider } from '../../contexts/AppNavContext';
import { KbSearchProvider } from '../../contexts/KbSearchContext';
import { useKbSearchState } from '../../hooks/useKbSearchState';
import { SIDEBAR_COLLAPSED_KEY } from '../../hooks/useSidebarCollapse';
import { NotificationsProvider } from '../../notifications/NotificationsContext';
import type { AppNotification, NotificationPage, UnreadState } from '../../notifications/api';
import { NotificationsView } from '../../pages/NotificationsView';
import type { User } from '../../types';

/* ---------------------------------------------------------------------------
 * The bell, its popover and the „Benachrichtigungen" page in the real shell
 * (AppFrame via the page's AppChrome), with the API answered at the network
 * boundary: axios-mock-adapter for the REST calls, a patched `fetch` for the
 * SSE stream, which opens with one `unread` event and then stays open.
 * Oracles: Atlas#214 (badge rules, the bell's accessible name, the popover
 * as a dialog with five entries) and the German strings.
 * ------------------------------------------------------------------------- */

const USER: User = { id: 'user-1', username: 'grace', role: 'user' };
const idle = () => fn();

const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

const ITEMS: AppNotification[] = [
  { id: 'n1', type: 'kb_updated', category: 'topics', createdAt: ago(12), kbId: 'kb-1', data: { kbTitle: 'Discovery Test', count: 2 } },
  {
    id: 'n2', type: 'ingest_failed', category: 'processing', createdAt: ago(40), kbId: 'kb-2', fileId: 'f-1',
    data: { kbTitle: 'Secanda-Intrakey', fileName: 'Manteltarifvertrag TV-H 2024.pdf', reason: 'Die Datei ist passwortgeschützt.' },
  },
  {
    id: 'n3', type: 'kb_shared', category: 'shares', createdAt: ago(120), kbId: 'kb-3', actor: { id: 'u2', name: 'M. Becker' },
    data: { kbTitle: 'Zeiterfassung HRZ', role: 'view' },
  },
  { id: 'n4', type: 'ingest_completed', category: 'processing', createdAt: ago(60 * 26), readAt: ago(60), kbId: 'kb-2', data: { kbTitle: 'Secanda-Intrakey', count: 12 } },
  {
    id: 'n5', type: 'announcement', category: 'announcements', createdAt: ago(60 * 30), readAt: ago(60),
    data: { title: 'Neu: Quellen aus Confluence und Git-Repositorys', text: 'Themen lassen sich jetzt direkt mit Confluence-Bereichen und Git-Repositorys verbinden.', tone: 'info' },
  },
  {
    id: 'n6', type: 'chat_shared', category: 'shares', createdAt: ago(60 * 24 * 12), readAt: ago(60), chatId: 'c-1', actor: { id: 'u3', name: 'J. Sommer' },
    data: { chatTitle: 'Wie wird die Seriennummer vergeben?' },
  },
  {
    id: 'n9', type: 'kb_role_changed', category: 'shares', createdAt: ago(60 * 24 * 2), readAt: ago(60), kbId: 'kb-3', actor: { id: 'u2', name: 'M. Becker' },
    data: { kbTitle: 'Zeiterfassung HRZ', role: 'edit', previousRole: 'view' },
  },
  {
    id: 'n8', type: 'kb_removed', category: 'shares', createdAt: ago(60 * 24 * 3), readAt: ago(60), actor: { id: 'u2', name: 'M. Becker' },
    data: { kbTitle: 'Projekt Altdaten' },
  },
  { id: 'n7', type: 'source_updated', category: 'topics', createdAt: ago(60 * 24 * 12 + 300), readAt: ago(60), kbId: 'kb-4', data: { kbTitle: 'HRZ Aktuelles', sourceName: 'HRZ-News', sourceType: 'rss', count: 4 } },
];

interface StoryArgs {
  items: AppNotification[];
  unread: UnreadState;
  onOpenTopic: () => void;
}

function pageOf(items: AppNotification[], filter: string | undefined, category: string | undefined): NotificationPage {
  const inFilter = items.filter((n) => filter !== 'unread' || !n.readAt);
  const count = (c: string) => inFilter.filter((n) => n.category === c).length;
  return {
    items: inFilter.filter((n) => !category || n.category === category),
    counts: { all: inFilter.length, topics: count('topics'), shares: count('shares'), processing: count('processing'), announcements: count('announcements') },
  };
}

/**
 * The REST half of the notifications API and the stream, for one story.
 * Installed in `beforeEach`, before the story renders: an effect in the
 * harness would run after its children's effects, i.e. after the first
 * requests went out.
 */
function installNotificationsApi(items: AppNotification[], unread: UnreadState): () => void {
  {
    const mock = new MockAdapter(axios, { onNoMatch: 'passthrough' });
    mock.onGet(/\/api\/notifications\/unread-count$/).reply(200, unread);
    mock.onGet(/\/api\/notifications\/preferences$/).reply(200, { emailAvailable: true, preferences: [] });
    mock.onGet(/\/api\/notifications$/).reply((config) => {
      const { filter, category, limit } = config.params ?? {};
      const page = pageOf(items, filter, category);
      return [200, { ...page, items: page.items.slice(0, limit ?? 30) }];
    });
    mock.onPost(/\/api\/notifications\/[^/]+\/(read|unread)$/).reply(200, unread);
    mock.onPost(/\/api\/notifications\/read-all$/).reply(200, { count: 0, announcements: 0 });

    const realFetch = window.fetch;
    window.fetch = (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
      if (!url.endsWith('/api/notifications/stream')) return realFetch(input, init);
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(new TextEncoder().encode(`event: unread\ndata: ${JSON.stringify(unread)}\n\n`));
          init?.signal?.addEventListener('abort', () => controller.close());
        },
      });
      return Promise.resolve(new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } }));
    };
    return () => {
      mock.restore();
      window.fetch = realFetch;
    };
  }
}

function StoryKbSearchProvider({ children }: { children: ReactNode }) {
  const kbSearch = useKbSearchState();
  return <KbSearchProvider value={kbSearch}>{children}</KbSearchProvider>;
}

function Harness({ onOpenTopic }: StoryArgs) {
  return (
    <AuthProvider user={USER} token="story-token" logout={idle()} siteConfigs={{}}>
      <ModalProvider>
        <AppNavProvider
          value={{
            onViewMyTopics: idle(), onViewSharedTopics: idle(), onViewDiscover: idle(), onViewFiles: idle(), onViewTranslator: idle(), onViewProfile: idle(),
            onEditGlobalKb: idle(), onViewLegal: idle(), onOpenTopic, onOpenSource: idle(), onOpenChat: idle(),
            onOpenTopicSettings: idle(), onOpenRagSettings: idle(), onViewNotifications: idle(), onOpenChatById: idle(),
          }}
        >
          <StoryKbSearchProvider>
            <NotificationsProvider>
              <NotificationsView />
            </NotificationsProvider>
          </StoryKbSearchProvider>
        </AppNavProvider>
      </ModalProvider>
    </AuthProvider>
  );
}

const meta = {
  title: 'Views/NotificationsView',
  component: Harness,
  parameters: { layout: 'fullscreen' },
  beforeEach: async ({ args }) => {
    localStorage.removeItem(SIDEBAR_COLLAPSED_KEY);
    localStorage.setItem('language', 'de');
    return installNotificationsApi(args.items, args.unread);
  },
  args: {
    items: ITEMS,
    unread: { count: 3, announcements: 0 },
    onOpenTopic: fn(),
  },
} satisfies Meta<typeof Harness>;

export default meta;
type Story = StoryObj<typeof meta>;

/**
 * The page with entries of every kind, grouped by day; the bell carries the
 * count and the active tint (the page is open).
 */
export const Page: Story = {
  play: async ({ canvas, userEvent }) => {
    await expect(await canvas.findByRole('heading', { level: 1, name: 'Benachrichtigungen' })).toBeVisible();
    await expect(await canvas.findByRole('heading', { name: 'Heute' })).toBeVisible();
    await expect(canvas.getByRole('heading', { name: 'Gestern' })).toBeVisible();
    const bell = await canvas.findByRole('button', { name: 'Benachrichtigungen, 3 ungelesen' });
    await expect(bell).toHaveAttribute('aria-current', 'page');
    await expect(within(bell).getByText('3')).toBeVisible();
    // The entry's action sits in its „more" menu, not in the row.
    await expect(canvas.queryByRole('button', { name: 'Thema öffnen' })).toBeNull();
    await userEvent.click(canvas.getAllByRole('button', { name: /^Weitere Aktionen: / })[1]);
    await expect(await screen.findByRole('menuitem', { name: 'Thema öffnen' })).toBeVisible();
    await userEvent.keyboard('{Escape}');
    await expect(canvas.getByText('Benachrichtigungen werden nach 90 Tagen automatisch entfernt.')).toBeVisible();
  },
};

/** No entries: „Du bist auf dem neuesten Stand", no badge. */
export const Empty: Story = {
  args: { items: [], unread: { count: 0, announcements: 0 } },
  play: async ({ canvas }) => {
    await expect(await canvas.findByRole('heading', { name: 'Du bist auf dem neuesten Stand' })).toBeVisible();
    await expect(canvas.getByRole('button', { name: 'Benachrichtigungen' })).toBeVisible();
  },
};

/** Only announcements unread: a dot on the bell, no number. */
export const AnnouncementsOnly: Story = {
  args: { items: ITEMS.slice(4, 5).map((n) => ({ ...n, readAt: undefined })), unread: { count: 0, announcements: 1 } },
  play: async ({ canvas, canvasElement }) => {
    await canvas.findByRole('button', { name: 'Benachrichtigungen, neue Ankündigungen' });
    await waitFor(() => expect(canvasElement.querySelector('[data-slot="count-badge-dot"]')).not.toBeNull());
    await expect(canvasElement.querySelector('[data-slot="count-badge-count"]')).toBeNull();
  },
};

/** The popover: a dialog with the newest unread entries and the way to the page. */
export const Popover: Story = {
  play: async ({ canvas, userEvent, args }) => {
    await userEvent.click(await canvas.findByRole('button', { name: 'Benachrichtigungen, 3 ungelesen' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Benachrichtigungen' }));
    // Only the three unread entries; the read ones are on the page.
    await waitFor(() => expect(dialog.getAllByRole('listitem')).toHaveLength(3));
    await expect(dialog.getByRole('button', { name: 'Alle Benachrichtigungen anzeigen' })).toBeVisible();
    await userEvent.click(dialog.getByRole('button', { name: /„Discovery Test" wurde aktualisiert/ }));
    await expect(args.onOpenTopic).toHaveBeenCalledWith('kb-1');
  },
};
