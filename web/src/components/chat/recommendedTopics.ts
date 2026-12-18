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
  const ids = new Set(steps?.flatMap(step => (step.decision === 'agent_tool_call' && step.reason === RECOMMEND_TOPIC_TOOL ? step.topics ?? [] : [])));
  return [...ids].flatMap(id => {
    const topic = topics.get(id);
    return topic && kbRequiresJoin(topic) ? [topic] : [];
  }).slice(0, 3);
}
