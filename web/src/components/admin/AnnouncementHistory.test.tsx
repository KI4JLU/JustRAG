import { describe, expect, it, vi, beforeEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AnnouncementHistory } from './AnnouncementHistory';
import { SITE_CONFIG_UPDATED_EVENT } from '../../utils/siteConfigEvents';
import type { AnnouncementPage, PastAnnouncement } from '../../notifications/api';

/* The admin's history of announcements. ORACLE: the API answers given to the
   component (mocked) against what the rows say, and the calls it makes. */

const COPY: Record<string, string> = { announcementHistoryRecipients: 'to {n}', announcementHistoryRead: '{n} read' };
const themeMock = { t: (k: string) => COPY[k] ?? k, language: 'en' as const };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));
const modal = vi.hoisted(() => ({ showConfirm: vi.fn(async () => true) }));
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => modal }));
const api = vi.hoisted(() => ({
  fetchAnnouncementHistory: vi.fn<(before?: string) => Promise<AnnouncementPage>>(),
  setAnnouncementPublished: vi.fn(async () => {}),
  deleteAnnouncement: vi.fn(async () => {}),
  editAnnouncement: vi.fn(async () => {}),
}));
vi.mock('../../notifications/api', async (orig) => ({ ...(await orig<object>()), ...api }));

const item = (id: string, over: Partial<PastAnnouncement> = {}): PastAnnouncement => ({
  id, type: 'announcement', createdAt: '2026-11-20T10:00:00Z',
  data: { title: `Titel ${id}`, text: `Text ${id}`, tone: 'warning' }, recipients: 12, read: 5, current: true, withdrawn: false, ...over,
});

beforeEach(() => api.fetchAnnouncementHistory.mockReset());

describe('AnnouncementHistory', () => {
  it('lists announcements with title, text, recipients, reads and tone; loads older ones', async () => {
    api.fetchAnnouncementHistory
      .mockResolvedValueOnce({ items: [item('a'), item('r', { type: 'release', data: { version: 'v26.12.0' } })], nextCursor: 'c1' })
      .mockResolvedValueOnce({ items: [item('b', { current: false, read: 0 })] });
    render(<AnnouncementHistory />);
    expect(await screen.findByText('Titel a')).toBeInTheDocument();
    expect(screen.getByText('Text a')).toBeInTheDocument();
    expect(screen.getAllByText(/ · to 12 · 5 read$/)).toHaveLength(2);
    expect(screen.getByText('systemNoticeToneWarning')).toBeInTheDocument();
    expect(screen.getByText('notifPrefRelease')).toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole('button', { name: 'announcementHistoryMore' }));
    expect(await screen.findByText('Titel b')).toBeInTheDocument();
    expect(api.fetchAnnouncementHistory).toHaveBeenLastCalledWith('c1');
    expect(screen.queryByRole('button', { name: 'announcementHistoryMore' })).toBeNull();
  });

  it('shows reads only while the entries exist, and a pruned old broadcast without content', async () => {
    api.fetchAnnouncementHistory.mockResolvedValueOnce({
      items: [item('gone', { current: false, read: 0 }), item('old', { data: {}, recipients: null, current: false, read: 0 })],
    });
    render(<AnnouncementHistory />);
    await screen.findByText('Titel gone');
    expect(screen.queryByText(/ read$/)).toBeNull();
    expect(screen.getByText(/ · to 12$/)).toBeInTheDocument();
    expect(screen.getByText('announcementHistoryNoContent')).toBeInTheDocument();
  });

  it('reloads after a saved notice, says when it is empty, and retries after a failure', async () => {
    api.fetchAnnouncementHistory
      .mockRejectedValueOnce(new Error('500'))
      .mockResolvedValueOnce({ items: [] })
      .mockResolvedValueOnce({ items: [item('new')] });
    render(<AnnouncementHistory />);
    await userEvent.setup().click(await screen.findByRole('button', { name: 'notifRetry' }));
    expect(await screen.findByText('announcementHistoryEmptyTitle')).toBeInTheDocument();
    act(() => { window.dispatchEvent(new CustomEvent(SITE_CONFIG_UPDATED_EVENT, { detail: {} })); });
    await waitFor(() => expect(screen.getByText('Titel new')).toBeInTheDocument());
    expect(api.fetchAnnouncementHistory).toHaveBeenCalledTimes(3);
  });

  it('never submits the notice form it sits in', async () => {
    api.fetchAnnouncementHistory
      .mockRejectedValueOnce(new Error('500'))
      .mockResolvedValueOnce({ items: [item('a')], nextCursor: 'c1' })
      .mockResolvedValueOnce({ items: [] });
    const submit = vi.fn((e: React.FormEvent) => e.preventDefault());
    render(<form onSubmit={submit}><AnnouncementHistory /></form>);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'notifRetry' }));
    await user.click(await screen.findByRole('button', { name: 'announcementHistoryMore' }));
    await waitFor(() => expect(api.fetchAnnouncementHistory).toHaveBeenCalledTimes(3));
    expect(submit).not.toHaveBeenCalled();
  });

  it('drops the old cursor while a reload runs', async () => {
    let answer: (p: AnnouncementPage) => void = () => {};
    api.fetchAnnouncementHistory
      .mockResolvedValueOnce({ items: [item('a')], nextCursor: 'c1' })
      .mockReturnValueOnce(new Promise((r) => { answer = r; }));
    render(<AnnouncementHistory />);
    await screen.findByRole('button', { name: 'announcementHistoryMore' });
    act(() => { window.dispatchEvent(new CustomEvent(SITE_CONFIG_UPDATED_EVENT, { detail: {} })); });
    expect(screen.queryByRole('button', { name: 'announcementHistoryMore' })).toBeNull();
    await act(async () => answer({ items: [item('n'), item('a')], nextCursor: 'c2' }));
    expect(await screen.findByText('Titel n')).toBeInTheDocument();
  });

  it('withdraws, publishes again and deletes (after a confirmation), then reloads', async () => {
    api.fetchAnnouncementHistory.mockResolvedValue({ items: [item('a'), item('w', { withdrawn: true })] });
    render(<AnnouncementHistory />);
    const user = userEvent.setup();
    expect(await screen.findByText('announcementWithdrawnBadge')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'announcementActions: Titel a' }));
    await user.click(await screen.findByRole('menuitem', { name: 'announcementWithdraw' }));
    await waitFor(() => expect(api.setAnnouncementPublished).toHaveBeenCalledWith('a', false));
    await user.click(screen.getByRole('button', { name: 'announcementActions: Titel w' }));
    await user.click(await screen.findByRole('menuitem', { name: 'announcementPublish' }));
    await waitFor(() => expect(api.setAnnouncementPublished).toHaveBeenCalledWith('w', true));
    await user.click(screen.getByRole('button', { name: 'announcementActions: Titel a' }));
    await user.click(await screen.findByRole('menuitem', { name: 'announcementDelete' }));
    await waitFor(() => expect(api.deleteAnnouncement).toHaveBeenCalledWith('a'));
    expect(modal.showConfirm).toHaveBeenCalled();
    await waitFor(() => expect(api.fetchAnnouncementHistory.mock.calls.length).toBeGreaterThanOrEqual(4));
  });

  it('sends an explicit clear for an edited English field and omits the untouched translation', async () => {
    const bilingual = item('a');
    bilingual.data = { ...bilingual.data, titleEn: 'Notice', textEn: 'Original' };
    api.fetchAnnouncementHistory.mockResolvedValue({ items: [bilingual] });
    render(<AnnouncementHistory />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'announcementActions: Notice' }));
    await user.click(await screen.findByRole('menuitem', { name: 'announcementEdit' }));
    await user.clear(screen.getByLabelText('systemNoticeTitleEn'));
    await user.click(screen.getByRole('button', { name: 'save' }));
    expect(api.editAnnouncement).toHaveBeenLastCalledWith('a', {
      title: 'Titel a', text: 'Text a', tone: 'warning', linkUrl: '', linkLabel: '', titleEn: '',
    });
  });

  it('offers no edit for a release entry; edits an announcement in place without submitting the form around it', async () => {
    api.fetchAnnouncementHistory.mockResolvedValue({
      items: [item('a'), item('r', { type: 'release', data: { version: 'v26.12.0' } })],
    });
    const submit = vi.fn((e: React.FormEvent) => e.preventDefault());
    render(<form onSubmit={submit}><AnnouncementHistory /></form>);
    const user = userEvent.setup();
    await screen.findByText('Titel a');
    const menus = screen.getAllByRole('button', { name: /^announcementActions: / });
    await user.click(menus[1]);
    expect(screen.queryByRole('menuitem', { name: 'announcementEdit' })).toBeNull();
    await user.keyboard('{Escape}');
    await user.click(menus[0]);
    await user.click(await screen.findByRole('menuitem', { name: 'announcementEdit' }));
    const text = await screen.findByRole('textbox', { name: 'systemNoticeText' });
    await user.clear(text);
    await user.type(text, 'Korrigiert');
    await user.type(screen.getByLabelText('systemNoticeTitleEn'), 'Notice');
    await user.type(screen.getByLabelText('systemNoticeTextEn'), 'Corrected');
    await user.click(screen.getByRole('button', { name: 'save' }));
    await waitFor(() => expect(api.editAnnouncement).toHaveBeenCalledWith('a', expect.objectContaining({ text: 'Korrigiert', title: 'Titel a', titleEn: 'Notice', textEn: 'Corrected', tone: 'warning' })));
    expect(submit).not.toHaveBeenCalled();
  });
});
