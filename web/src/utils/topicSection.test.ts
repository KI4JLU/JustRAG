import { describe, expect, it } from 'vitest';
import { topicSection } from './topicSection';

// ORACLE: the three overviews' own lists — MyTopicsView shows owned topics,
// SharedTopicsView private topics shared with the user plus joined public
// ones, DiscoverView the public catalog.
describe('topicSection', () => {
  it.each([
    [{ isPublic: false, isOwner: true, isJoined: false }, 'my-topics'],
    [{ isPublic: false, isOwner: false, isJoined: false }, 'shared-topics'],
    [{ isPublic: true, isOwner: false, isJoined: true }, 'shared-topics'],
    [{ isPublic: true, isOwner: false, isJoined: false }, 'discover'],
    // A public topic has no owner; a role there never moves it to „Mein Wissen".
    [{ isPublic: true, isOwner: true, isJoined: false }, 'discover'],
  ] as const)('%o is listed in %s', (topic, section) => {
    expect(topicSection(topic)).toBe(section);
  });
});
