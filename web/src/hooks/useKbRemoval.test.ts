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
let systemRole = 'user';
vi.mock('../contexts/AuthContext', () => ({
  useAuth: () => ({ user: { id: 'u1', role: systemRole } }),
}));
vi.mock('axios');

const kb = (myRole?: KnowledgeBase['myRole'], visibility: KnowledgeBase['visibility'] = 'private', isPublished = true) =>
  ({ id: 'kb-1', name: 'Handbuch', myRole, visibility, isPublished } as KnowledgeBase);

describe('useKbRemoval', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    systemRole = 'user';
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

  /* Oracle: API.md § leaving — keeping the chats goes through POST /leave
   * (an older server refuses it instead of deleting them) and only where the
   * impact says canKeepChats (a published public topic); everything else
   * deletes them through DELETE /membership. */
  it.each([
    ['private', 'edit', false, false, 0, 'left-hidden'],
    ['private', 'view', false, true, 3, 'left-and-deleted-chats'],
    ['public', 'admin', true, false, 0, 'left'],
    ['public', 'view', true, true, 3, 'left-and-deleted-chats'],
    ['public', 'owner', true, true, 0, 'left'],
    // An older server without canKeepChats: the chats cannot stay.
    ['public', 'view', undefined, false, 3, 'left-and-deleted-chats'],
  ] as const)('leaves a %s topic as %s (keep allowed %s, delete chats %s)', async (visibility, role, canKeepChats, choice, deletedChats, outcome) => {
    vi.mocked(axios.get).mockResolvedValue({ data: { chatCount: 3, canKeepChats } });
    vi.mocked(axios.delete).mockResolvedValue({ data: { deletedChats } });
    vi.mocked(axios.post).mockResolvedValue({ data: { deletedChats } });
    showLeaveTopic.mockResolvedValue(choice);
    const { result } = renderHook(useKbRemoval);

    await act(async () => {
      await expect(result.current.removeKb(kb(role, visibility))).resolves.toBe(outcome);
    });

    expect(axios.get).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/kb-1\/membership\/impact$/));
    expect(showLeaveTopic).toHaveBeenCalledExactlyOnceWith('Handbuch', visibility, 3, canKeepChats === true);
    if (choice || canKeepChats !== true) {
      expect(axios.delete).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/kb-1\/membership$/));
      expect(axios.post).not.toHaveBeenCalled();
    } else {
      expect(axios.post).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/\/kb-1\/leave$/), { deleteChats: false });
      expect(axios.delete).not.toHaveBeenCalled();
    }
    expect(showConfirm).not.toHaveBeenCalled();
  });

  // Oracle: kbaccess.EffectiveRole without the membership row — a staged
  // topic stays in sight for a system admin, a private one for a superadmin.
  it.each([
    ['user', 'public', false, 'left-hidden'],
    ['admin', 'public', false, 'left'],
    ['admin', 'private', true, 'left-hidden'],
    ['superadmin', 'private', true, 'left'],
  ] as const)('a %s leaving a %s topic (published %s) without chats: %s', async (role, visibility, isPublished, outcome) => {
    systemRole = role;
    vi.mocked(axios.get).mockResolvedValue({ data: { chatCount: 0, canKeepChats: false } });
    vi.mocked(axios.delete).mockResolvedValue({ data: { deletedChats: 0 } });
    showLeaveTopic.mockResolvedValue(false);
    const { result } = renderHook(useKbRemoval);
    await act(async () => {
      await expect(result.current.removeKb(kb('view', visibility, isPublished))).resolves.toBe(outcome);
    });
  });

  it('offers the dialog without a chat count and makes no write on cancel', async () => {
    vi.mocked(axios.get).mockResolvedValue({ data: { chatCount: 0 } });
    showLeaveTopic.mockResolvedValue(null);
    const { result } = renderHook(useKbRemoval);

    await act(async () => {
      await expect(result.current.removeKb(kb('view', 'public'))).resolves.toBe('cancelled');
    });
    expect(showLeaveTopic).toHaveBeenCalledWith('Handbuch', 'public', 0, false);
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
    expect(axios.post).not.toHaveBeenCalled();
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
