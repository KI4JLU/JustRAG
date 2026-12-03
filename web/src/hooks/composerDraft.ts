// One draft per useChat instance. It survives composer unmounts while only
// the input and its buttons subscribe to changes.
export function createComposerDraft() {
  let text = '';
  let revision = 0;
  const listeners = new Set<() => void>();
  return {
    get: () => text,
    getRevision: () => revision,
    hasText: () => text.trim().length > 0,
    set(value: string) {
      if (value === text) return;
      text = value;
      revision++;
      listeners.forEach(notify => notify());
    },
    subscribe(notify: () => void) {
      listeners.add(notify);
      return () => { listeners.delete(notify); };
    },
  };
}
