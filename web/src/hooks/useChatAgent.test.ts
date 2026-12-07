import { act, renderHook, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import axios from 'axios';
import { useChatAgent } from './useChatAgent';

vi.mock('axios');
it('recovers from a temporary failure and reloads empty discovery after settings change', async () => {
  const agent = { id: 'atlas', name: 'Updated', description: '' };
  vi.mocked(axios.get).mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce({ data: [] }).mockResolvedValueOnce({ data: [agent] });
  const { result } = renderHook(useChatAgent);
  await waitFor(() => expect(result.current.failed).toBe(true));
  expect(result.current.agent).toBeUndefined();
  act(result.current.retry);
  await waitFor(() => expect(result.current.agent).toBeNull());
  expect(result.current.failed).toBe(false);
  act(() => { window.dispatchEvent(new Event('justrag:agents-changed')); });
  await waitFor(() => expect(result.current.agent).toEqual(agent));
});
