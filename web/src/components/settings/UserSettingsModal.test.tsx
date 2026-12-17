import { describe, it, expect, beforeEach, vi } from 'vitest';
import axios from 'axios';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { translations } from '../../i18n/translations';
import { UserSettingsModal, type SettingsTab } from './UserSettingsModal';

vi.mock('axios');

// Translation keys stand in for the labels, so the assertions name the setting, not its wording.
const themeMock = { t: (k: string) => k, theme: 'light', setTheme: vi.fn(), language: 'de', setLanguage: vi.fn() };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const authMock = vi.hoisted(() => ({ user: null as null | Record<string, unknown>, siteConfigs: {} }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => authMock }));
// The e-mail row loads and toasts on its own (AccountEmailRow tests); here it only takes room.
vi.mock('./AccountEmailRow', () => ({ AccountEmailRow: () => null }));

/** A real in-memory Storage, installed fresh per test (jsdom's is unreliable on Node 25). */
function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() { return data.size; },
    clear: () => data.clear(),
    getItem: (k: string) => data.get(k) ?? null,
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    removeItem: (k: string) => { data.delete(k); },
    setItem: (k: string, v: string) => { data.set(k, v); },
  } as Storage;
}

function renderTab(tab: SettingsTab) {
  return render(<UserSettingsModal open onOpenChange={() => {}} tab={tab} onTabChange={() => {}} />);
}

beforeEach(() => {
  vi.mocked(axios.get).mockReset();
  vi.mocked(axios.put).mockReset();
  vi.stubGlobal('localStorage', memoryStorage());
  authMock.user = null;
});

// Oracle: API.md — a system account's password is set by the deployment (PATCH /users/{id}
// answers 409 system_account), so its profile offers no password change; other local accounts do.
describe('UserSettingsModal — Profile password row', () => {
  const local = { id: 'u-1', username: 'jdoe', role: 'user', authMethod: 'local' };

  it('offers a local account the password change', () => {
    authMock.user = local;
    renderTab('profile');
    expect(screen.getByRole('button', { name: 'pwChange' })).toBeInTheDocument();
    expect(screen.queryByText('pwSystemAccountNotice')).toBeNull();
  });

  it('explains instead of offering it to a system account', () => {
    authMock.user = { ...local, username: 'admin', role: 'superadmin', systemAccount: true };
    renderTab('profile');
    expect(screen.queryByRole('button', { name: 'pwChange' })).toBeNull();
    expect(screen.getByText('pwSystemAccountNotice')).toBeInTheDocument();
  });
});

describe('UserSettingsModal — Chat section', () => {
  // Oracle: the requested layout — suggestions, follow-ups and autoscroll live under "Chat".
  it('holds the suggestions, follow-ups and autoscroll switches', () => {
    renderTab('chat');
    expect(screen.getByRole('switch', { name: 'promptSuggestions' })).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'followUpsLabel' })).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'autoScrollLabel' })).toBeInTheDocument();
  });

  it('no longer shows the chat switches under General', () => {
    renderTab('general');
    expect(screen.queryByRole('switch', { name: 'promptSuggestions' })).not.toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: 'followUpsLabel' })).not.toBeInTheDocument();
  });

  // Oracle: the product decision that the transcript does not follow an answer unless asked to,
  // and the storage convention of useStoredFlag ('1'/'0' under a `justrag.` key).
  it('starts with autoscroll off and remembers turning it on', async () => {
    renderTab('chat');
    const toggle = screen.getByRole('switch', { name: 'autoScrollLabel' });
    expect(toggle).not.toBeChecked();
    await userEvent.click(toggle);
    expect(toggle).toBeChecked();
    expect(localStorage.getItem('justrag.chat.autoScroll')).toBe('1');
  });

  it('reads a stored autoscroll choice', () => {
    localStorage.setItem('justrag.chat.autoScroll', '1');
    renderTab('chat');
    expect(screen.getByRole('switch', { name: 'autoScrollLabel' })).toBeChecked();
  });
});

it.each(['Fähigkeiten', 'Plugins'])('finds Chat for %s only when agent chat is available', async keyword => {
  const language = vi.spyOn(themeMock, 't').mockImplementation(key => translations[key as keyof typeof translations]?.de ?? key);
  try {
    authMock.user = { id: 'u', role: 'user' };
    vi.mocked(axios.get).mockResolvedValue({ data: [] });
    const props = { open: true, onOpenChange: vi.fn(), tab: 'general' as const, onTabChange: vi.fn() };
    const view = render(<UserSettingsModal {...props} agentChatEnabled={false} />);
    await userEvent.type(screen.getByRole('searchbox'), keyword);
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Chat' })).toBeNull());
    view.rerender(<UserSettingsModal {...props} agentChatEnabled />);
    expect(await screen.findByRole('button', { name: 'Chat' })).toBeVisible();
  } finally {
    language.mockRestore();
  }
});

it('requests capabilities only for available agent chat and persists the caller’s individual switch', async () => {
  authMock.user = { id: 'u', role: 'user' };
  const props = { open: true, onOpenChange: vi.fn(), tab: 'chat' as const, onTabChange: vi.fn() };
  const view = render(<UserSettingsModal {...props} agentChatEnabled={false} />);
  expect(axios.get).not.toHaveBeenCalled();
  vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'p1', name: 'Kalender', enabled: true, description: 'Berechnet Fristen' }] });
  view.rerender(<UserSettingsModal {...props} agentChatEnabled />);
  const toggle = await screen.findByRole('switch', { name: 'Kalender' });
  expect(toggle).toBeChecked();
  await userEvent.click(toggle);
  await waitFor(() => expect(toggle).not.toBeChecked());
  expect(axios.put).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/agents\/atlas\/plugins$/), { id: 'p1', enabled: false });
});

it('omits the capabilities section when the caller has no available plugins', async () => {
  vi.mocked(axios.get).mockResolvedValueOnce({ data: [] });
  authMock.user = { id: 'u', role: 'user' };
  render(<UserSettingsModal open tab="chat" agentChatEnabled onOpenChange={vi.fn()} onTabChange={vi.fn()} />);
  await waitFor(() => expect(screen.queryByLabelText('loading')).toBeNull());
  expect(screen.queryByText('pluginCapabilities')).toBeNull();
});
