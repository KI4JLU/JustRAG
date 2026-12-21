import { describe, it, expect, vi } from 'vitest';
import { createComposerDraft, createComposerDraftStore, draftKeyFor } from './composerDraft';

const A = draftKeyFor('kb1', 'a');
const B = draftKeyFor('kb1', 'b');
const NEW = draftKeyFor('kb1', null);

describe('draftKeyFor', () => {
  it('keys a chat by its id and a new chat by its topic', () => {
    expect(draftKeyFor('kb1', 'a')).toBe(draftKeyFor('kb2', 'a'));
    expect(draftKeyFor('kb1', null)).not.toBe(draftKeyFor('kb2', null));
    expect(draftKeyFor('kb1', null)).not.toBe(draftKeyFor('kb1', 'a'));
  });
});

describe('shared composer slots', () => {
  it('uses the chat id after admission and separates new drafts by topic or agent', () => {
    expect(draftKeyFor(null, null)).toBe('new:kb:');
    expect(draftKeyFor('one', null)).toBe('new:kb:one');
    expect(draftKeyFor('one', null, 'one')).toBe('new:agent:one');
    expect(draftKeyFor('two', null, 'one')).toBe('new:agent:one');
    expect(draftKeyFor(null, null, 'two')).toBe('new:agent:two');
    expect(draftKeyFor('two', 'saved', 'one')).toBe('chat:saved');
  });

  it('leaves a reopened new-agent draft with the new cursor when an older send gets its id', () => {
    const store = createComposerDraftStore();
    const key = draftKeyFor(null, null, 'atlas');
    const first = store.createCursor(key);
    const visit = first.visit();
    first.switchTo(A);
    const reopened = store.createCursor(key);
    reopened.set('another question');
    store.moveParked(key, B, visit);
    expect(store.entries()).toEqual({ [key]: 'another question' });
  });

  it('shares edits between cursors on the same slot and isolates revisions and notifications by slot', () => {
    const store = createComposerDraftStore();
    const first = store.createCursor(A);
    const peer = store.createCursor(A);
    const other = store.createCursor(B);
    const listen = vi.fn();
    const elsewhere = vi.fn();
    peer.subscribe(listen);
    other.subscribe(elsewhere);
    first.set('one');
    expect(peer.get()).toBe('one');
    expect(peer.getRevision()).toBeGreaterThan(0);
    peer.set('two');
    expect(first.get()).toBe('two');
    const revision = first.getRevision();
    first.rekey(B);
    expect(first.getRevision()).toBe(revision);
    expect(peer.get()).toBe('');
    expect(listen).toHaveBeenCalledTimes(3);
    expect(other.get()).toBe('two');
    expect(elsewhere).toHaveBeenCalledTimes(1);
    peer.set('another draft');
    expect(first.getRevision()).toBe(revision);
    expect(elsewhere).toHaveBeenCalledTimes(1);
    store.drop(B);
    expect(first.get()).toBe('');
    expect(other.get()).toBe('');
    expect(store.entries()).toEqual({ [A]: 'another draft' });
  });
});

describe('createComposerDraft: one text per slot', () => {
  it('shows each slot its own text when switching back and forth', () => {
    const draft = createComposerDraft(NEW);
    draft.set('new chat text');
    draft.switchTo(A);
    expect(draft.get()).toBe('');
    draft.set('text of a');
    draft.switchTo(B);
    expect(draft.get()).toBe('');
    draft.switchTo(A);
    expect(draft.get()).toBe('text of a');
    draft.switchTo(NEW);
    expect(draft.get()).toBe('new chat text');
  });

  it('does nothing when the slot is already shown', () => {
    const draft = createComposerDraft(A);
    draft.set('typed');
    const revision = draft.getRevision();
    const listener = vi.fn();
    draft.subscribe(listener);
    draft.switchTo(A);
    expect(draft.get()).toBe('typed');
    expect(draft.getRevision()).toBe(revision);
    expect(listener).not.toHaveBeenCalled();
  });

  it('moves the revision and notifies on a switch, so a request for the old text is dropped', () => {
    const draft = createComposerDraft(A);
    draft.set('typed');
    const revision = draft.getRevision();
    const listener = vi.fn();
    draft.subscribe(listener);
    draft.switchTo(B);
    expect(draft.getRevision()).toBeGreaterThan(revision);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('does not keep a blank text', () => {
    const draft = createComposerDraft(A);
    draft.set('   ');
    draft.switchTo(B);
    expect(draft.entries()).toEqual({});
  });
});

describe('createComposerDraft.rekey', () => {
  it('switches to an existing draft and leaves the follow-up in its source slot', () => {
    const draft = createComposerDraft(NEW);
    draft.set('origin follow-up');
    draft.restore(A, 'already parked');
    const revision = draft.getRevision();
    const listener = vi.fn();
    draft.subscribe(listener);
    draft.rekey(A);
    expect(draft.get()).toBe('already parked');
    expect(draft.getRevision()).toBeGreaterThan(revision);
    expect(listener).toHaveBeenCalledOnce();
    expect(draft.entries()).toEqual({ [A]: 'already parked', [NEW]: 'origin follow-up' });
  });

  it('moves the text on screen to the new slot without touching text or revision', () => {
    const draft = createComposerDraft(NEW);
    draft.set('typed while the answer streams');
    const revision = draft.getRevision();
    const listener = vi.fn();
    draft.subscribe(listener);
    draft.rekey(A);
    expect(draft.get()).toBe('typed while the answer streams');
    expect(draft.getRevision()).toBe(revision);
    expect(listener).not.toHaveBeenCalled();
    draft.switchTo(B);
    draft.switchTo(NEW);
    expect(draft.get()).toBe('');
    draft.switchTo(A);
    expect(draft.get()).toBe('typed while the answer streams');
  });
});

describe('createComposerDraft.drop', () => {
  it('forgets a parked slot', () => {
    const draft = createComposerDraft(A);
    draft.set('text of a');
    draft.switchTo(B);
    draft.drop(A);
    draft.switchTo(A);
    expect(draft.get()).toBe('');
  });

  it('empties the slot on screen', () => {
    const draft = createComposerDraft(A);
    draft.set('text of a');
    draft.drop(A);
    expect(draft.get()).toBe('');
  });
});

describe('createComposerDraft.entries and hydrate', () => {
  it('lists every unsent text, the one on screen included', () => {
    const draft = createComposerDraft(A);
    draft.set('text of a');
    draft.switchTo(B);
    draft.set('text of b');
    expect(draft.entries()).toEqual({ [A]: 'text of a', [B]: 'text of b' });
  });

  it('lists a turn in flight, in front of what was typed after it', () => {
    const draft = createComposerDraft(NEW);
    draft.set('the sent question');
    const sent = draft.markInflight(draft.get());
    draft.set('');
    expect(draft.entries()).toEqual({ [NEW]: 'the sent question' });
    draft.set('and the next');
    expect(draft.entries()).toEqual({ [NEW]: 'the sent question\n\nand the next' });
    draft.settleInflight(sent, true);
    expect(draft.entries()).toEqual({ [NEW]: 'and the next' });
  });

  it('keeps each send in flight until that send settles', () => {
    const draft = createComposerDraft(A);
    const first = draft.markInflight('question in a');
    draft.switchTo(B);
    const second = draft.markInflight('question in b');
    expect(draft.entries()).toEqual({ [A]: 'question in a', [B]: 'question in b' });
    draft.settleInflight(first, true);
    expect(draft.entries()).toEqual({ [B]: 'question in b' });
    draft.settleInflight(second, true);
    expect(draft.entries()).toEqual({});
  });

  it('keeps a refused first question out of the chat another first send creates', () => {
    const store = createComposerDraftStore();
    const first = store.createCursor(NEW);
    const sentA = first.markInflight('question a');
    const second = store.createCursor(NEW);
    const sentB = second.markInflight('question b');

    first.settleInflight(sentA, false, 'question a');
    expect(second.get()).toBe('');
    expect(store.entries()[NEW]).toContain('question a');
    second.rekey(A);
    second.settleInflight(sentB, true);
    expect(second.get()).toBe('');
    expect(store.entries()).toEqual({ [NEW]: 'question a' });
    expect(store.hasDraft(NEW)).toBe(true);
  });

  it('puts a refused question back into its own composer before an earlier one', () => {
    const draft = createComposerDraft(NEW);
    const earlier = draft.markInflight('question a');
    const own = draft.markInflight('question b');
    draft.settleInflight(earlier, false, 'question a');
    draft.settleInflight(own, false, 'question b', () => draft.set('question b'));
    expect(draft.entries()).toEqual({ [NEW]: 'question b' });
  });

  it('does not restore a refused question of a deleted chat', () => {
    const draft = createComposerDraft(A);
    const sent = draft.markInflight('question');
    draft.drop(A);
    draft.settleInflight(sent, false, 'question');
    expect(draft.entries()).toEqual({});
  });

  it('moves a parked new-chat text to the chat its send created', () => {
    const store = createComposerDraftStore();
    const draft = store.createCursor(NEW);
    const visit = draft.visit();
    draft.set('typed after the send');
    draft.switchTo(B);
    store.moveParked(NEW, A, visit);
    expect(draft.entries()).toEqual({ [A]: 'typed after the send' });
    draft.switchTo(NEW);
    expect(draft.get()).toBe('');
    draft.switchTo(A);
    expect(draft.get()).toBe('typed after the send');
  });

  it('does not hand a later new chat\'s text to an earlier send', () => {
    const store = createComposerDraftStore();
    const draft = store.createCursor(NEW);
    const visit = draft.visit();
    draft.switchTo(B);
    draft.switchTo(NEW);
    draft.set('a different new chat');
    draft.switchTo(B);
    store.moveParked(NEW, A, visit);
    expect(draft.entries()).toEqual({ [NEW]: 'a different new chat' });
  });

  it('restores a refused text into its slot only when that is empty', () => {
    const draft = createComposerDraft(A);
    draft.switchTo(B);
    draft.restore(A, 'refused question');
    draft.set('typed in b');
    draft.restore(B, 'other refused');
    expect(draft.entries()).toEqual({ [A]: 'refused question', [B]: 'typed in b' });
  });

  it.each([true, false])('keeps both drafts when the saved chat already has text (subscribed: %s)', subscribed => {
    const store = createComposerDraftStore();
    const source = store.createCursor(NEW);
    const visit = source.visit();
    source.set('follow-up before admission');
    const saved = store.createCursor(A);
    const unsubscribe = saved.subscribe(() => {});
    saved.set('newer draft from history');
    if (!subscribed) unsubscribe();

    store.moveParked(NEW, A, visit);
    expect(store.entries()).toEqual({ [NEW]: 'follow-up before admission', [A]: 'newer draft from history' });
  });

  it('files an in-flight turn under the slot it was sent from', () => {
    const draft = createComposerDraft(NEW);
    draft.markInflight('the sent question');
    draft.rekey(A);
    draft.switchTo(B);
    expect(draft.entries()).toEqual({ [NEW]: 'the sent question' });
  });

  it('shows saved text in the slot on screen and parks the rest', () => {
    const draft = createComposerDraft(A);
    draft.hydrate({ [A]: 'saved a', [B]: 'saved b' });
    expect(draft.get()).toBe('saved a');
    draft.switchTo(B);
    expect(draft.get()).toBe('saved b');
  });

  it('keeps what is already typed over saved text', () => {
    const draft = createComposerDraft(A);
    draft.set('typed');
    draft.switchTo(B);
    draft.set('typed b');
    draft.hydrate({ [A]: 'saved a', [B]: 'saved b' });
    expect(draft.get()).toBe('typed b');
    draft.switchTo(A);
    expect(draft.get()).toBe('typed');
  });
});

describe('watchDraft: whether a chat holds unsent text', () => {
  it('tells only when the slot gains or loses text, and makes no slot', () => {
    const store = createComposerDraftStore();
    const key = draftKeyFor(null, 'c1');
    const heard = vi.fn();
    const stop = store.watchDraft(key, heard);
    expect(store.hasDraft(key)).toBe(false);
    expect(store.entries()).toEqual({});

    const cursor = store.createCursor(key);
    cursor.set('H');
    cursor.set('Hallo');
    cursor.set('Hallo Welt');
    expect(store.hasDraft(key)).toBe(true);
    expect(heard).toHaveBeenCalledTimes(1);

    cursor.set('   ');
    expect(store.hasDraft(key)).toBe(false);
    expect(heard).toHaveBeenCalledTimes(2);

    stop();
    cursor.set('wieder');
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it('keeps a draft parked by a chat switch, and hears texts of an earlier session', () => {
    const store = createComposerDraftStore();
    const key = draftKeyFor(null, 'c1');
    const later = draftKeyFor(null, 'c8');
    const heard = vi.fn();
    const heardLater = vi.fn();
    store.watchDraft(key, heard);
    store.watchDraft(later, heardLater);
    const cursor = store.createCursor(key);
    cursor.set('Hallo');
    cursor.switchTo(draftKeyFor(null, 'c2'));
    expect(store.hasDraft(key)).toBe(true);
    expect(heard).toHaveBeenCalledTimes(1);
    store.hydrate({ [later]: 'aus der letzten Sitzung' });
    expect(store.hasDraft(later)).toBe(true);
    expect(heardLater).toHaveBeenCalledTimes(1);
  });

  it('hears a first send carrying the text to the saved chat', () => {
    const store = createComposerDraftStore();
    const saved = draftKeyFor(null, 'c9');
    const heard = vi.fn();
    store.watchDraft(saved, heard);
    const cursor = store.createCursor(draftKeyFor('kb1', null));
    cursor.set('Frage');
    cursor.rekey(saved);
    expect(store.hasDraft(saved)).toBe(true);
    expect(heard).toHaveBeenCalledTimes(1);
    store.drop(saved);
    expect(store.hasDraft(saved)).toBe(false);
    expect(heard).toHaveBeenCalledTimes(2);
  });
});
