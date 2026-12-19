import { useEffect, useMemo, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { RECOMMEND_TOPIC_TOOL } from '../../chatTurns/toolSteps';
import type { KnowledgeBase, Message, TrajectoryEvent } from '../../types';
import { kbRequiresJoin } from '../../utils/kbAccess';

/** The steps of the chat's last answer. */
export function lastAnswerSteps(messages: readonly Message[]): TrajectoryEvent[] | undefined {
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === 'ai') return messages[i].trajectory;
  }
  return undefined;
}

/**
 * The topics a recommend_topic step names that the user can join now
 * (kbRequiresJoin), at most three: one that is joined, unknown or out of
 * reach shows nothing.
 */
export function recommendedTopics(steps: readonly TrajectoryEvent[] | undefined, topics: ReadonlyMap<string, KnowledgeBase>): KnowledgeBase[] {
  return recommendedIds(steps).flatMap(id => {
    const topic = topics.get(id);
    return topic && kbRequiresJoin(topic) ? [topic] : [];
  }).slice(0, 3);
}

/** The topic ids the recommend_topic steps name, each once. */
export function recommendedIds(steps: readonly TrajectoryEvent[] | undefined): string[] {
  return [...new Set(steps?.flatMap(step => (step.decision === 'agent_tool_call' && step.reason === RECOMMEND_TOPIC_TOOL ? step.topics ?? [] : [])))];
}

/**
 * recommendedTopics over the user's topics and, for a recommended one they
 * have not joined (the topic lists carry only memberships), the topic read on
 * its own (`GET /api/kb/{id}`, at most three). A topic that cannot be read
 * shows nothing.
 */
export function useRecommendedTopics(steps: readonly TrajectoryEvent[] | undefined, topics: ReadonlyMap<string, KnowledgeBase>): KnowledgeBase[] {
  const [read, setRead] = useState<ReadonlyMap<string, KnowledgeBase | null>>(new Map());
  const missing = useMemo(() => recommendedIds(steps).filter(id => !topics.has(id)).slice(0, 3), [steps, topics]);
  useEffect(() => {
    const todo = missing.filter(id => !read.has(id));
    if (todo.length === 0) return;
    const controller = new AbortController();
    void Promise.all(todo.map(async id => {
      try {
        const res = await axios.get<KnowledgeBase>(`${API_BASE_URL}/api/kb/${encodeURIComponent(id)}`, { signal: controller.signal });
        return [id, res.data] as const;
      } catch {
        return [id, null] as const;
      }
    })).then(rows => {
      if (!controller.signal.aborted) setRead(prev => new Map([...prev, ...rows]));
    });
    return () => controller.abort();
  }, [missing, read]);
  return useMemo(() => {
    if (missing.length === 0) return recommendedTopics(steps, topics);
    const all = new Map(topics);
    for (const [id, kb] of read) if (kb && !all.has(id)) all.set(id, kb);
    return recommendedTopics(steps, all);
  }, [steps, topics, read, missing]);
}
