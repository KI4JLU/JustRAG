import { describe, it, expect, vi, beforeEach } from 'vitest';
import { renderHook, act, waitFor } from '@testing-library/react';
import axios from 'axios';
import { useWebSources } from './useWebSources';
import type { FileEntry, KnowledgeBase, WebSource } from '../types';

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
const source = (over: Partial<WebSource> = {}): WebSource => ({
  id: 'web-1', kbId: 'kb-1', kind: 'page', url: 'https://example.org/a', syncSchedule: 'manual', status: 'active',
  lastSyncedAt: null, nextSyncAt: null, createdAt: '2026-12-01T00:00:00Z', pageCount: 1, ...over,
});
const page = (webSourceId: string) => ({ id: `p-${webSourceId}`, name: 'A.md', webSourceId }) as FileEntry;

beforeEach(() => {
  vi.mocked(axios.get).mockReset().mockResolvedValue({ data: [source()] });
  vi.mocked(axios.post).mockReset().mockResolvedValue({ data: {} });
  vi.mocked(axios.patch).mockReset();
  vi.mocked(axios.delete).mockReset().mockResolvedValue({ data: {} });
  for (const fn of Object.values(toast)) fn.mockReset();
});

describe('useWebSources', () => {
  // Oracle: a page added elsewhere (web search, crawl) names its source, so
  // the list follows the topic's files without a refresh of its own.
  it('reads the list again when a new source shows up among the files', async () => {
    const fetchFiles = vi.fn(async () => undefined);
    const { result, rerender } = renderHook(({ files }) => useWebSources({ currentKb: kb, files, fetchFiles }), {
      initialProps: { files: [page('web-1')] },
    });
    await waitFor(() => expect(result.current.webSources).toHaveLength(1));
    expect(axios.get).toHaveBeenCalledTimes(1);
    rerender({ files: [page('web-1')] });
    expect(axios.get).toHaveBeenCalledTimes(1);
    vi.mocked(axios.get).mockResolvedValue({ data: [source(), source({ id: 'web-2' })] });
    rerender({ files: [page('web-1'), page('web-2')] });
    await waitFor(() => expect(result.current.webSources).toHaveLength(2));
  });

  it('syncs, schedules and removes through the topic routes', async () => {
    const fetchFiles = vi.fn(async () => undefined);
    vi.mocked(axios.patch).mockResolvedValue({ data: source({ syncSchedule: 'daily' }) });
    const { result } = renderHook(() => useWebSources({ currentKb: kb, files: [page('web-1')], fetchFiles }));
    await waitFor(() => expect(result.current.webSources).toHaveLength(1));
    await act(() => result.current.syncWebSourceNow('web-1'));
    expect(axios.post).toHaveBeenCalledWith(expect.stringMatching(/\/api\/kb\/kb-1\/web-sources\/web-1\/sync$/));
    expect(result.current.syncingWebSourceIds.has('web-1')).toBe(true);
    await act(() => result.current.updateWebSource('web-1', { syncSchedule: 'daily' }));
    expect(axios.patch).toHaveBeenCalledWith(expect.stringMatching(/\/web-sources\/web-1$/), { syncSchedule: 'daily' });
    expect(result.current.webSources[0].syncSchedule).toBe('daily');
    await act(() => result.current.deleteWebSources(['web-1']));
    expect(axios.delete).toHaveBeenCalledWith(expect.stringMatching(/\/web-sources\/web-1$/));
    expect(fetchFiles).toHaveBeenCalledWith('kb-1');
  });

  describe('following syncs', () => {
    beforeEach(() => { vi.useFakeTimers({ shouldAdvanceTime: true }); return () => { vi.useRealTimers(); }; });
    const serve = (over: Partial<WebSource>) => vi.mocked(axios.get).mockResolvedValue({ data: [source(over)] });
    const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
    const setup = (files: FileEntry[] = [page('web-1')]) => {
      const fetchFiles = vi.fn(async () => undefined);
      return { fetchFiles, ...renderHook(() => useWebSources({ currentKb: kb, files, fetchFiles })) };
    };

    // Oracle: the old failure is not the retry's: the source counts as
    // syncing until the new run was seen and ended, or succeeded.
    it('keeps a retry waiting while the source still shows the failure before it', async () => {
      serve({ status: 'error' });
      const { result } = setup();
      await waitFor(() => expect(result.current.webSources).toHaveLength(1));
      await act(() => result.current.syncWebSourceNow('web-1'));
      await tick(3100);
      expect(result.current.syncingWebSourceIds.has('web-1')).toBe(true);
      serve({ status: 'syncing' });
      await tick(3100);
      serve({ status: 'error' });
      await tick(3100);
      expect(result.current.syncingWebSourceIds.has('web-1')).toBe(false);
    });

    it('follows a sync started elsewhere until it ends', async () => {
      serve({ status: 'syncing' });
      const { result, fetchFiles } = setup();
      await waitFor(() => expect(result.current.webSources[0]?.status).toBe('syncing'));
      serve({ status: 'active', lastSyncedAt: '2026-12-17T00:00:00Z' });
      await tick(10_100);
      expect(result.current.webSources[0].status).toBe('active');
      expect(fetchFiles).toHaveBeenCalledTimes(1);
      await tick(30_000);
      expect(fetchFiles).toHaveBeenCalledTimes(1);
    });

    it('re-reads the files while a page\'s new copy has not taken over, but not forever', async () => {
      const { result, fetchFiles } = setup([page('web-1'), { ...page('web-1'), id: 'new' }]);
      await waitFor(() => expect(result.current.webSources).toHaveLength(1));
      await tick(10_100);
      expect(fetchFiles).toHaveBeenCalledTimes(1);
      await tick(1_000_000);
      expect(fetchFiles).toHaveBeenCalledTimes(60);
    });
  });
});
