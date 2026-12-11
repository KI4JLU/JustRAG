import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AppNavProvider } from '../../contexts/AppNavContext';
import { AppUserMenu } from './AppUserMenu';

// Oracle: the menu's „Benachrichtigungen" item opens the page and carries
// the unread count of the bell (without announcements).

const DE: Record<string, string> = { notifications: 'Benachrichtigungen', profile: 'Profil' };
let unread = { count: 3, announcements: 2 };

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => DE[k] ?? k, language: 'de' }) }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'u1', username: 'ada', role: 'user' }, logout: vi.fn() }) }));
vi.mock('../settings/UserSettingsModal', () => ({ UserSettingsModal: () => null }));
vi.mock('../../hooks/settingsDialog', () => ({
  openSettingsDialog: vi.fn(), setSettingsDialogOpen: vi.fn(), setSettingsDialogTab: vi.fn(),
  useSettingsDialog: () => ({ open: false, tab: undefined }),
}));
vi.mock('../../hooks/adminDialog', () => ({
  openAdminDialog: vi.fn(), setAdminDialogOpen: vi.fn(), setAdminDialogSection: vi.fn(), stripAdminDialog: vi.fn(),
  useAdminDialog: () => ({ open: false, section: undefined }),
}));
vi.mock('../../notifications/notificationsContextValue', () => ({ useOptionalNotifications: () => ({ unread }) }));

const nav = { onViewProfile: vi.fn(), onViewNotifications: vi.fn(), onViewLegal: vi.fn() };

function setup() {
  return render(
    <AppNavProvider value={nav as never}>
      <AppUserMenu />
    </AppNavProvider>,
  );
}

beforeEach(() => { vi.clearAllMocks(); unread = { count: 3, announcements: 2 }; });

describe('AppUserMenu', () => {
  it('opens the notifications page and shows the unread count', async () => {
    setup();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: /ada/ }));
    const item = await screen.findByRole('menuitem', { name: /Benachrichtigungen/ });
    expect(item).toHaveTextContent('3');
    await user.click(item);
    await waitFor(() => expect(nav.onViewNotifications).toHaveBeenCalled());
  });

  it('shows no count when nothing but announcements is unread', async () => {
    unread = { count: 0, announcements: 2 };
    setup();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: /ada/ }));
    expect(await screen.findByRole('menuitem', { name: 'Benachrichtigungen' })).toBeInTheDocument();
  });
});
