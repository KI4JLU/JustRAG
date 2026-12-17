/** The overview a topic is listed in. */
export type TopicSection = 'my-topics' | 'shared-topics' | 'discover';

/**
 * Which overview lists a topic: „Mein Wissen" for one the user owns,
 * „Entdecken" for a public one they have not joined, „Geteiltes
 * Wissen" otherwise (shared with them, or a joined public topic).
 */
export function topicSection(topic: { isPublic: boolean; isOwner: boolean; isJoined: boolean }): TopicSection {
  if (topic.isPublic) return topic.isJoined ? 'shared-topics' : 'discover';
  return topic.isOwner ? 'my-topics' : 'shared-topics';
}
