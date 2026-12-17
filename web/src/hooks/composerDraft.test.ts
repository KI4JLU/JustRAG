import { describe, it, expect, vi } from 'vitest';
import { createComposerDraft, draftKeyFor } from './composerDraft';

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
    draft.clearInflight(sent);
    expect(draft.entries()).toEqual({ [NEW]: 'and the next' });
  });

  it('keeps each send in flight until that send settles', () => {
    const draft = createComposerDraft(A);
    const first = draft.markInflight('question in a');
    draft.switchTo(B);
    const second = draft.markInflight('question in b');
    expect(draft.entries()).toEqual({ [A]: 'question in a', [B]: 'question in b' });
    draft.clearInflight(first);
    expect(draft.entries()).toEqual({ [B]: 'question in b' });
    draft.clearInflight(second);
    expect(draft.entries()).toEqual({});
  });

  it('moves a parked new-chat text to the chat its send created', () => {
    const draft = createComposerDraft(NEW);
    const visit = draft.visit();
    draft.set('typed after the send');
    draft.switchTo(B);
    draft.moveParked(NEW, A, visit);
    expect(draft.entries()).toEqual({ [A]: 'typed after the send' });
    draft.switchTo(NEW);
    expect(draft.get()).toBe('');
    draft.switchTo(A);
    expect(draft.get()).toBe('typed after the send');
  });

  it('does not hand a later new chat\'s text to an earlier send', () => {
    const draft = createComposerDraft(NEW);
    const visit = draft.visit();
    draft.switchTo(B);
    draft.switchTo(NEW);
    draft.set('a different new chat');
    draft.switchTo(B);
    draft.moveParked(NEW, A, visit);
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

  it('leaves a new-chat text on screen where it is', () => {
    const draft = createComposerDraft(NEW);
    draft.set('on screen');
    draft.moveParked(NEW, A, draft.visit());
    expect(draft.get()).toBe('on screen');
    expect(draft.entries()).toEqual({ [NEW]: 'on screen' });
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
  it('tells only when a slot gains or loses text, on screen or parked', () => {
    const draft = createComposerDraft(draftKeyFor(null, 'c1'));
    const c1 = draftKeyFor(null, 'c1');
    const heard = vi.fn();
    const stop = draft.watchDraft(c1, heard);
    expect(draft.hasDraft(c1)).toBe(false);

    draft.set('H');
    draft.set('Hallo');
    draft.set('Hallo Welt');
    expect(draft.hasDraft(c1)).toBe(true);
    expect(heard).toHaveBeenCalledTimes(1);

    // Parked by a chat switch: still a draft, no news.
    draft.switchTo(draftKeyFor(null, 'c2'));
    expect(draft.hasDraft(c1)).toBe(true);
    expect(heard).toHaveBeenCalledTimes(1);

    draft.drop(c1);
    expect(draft.hasDraft(c1)).toBe(false);
    expect(heard).toHaveBeenCalledTimes(2);

    stop();
    draft.restore(c1, 'wieder');
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it('hears a first send carry the text to the saved chat, and texts saved earlier', () => {
    const draft = createComposerDraft(draftKeyFor('kb1', null));
    const saved = draftKeyFor(null, 'c9');
    const later = draftKeyFor(null, 'c8');
    const heard = vi.fn();
    const heardLater = vi.fn();
    draft.watchDraft(saved, heard);
    draft.watchDraft(later, heardLater);
    draft.set('Frage');
    draft.rekey(saved);
    expect(heard).toHaveBeenCalledTimes(1);
    draft.hydrate({ [later]: 'aus der letzten Sitzung' });
    expect(draft.hasDraft(later)).toBe(true);
    expect(heardLater).toHaveBeenCalledTimes(1);
  });
});
