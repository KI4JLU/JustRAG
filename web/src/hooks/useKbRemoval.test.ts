import { describe, it, expect, vi, beforeEach } from 'vitest';
import { renderHook, act, waitFor } from '@testing-library/react';
import axios from 'axios';
import { useKbRemoval } from './useKbRemoval';
import type { KnowledgeBase } from '../types';

const showConfirm = vi.fn();
const showLeaveTopic = vi.fn();
vi.mock('../contexts/ModalContext', () => ({
  useModalContext: () => ({ showConfirm, showLeaveTopic }),
}));
vi.mock('../contexts/ThemeContext', () => ({
  useTheme: () => ({ t: (key: string) => key }),
}));
vi.mock('axios');

const kb = (myRole?: KnowledgeBase['myRole'], visibility: KnowledgeBase['visibility'] = 'private') =>
  ({ id: 'kb-1', name: 'Handbuch', myRole, visibility } as KnowledgeBase);

describe('useKbRemoval', () => {
  beforeEach(() => {
    vi.resetAllMocks();
  });

  it('confirms and deletes an owned private topic', async () => {
    vi.mocked(axios.delete).mockResolvedValue({ status: 204 });
    showConfirm.mockResolvedValue(true);
    const { result } = renderHook(useKbRemoval);
    await act(async () => {
      await expect(result.current.removeKb(kb('owner'))).resolves.toBe('deleted');
    });
    expect(axios.delete).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/api\/kb\/kb-1$/));
    expect(axios.get).not.toHaveBeenCalled();
  });

  it.each([
    ['private', 'edit', false, 0, 'left'],
    ['private', 'view', true, 3, 'left-and-deleted-chats'],
    ['public', 'admin', false, 0, 'left'],
    ['public', 'view', true, 3, 'left-and-deleted-chats'],
    ['public', 'owner', true, 0, 'left'],
  ] as const)('leaves a %s topic as %s (delete chats %s)', async (visibility, role, deleteChats, deletedChats, outcome) => {
    vi.mocked(axios.get).mockResolvedValue({ data: { chatCount: 3 } });
    vi.mocked(axios.delete).mockResolvedValue({ data: { deletedChats } });
    showLeaveTopic.mockResolvedValue(deleteChats);
    const { result } = renderHook(useKbRemoval);

    await act(async () => {
      await expect(result.current.removeKb(kb(role, visibility))).resolves.toBe(outcome);
    });

    expect(axios.get).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/kb-1\/membership\/impact$/));
    expect(showLeaveTopic).toHaveBeenCalledExactlyOnceWith('Handbuch', visibility, 3);
    expect(axios.delete).toHaveBeenCalledExactlyOnceWith(
      expect.stringMatching(/\/kb-1\/membership$/), { params: { deleteChats } },
    );
    expect(showConfirm).not.toHaveBeenCalled();
  });

  it('offers the dialog without a chat count and makes no write on cancel', async () => {
    vi.mocked(axios.get).mockResolvedValue({ data: { chatCount: 0 } });
    showLeaveTopic.mockResolvedValue(null);
    const { result } = renderHook(useKbRemoval);

    await act(async () => {
      await expect(result.current.removeKb(kb('view', 'public'))).resolves.toBe('cancelled');
    });
    expect(showLeaveTopic).toHaveBeenCalledWith('Handbuch', 'public', 0);
    expect(axios.delete).not.toHaveBeenCalled();
  });

  it('surfaces a missing membership without sending another request', async () => {
    const error = { response: { status: 404 } };
    vi.mocked(axios.get).mockRejectedValue(error);
    const { result } = renderHook(useKbRemoval);

    await act(async () => {
      await expect(result.current.removeKb(kb())).rejects.toBe(error);
    });
    expect(axios.delete).not.toHaveBeenCalled();
    expect(showLeaveTopic).not.toHaveBeenCalled();
    expect(result.current.removing).toBe(false);
  });

  it('keeps the guard active through confirmation and the request', async () => {
    vi.mocked(axios.get).mockResolvedValue({ data: { chatCount: 3 } });
    let answer!: (value: boolean | null) => void;
    showLeaveTopic.mockImplementation(() => new Promise(resolve => { answer = resolve; }));
    const { result } = renderHook(useKbRemoval);
    let first!: ReturnType<typeof result.current.removeKb>;
    act(() => { first = result.current.removeKb(kb('view')); });

    await waitFor(() => expect(showLeaveTopic).toHaveBeenCalledOnce());
    expect(result.current.removing).toBe(true);
    await expect(result.current.removeKb(kb('view'))).resolves.toBe('cancelled');
    await act(async () => {
      answer(null);
      await expect(first).resolves.toBe('cancelled');
    });
    expect(axios.get).toHaveBeenCalledOnce();
    expect(result.current.removing).toBe(false);
  });
});
