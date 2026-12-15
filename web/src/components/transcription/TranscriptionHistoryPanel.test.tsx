import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, render, renderHook, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TranscriptionHistoryPanel } from './TranscriptionHistoryPanel';
import {
  groupByAge,
  refreshTranscriptionHistory,
  resetTranscriptionHistory,
  transcriptionHistoryApi,
  useTranscriptionHistorySource,
} from './transcriptionHistory';
import { finishedTranscripts, type TranscriptEntry } from './transcripts';
import type { Job, TranscriptionApi } from './types';

const themeMock = { t: (k: string): string => k, language: 'en' as const };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));
const toastMock = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toastMock }));
const onOpenTranscriptionResult = vi.fn();
const onViewTranscription = vi.fn();
vi.mock('../../contexts/AppNavContext', () => ({
  useAppNav: () => ({ onOpenTranscriptionResult, onViewTranscription }),
}));
const showConfirm = vi.fn(async () => true);
const showPrompt = vi.fn(async (): Promise<string | null> => null);
vi.mock('../../contexts/ModalContext', () => ({ useModalContext: () => ({ showConfirm, showPrompt }) }));
vi.mock('../../hooks/useFoldedSections', () => ({
  useFoldedSections: () => ({ isOpen: () => true, setOpen: () => {}, foldOthers: () => {} }),
}));

/*
 * The sidebar's „Verlauf" on the transcription pages. ORACLE: ki-chat's transcript page (the user's
 * screenshots): the days („Heute", „Gestern", a date), a row per finished transcript — a group of files
 * under its name („Transcript 1"), a single file without a group by its name without the extension —, the
 * open one marked, a click opens it.
 */

let activeId: string | null = null;

const NOW = '2026-12-07T12:00:00Z';

function job(
  id: string,
  filename: string,
  updatedAt: string,
  status: Job['status'] = 'completed',
  group?: { id: string; name: string; order: number },
): Job {
  return {
    id, filename, groupId: group?.id ?? null, groupName: group?.name ?? null, groupOrder: group?.order ?? 0, size: 1000, mimeType: 'audio/mpeg', duration: 60, status, progress: null, error: null,
    createdAt: updatedAt, updatedAt, expiresAt: null,
  };
}

function apiWith(jobs: Job[], deleteTranscript = vi.fn(async () => {})): TranscriptionApi {
  // A transcript's name, pin and read state change on every file of it, as the fake server does.
  const updateTranscript = vi.fn(async (id: string, patch: { name?: string; pinned?: boolean; unread?: boolean }) => {
    jobs = jobs.map((one) => ((one.groupId ?? one.id) !== id ? one : {
      ...one,
      ...(patch.name !== undefined ? { groupName: patch.name } : {}),
      ...(patch.pinned !== undefined ? { pinned: patch.pinned } : {}),
      ...(patch.unread !== undefined ? { unread: patch.unread } : {}),
    }));
  });
  return { listJobs: vi.fn(async () => jobs), deleteTranscript, updateTranscript } as unknown as TranscriptionApi;
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true, now: new Date(NOW) });
  vi.clearAllMocks();
  resetTranscriptionHistory();
  activeId = null;
});

afterEach(() => {
  vi.useRealTimers();
});

describe('transcription list helpers', () => {
  it('names a file without a group by its name without the extension, and keeps a name that is only an extension', () => {
    const names = finishedTranscripts([
      job('a', 'huckfinn_01_twain_32kb.mp3', NOW),
      job('b', 'Sitzung.2026.final.wav', NOW),
      job('c', '.mp3', NOW),
      job('d', 'ohne-endung', NOW),
    ]).map((one) => one.name);
    expect(names.sort()).toEqual(['.mp3', 'Sitzung.2026.final', 'huckfinn_01_twain_32kb', 'ohne-endung']);
  });

  it('lists a group once, under its name, once every file of it is finished; newest first', () => {
    const one = { id: 'g1', name: 'Transkript 1', order: 0 };
    const list = finishedTranscripts([
      job('a', 'a.mp3', '2026-12-01T10:00:00Z'),
      job('b1', 'b1.mp3', '2026-12-04T10:00:00Z', 'completed', one),
      job('b2', 'b2.mp3', '2026-12-05T10:00:00Z', 'completed', { ...one, order: 1 }),
      job('c', 'c.mp3', '2026-12-06T10:00:00Z', 'transcribing'),
      job('d1', 'd1.mp3', '2026-12-06T10:00:00Z', 'completed', { id: 'g2', name: 'Transkript 2', order: 0 }),
      job('d2', 'd2.mp3', '2026-12-06T10:00:00Z', 'transcribing', { id: 'g2', name: 'Transkript 2', order: 1 }),
    ]);
    // The group of b1 and b2 by its last file's time; g2 waits for d2; c is not finished.
    expect(list.map((entry) => [entry.id, entry.name])).toEqual([
      ['g1', 'Transkript 1'],
      ['a', 'a'],
    ]);
  });
});

describe('groupByAge', () => {
  const now = new Date('2026-12-07T12:00:00');
  const at = (days: number) => {
    const date = new Date(now);
    date.setDate(date.getDate() - days);
    return date.toISOString();
  };
  const entry = (id: string, updatedAt: string): TranscriptEntry => ({ id, name: id, updatedAt, pinned: false, unread: false });

  it('splits by calendar day into today, the last 7 days, the last 30 days and older, leaving empty ranges out', () => {
    const entries = [
      entry('t', now.toISOString()),
      entry('y', at(1)),
      entry('w7', at(7)),
      entry('m8', at(8)),
      entry('m30', at(30)),
      entry('o31', at(31)),
    ];
    const groups = groupByAge(entries, now);
    expect(groups.map((group) => [group.range, group.transcripts.map((one) => one.id)])).toEqual([
      ['today', ['t']],
      ['week', ['y', 'w7']],
      ['month', ['m8', 'm30']],
      ['older', ['o31']],
    ]);
    expect(groupByAge([entry('t', now.toISOString())], now).map((group) => group.range)).toEqual(['today']);
    expect(groupByAge([], now)).toEqual([]);
  });

  it('counts a late-evening transcript as today and the day before midnight as one day ago', () => {
    const late = new Date('2026-12-07T23:59:00');
    const early = new Date('2026-12-06T00:01:00');
    expect(groupByAge([entry('a', late.toISOString())], now)[0].range).toBe('today');
    expect(groupByAge([entry('b', early.toISOString())], now)[0].range).toBe('week');
  });
});

describe('TranscriptionHistoryPanel', () => {
  async function renderPanel(jobs: Job[], deleteTranscript?: ReturnType<typeof vi.fn>) {
    const api = apiWith(jobs, deleteTranscript as never);
    const view = render(<TranscriptionHistoryPanel nav={<nav aria-label="primary">nav</nav>} activeId={activeId} />);
    await act(async () => { await refreshTranscriptionHistory(api); });
    return { api, ...view };
  }

  it('groups the finished transcriptions by age, newest first, under the navigation', async () => {
    await renderPanel([
      job('today', 'Heute_Sitzung.mp3', '2026-12-07T08:00:00Z'),
      job('week', 'Wochen_Sitzung.mp3', '2026-12-03T08:00:00Z'),
      job('month', 'Monats_Sitzung.mp3', '2026-11-20T09:00:00Z'),
      job('old', 'Altes_Gespraech.mp3', '2026-09-01T09:00:00Z'),
    ]);
    expect(screen.getByRole('navigation', { name: 'primary' })).toBeInTheDocument();
    const text = document.body.textContent ?? '';
    const order = [
      'transcriptionHistoryToday', 'Heute_Sitzung',
      'transcriptionHistoryWeek', 'Wochen_Sitzung',
      'transcriptionHistoryMonth', 'Monats_Sitzung',
      'transcriptionHistoryOlder', 'Altes_Gespraech',
    ].map((part) => text.indexOf(part));
    expect(order.every((position) => position > -1)).toBe(true);
    expect([...order].sort((a, b) => a - b)).toEqual(order);
  });

  it('shows no unfinished job', async () => {
    await renderPanel([job('a', 'fertig.mp3', NOW), job('b', 'laeuft.mp3', NOW, 'transcribing')]);
    expect(screen.getByText('fertig')).toBeInTheDocument();
    expect(screen.queryByText('laeuft')).toBeNull();
  });

  it('opens a group of files as one transcript, under its name', async () => {
    const group = { id: 'g1', name: 'Transkript 1', order: 0 };
    await renderPanel([job('j1', 'Teil_1.mp3', NOW, 'completed', group), job('j2', 'Teil_2.mp3', NOW, 'completed', { ...group, order: 1 })]);
    expect(screen.queryByText('Teil_1')).toBeNull();
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByText('Transkript 1'));
    expect(onOpenTranscriptionResult).toHaveBeenCalledWith('g1');
  });

  it('opens the result of a clicked transcription', async () => {
    await renderPanel([job('j1', 'Interview_Beck.m4a', NOW)]);
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByText('Interview_Beck'));
    expect(onOpenTranscriptionResult).toHaveBeenCalledWith('j1');
  });

  it('marks the transcription whose result is open', async () => {
    activeId = 'j2';
    await renderPanel([job('j1', 'Eins.mp3', NOW), job('j2', 'Zwei.mp3', NOW)]);
    const open = screen.getByText('Zwei').closest('[aria-current]');
    expect(open).not.toBeNull();
    expect(screen.getByText('Eins').closest('[aria-current]')).toBeNull();
    // Exactly a chat row of „Mein Wissen": the chat icon in front, the „Transkription" icon at the end,
    // and the open one in the primary tint.
    expect(document.querySelectorAll('[data-slot=sidebar-card-icon] .lucide-message-square')).toHaveLength(2);
    expect(document.querySelectorAll('[data-slot=sidebar-card] .lucide-audio-lines')).toHaveLength(2);
    const row = screen.getByText('Zwei').closest('[data-slot=sidebar-card]');
    expect(row).not.toHaveClass('bg-hover-raised');
  });


  it('says so when there is no finished transcription yet', async () => {
    await renderPanel([]);
    expect(screen.getByText('transcriptionHistoryEmpty')).toBeInTheDocument();
  });

  it('starts a new transcription from its action', async () => {
    await renderPanel([]);
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByRole('button', { name: /transcriptionNew/ }));
    expect(onViewTranscription).toHaveBeenCalled();
  });

  /** Opens a row's menu and picks an entry of it. */
  async function pick(rowText: string, item: string) {
    const row = screen.getByText(rowText).closest('li') ?? document.body;
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await user.click(within(row as HTMLElement).getByRole('button', { name: /transcriptionHistoryActions/ }));
    await user.click(await screen.findByRole('menuitem', { name: item }));
  }

  // ORACLE: the Atlas proposal's menu of a transcription in „Verlauf": Anpinnen, Als ungelesen markieren,
  // Transkription umbenennen, a line, Löschen (in red).
  it('offers pin, read state and rename before delete, as a chat row does', async () => {
    await renderPanel([job('j1', 'Interview_Beck.m4a', NOW)]);
    const row = screen.getByText('Interview_Beck').closest('li') ?? document.body;
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(
      within(row as HTMLElement).getByRole('button', { name: /transcriptionHistoryActions/ }),
    );
    const items = await screen.findAllByRole('menuitem');
    expect(items.map((item) => item.textContent)).toEqual(['pinChat', 'markChatUnread', 'transcriptionRename', 'transcriptionDelete']);
  });

  it('pins a transcription into „Angepinnt" on top, and unpins it again', async () => {
    const { api } = await renderPanel([job('a', 'Erste.mp3', NOW), job('b', 'Zweite.mp3', '2026-12-01T10:00:00Z')]);
    await pick('Zweite', 'pinChat');
    expect(api.updateTranscript).toHaveBeenCalledWith('b', { pinned: true });
    const pinnedGroup = (await screen.findByText('pinnedChats')).closest('li') as HTMLElement;
    expect(within(pinnedGroup).getByText('Zweite')).toBeInTheDocument();
    await pick('Zweite', 'unpinChat');
    await waitFor(() => expect(screen.queryByText('pinnedChats')).toBeNull());
  });

  it('marks a transcription unread with the dot, and read again when it is opened', async () => {
    const { api } = await renderPanel([job('a', 'Erste.mp3', NOW)]);
    await pick('Erste', 'markChatUnread');
    expect(api.updateTranscript).toHaveBeenCalledWith('a', { unread: true });
    // The DS row describes its controls with the state (the dot itself is decorative).
    await waitFor(() => expect(screen.getByRole('button', { name: 'Erste' })).toHaveAccessibleDescription(/transcriptionUnread/));
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByText('Erste'));
    expect(onOpenTranscriptionResult).toHaveBeenCalledWith('a');
    await waitFor(() => expect(api.updateTranscript).toHaveBeenLastCalledWith('a', { unread: false }));
  });

  it('renames a transcription with the name asked for, and keeps it when the prompt is left', async () => {
    const { api } = await renderPanel([job('a', 'Erste.mp3', NOW)]);
    showPrompt.mockResolvedValueOnce('  Sitzung Fachbereich  ');
    await pick('Erste', 'transcriptionRename');
    expect(showPrompt).toHaveBeenCalledWith('transcriptionRenamePrompt', 'Erste', 'transcriptionRename');
    await waitFor(() => expect(api.updateTranscript).toHaveBeenCalledWith('a', { name: 'Sitzung Fachbereich' }));
    expect(await screen.findByText('Sitzung Fachbereich')).toBeInTheDocument();
    showPrompt.mockResolvedValueOnce(null);
    await pick('Sitzung Fachbereich', 'transcriptionRename');
    expect(api.updateTranscript).toHaveBeenCalledTimes(1);
  });

  it('says so when the server refuses the change', async () => {
    const { api } = await renderPanel([job('a', 'Erste.mp3', NOW)]);
    (api.updateTranscript as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error('down'));
    await pick('Erste', 'pinChat');
    await waitFor(() => expect(toastMock.error).toHaveBeenCalledWith('transcriptionPinError'));
  });

  it('deletes a transcription after asking, and drops it from the list', async () => {
    const deleteTranscript = vi.fn(async () => {});
    const { api } = await renderPanel([job('j1', 'Interview_Beck.m4a', NOW)], deleteTranscript);
    (api.listJobs as ReturnType<typeof vi.fn>).mockResolvedValue([]);
    const row = screen.getByText('Interview_Beck').closest('li') ?? document.body;
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(
      within(row as HTMLElement).getByRole('button', { name: /transcriptionHistoryActions/ }),
    );
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(
      await screen.findByRole('menuitem', { name: 'transcriptionDelete' }),
    );
    await waitFor(() => expect(deleteTranscript).toHaveBeenCalledWith('j1'));
    expect(showConfirm).toHaveBeenCalled();
    await waitFor(() => expect(screen.queryByText('Interview_Beck')).toBeNull());
  });

  it('keeps the transcription when the user does not confirm', async () => {
    showConfirm.mockResolvedValueOnce(false);
    const deleteTranscript = vi.fn(async () => {});
    await renderPanel([job('j1', 'Interview_Beck.m4a', NOW)], deleteTranscript);
    const row = screen.getByText('Interview_Beck').closest('li') ?? document.body;
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(
      within(row as HTMLElement).getByRole('button', { name: /transcriptionHistoryActions/ }),
    );
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(
      await screen.findByRole('menuitem', { name: 'transcriptionDelete' }),
    );
    await waitFor(() => expect(showConfirm).toHaveBeenCalled());
    expect(deleteTranscript).not.toHaveBeenCalled();
    expect(screen.getByText('Interview_Beck')).toBeInTheDocument();
  });

  it('returns to the upload page when the open transcription is deleted', async () => {
    activeId = 'j1';
    await renderPanel([job('j1', 'Interview_Beck.m4a', NOW)]);
    const row = screen.getByText('Interview_Beck').closest('li') ?? document.body;
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(
      within(row as HTMLElement).getByRole('button', { name: /transcriptionHistoryActions/ }),
    );
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(
      await screen.findByRole('menuitem', { name: 'transcriptionDelete' }),
    );
    await waitFor(() => expect(onViewTranscription).toHaveBeenCalled());
  });

  it('says it could not load, keeps the list it has and reads again on retry', async () => {
    const jobs = [job('j1', 'Interview_Beck.m4a', NOW)];
    await renderPanel(jobs);
    const failing = { listJobs: vi.fn(async () => { throw new Error('offline'); }) } as unknown as TranscriptionApi;
    await act(async () => { await refreshTranscriptionHistory(failing); });
    expect(screen.getByText('historyLoadError')).toBeInTheDocument();
    expect(screen.getByText('Interview_Beck')).toBeInTheDocument();
    const again = apiWith(jobs);
    (failing.listJobs as ReturnType<typeof vi.fn>).mockResolvedValue(jobs);
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByRole('button', { name: 'historyRetry' }));
    await waitFor(() => expect(screen.queryByText('historyLoadError')).toBeNull());
    expect(again).toBeDefined();
  });
});

describe('the list follows the page\'s own api', () => {
  it('reads the jobs of a page that brings its own server (a story, a test), and not again for the same one', async () => {
    const api = apiWith([job('a', 'Interview.mp3', NOW)]);
    const { rerender } = renderHook(({ source }) => useTranscriptionHistorySource(source), { initialProps: { source: api } });
    await waitFor(() => expect(api.listJobs).toHaveBeenCalledTimes(1));
    expect(transcriptionHistoryApi()).toBe(api);
    rerender({ source: api });
    expect(api.listJobs).toHaveBeenCalledTimes(1);
  });
});
