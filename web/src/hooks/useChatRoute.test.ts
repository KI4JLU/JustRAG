import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import axios from 'axios';
import { useChatRoute } from './useChatRoute';
import type { ChatEntry } from '../types';

vi.mock('axios');
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: string) => key }) }));
vi.mock('../contexts/ToastContext', () => ({ useToast: () => ({ error: vi.fn() }) }));

const row: ChatEntry = { id: 'B', kbId: 'topic', title: 'B', userId: 'user', createdAt: '', updatedAt: '' };

function params(): Parameters<typeof useChatRoute>[0] {
  return {
    kbId: row.kbId, routeChatId: row.id, routeChatEntry: null, activeChatId: 'A', chats: [],
    sending: false, chatLoadFailed: false, selectChat: vi.fn(), newChat: vi.fn(),
    rememberTopic: vi.fn(), navigateTo: vi.fn(),
  };
}

describe('useChatRoute — selection from a known topic', () => {
  it('keeps sending locked until the failed detail URL is replaced', async () => {
    vi.mocked(axios.get).mockRejectedValueOnce({ response: { status: 503 } });
    const p = params();
    const { result } = renderHook(() => useChatRoute(p));
    expect(result.current).toBe(true);
    await waitFor(() => expect(p.navigateTo).toHaveBeenCalledWith({ view: 'my-topics' }, { replace: true }));
    expect(result.current).toBe(true);
    expect(p.selectChat).not.toHaveBeenCalled();
  });

  it.each(['before', 'after'])('restarts an interrupted lookup when the old response arrives %s Back', async (when) => {
    let finish!: () => void;
    vi.mocked(axios.get).mockImplementationOnce(() => new Promise(resolve => {
      finish = () => resolve({ data: { ...row, title: 'old response' } });
    })).mockResolvedValueOnce({ data: row });
    const p = params();
    const { rerender } = renderHook(useChatRoute, { initialProps: p });
    rerender({ ...p, kbId: null, routeChatId: null });
    if (when === 'before') await act(async () => finish());
    expect(p.selectChat).not.toHaveBeenCalled();
    rerender(p);
    await act(async () => { if (when === 'after') finish(); });
    expect(p.selectChat).toHaveBeenCalledTimes(1);
    expect(p.selectChat).toHaveBeenCalledWith(row);
  });

  it('ignores a list row from the previous topic when selecting the route entry', () => {
    const p = params();
    renderHook(() => useChatRoute({ ...p, routeChatEntry: row, chats: [{ ...row, kbId: 'previous-topic' }] }));
    expect(p.selectChat).toHaveBeenCalledWith(row);
  });
});
