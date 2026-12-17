import { createContext, useCallback, useContext, useSyncExternalStore } from 'react';
import { draftKeyFor, type ComposerDraftStore } from '../hooks/composerDraft';

const ComposerDraftsContext = createContext<ComposerDraftStore | null>(null);

export const ComposerDraftsProvider = ComposerDraftsContext.Provider;

/** Whether a saved chat holds text the user has not sent. False outside a login. */
export function useChatHasDraft(chatId: string | null): boolean {
  const store = useContext(ComposerDraftsContext);
  const key = store && chatId ? draftKeyFor(null, chatId) : null;
  const subscribe = useCallback(
    (listener: () => void) => (store && key ? store.watchDraft(key, listener) : () => {}),
    [store, key],
  );
  const read = useCallback(() => !!store && !!key && store.hasDraft(key), [store, key]);
  return useSyncExternalStore(subscribe, read);
}
