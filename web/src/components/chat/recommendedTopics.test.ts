import { afterEach, describe, expect, it, vi } from 'vitest';
import { renderHook, waitFor } from '@testing-library/react';
import axios from 'axios';
import type { KnowledgeBase, Message, TrajectoryEvent } from '../../types';
import { lastAnswerSteps, recommendedTopics, useRecommendedTopics } from './recommendedTopics';

const topic = (id: string, joined: boolean) =>
  ({ id, name: id, visibility: 'public', isPublished: true, isGlobal: true, ...(joined && { myRole: 'view' }) }) as KnowledgeBase;

// Oracle: which topics the last answer recommends and the user has not joined.
describe('recommendedTopics', () => {
  const topics = new Map([['a', topic('a', false)], ['b', topic('b', true)], ['c', topic('c', false)]]);
  const step = (ids: string[]) => ({ stage: 'decision', decision: 'agent_tool_call', reason: 'recommend_topic', topics: ids });

  it('keeps the unjoined topics it knows, once each', () => {
    expect(recommendedTopics([step(['a', 'b', 'x']), step(['a', 'c'])], topics).map(t => t.id)).toEqual(['a', 'c']);
  });

  it('reads only the last answer', () => {
    const messages = [
      { id: '1', role: 'ai', content: '', trajectory: [step(['a'])] },
      { id: '2', role: 'user', content: '' },
      { id: '3', role: 'ai', content: '', trajectory: [step(['c'])] },
    ] as Message[];
    expect(recommendedTopics(lastAnswerSteps(messages), topics).map(t => t.id)).toEqual(['c']);
  });
});

// Oracle: the topic lists carry only memberships, so a recommended topic the
// user has not joined is read on its own; one that cannot be read shows nothing.
describe('useRecommendedTopics', () => {
  afterEach(() => vi.restoreAllMocks());
  const step = (ids: string[]) => ({ stage: 'decision', decision: 'agent_tool_call', reason: 'recommend_topic', topics: ids }) as TrajectoryEvent;

  it('reads an unjoined recommended topic that is not in the lists', async () => {
    const get = vi.spyOn(axios, 'get').mockImplementation(async (url: string) => {
      if (url.endsWith('/api/kb/pub')) return { data: topic('pub', false) };
      throw new Error('not found');
    });
    const steps = [step(['pub', 'gone'])];
    const empty = new Map<string, KnowledgeBase>();
    const { result } = renderHook(() => useRecommendedTopics(steps, empty));
    await waitFor(() => expect(result.current.map(t => t.id)).toEqual(['pub']));
    expect(get).toHaveBeenCalledTimes(2);
  });
});
