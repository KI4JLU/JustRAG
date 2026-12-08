/** Where a draft lives: one slot per chat, and one per topic for a chat that
 * does not exist yet. Chat ids are unique across topics, so the topic only
 * matters for the new-chat slot. */
export function draftKeyFor(kbId: string | null | undefined, chatId: string | null | undefined): string {
  return chatId ? `chat:${chatId}` : `new:${kbId ?? ''}`;
}

// One composer draft per useChat instance, one text per chat. The store shows
// the text of the current slot; `switchTo` parks it and loads another slot's.
// It survives composer unmounts while only the input and its buttons
// subscribe to changes.
export function createComposerDraft(initialKey: string = draftKeyFor(null, null)) {
  let key = initialKey;
  let text = '';
  let revision = 0;
  // Texts of every slot but the current one. Only non-blank texts are kept.
  const parked = new Map<string, string>();
  // Texts of turns that left the composer and are not accepted yet, one per
  // send. They are in no slot, so a session that ends meanwhile takes them along.
  const inflight = new Map<symbol, { key: string; text: string }>();
  // How often each slot was opened: a late first-send id only claims the
  // new-chat text of the visit that sent it, not a later new chat's.
  const visits = new Map<string, number>();
  const listeners = new Set<() => void>();
  const notifyAll = () => listeners.forEach(notify => notify());
  const park = (slot: string, value: string) => {
    if (value.trim().length > 0) parked.set(slot, value);
    else parked.delete(slot);
  };
  return {
    get: () => text,
    getRevision: () => revision,
    getKey: () => key,
    hasText: () => text.trim().length > 0,
    set(value: string) {
      if (value === text) return;
      text = value;
      revision++;
      notifyAll();
    },
    /** Shows another slot's text and parks the current one. The revision
     * moves, so a request made for the old text (improve-draft) is dropped. */
    switchTo(next: string) {
      if (next === key) return;
      park(key, text);
      key = next;
      visits.set(next, (visits.get(next) ?? 0) + 1);
      text = parked.get(next) ?? '';
      parked.delete(next);
      revision++;
      notifyAll();
    },
    /** The text on screen becomes `next`'s: the chat it is typed into got an
     * id (first send), or a branch took its place. Neither text nor revision
     * moves — a send in flight judges its draft by them. */
    rekey(next: string) {
      if (next === key) return;
      parked.delete(next);
      key = next;
    },
    /** Which visit of its slot the composer is in (see `moveParked`). */
    visit: () => visits.get(key) ?? 0,
    /** A chat got its id while its composer was not on screen: what was
     * typed into its new-chat slot after the send is that chat's — unless the
     * slot was opened again since (`visit` from the send), as another chat's. */
    moveParked(from: string, to: string, visit: number) {
      if (from === key || (visits.get(from) ?? 0) !== visit) return;
      const value = parked.get(from);
      if (value === undefined) return;
      parked.delete(from);
      if (to === key) {
        if (text.trim().length === 0) { text = value; revision++; notifyAll(); }
        return;
      }
      parked.set(to, value);
    },
    /** A refused text back in the slot it was sent from, if that is empty. */
    restore(slot: string, value: string) {
      if (value.trim().length === 0) return;
      if (slot === key) {
        if (text.trim().length > 0) return;
        text = value;
        revision++;
        notifyAll();
      } else if (!parked.has(slot)) {
        parked.set(slot, value);
      }
    },
    /** Forgets a slot — its chat is gone. */
    drop(slot: string) {
      if (slot === key) {
        if (text === '') return;
        text = '';
        revision++;
        notifyAll();
        return;
      }
      parked.delete(slot);
    },
    /** Holds a sent text until the server took it; returns the handle that
     * releases it. Each send has its own. */
    markInflight(sent: string): symbol {
      const id = Symbol('inflight');
      inflight.set(id, { key, text: sent });
      return id;
    },
    clearInflight(id: symbol) { inflight.delete(id); },
    /** Every unsent text by slot, the turn in flight included. */
    entries(): Record<string, string> {
      const all: Record<string, string> = Object.fromEntries(parked);
      if (text.trim().length > 0) all[key] = text;
      for (const sent of inflight.values()) {
        if (sent.text.trim().length === 0) continue;
        const typed = all[sent.key];
        all[sent.key] = typed ? `${sent.text}\n\n${typed}` : sent.text;
      }
      return all;
    },
    /** Takes texts saved earlier. A slot already holding text keeps it. */
    hydrate(saved: Record<string, string>) {
      let shown = false;
      for (const [slot, value] of Object.entries(saved)) {
        if (value.trim().length === 0) continue;
        if (slot === key) {
          if (text.trim().length === 0) { text = value; shown = true; }
        } else if (!parked.has(slot)) {
          parked.set(slot, value);
        }
      }
      if (shown) {
        revision++;
        notifyAll();
      }
    },
    subscribe(notify: () => void) {
      listeners.add(notify);
      return () => { listeners.delete(notify); };
    },
  };
}

export type ComposerDraft = ReturnType<typeof createComposerDraft>;
