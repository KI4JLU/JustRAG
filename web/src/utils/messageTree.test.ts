import { describe, it, expect } from 'vitest';
import type { Message } from '../types';
import {
  buildMessageMap,
  getPathToRoot,
  findDefaultLeaf,
  addMessageToTree,
  updateMessageInTree,
  remapMessageId,
  nearestPersistedAncestorId,
  removeSubtree,
} from './messageTree';

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------
function msg(id: string, role: 'user' | 'ai', parentMessageId?: string): Message {
  return { id, role, content: `msg-${id}`, parentMessageId };
}

// A simple linear chain: u1 -> a1 -> u2 -> a2
const linearMessages: Message[] = [
  msg('u1', 'user'),
  msg('a1', 'ai', 'u1'),
  msg('u2', 'user', 'a1'),
  msg('a2', 'ai', 'u2'),
];

// A branching tree:
//   u1 -> a1 -> u2 -> a2
//           \-> u3 -> a3
const branchingMessages: Message[] = [
  msg('u1', 'user'),
  msg('a1', 'ai', 'u1'),
  msg('u2', 'user', 'a1'),
  msg('a2', 'ai', 'u2'),
  msg('u3', 'user', 'a1'),
  msg('a3', 'ai', 'u3'),
];

// ---------------------------------------------------------------------------
// buildMessageMap
// ---------------------------------------------------------------------------
describe('buildMessageMap', () => {
  it('creates a map with all messages keyed by id', () => {
    const map = buildMessageMap(linearMessages);
    expect(map.size).toBe(4);
    expect(map.has('u1')).toBe(true);
    expect(map.has('a2')).toBe(true);
  });

  it('computes childIds from parentMessageId', () => {
    const map = buildMessageMap(linearMessages);
    expect(map.get('u1')!.childIds).toEqual(['a1']);
    expect(map.get('a1')!.childIds).toEqual(['u2']);
    expect(map.get('a2')!.childIds).toEqual([]);
  });

  it('computes multiple childIds at a branch point', () => {
    const map = buildMessageMap(branchingMessages);
    expect(map.get('a1')!.childIds).toEqual(['u2', 'u3']);
  });

  it('returns an empty map for empty input', () => {
    const map = buildMessageMap([]);
    expect(map.size).toBe(0);
  });

  it('skips messages without IDs', () => {
    const msgs: Message[] = [
      { role: 'user', content: 'no id' },
      msg('a1', 'ai'),
    ];
    const map = buildMessageMap(msgs);
    expect(map.size).toBe(1);
    expect(map.has('a1')).toBe(true);
  });
});

// ---------------------------------------------------------------------------
// getPathToRoot
// ---------------------------------------------------------------------------
describe('getPathToRoot', () => {
  it('returns root-first path from root to the given leaf', () => {
    const map = buildMessageMap(linearMessages);
    const path = getPathToRoot(map, 'a2');
    expect(path.map(m => m.id)).toEqual(['u1', 'a1', 'u2', 'a2']);
  });

  it('returns single-element path for a root message', () => {
    const map = buildMessageMap(linearMessages);
    const path = getPathToRoot(map, 'u1');
    expect(path.map(m => m.id)).toEqual(['u1']);
  });

  it('returns empty array for null leafId', () => {
    const map = buildMessageMap(linearMessages);
    expect(getPathToRoot(map, null)).toEqual([]);
  });

  it('returns empty array for unknown leafId', () => {
    const map = buildMessageMap(linearMessages);
    expect(getPathToRoot(map, 'nonexistent')).toEqual([]);
  });
});

// ---------------------------------------------------------------------------
// findDefaultLeaf
// ---------------------------------------------------------------------------
describe('findDefaultLeaf', () => {
  it('follows last child at each branch to reach the deepest leaf', () => {
    const map = buildMessageMap(branchingMessages);
    // Last root = u1, a1 has children [u2, u3], last = u3, u3 -> a3 (leaf)
    expect(findDefaultLeaf(map)).toBe('a3');
  });

  it('returns the deepest node in a linear chain', () => {
    const map = buildMessageMap(linearMessages);
    expect(findDefaultLeaf(map)).toBe('a2');
  });

  it('returns null for an empty map', () => {
    expect(findDefaultLeaf(new Map())).toBeNull();
  });

  // A2 was generated after A1, then the user went back to A1 and kept
  // chatting under it: the chat opens on that newest continuation, not on A2.
  it('opens on the newest leaf even when it hangs under an older sibling', () => {
    const at = (m: Message, createdAt: string): Message => ({ ...m, createdAt });
    const map = buildMessageMap([
      at(msg('u1', 'user'), '2026-11-01T10:00:00Z'),
      at(msg('a1', 'ai', 'u1'), '2026-11-01T10:01:00Z'),
      at(msg('a2', 'ai', 'u1'), '2026-11-01T10:02:00Z'),
      at(msg('u2', 'user', 'a1'), '2026-11-01T10:03:00Z'),
      at(msg('a3', 'ai', 'u2'), '2026-11-01T10:04:00Z'),
    ]);
    expect(findDefaultLeaf(map)).toBe('a3');
  });

  it('keeps the last-child leaf on equal timestamps', () => {
    const t = '2026-11-01T10:00:00Z';
    const map = buildMessageMap(branchingMessages.map(m => ({ ...m, createdAt: t })));
    expect(findDefaultLeaf(map)).toBe('a3');
  });
});

// ---------------------------------------------------------------------------
// addMessageToTree
// ---------------------------------------------------------------------------
// Oracle for the frozen chat copy (go-backend/internal/chat/feedback_copy.go,
// TestFrozenCopyFollowsTheRatedBranch uses the same fixture): the view follows
// parent pointers only, so a chat whose messages have none shows its newest
// answer alone, and the copy of that answer holds exactly that.
describe('parentless chat (frozen copy parity)', () => {
  it('shows the rated answer alone for Q1, A1, Q2, A2 without parents', () => {
    const at = (s: number) => new Date(Date.UTC(2026, 0, 1, 0, 0, s)).toISOString();
    const rows: Message[] = [
      { ...msg('q1', 'user'), createdAt: at(0) },
      { ...msg('a1', 'ai'), createdAt: at(1) },
      { ...msg('q2', 'user'), createdAt: at(2) },
      { ...msg('a2', 'ai'), createdAt: at(3) },
    ];
    const map = buildMessageMap(rows);
    const leaf = findDefaultLeaf(map);
    expect(leaf).toBe('a2');
    expect(getPathToRoot(map, leaf).map(m => m.id)).toEqual(['a2']);
  });
});

describe('addMessageToTree', () => {
  it('adds a new message and updates parent childIds', () => {
    const map = buildMessageMap(linearMessages);
    const newMsg = msg('u3', 'user', 'a2');
    const updated = addMessageToTree(map, newMsg);

    expect(updated.has('u3')).toBe(true);
    expect(updated.get('u3')!.childIds).toEqual([]);
    expect(updated.get('a2')!.childIds).toContain('u3');
  });

  it('returns a new Map (does not mutate original)', () => {
    const map = buildMessageMap(linearMessages);
    const newMsg = msg('u3', 'user', 'a2');
    const updated = addMessageToTree(map, newMsg);

    expect(updated).not.toBe(map);
    expect(map.has('u3')).toBe(false);
  });

  it('handles message without an id gracefully', () => {
    const map = buildMessageMap(linearMessages);
    const noId: Message = { role: 'user', content: 'no id' };
    const updated = addMessageToTree(map, noId);
    expect(updated.size).toBe(map.size);
  });
});

// ---------------------------------------------------------------------------
// updateMessageInTree
// ---------------------------------------------------------------------------
describe('updateMessageInTree', () => {
  it('updates content while preserving childIds', () => {
    const map = buildMessageMap(linearMessages);
    const updated = updateMessageInTree(map, 'a1', { content: 'new content' });

    expect(updated.get('a1')!.content).toBe('new content');
    expect(updated.get('a1')!.childIds).toEqual(map.get('a1')!.childIds);
  });

  it('returns unchanged map for unknown id', () => {
    const map = buildMessageMap(linearMessages);
    const updated = updateMessageInTree(map, 'nonexistent', { content: 'x' });
    expect(updated.size).toBe(map.size);
  });
});

// ---------------------------------------------------------------------------
// remapMessageId
// ---------------------------------------------------------------------------
describe('remapMessageId', () => {
  it('replaces temp ID with real ID', () => {
    const map = buildMessageMap(linearMessages);
    const updated = remapMessageId(map, 'a2', 'real-a2');

    expect(updated.has('a2')).toBe(false);
    expect(updated.has('real-a2')).toBe(true);
    expect(updated.get('real-a2')!.id).toBe('real-a2');
  });

  // Oracle: the temp id literal passed in. The row key must stay the id the
  // message was rendered under, or the transcript remounts the row mid-stream.
  it('keeps the temp ID as renderKey, across repeated remaps', () => {
    const map = buildMessageMap(linearMessages);
    const once = remapMessageId(map, 'a2', 'real-a2');
    expect(once.get('real-a2')!.renderKey).toBe('a2');
    const twice = remapMessageId(once, 'real-a2', 'final-a2');
    expect(twice.get('final-a2')!.renderKey).toBe('a2');
  });

  it('updates parent childIds reference', () => {
    const map = buildMessageMap(linearMessages);
    const updated = remapMessageId(map, 'a2', 'real-a2');

    expect(updated.get('u2')!.childIds).toContain('real-a2');
    expect(updated.get('u2')!.childIds).not.toContain('a2');
  });

  it('updates children parentMessageId reference', () => {
    const map = buildMessageMap(linearMessages);
    // Remap a1 which has child u2
    const updated = remapMessageId(map, 'a1', 'real-a1');

    expect(updated.get('u2')!.parentMessageId).toBe('real-a1');
  });

  it('returns unchanged map for unknown tempId', () => {
    const map = buildMessageMap(linearMessages);
    const updated = remapMessageId(map, 'nonexistent', 'real');
    expect(updated.size).toBe(map.size);
  });
});

describe('nearestPersistedAncestorId', () => {
  // A failed send leaves a temp-error leaf whose ancestors up to the last
  // real message are all temp ids: temp-error -> temp-user -> <real parent>.
  const map = buildMessageMap([
    msg('real-a1', 'ai', 'real-u1'),
    msg('temp-user-123', 'user', 'real-a1'),
    msg('temp-error-123', 'ai', 'temp-user-123'),
  ]);

  it('returns the id itself when it is already persisted (non-temp)', () => {
    expect(nearestPersistedAncestorId(map, 'real-a1')).toBe('real-a1');
  });

  it('walks past temp ancestors to the nearest persisted id', () => {
    expect(nearestPersistedAncestorId(map, 'temp-error-123')).toBe('real-a1');
  });

  it('returns null when the whole chain is temp / unpersisted', () => {
    const allTemp = buildMessageMap([
      msg('temp-user-9', 'user'),
      msg('temp-error-9', 'ai', 'temp-user-9'),
    ]);
    expect(nearestPersistedAncestorId(allTemp, 'temp-error-9')).toBeNull();
  });

  it('returns null for null/undefined input', () => {
    expect(nearestPersistedAncestorId(map, undefined)).toBeNull();
    expect(nearestPersistedAncestorId(map, null)).toBeNull();
  });
});

describe('removeSubtree', () => {
  it('removes the node with its descendants and unlinks it from its parent', () => {
    let m = new Map<string, Message>();
    m = addMessageToTree(m, { id: 'p', role: 'ai', content: '' });
    m = addMessageToTree(m, { id: 'q', role: 'user', content: '', parentMessageId: 'p' });
    m = addMessageToTree(m, { id: 'e', role: 'ai', content: '', parentMessageId: 'q' });
    m = addMessageToTree(m, { id: 's', role: 'user', content: '', parentMessageId: 'p' });
    const out = removeSubtree(m, 'q');
    expect([...out.keys()].sort()).toEqual(['p', 's']);
    expect(out.get('p')?.childIds).toEqual(['s']);
    expect(removeSubtree(m, 'missing')).toBe(m);
  });
});
