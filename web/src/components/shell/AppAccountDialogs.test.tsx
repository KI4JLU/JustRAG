import { render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AppNavProvider } from '../../contexts/AppNavContext';
import { AppAccountDialogs } from './AppAccountDialogs';

// Oracle: the URL dialogs render without the sidebar (a phone's closed
// drawer), and `?admin=` is taken off the URL for a user who may not open it.

let role = 'superadmin';
const admin = { open: true, section: 'agents' };
const strip = vi.hoisted(() => vi.fn());

vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'u1', username: 'ada', role } }) }));
vi.mock('../settings/UserSettingsModal', () => ({ UserSettingsModal: ({ open }: { open: boolean }) => (open ? <div>settings</div> : null) }));
vi.mock('../admin/AdminUI', () => ({ default: ({ section }: { section: string }) => <div>admin:{section}</div> }));
vi.mock('../../hooks/settingsDialog', () => ({
  setSettingsDialogOpen: vi.fn(), setSettingsDialogTab: vi.fn(), useSettingsDialog: () => ({ open: true, tab: undefined }),
}));
vi.mock('../../hooks/adminDialog', () => ({
  setAdminDialogOpen: vi.fn(), setAdminDialogSection: vi.fn(), stripAdminDialog: strip, useAdminDialog: () => admin,
}));

const setup = () => render(<AppNavProvider value={{} as never}><AppAccountDialogs /></AppNavProvider>);

beforeEach(() => { vi.clearAllMocks(); role = 'superadmin'; });

describe('AppAccountDialogs', () => {
  it('renders both dialogs on its own', async () => {
    setup();
    expect(screen.getByText('settings')).toBeInTheDocument();
    expect(await screen.findByText('admin:agents')).toBeInTheDocument();
    expect(strip).not.toHaveBeenCalled();
  });

  it('strips the admin parameter for a user who is no system admin', async () => {
    role = 'user';
    setup();
    await waitFor(() => expect(strip).toHaveBeenCalled());
    expect(screen.queryByText('admin:agents')).not.toBeInTheDocument();
  });
});
