import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import axios from 'axios';
import { useGitRepoSources } from './useGitRepoSources';
import type { KnowledgeBase } from '../types';

vi.mock('axios', async (importOriginal) => {
  const actual = await importOriginal<typeof import('axios')>();
  return {
    ...actual,
    default: { ...actual.default, get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() },
  };
});
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }));
vi.mock('../contexts/ToastContext', () => ({ useToast: () => toast }));
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));

const kb = { id: 'kb-1', name: 'K' } as KnowledgeBase;
const POLL_MS = 3000;

/** The list `GET …/git-repos` answers, one source in the given status. */
function listing(status: string) {
  return { data: [{ id: 'g1', status }] };
}

/** The list for a source that was just added and has not synced yet. */
function unsynced() {
  return { data: [{ id: 'g1', status: 'active', lastSyncedAt: null, consecutiveFailures: 0 }] };
}
function synced() {
  return { data: [{ id: 'g1', status: 'active', lastSyncedAt: '2026-12-04T09:00:00Z', consecutiveFailures: 0 }] };
}

/** Lets the pending requests and the state updates they cause settle. */
async function settle() {
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
}

describe('useGitRepoSources file refresh', () => {
  const fetchFiles = vi.fn().mockResolvedValue(undefined);

  beforeEach(() => {
    vi.useFakeTimers();
    fetchFiles.mockClear();
    vi.mocked(axios.get).mockReset();
    vi.mocked(axios.post).mockReset().mockResolvedValue({ data: {} });
  });
  afterEach(() => { vi.useRealTimers(); });

  it('fetches the files after the list reports the sync as finished', async () => {
    vi.mocked(axios.get).mockResolvedValueOnce(listing('syncing'));
    const { result } = renderHook(() => useGitRepoSources({ currentKb: kb, fetchFiles }));
    await act(async () => { await result.current.fetchGitRepoSources(kb.id); });

    // The poll tick asks for the list and the files at once; the list answer
    // ("active") comes back only later, once the worker has written the files.
    let answer!: (v: ReturnType<typeof listing>) => void;
    vi.mocked(axios.get).mockReturnValueOnce(new Promise(r => { answer = r; }));
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    fetchFiles.mockClear();
    vi.mocked(axios.get).mockResolvedValue(listing('active'));
    await act(async () => { answer(listing('active')); });
    await settle();

    expect(result.current.gitRepoSources[0].status).toBe('active');
    expect(fetchFiles).toHaveBeenCalledWith(kb.id);
  });

  it('keeps polling while the source stays "syncing" and stops when it is done', async () => {
    vi.mocked(axios.get)
      .mockResolvedValueOnce(listing('syncing'))
      .mockResolvedValueOnce(listing('syncing'))
      .mockResolvedValue(listing('active'));
    const { result } = renderHook(() => useGitRepoSources({ currentKb: kb, fetchFiles }));
    await act(async () => { await result.current.fetchGitRepoSources(kb.id); });

    for (let i = 0; i < 4; i++) await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    await settle();
    const callsAfterDone = vi.mocked(axios.get).mock.calls.length;
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS * 3); });

    expect(result.current.gitRepoSources[0].status).toBe('active');
    expect(vi.mocked(axios.get).mock.calls.length).toBe(callsAfterDone);
  });

  it('reads "syncing" after a source is added, until its sync has landed', async () => {
    // The worker flips the status to "syncing" only after the request is answered,
    // and a small repository is done within a second: the list says "active" with
    // no sync stamp before, and "active" with a stamp after.
    vi.mocked(axios.post).mockResolvedValue({ data: { id: 'g1', status: 'active', lastSyncedAt: null, consecutiveFailures: 0 } });
    vi.mocked(axios.get).mockResolvedValue(unsynced());
    const { result } = renderHook(() => useGitRepoSources({ currentKb: kb, fetchFiles }));
    await act(async () => {
      await result.current.addGitRepoSource({ repoUrl: 'https://x/r.git', isPrivate: false });
    });
    expect(result.current.gitRepoSources[0].status).toBe('syncing');

    // Still unsynced after a poll: still reads syncing, and the files are polled.
    fetchFiles.mockClear();
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(result.current.gitRepoSources[0].status).toBe('syncing');
    expect(fetchFiles).toHaveBeenCalledWith(kb.id);

    // The sync landed: the stamp is set, the source reads "active" again and the
    // files are fetched once more.
    vi.mocked(axios.get).mockResolvedValue(synced());
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    await settle();
    expect(result.current.gitRepoSources[0].status).toBe('active');
    fetchFiles.mockClear();
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS * 3); });
    expect(fetchFiles).not.toHaveBeenCalled();
  });

  it('stops reading "syncing" when no sync ever shows up', async () => {
    vi.mocked(axios.post).mockResolvedValue({ data: { id: 'g1', status: 'active', lastSyncedAt: null, consecutiveFailures: 0 } });
    vi.mocked(axios.get).mockResolvedValue(unsynced());
    const { result } = renderHook(() => useGitRepoSources({ currentKb: kb, fetchFiles }));
    await act(async () => {
      await result.current.addGitRepoSource({ repoUrl: 'https://x/r.git', isPrivate: false });
    });
    await act(async () => { await vi.advanceTimersByTimeAsync(130_000); });
    expect(result.current.gitRepoSources[0].status).toBe('active');
  });

  it('reads "syncing" after "sync now" until the sync stamp moves', async () => {
    vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'g1', status: 'active', lastSyncedAt: '2026-12-01T10:00:00Z', consecutiveFailures: 0 }] });
    const { result } = renderHook(() => useGitRepoSources({ currentKb: kb, fetchFiles }));
    await act(async () => { await result.current.fetchGitRepoSources(kb.id); });
    await act(async () => { await result.current.syncGitRepoNow('g1'); });
    expect(result.current.gitRepoSources[0].status).toBe('syncing');

    vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'g1', status: 'active', lastSyncedAt: '2026-12-04T09:00:00Z', consecutiveFailures: 0 }] });
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    await settle();
    expect(result.current.gitRepoSources[0].status).toBe('active');
  });

  it('reads "syncing" after a retry of a failed source, and stops when the retry fails again', async () => {
    const failed = (failures: number) => ({ data: [{ id: 'g1', status: 'error', lastSyncedAt: null, consecutiveFailures: failures }] });
    vi.mocked(axios.get).mockResolvedValue(failed(1));
    const { result } = renderHook(() => useGitRepoSources({ currentKb: kb, fetchFiles }));
    await act(async () => { await result.current.fetchGitRepoSources(kb.id); });
    expect(result.current.gitRepoSources[0].status).toBe('error');

    await act(async () => { await result.current.syncGitRepoNow('g1'); });
    // The list still says "error" until the worker starts: it reads "syncing" and is polled.
    expect(result.current.gitRepoSources[0].status).toBe('syncing');
    fetchFiles.mockClear();
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(fetchFiles).toHaveBeenCalledWith(kb.id);

    // The retry failed again: the failure count rose, the source is "error" again.
    vi.mocked(axios.get).mockResolvedValue(failed(2));
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    await settle();
    expect(result.current.gitRepoSources[0].status).toBe('error');
  });

  it('keeps awaiting a slow first import beyond 30 seconds', async () => {
    vi.mocked(axios.post).mockResolvedValue({ data: { id: 'g1', status: 'active', lastSyncedAt: null, consecutiveFailures: 0 } });
    vi.mocked(axios.get).mockResolvedValue(unsynced());
    const { result } = renderHook(() => useGitRepoSources({ currentKb: kb, fetchFiles }));
    await act(async () => { await result.current.addGitRepoSource({ repoUrl: 'https://x/r.git', isPrivate: false }); });
    await act(async () => { await vi.advanceTimersByTimeAsync(45_000); });
    expect(result.current.gitRepoSources[0].status).toBe('syncing');
  });
});
