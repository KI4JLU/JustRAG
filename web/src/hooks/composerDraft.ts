/** Saved chats share an id space. A new chat belongs to its topic or agent. */
export function draftKeyFor(kbId: string | null | undefined, chatId: string | null | undefined, agentId?: string): string {
  if (chatId) return `chat:${chatId}`;
  return agentId ? `new:agent:${agentId}` : `new:kb:${kbId ?? ''}`;
}

interface Slot {
  key: string;
  text: string;
  revision: number;
  visits: number;
  listeners: Set<() => void>;
}

export function createComposerDraftStore() {
  const slots = new Map<string, Slot>();
  // `refused`: the text waits until the other sends from its slot are settled.
  const inflight = new Map<symbol, { key: string; text: string; refused?: boolean }>();
  // Watchers of whether a slot holds text (the history's draft marker). They
  // hear only that flip, so typing re-renders no row, and they make no slot.
  const watchers = new Map<string, Set<() => void>>();
  const holdsText = (text: string) => !!text.trim();
  const slotFor = (key: string) => {
    let slot = slots.get(key);
    if (!slot) {
      slot = { key, text: '', revision: 0, visits: 0, listeners: new Set() };
      slots.set(key, slot);
    }
    return slot;
  };
  const setText = (slot: Slot, value: string) => {
    if (slot.text === value) return false;
    const flipped = holdsText(slot.text) !== holdsText(value);
    slot.text = value;
    slot.revision++;
    if (flipped) watchers.get(slot.key)?.forEach(notify => notify());
    return true;
  };
  const hasDraft = (key: string) => holdsText(slots.get(key)?.text ?? '');
  const watchDraft = (key: string, listener: () => void) => {
    let set = watchers.get(key);
    if (!set) watchers.set(key, set = new Set());
    set.add(listener);
    return () => {
      set.delete(listener);
      if (!set.size && watchers.get(key) === set) watchers.delete(key);
    };
  };
  const publish = (slot: Slot) => slot.listeners.forEach(notify => notify());
  const write = (slot: Slot, value: string) => {
    if (setText(slot, value)) publish(slot);
  };
  const restore = (key: string, value: string) => {
    if (value.trim() && !slots.get(key)?.text.trim()) write(slotFor(key), value);
  };
  const drop = (key: string) => {
    for (const [id, send] of inflight) {
      if (send.key === key) inflight.delete(id);
    }
    const slot = slots.get(key);
    if (slot) write(slot, '');
  };
  const pending = (key: string) => [...inflight.values()].some(send => send.key === key && !send.refused);
  const releaseRefused = (key: string) => {
    if (pending(key)) return;
    for (const [id, send] of inflight) {
      if (send.key !== key) continue;
      inflight.delete(id);
      restore(key, send.text);
    }
  };
  const entries = (): Record<string, string> => {
    const all: Record<string, string> = {};
    for (const [key, slot] of slots) {
      if (slot.text.trim()) all[key] = slot.text;
    }
    for (const sent of inflight.values()) {
      if (!sent.text.trim()) continue;
      const typed = all[sent.key];
      all[sent.key] = typed ? `${sent.text}\n\n${typed}` : sent.text;
    }
    return all;
  };
  const hydrate = (saved: Record<string, string>) => {
    for (const [key, value] of Object.entries(saved)) restore(key, value);
  };

  const moveParked = (from: string, to: string, visit: number) => {
    const source = slots.get(from);
    if (!source || source.visits !== visit || !source.text.trim()) return;
    const value = source.text;
    const target = slotFor(to);
    if (target.text) return;
    setText(source, '');
    setText(target, value);
    publish(source);
    publish(target);
  };

  function createCursor(initialKey = draftKeyFor(null, null)) {
    let key = initialKey;
    let slot = slotFor(key);
    // Rendering a cursor is speculative. Its initial slot counts as a visit
    // once the composer subscribes, edits, or starts a send.
    let entered = false;
    const visit = () => {
      if (!entered) {
        slot.visits++;
        entered = true;
      }
      return slot.visits;
    };
    // Only edits in this slot and switches by this cursor advance its revision.
    let revisionOffset = -slot.revision;
    const getRevision = () => revisionOffset + slot.revision;
    const listeners = new Set<() => void>();
    const notify = () => listeners.forEach(listener => listener());
    const select = (next: string, revision: number) => {
      slot.listeners.delete(notify);
      key = next;
      slot = slotFor(key);
      slot.visits++;
      entered = true;
      revisionOffset = revision - slot.revision;
      if (listeners.size) slot.listeners.add(notify);
    };
    return {
      get: () => slot.text,
      getRevision,
      getKey: () => key,
      hasText: () => !!slot.text.trim(),
      set(value: string) {
        visit();
        write(slot, value);
      },
      subscribe(listener: () => void) {
        visit();
        listeners.add(listener);
        slot.listeners.add(notify);
        return () => {
          listeners.delete(listener);
          if (!listeners.size) slot.listeners.delete(notify);
        };
      },
      switchTo(next: string) {
        if (next === key) return;
        const previous = slot;
        select(next, getRevision() + 1);
        if (!previous.listeners.size && !previous.text.trim()) write(previous, '');
        notify();
      },
      /** A first admission or branch carries the text, including its revision. */
      rekey(next: string) {
        if (next === key) return;
        const revision = getRevision();
        const previous = slot;
        const target = slotFor(next);
        if (target.text) {
          select(next, revision + 1);
          notify();
          return;
        }
        const changedTarget = setText(target, previous.text);
        const changedSource = setText(previous, '');
        select(next, revision);
        // Observers of either slot see the completed move. This cursor's
        // subscribers already show the carried text.
        if (changedSource) publish(previous);
        if (changedTarget) target.listeners.forEach(listener => { if (listener !== notify) listener(); });
      },
      visit,
      markInflight(text: string) {
        const id = Symbol('inflight');
        inflight.set(id, { key, text });
        return id;
      },
      /** `onRefused` puts the text back into the composer it was sent from. Without it the text
       * returns to its slot, but not while another send from there is open: the chat that send
       * creates takes the slot's text along. */
      settleInflight(id: symbol, accepted: boolean, text = '', onRefused?: () => void) {
        const send = inflight.get(id);
        // Deleting the chat invalidated this send and its right to restore text.
        if (!send) return;
        if (!accepted && !onRefused) inflight.set(id, { key: send.key, text, refused: true });
        else {
          inflight.delete(id);
          if (!accepted) onRefused?.();
        }
        releaseRefused(send.key);
      },
      restore, drop, entries, hydrate,
    };
  }
  return { createCursor, entries, hydrate, drop, restore, moveParked, hasDraft, watchDraft };
}

export type ComposerDraftStore = ReturnType<typeof createComposerDraftStore>;
export type ComposerDraft = ReturnType<ComposerDraftStore['createCursor']>;

/** A standalone composer for isolated components and stories. */
export function createComposerDraft(initialKey?: string): ComposerDraft {
  return createComposerDraftStore().createCursor(initialKey);
}
