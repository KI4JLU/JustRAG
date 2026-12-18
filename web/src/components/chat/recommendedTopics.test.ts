import { describe, expect, it } from 'vitest';
import type { KnowledgeBase, Message } from '../../types';
import { lastAnswerSteps, recommendedTopics } from './recommendedTopics';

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
