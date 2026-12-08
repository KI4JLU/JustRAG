import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import {
  COMPOSER_DRAFTS_KEY, discardStashedDrafts, registerLiveDrafts, stashLiveDrafts, takeStashedDrafts,
} from './composerDraftStash';

function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() { return data.size; },
    clear: () => data.clear(),
    getItem: (k: string) => data.get(k) ?? null,
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    removeItem: (k: string) => { data.delete(k); },
    setItem: (k: string, v: string) => { data.set(k, v); },
  } as Storage;
}

let storage: Storage;
let unregister: () => void = () => {};
beforeEach(() => {
  storage = memoryStorage();
  vi.stubGlobal('sessionStorage', storage);
});
afterEach(() => {
  unregister();
  unregister = () => {};
  vi.unstubAllGlobals();
});

describe('composer draft stash', () => {
  it('gives the same user the texts back, once', () => {
    unregister = registerLiveDrafts('u1', () => ({ 'chat:a': 'text of a', 'new:kb1': 'new' }));
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toEqual({ 'chat:a': 'text of a', 'new:kb1': 'new' });
    expect(takeStashedDrafts('u1')).toBeNull();
  });

  it('gives another user nothing and removes the texts unread', () => {
    unregister = registerLiveDrafts('u1', () => ({ 'chat:a': 'text of a' }));
    stashLiveDrafts();
    expect(takeStashedDrafts('u2')).toBeNull();
    expect(storage.getItem(COMPOSER_DRAFTS_KEY)).toBeNull();
    expect(takeStashedDrafts('u1')).toBeNull();
  });

  it('leaves nothing after a deliberate logout', () => {
    unregister = registerLiveDrafts('u1', () => ({ 'chat:a': 'text of a' }));
    stashLiveDrafts();
    discardStashedDrafts();
    expect(takeStashedDrafts('u1')).toBeNull();
  });

  it('clears an earlier stash when the composer is empty', () => {
    unregister = registerLiveDrafts('u1', () => ({ 'chat:a': 'text of a' }));
    stashLiveDrafts();
    unregister();
    unregister = registerLiveDrafts('u1', () => ({}));
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toBeNull();
  });

  it('stashes nothing when no composer is open', () => {
    stashLiveDrafts();
    expect(storage.getItem(COMPOSER_DRAFTS_KEY)).toBeNull();
  });

  it('keeps an earlier stash when the session ends before a composer opened', () => {
    unregister = registerLiveDrafts('u1', () => ({ 'chat:a': 'text of a' }));
    stashLiveDrafts();
    unregister();
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toEqual({ 'chat:a': 'text of a' });
  });

  it('forgets a composer that unregistered', () => {
    const off = registerLiveDrafts('u1', () => ({ 'chat:a': 'text of a' }));
    off();
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toBeNull();
  });

  it('does not let an old composer unregister a newer one', () => {
    const first = registerLiveDrafts('u1', () => ({ 'chat:a': 'first' }));
    unregister = registerLiveDrafts('u1', () => ({ 'chat:a': 'second' }));
    first();
    stashLiveDrafts();
    expect(takeStashedDrafts('u1')).toEqual({ 'chat:a': 'second' });
  });

  it('survives a storage that refuses the write', () => {
    storage.setItem = () => { throw new DOMException('full', 'QuotaExceededError'); };
    unregister = registerLiveDrafts('u1', () => ({ 'chat:a': 'text of a' }));
    expect(() => stashLiveDrafts()).not.toThrow();
  });

  it('ignores a stash it cannot read', () => {
    storage.setItem(COMPOSER_DRAFTS_KEY, '{not json');
    expect(takeStashedDrafts('u1')).toBeNull();
    storage.setItem(COMPOSER_DRAFTS_KEY, JSON.stringify({ userId: 'u1', drafts: { a: 5 } }));
    expect(takeStashedDrafts('u1')).toBeNull();
  });
});
