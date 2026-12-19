import { act, renderHook } from '@testing-library/react';
import axios from 'axios';
import { describe, expect, it, vi } from 'vitest';
import type { ChatEntry, ChatTopic } from '../types';
import { useAgentChatTopics, withTopic } from './useAgentChatTopics';

vi.mock('../contexts/ToastContext', () => ({ useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }) }));
vi.mock('../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k }) }));

// Oracle: an answer to one topic change sets only that topic's row, so answers
// to two quick changes arriving in either order end in the same list.
describe('withTopic', () => {
  const a: ChatTopic = { kbId: 'a', addedBy: 'user' };
  const b: ChatTopic = { kbId: 'b', addedBy: 'user' };
  const stopped = (t: ChatTopic): ChatTopic => ({ ...t, stopped: true });

  it('ends the same whichever answer comes first', () => {
    const answerA = [stopped(a), b];
    const answerB = [a, stopped(b)];
    const first = withTopic(withTopic([a, b], 'b', answerB), 'a', answerA);
    const second = withTopic(withTopic([a, b], 'a', answerA), 'b', answerB);
    expect(first).toEqual([stopped(a), stopped(b)]);
    expect(second).toEqual(first);
  });

  it('adds a new topic and removes one the answer lacks', () => {
    expect(withTopic([a], 'b', [a, b])).toEqual([a, b]);
    expect(withTopic([a, b], 'b', [a])).toEqual([a]);
  });
});

// Oracle: two stops whose answers both arrive before React renders the first
// update end with both topics stopped; a list read that began while a change
// was open is not applied.
describe('useAgentChatTopics', () => {
  it('keeps both of two quick changes', async () => {
    const a: ChatTopic = { kbId: 'a', addedBy: 'user' };
    const b: ChatTopic = { kbId: 'b', addedBy: 'user' };
    const answers: Array<(v: unknown) => void> = [];
    vi.spyOn(axios, 'delete').mockImplementation(() => new Promise(resolve => { answers.push(resolve); }));
    const onEntry = vi.fn();
    const entry = { id: 'c1', topics: [a, b] } as ChatEntry;
    const { result } = renderHook(() => useAgentChatTopics(entry, onEntry));
    const fresh = result.current.readStarted();
    let stops: Promise<boolean>[] = [];
    act(() => { stops = [result.current.stop('a'), result.current.stop('b')]; });
    expect(fresh()).toBe(false);
    await act(async () => {
      answers[1]({ data: { topics: [a, { ...b, stopped: true }] } });
      answers[0]({ data: { topics: [{ ...a, stopped: true }, b] } });
      await Promise.all(stops);
    });
    expect(onEntry.mock.lastCall?.[0].topics).toEqual([{ ...a, stopped: true }, { ...b, stopped: true }]);
    vi.restoreAllMocks();
  });
});
