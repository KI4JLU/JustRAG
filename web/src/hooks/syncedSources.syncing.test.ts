import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import axios from 'axios';
import { useConfluenceSources } from './useConfluenceSources';
import { useRssFeeds } from './useRssFeeds';
import type { KnowledgeBase } from '../types';

vi.mock('axios', async (importOriginal) => {
  const actual = await importOriginal<typeof import('axios')>();
  return { ...actual, default: { ...actual.default, get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() } };
});
vi.mock('../contexts/ToastContext', () => ({
  useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }),
}));
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));

const kb = { id: 'kb-1', name: 'K' } as KnowledgeBase;
const POLL_MS = 3000;

beforeEach(() => {
  vi.useFakeTimers();
  vi.mocked(axios.get).mockReset();
  vi.mocked(axios.post).mockReset();
});
afterEach(() => { vi.useRealTimers(); });

// A sync is asked for, the list still says "active" (the worker sets "syncing"
// only when it starts, a small source is done within a second): every kind of
// synced source must still read "syncing" until its sync stamp moves.
describe('synced sources read "syncing" until the sync has landed', () => {
  it('Confluence: after "sync now"', async () => {
    const fetchFiles = vi.fn().mockResolvedValue(undefined);
    vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'c1', status: 'active', lastSyncedAt: '2026-12-01T10:00:00Z', consecutiveFailures: 0, pageCount: 3 }] });
    vi.mocked(axios.post).mockResolvedValue({ data: {} });
    const { result } = renderHook(() => useConfluenceSources({ currentKb: kb, fetchFiles }));
    await act(async () => { await result.current.fetchSources(); });
    await act(async () => { await result.current.syncNow('c1'); });
    expect(result.current.confluenceSources[0].status).toBe('syncing');

    fetchFiles.mockClear();
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(fetchFiles).toHaveBeenCalledWith(kb.id);

    vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'c1', status: 'active', lastSyncedAt: '2026-12-04T09:00:00Z', consecutiveFailures: 0, pageCount: 5 }] });
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(result.current.confluenceSources[0].status).toBe('active');
  });

  it('RSS: a feed that was just added counts as polling until it reports a poll time', async () => {
    const fetchFiles = vi.fn().mockResolvedValue(undefined);
    vi.mocked(axios.post).mockResolvedValue({ data: { id: 'f1', status: 'active', lastPolledAt: null } });
    vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'f1', status: 'active', lastPolledAt: null }] });
    const { result } = renderHook(() => useRssFeeds({ currentKb: kb, fetchFiles }));
    await act(async () => { await result.current.addRssFeed('https://x/feed', 'manual', false); });
    expect(result.current.pollingFeedIds.has('f1')).toBe(true);

    fetchFiles.mockClear();
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    expect(fetchFiles).toHaveBeenCalledWith(kb.id);

    vi.mocked(axios.get).mockResolvedValue({ data: [{ id: 'f1', status: 'active', lastPolledAt: '2026-12-04T09:00:00Z' }] });
    await act(async () => { await vi.advanceTimersByTimeAsync(POLL_MS); });
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(result.current.pollingFeedIds.has('f1')).toBe(false);
  });
});
