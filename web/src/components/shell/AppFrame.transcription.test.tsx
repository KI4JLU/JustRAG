import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import axios from 'axios';
import type { AppShellLayoutProps } from '@ki4jlu/design-system';
import { AppFrame } from './AppChrome';
import { resetTranscriptionConfig } from '../transcription/transcriptionConfig';

/*
 * The transcription's entry in the navigation. ORACLE: the draft contract (Atlas#266): the UI reads
 * `enabled` of GET /api/transcription/config to show or hide the entry; a user without the
 * permission gets 403 there and sees no entry. The shell itself is the design system's (stubbed, as
 * in AppFrame.topic.test.tsx); what is asserted is the nav it is handed.
 */
vi.mock('axios');
vi.mock('../../api', () => ({ API_BASE_URL: '' }));

vi.mock('@ki4jlu/design-system', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>();
  return {
    ...actual,
    usePersistedWidth: () => [320, vi.fn()] as const,
    AppShellLayout: (props: AppShellLayoutProps) => (
      <div>
        <div data-testid="shell-bar" data-bar={String(Boolean(props.bar))}>{props.pageLabel}</div>
        <div data-testid="shell-nav">{props.nav}</div>
        <div data-testid="shell-main">{props.children}</div>
      </div>
    ),
  };
});
vi.mock('../history/HistoryPanel', () => ({
  HistoryPanel: ({ nav }: { nav: React.ReactNode }) => <div>{nav}</div>,
  NewChatButton: () => null,
}));
vi.mock('../transcription/TranscriptionHistoryPanel', () => ({
  TranscriptionHistoryPanel: ({ nav }: { nav: React.ReactNode }) => <div>{nav}</div>,
}));
vi.mock('../transcription/TranscriptionBreadcrumb', () => ({
  TranscriptionBreadcrumb: ({ transcriptId }: { transcriptId: string }) => <nav>breadcrumb {transcriptId}</nav>,
}));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));
vi.mock('./HistoryControls', () => ({ HistoryControls: () => null }));
vi.mock('./DesktopMenuCommands', () => ({ DesktopMenuCommands: () => null }));
const onViewTranscription = vi.fn();
vi.mock('../../contexts/AppNavContext', () => ({
  useAppNav: () => ({
    onViewMyTopics: vi.fn(), onViewSharedTopics: vi.fn(), onViewDiscover: vi.fn(), onViewTranscription,
    onOpenTopic: vi.fn(), onOpenSource: vi.fn(), onOpenChat: vi.fn(),
  }),
}));
vi.mock('../../contexts/KbSearchContext', () => ({
  useKbSearch: () => ({
    query: '', setQuery: vi.fn(), applyCatalogQuery: vi.fn(),
    focusPendingFor: null, requestFocus: vi.fn(), consumeFocus: vi.fn(),
  }),
}));
vi.mock('../../hooks/useAccountSearchGroup', () => ({ useAccountSearchGroup: () => ({ heading: '', items: [] }) }));
vi.mock('../search/GlobalSearch', () => ({ GlobalSearch: () => null }));
vi.mock('./AppUserMenu', () => ({ AppUserMenu: () => null }));
vi.mock('../search/SearchPalette', () => ({ SearchNavRow: () => null, SearchPalette: () => null }));
vi.mock('../../hooks/useSidebarCollapse', () => ({ useSidebarCollapse: () => ({ collapsed: false, onCollapsedChange: vi.fn() }) }));
let userId = 'u1';
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: userId, role: 'user' }, siteConfigs: {} }) }));

function config(enabled: boolean) {
  vi.mocked(axios.get).mockResolvedValue({
    data: { enabled, limits: { maxFileBytes: 1000, maxActiveJobs: 3, maxDurationSeconds: null } },
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  userId = 'u1';
  resetTranscriptionConfig();
});

const renderFrame = (active: 'my-topics' | 'transcription' = 'my-topics') =>
  render(<AppFrame active={active}><div data-testid="page" /></AppFrame>);

describe('AppFrame: Transkription in the navigation', () => {
  it('shows the entry while transcription is switched on, and it opens the page', async () => {
    config(true);
    renderFrame();
    await userEvent.click(await screen.findByRole('button', { name: 'transcriptionNav' }));
    expect(onViewTranscription).toHaveBeenCalledTimes(1);
    expect(vi.mocked(axios.get)).toHaveBeenCalledWith('/api/transcription/config', expect.anything());
  });

  it('marks the entry as the current page on the transcription page', async () => {
    config(true);
    renderFrame('transcription');
    expect(await screen.findByRole('button', { name: 'transcriptionNav' })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('button', { name: 'myTopics' })).not.toHaveAttribute('aria-current');
  });

  it('hides the entry while transcription is off', async () => {
    config(false);
    renderFrame();
    await waitFor(() => expect(axios.get).toHaveBeenCalled());
    expect(screen.getByRole('button', { name: 'myTopics' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'transcriptionNav' })).toBeNull();
  });

  it('hides the entry for a user without the permission (the config answers 403)', async () => {
    vi.mocked(axios.get).mockRejectedValue(Object.assign(new Error('403'), { response: { status: 403 } }));
    renderFrame();
    await waitFor(() => expect(axios.get).toHaveBeenCalled());
    expect(screen.queryByRole('button', { name: 'transcriptionNav' })).toBeNull();
  });

  it('reads the config again when another user signs in', async () => {
    config(true);
    const { rerender } = renderFrame();
    await screen.findByRole('button', { name: 'transcriptionNav' });
    config(false);
    userId = 'u2';
    rerender(<AppFrame active="my-topics"><div data-testid="page" /></AppFrame>);
    await waitFor(() => expect(screen.queryByRole('button', { name: 'transcriptionNav' })).toBeNull());
  });
});

describe('AppFrame: the bar of a transcription result', () => {
  // ORACLE: the developer (8.12.2026) — a result is headed as a topic is („Mein Wissen / Thema 1"), in the bar.
  it('shows the bar with the breadcrumb on a result, and none on the queue page', async () => {
    config(true);
    const { unmount } = render(<AppFrame active="transcription" transcriptionId="job-7"><div /></AppFrame>);
    expect(screen.getByTestId('shell-bar')).toHaveAttribute('data-bar', 'true');
    expect(screen.getByText('breadcrumb job-7')).toBeInTheDocument();
    unmount();
    renderFrame('transcription');
    expect(screen.getByTestId('shell-bar')).toHaveAttribute('data-bar', 'false');
    expect(screen.queryByText(/breadcrumb/)).toBeNull();
  });
});
